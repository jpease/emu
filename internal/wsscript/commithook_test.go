package wsscript

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runHook installs CommitHookScript as name beside cmds (key -> command line) and runs it with args, as git would.
func runHook(t *testing.T, name string, cmds map[string]string, args ...string) (string, int) {
	t.Helper()
	return runHookEnv(t, name, cmds, nil, args...)
}

// runHookEnv is runHook with env added to the hook's environment.
func runHookEnv(t *testing.T, name string, cmds map[string]string, env []string, args ...string) (string, int) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(CommitHookScript), 0o555); err != nil {
		t.Fatal(err)
	}
	for k, c := range cmds {
		if err := os.WriteFile(filepath.Join(dir, k), []byte(c), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(filepath.Join(dir, name), args...)
	cmd.Dir, cmd.Env = t.TempDir(), append([]string{"PATH=/usr/bin:/bin"}, env...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &exit):
		return string(out), exit.ExitCode()
	}
	t.Fatalf("%s: %v", name, err)
	return "", 0
}

// The name git runs the hook under picks the key: pre-commit runs commit_hook, commit-msg runs commit_msg_hook with
// the message file as $1; the command's status is the hook's, with emu's note on a failure; any other name, or a
// missing command file, is refused.
func TestCommitHookScript(t *testing.T) {
	cmds := map[string]string{"commit_hook": `echo "pre $# $0"; exit 4`, "commit_msg_hook": `echo "msg $1"`}
	out, rc := runHook(t, "pre-commit", cmds)
	if rc != 4 || !strings.HasPrefix(out, "pre 0 emu-pre-commit\n") || !strings.Contains(out, "emu: error: the repo's commit_hook (echo") {
		t.Errorf("pre-commit: rc %d\n%s", rc, out)
	}
	if out, rc := runHook(t, "commit-msg", cmds, ".git/COMMIT_EDITMSG"); rc != 0 || out != "msg .git/COMMIT_EDITMSG\n" {
		t.Errorf("commit-msg: rc %d %q", rc, out)
	}
	if _, rc := runHook(t, "pre-push", cmds); rc != 2 {
		t.Errorf("pre-push ran: rc %d", rc)
	}
	if _, rc := runHook(t, "commit-msg", map[string]string{"commit_hook": "true"}, "m"); rc != 2 {
		t.Errorf("commit-msg without its command file: rc %d", rc)
	}
}

// At pre-commit the import pre-check ($EMU_PRECHECK --staged) runs first and the owner's command after it either way:
// a pre-check that says the import would refuse the commit refuses it, one that cannot run holds nothing up, and the
// owner's failing command decides the status. commit-msg does not run it.
func TestCommitHookRunsPrecheck(t *testing.T) {
	pre := filepath.Join(t.TempDir(), "emu-precheck")
	if err := os.WriteFile(pre, []byte("#!/bin/sh\necho \"precheck $*\"\nexit \"$PRE_RC\"\n"), 0o555); err != nil {
		t.Fatal(err)
	}
	cmds := map[string]string{"commit_hook": `echo owner; exit "$OWNER_RC"`, "commit_msg_hook": "true"}
	for _, c := range []struct {
		pre, owner string
		rc         int
		says       string
	}{
		{"0", "0", 0, ""},
		{"1", "0", 1, "emu import would refuse this commit"},
		{"2", "0", 0, "could not check this commit (exit 2)"},
		{"1", "3", 3, "commit_hook"},
	} {
		out, rc := runHookEnv(t, "pre-commit", cmds, []string{"EMU_PRECHECK=" + pre, "PRE_RC=" + c.pre, "OWNER_RC=" + c.owner})
		if rc != c.rc || !strings.HasPrefix(out, "precheck --staged\n") || !strings.Contains(out, "owner\n") || !strings.Contains(out, c.says) {
			t.Errorf("pre-check %s, owner %s: rc %d, want %d\n%s", c.pre, c.owner, rc, c.rc, out)
		}
	}
	if out, rc := runHookEnv(t, "commit-msg", cmds, []string{"EMU_PRECHECK=" + pre, "PRE_RC=1"}, "m"); rc != 0 || strings.Contains(out, "precheck") {
		t.Errorf("commit-msg ran the pre-check: rc %d\n%s", rc, out)
	}
}
