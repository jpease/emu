package vm

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/wsscript"
)

// A macOS VM session with commit hooks gets them installed by root through the guest admin, after the workspace and
// before the tool, with the hooks executable and the commands not, and core.hooksPath naming them in its environment
// after the dev registry settings (#251).
func TestCommitHooksInstalledInGuest(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.labels[macLayout.hooksInstall()] = "install hooks"
	o := r.opts()
	o.CommitHook, o.CommitMsgHook = "just lint", `check-msg "$1"`
	if rc, err := r.runSession(o); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v", rc, err)
	}
	if got := r.log(); !ranBeforeTool(got, "ssh install hooks") || !ranBeforeTool(got, "ssh receive env") {
		t.Errorf("session events %q; want the hooks and the environment installed before the tool", got)
	}
	if u := r.users["install hooks"]; u != "admin" {
		t.Errorf("hooks installed as %q; want the guest admin", u)
	}
	files, modes := tarFiles(t, []byte(r.stdins["install hooks"]))
	want := map[string]string{"pre-commit": wsscript.CommitHookScript, "commit_hook": "just lint",
		"commit-msg": wsscript.CommitHookScript, "commit_msg_hook": `check-msg "$1"`}
	for n, body := range want {
		if files[n] != body {
			t.Errorf("%s in the tar: %q, want %q", n, files[n], body)
		}
	}
	if modes["pre-commit"] != 0o555 || modes["commit-msg"] != 0o555 || modes["commit_hook"] != 0o444 || modes["commit_msg_hook"] != 0o444 {
		t.Errorf("tar modes %v", modes)
	}
	if !strings.Contains(r.remote(macLayout.hooks), "chown -R root:wheel") {
		t.Errorf("hooks not installed root-owned: %s", r.remote(macLayout.hooks))
	}
	if env := r.stdins["receive env"]; !strings.Contains(env, envFile([]string{"GIT_CONFIG_COUNT=3"})) ||
		!strings.Contains(env, envFile([]string{"GIT_CONFIG_KEY_2=core.hooksPath", "GIT_CONFIG_VALUE_2=" + macLayout.hooks})) {
		t.Errorf("session environment lacks core.hooksPath at %s:\n%s", macLayout.hooks, env)
	}
	for _, dir := range []string{macLayout.home, macLayout.work, macLayout.repo, macLayout.emu} {
		if strings.HasPrefix(macLayout.hooks, dir+"/") {
			t.Errorf("%s lies in %s", macLayout.hooks, dir)
		}
	}
}

// Without commit hooks nothing is installed and the environment does not name a hooks path.
func TestNoCommitHooksInGuest(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.labels[macLayout.hooksInstall()] = "install hooks"
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v", rc, err)
	}
	if slices.Contains(r.log(), "ssh install hooks") || strings.Contains(r.stdins["receive env"], "core.hooksPath") {
		t.Errorf("hooks without the keys: %q\n%s", r.log(), r.stdins["receive env"])
	}
	if driver.CommitHooks(r.opts()) != nil {
		t.Error("the rig's options set a commit hook")
	}
}
