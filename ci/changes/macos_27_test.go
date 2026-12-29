package changes

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The script skips the macos-27 job only for a pull request that leaves alone every path that can behave differently
// under the macOS 27 SDK, and runs it whenever it cannot tell.
func TestMacOS27(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	script, err := filepath.Abs("macos-27.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, event string
		add, del    []string
		want        string
	}{
		{name: "go code", event: "pull_request", add: []string{"internal/cli/x.go", "internal/driver/run.go", "docs/a.md"}, want: "false"},
		{name: "names that only begin alike", event: "pull_request", add: []string{"vmx/a.go", "internal/driver/vm.go", "docs/vm/a.md", "justfile_test.go"}, want: "false"},
		{name: "swift tools", event: "pull_request", add: []string{"docs/a.md", "vm/Sources/emu-vm/main.swift"}, want: "true"},
		{name: "vm driver", event: "pull_request", add: []string{"internal/driver/vm/linux.go"}, want: "true"},
		{name: "justfile", event: "pull_request", add: []string{"justfile"}, want: "true"},
		{name: "workflow", event: "pull_request", add: []string{".github/workflows/linux.yml"}, want: "true"},
		{name: "deleted swift file", event: "pull_request", del: []string{"vm/old.swift"}, want: "true"},
		{name: "renamed out of vm", event: "pull_request", add: []string{"docs/new.md"}, del: []string{"vm/notes.md"}, want: "true"},
		{name: "quoted path", event: "pull_request", add: []string{"vm/é.swift"}, want: "true"},
		{name: "no change", event: "pull_request", want: "true"},
		{name: "push", event: "push", add: []string{"docs/a.md"}, want: "true"},
		{name: "manual run", event: "workflow_dispatch", add: []string{"docs/a.md"}, want: "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo, _ := history(t, tc.add, tc.del)
			cmd := exec.Command("bash", script)
			cmd.Dir = repo
			cmd.Env = append(os.Environ(), "EVENT="+tc.event)
			var errs strings.Builder
			cmd.Stderr = &errs
			out, err := cmd.Output()
			if err != nil || string(out) != "macos_27="+tc.want+"\n" {
				t.Errorf("output %q, err %v; want macos_27=%s\n%s", out, err, tc.want, errs.String())
			}
		})
	}
}

// A pull request checkout that is not a merge commit would show only its last commit.
func TestMacOS27PullRequestNeedsMergeCommit(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	script, err := filepath.Abs("macos-27.sh")
	if err != nil {
		t.Fatal(err)
	}
	repo, _ := history(t, []string{"vm/x.swift"}, nil)
	git(t, repo, "checkout", "-q", "topic")
	write(t, filepath.Join(repo, "README.md"), "docs\n", 0o644)
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "docs")
	cmd := exec.Command("bash", script)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "EVENT=pull_request")
	if out, err := cmd.Output(); err != nil || string(out) != "macos_27=true\n" {
		t.Errorf("output %q, err %v; want macos_27=true", out, err)
	}
}
