package changes

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/testgit"
)

func TestMain(m *testing.M) { testgit.Main(m) }

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// history is a repository whose HEAD merges a branch into main, as a pull request's checkout does. The branch holds one
// commit that adds or edits the add paths and removes the del paths. It returns the repository and main's commit.
func history(t *testing.T, add, del []string) (repo, base string) {
	t.Helper()
	repo = t.TempDir()
	git(t, repo, "init", "-q", "-b", "main")
	for _, p := range append([]string{"main.go"}, del...) {
		write(t, filepath.Join(repo, p), "package main\n", 0o644)
	}
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "base")
	base = git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "checkout", "-q", "-b", "topic")
	for _, p := range add {
		write(t, filepath.Join(repo, p), "changed\n", 0o644)
	}
	for _, p := range del {
		git(t, repo, "rm", "-q", p)
	}
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "change")
	git(t, repo, "checkout", "-q", "main")
	git(t, repo, "merge", "-q", "--no-ff", "-m", "merge", "topic")
	return repo, base
}

// The script skips the integration job only for a change that is documentation alone, and runs it whenever it cannot
// tell. In the cases, "BASE" stands for the commit before the change, and runs is the number of passing linux runs gh
// reports for it ("" makes gh fail).
func TestIntegration(t *testing.T) {
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	script, err := filepath.Abs("integration.sh")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	write(t, filepath.Join(bin, "gh"), "#!/bin/sh\n[ -n \"$RUNS\" ] || exit 1\nprintf '{\"total_count\":%s}\\n' \"$RUNS\"\n", 0o755)
	docs := []string{"README.md", "DECISIONS.md", "docs/a.md", "docs/reference/b.md"}
	for _, tc := range []struct {
		name, event, before, forced, runs string
		add, del                          []string
		want                              string
	}{
		{name: "documentation", event: "pull_request", add: docs, want: "false"},
		{name: "deleted documentation", event: "pull_request", del: []string{"docs/old.md"}, want: "false"},
		{name: "go file among documentation", event: "pull_request", add: append([]string{"x.go"}, docs...), want: "true"},
		{name: "image markdown", event: "pull_request", add: []string{"image/extensions/README.md"}, want: "true"},
		{name: "embedded guide", event: "pull_request", add: []string{"internal/hostprofile/host-agent-guide.md"}, want: "true"},
		{name: "non-markdown under docs", event: "pull_request", add: []string{"docs/mcp-client.json"}, want: "true"},
		{name: "code renamed into docs", event: "pull_request", add: []string{"docs/new.md"}, del: []string{"image/notes"}, want: "true"},
		{name: "deleted code", event: "pull_request", del: []string{"image/Dockerfile"}, want: "true"},
		{name: "quoted path", event: "pull_request", add: []string{"docs/é.md"}, want: "true"},
		{name: "no change", event: "pull_request", want: "true"},
		{name: "push of documentation", event: "push", before: "BASE", forced: "false", runs: "1", add: docs, want: "false"},
		{name: "push of code", event: "push", before: "BASE", forced: "false", runs: "1", add: []string{"x.go"}, want: "true"},
		{name: "previous run did not pass", event: "push", before: "BASE", forced: "false", runs: "0", add: docs, want: "true"},
		{name: "previous run unreadable", event: "push", before: "BASE", forced: "false", add: docs, want: "true"},
		{name: "forced push", event: "push", before: "BASE", forced: "true", runs: "1", add: docs, want: "true"},
		{name: "new branch", event: "push", before: strings.Repeat("0", 40), forced: "false", runs: "1", add: docs, want: "true"},
		{name: "no before", event: "push", forced: "false", runs: "1", add: docs, want: "true"},
		{name: "before is gone", event: "push", before: strings.Repeat("1", 40), forced: "false", runs: "1", add: docs, want: "true"},
		{name: "manual run", event: "workflow_dispatch", add: docs, want: "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo, base := history(t, tc.add, tc.del)
			cmd := exec.Command("bash", script)
			cmd.Dir = repo
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"EVENT="+tc.event, "BEFORE="+strings.Replace(tc.before, "BASE", base, 1), "FORCED="+tc.forced, "RUNS="+tc.runs, "REPO=o/r")
			var errs strings.Builder
			cmd.Stderr = &errs
			out, err := cmd.Output()
			if err != nil || string(out) != "integration="+tc.want+"\n" {
				t.Errorf("output %q, err %v; want integration=%s\n%s", out, err, tc.want, errs.String())
			}
		})
	}
}

// A pull request checkout that is not a merge commit would show only its last commit.
func TestIntegrationPullRequestNeedsMergeCommit(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	script, err := filepath.Abs("integration.sh")
	if err != nil {
		t.Fatal(err)
	}
	repo, _ := history(t, []string{"x.go"}, nil)
	git(t, repo, "checkout", "-q", "topic")
	write(t, filepath.Join(repo, "README.md"), "docs\n", 0o644)
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "docs")
	cmd := exec.Command("bash", script)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "EVENT=pull_request")
	if out, err := cmd.Output(); err != nil || string(out) != "integration=true\n" {
		t.Errorf("output %q, err %v; want integration=true", out, err)
	}
}
