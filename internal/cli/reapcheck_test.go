package cli

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/schedule"
)

// fakeAgents is a scheduler holding at most the reap agent: loaded or not, with env or envErr as its environment.
type fakeAgents struct {
	loaded bool
	env    map[string]string
	envErr error
}

func (fakeAgents) Install(schedule.Job) error { return nil }
func (fakeAgents) Uninstall(string) error     { return nil }
func (f fakeAgents) Loaded(label string) bool { return f.loaded && label == reapAgent }
func (fakeAgents) Definition(l string) string { return "/defs/" + l }
func (f fakeAgents) Env(string) (map[string]string, error) {
	return f.env, f.envErr
}

func TestReapNotLoadedWarning(t *testing.T) {
	if got := reapNotLoadedWarning(fakeAgents{loaded: true}); got != "" {
		t.Errorf("loaded agent: %q", got)
	}
	if got := reapNotLoadedWarning(fakeAgents{}); !strings.Contains(got, "com.emu.reap is not loaded") {
		t.Errorf("missing agent: %q", got)
	}
}

func TestReapStaleWarning(t *testing.T) {
	captured := map[string]string{"DOCKER_HOST": "unix:///a.sock"}
	endpoint := func(current string) func(host, dockerContext string) (string, error) {
		return func(host, _ string) (string, error) {
			if host != "" {
				return host, nil
			}
			return current, nil
		}
	}
	cur := schedule.Effective{Home: t.TempDir(), Endpoint: endpoint("unix:///a.sock")}
	if got := reapStaleWarning(captured, cur); got != "" {
		t.Errorf("same effective endpoint: %q", got)
	}
	cur.Environ = []string{"DOCKER_HOST=unix:///z.sock", "HOME=/h"} // the shell's text does not matter
	if got := reapStaleWarning(captured, cur); got != "" {
		t.Errorf("another shell, same effective endpoint: %q", got)
	}
	cur.Endpoint = endpoint("unix:///b.sock")
	cur.Environ = []string{"EMU_STATE=/s"}
	got := reapWarning(fakeAgents{loaded: true, env: captured}, cur)
	if !strings.Contains(got, "com.emu.reap's DOCKER_HOST, EMU_STATE no longer match what emu uses now") || !strings.Contains(got, "just install") {
		t.Errorf("stale environment: %q", got)
	}
	if got := reapWarning(fakeAgents{loaded: true, envErr: fs.ErrNotExist}, cur); got != "" {
		t.Errorf("unreadable environment: %q", got)
	}
}

// An unattended run (a schedule's tick) prints a given warning once until it goes away; a person gets it every time.
func TestReapWarningToShow(t *testing.T) {
	dir := t.TempDir()
	const msg = "warning: com.emu.reap is not loaded"
	if got := reapWarningToShow(dir, msg, false); got != msg {
		t.Errorf("first unattended run: %q", got)
	}
	for i := range 3 {
		if got := reapWarningToShow(dir, msg, false); got != "" {
			t.Errorf("unattended run %d repeated the warning: %q", i+2, got)
		}
	}
	if got := reapWarningToShow(dir, msg, true); got != msg {
		t.Errorf("attended run: %q", got)
	}
	if got := reapWarningToShow(dir, msg+" differently", false); got == "" {
		t.Error("a different warning was swallowed")
	}
	if got := reapWarningToShow(dir, "", false); got != "" {
		t.Errorf("no warning: %q", got)
	}
	if got := reapWarningToShow(dir, msg, false); got != msg {
		t.Errorf("after the agent was fine, the warning came back and was swallowed: %q", got)
	}
}

// An unattended reap prints a standing error once; a person always gets it; a clean run re-arms it.
func TestReapErrToShow(t *testing.T) {
	dir := t.TempDir()
	err := errors.New("policy.toml: [repo.\"/gone\"]: the path does not exist")
	if got := reapErrToShow(dir, err, false); got == nil {
		t.Fatal("first unattended error swallowed")
	}
	if got := reapErrToShow(dir, err, false); got != nil {
		t.Errorf("repeated: %v", got)
	}
	if got := reapErrToShow(dir, err, true); got == nil {
		t.Error("attended run swallowed it")
	}
	if got := reapErrToShow(dir, errors.New("other"), false); got == nil {
		t.Error("a different error was swallowed")
	}
	if got := reapErrToShow(dir, nil, false); got != nil {
		t.Errorf("no error: %v", got)
	}
	if got := reapErrToShow(dir, err, false); got == nil {
		t.Error("after a clean run, the error came back swallowed")
	}
}
