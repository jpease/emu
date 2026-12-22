package wsscript

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// trialGit runs git in dir and returns its trimmed output.
func trialGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// runTrial makes a workspace holding one commit and the untracked .raven/git-hooks/commit-msg, installs emu's hook
// (CommitHookScript) for each key of cmds the way a session does, and runs HookTrialScript in the workspace with
// .raven as the include path. It returns the script's output and the workspace.
func runTrial(t *testing.T, cmds map[string]string) (string, string) {
	t.Helper()
	ws := t.TempDir()
	trialGit(t, ws, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(ws, "README"), []byte("app\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	trialGit(t, ws, "add", "README")
	trialGit(t, ws, "commit", "-q", "-m", "init")
	if err := os.MkdirAll(filepath.Join(ws, ".raven", "git-hooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	strip := "#!/bin/sh\ngrep -v '^Co-Authored-By:' \"$1\" >\"$1.tmp\" && mv \"$1.tmp\" \"$1\"\n"
	if err := os.WriteFile(filepath.Join(ws, ".raven", "git-hooks", "commit-msg"), []byte(strip), 0o700); err != nil {
		t.Fatal(err)
	}
	hooks := t.TempDir()
	var want []string
	for _, h := range []struct{ hook, key string }{{"pre-commit", "commit_hook"}, {"commit-msg", "commit_msg_hook"}} {
		cmd, ok := cmds[h.key]
		if !ok {
			continue
		}
		want = append(want, h.hook)
		if err := os.WriteFile(filepath.Join(hooks, h.hook), []byte(CommitHookScript), 0o555); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(hooks, h.key), []byte(cmd), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", "-c", HookTrialScript, "emu-doctor-hooks", strings.Join(want, " "), "120", ".raven")
	cmd.Dir = ws
	cmd.Env = append(os.Environ(), "WS="+ws)
	if len(want) > 0 { // emu points core.hooksPath at its hooks only when the policy sets a key
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0="+hooks)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("trial: %v\n%s", err, out)
	}
	return string(out), ws
}

// A commit_hook that calls a tool the image lacks is reported with its exit status and output, the commit-msg hook
// still runs on the message, which is then not committed; a working commit_msg_hook from an include path strips the
// trailer from the committed message. The workspace keeps no commit either way, and its untracked files stay as
// they were.
func TestHookTrialScript(t *testing.T) {
	const msgHook = `.raven/git-hooks/commit-msg "$1"`
	out, ws := runTrial(t, map[string]string{"commit_hook": "no-such-tool-in-the-image check-fast", "commit_msg_hook": msgHook})
	m := HookTrialMark
	for _, want := range []string{m + " hook pre-commit 127 ", "no-such-tool-in-the-image", "not found",
		m + " hook commit-msg 0 ", m + " message refused\nchore: try the commit hooks (emu doctor --hooks)\n",
		m + " workspace unchanged\n" + m + " done\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("a failing commit_hook: output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Co-Authored-By") {
		t.Errorf("the commit-msg hook did not strip the trailer:\n%s", out)
	}

	out, ws2 := runTrial(t, map[string]string{"commit_hook": "true", "commit_msg_hook": msgHook})
	if !strings.Contains(out, m+" message committed\nchore: try the commit hooks (emu doctor --hooks)\n") ||
		strings.Contains(out, "Co-Authored-By") || !strings.Contains(out, m+" workspace unchanged") {
		t.Errorf("passing hooks:\n%s", out)
	}
	for _, w := range []string{ws, ws2} {
		if n := trialGit(t, w, "rev-list", "--count", "--all"); n != "1" {
			t.Errorf("the workspace holds %s commits, want only its own", n)
		}
		if s := trialGit(t, w, "status", "--porcelain"); s != "?? .raven/" {
			t.Errorf("workspace status %q", s)
		}
	}
}

// A hook that writes into the workspace instead of its scratch clone is reported; one emu did not install is named.
func TestHookTrialScriptReportsTheWorkspace(t *testing.T) {
	out, _ := runTrial(t, map[string]string{"commit_hook": `touch "$WS/stray"`})
	if !strings.Contains(out, HookTrialMark+" workspace changed") || !strings.Contains(out, HookTrialMark+" message committed") {
		t.Errorf("a hook that writes into the workspace:\n%s", out)
	}
	out, _ = runTrial(t, map[string]string{})
	if !strings.Contains(out, HookTrialMark+" error the session has no core.hooksPath") {
		t.Errorf("no hooks installed:\n%s", out)
	}
}
