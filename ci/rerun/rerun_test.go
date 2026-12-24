// Package rerun tests the script of .github/workflows/rerun-unacquired.yml, which holds it inline: the workflow checks
// nothing out.
package rerun

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Jobs as `gh api repos/OWNER/REPO/actions/runs/ID/attempts/N/jobs` returned them, cut to the fields the script reads.
const (
	// Run 51421962409: no runner took the job.
	unacquired = `{"id":158892574471,"conclusion":"cancelled","runner_name":"","steps":[]}`
	// Run 48444881159: a test failed.
	testFailed = `{"id":148805782719,"conclusion":"failure","runner_name":"GitHub Actions 1000023277","steps":[{"name":"Run go test -count=1 ./...","conclusion":"failure"}]}`
	// Run 51470444730: a newer push cancelled the job while it ran.
	superseded = `{"id":159057960374,"conclusion":"cancelled","runner_name":"GitHub Actions 1000028830","steps":[{"name":"Set up job","conclusion":"success"}]}`
	passed     = `{"id":1,"conclusion":"success","runner_name":"GitHub Actions 1","steps":[{"name":"Set up job","conclusion":"success"}]}`

	notAcquired = `[{"annotation_level":"failure","message":"The job was not acquired by Runner of type hosted even after multiple attempts"}]`
	cancelled   = `[{"annotation_level":"failure","message":"Canceling since a higher priority waiting request for macos-refs/heads/main exists"}]`
)

// stubGh answers the script's four gh calls from the environment and records a rerun in $LOG.
const stubGh = `#!/bin/sh
case "$*" in
  "api --paginate repos/o/r/actions/runs/7/attempts/"*/jobs) printf '%s\n' "$JOBS" ;;
  "api repos/o/r/check-runs/"*/annotations) [ -n "$NOTES" ] || exit 1; printf '%s\n' "$NOTES" ;;
  "api repos/fork/r/git/matching-refs/heads/topic") printf '%s\n' "$REFS" ;;
  "run rerun 7 --repo o/r --failed") echo rerun >>"$LOG" ;;
  *) echo "unexpected gh $*" >&2; exit 1 ;;
esac
`

func script(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../.github/workflows/rerun-unacquired.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, block, ok := strings.Cut(string(raw), "        run: |\n")
	if !ok || strings.Contains(block, "${{") {
		t.Fatalf("no run block, or one that interpolates an expression:\n%s", block)
	}
	return strings.ReplaceAll("\n"+block, "\n          ", "\n")
}

func jobs(j ...string) string { return `{"total_count":0,"jobs":[` + strings.Join(j, ",") + `]}` }

// A run is rerun only when no runner took any of its unfinished jobs, fewer than three times, at the branch's tip, and
// never when it may publish.
func TestRerun(t *testing.T) {
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	run := script(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(stubGh), 0o755); err != nil {
		t.Fatal(err)
	}
	// The branch also has a longer namesake, which the ref listing returns too.
	refs := `[{"ref":"refs/heads/topic","object":{"sha":"abc"}},{"ref":"refs/heads/topic-2","object":{"sha":"def"}}]`
	for _, tc := range []struct {
		name  string
		env   []string // overrides of a failed first attempt of macos on a pull request whose job no runner took
		rerun bool
	}{
		{name: "never got a runner", rerun: true},
		{name: "second attempt", env: []string{"ATTEMPT=2"}, rerun: true},
		{name: "third failure stays", env: []string{"ATTEMPT=3"}},
		{name: "cancelled by GitHub", env: []string{"CONCLUSION=cancelled"}, rerun: true},
		{name: "successful run", env: []string{"CONCLUSION=success"}},
		{name: "beside a passed job", env: []string{"JOBS=" + jobs(passed, unacquired)}, rerun: true},
		{name: "on two pages", env: []string{"JOBS=" + jobs(passed) + jobs(unacquired)}, rerun: true},
		{name: "failing test", env: []string{"JOBS=" + jobs(testFailed)}},
		{name: "failing test beside an unacquired job", env: []string{"JOBS=" + jobs(unacquired) + jobs(testFailed)}},
		{name: "superseded while running", env: []string{"JOBS=" + jobs(superseded), "NOTES=" + cancelled}},
		{name: "superseded while queued", env: []string{"NOTES=" + cancelled}},
		{name: "no annotation", env: []string{"NOTES=[]"}},
		{name: "no jobs", env: []string{"JOBS=" + jobs()}},
		{name: "branch moved on", env: []string{"HEAD_SHA=old"}},
		{name: "branch deleted", env: []string{"REFS=[]"}},
		{name: "release-binaries pull request", env: []string{"WORKFLOW=release-binaries"}, rerun: true},
		{name: "release-binaries tag", env: []string{"WORKFLOW=release-binaries", "EVENT=push"}},
		{name: "release-binaries manual", env: []string{"WORKFLOW=release-binaries", "EVENT=workflow_dispatch"}},
		{name: "macos push", env: []string{"EVENT=push"}, rerun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			log := filepath.Join(t.TempDir(), "log")
			cmd := exec.Command("bash", "-c", run)
			cmd.Env = append(append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "LOG="+log,
				"REPO=o/r", "WORKFLOW=macos", "RUN_ID=7", "ATTEMPT=1", "CONCLUSION=failure", "EVENT=pull_request",
				"HEAD_REPO=fork/r", "HEAD_BRANCH=topic", "HEAD_SHA=abc", "JOBS="+jobs(unacquired), "NOTES="+notAcquired, "REFS="+refs),
				tc.env...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			got, _ := os.ReadFile(log)
			if (string(got) == "rerun\n") != tc.rerun {
				t.Errorf("reran = %q, want %v\n%s", got, tc.rerun, out)
			}
		})
	}
}
