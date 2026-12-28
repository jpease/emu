package emu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/clipin/clipintest"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

var errStopRun = errors.New("stop the run here")

// stopAtDoctor is a container backend whose session never starts: its Doctor stops the run.
type stopAtDoctor struct{ withDefaults }

func (stopAtDoctor) Doctor(context.Context, repo.Path, sys.Size) error { return errStopRun }

// noLand is a LandFlow for a run that never gets to its end.
func noLand(string, repo.WorkspaceName) error { return errors.New("landed") }

// Only an attended emu run checks its tool's CLI: runIn without a LandFlow (emu task's RunTask, emu doctor's RunTrial)
// goes on to the session without it.
func TestCLICheckOnlyForAttendedRuns(t *testing.T) {
	root := commitRepo(t, "a.go")
	slug, _ := repo.SlugOf(root)
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), HostStateDir: t.TempDir()}
	oldNeed, oldDrivers, oldCheck := needDocker, hostDrivers, cliCheck
	t.Cleanup(func() { needDocker, hostDrivers, cliCheck = oldNeed, oldDrivers, oldCheck })
	needDocker = func(context.Context) error { return nil }
	b := stopAtDoctor{withDefaults{&fakeBackend{kind: workspace.KindContainer}}}
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: b} }
	for attended, land := range map[bool]LandFlow{false: nil, true: noLand} {
		checks := 0
		cliCheck = func(context.Context, *config.Config, driver.Driver, *driver.RunOptions, repo.Path) error {
			checks++
			return errStopRun
		}
		_, _, err := runIn(context.Background(), c, &driver.RunOptions{Tool: tool.ToolClaude}, root, slug, land)
		if want := map[bool]int{false: 0, true: 1}[attended]; checks != want || !errors.Is(err, errStopRun) {
			t.Errorf("attended %v: %d checks (want %d), err %v", attended, checks, want, err)
		}
	}
}

// A schedule tick's run loads only its own repo's [repo] table, so another's stale one does not stop it; an attended
// run still fails on it.
func TestAScheduleTickIgnoresAnotherReposStaleTable(t *testing.T) {
	root := commitRepo(t, "a.go")
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), HostStateDir: t.TempDir()}
	gone := filepath.Join(c.ConfigDir, "gone")
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), fmt.Appendf(nil, "[repo.%q]\nnet = \"llm\"\n", gone), 0o600); err != nil {
		t.Fatal(err)
	}
	oldNeed, oldDrivers, oldCheck := needDocker, hostDrivers, cliCheck
	t.Cleanup(func() { needDocker, hostDrivers, cliCheck = oldNeed, oldDrivers, oldCheck })
	needDocker = func(context.Context) error { return nil }
	b := stopAtDoctor{withDefaults{&fakeBackend{kind: workspace.KindContainer}}}
	hostDrivers = func(c *config.Config) driver.Registry { return driver.Registry{Container: b, Pinned: pinnedRoute(c)} }
	cliCheck = func(context.Context, *config.Config, driver.Driver, *driver.RunOptions, repo.Path) error {
		return errStopRun
	}
	for _, tick := range []string{"1", ""} {
		t.Setenv(ScheduleTickEnv, tick)
		_, err := runRepo(context.Background(), c, &driver.RunOptions{Tool: tool.ToolClaude, RepoArg: root.String()}, noLand)
		if tick != "" && !errors.Is(err, errStopRun) {
			t.Errorf("tick: %v; want the run to reach the session", err)
		}
		if tick == "" && (err == nil || !strings.Contains(err.Error(), "the path does not exist")) {
			t.Errorf("attended: %v; want the stale table named", err)
		}
	}
}

// failReader fails the test when anything reads it: nothing may be asked.
type failReader struct{ t *testing.T }

func (r failReader) Read([]byte) (int, error) {
	r.t.Error("the hook read stdin")
	return 0, errors.New("read")
}

// hookFor is a cliHook on a route that runs claude 2.1.334, with the host at host.
func hookFor(t *testing.T, con sys.Console, host string) (cliHook, *[]string) {
	var calls []string
	route := cliRoute{what: "the container image", cost: "minutes", fix: "emu build refresh", others: "other extensions keep theirs",
		behind:  func(context.Context, clipin.Active) bool { return false },
		runs:    func(tool.Tool, clipin.Active, bool) string { return "2.1.334" },
		rebuild: func(context.Context) error { calls = append(calls, "rebuild"); return nil },
		match: func(_ context.Context, tl tool.Tool, v string) error {
			calls = append(calls, "match "+string(tl)+" "+v)
			return nil
		}}
	return cliHook{store: clipin.Open(t.TempDir()), con: con, route: route,
		probe:      func(context.Context, tool.Tool) (string, string) { return host, "/usr/local/bin/claude" },
		policyFile: "/c/policy.toml", setKeep: func() error { t.Error("cli_match was set"); return nil }}, &calls
}

// Without a terminal, with --no-input, or with a trial golden (--golden NAME), the hook only warns: it reads nothing
// and builds nothing.
func TestCLIHookOnlyWarnsWhenItCannotAsk(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		con   func(*bytes.Buffer) sys.Console
		trial bool
	}{
		"no terminal": {con: func(out *bytes.Buffer) sys.Console { return sys.Console{In: failReader{t}, Out: out} }},
		"--no-input": {con: func(out *bytes.Buffer) sys.Console {
			return sys.Console{In: failReader{t}, Out: out, TTY: true, NoInput: true}
		}},
		"--golden": {con: func(out *bytes.Buffer) sys.Console { return sys.Console{In: failReader{t}, Out: out, TTY: true} }, trial: true},
	} {
		var out bytes.Buffer
		h, calls := hookFor(t, tc.con(&out), "2.1.352")
		h.trial = tc.trial
		h.route.behind = func(context.Context, clipin.Active) bool { return true }
		if err := h.run(context.Background(), tool.ToolClaude); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(*calls) > 0 {
			t.Errorf("%s: %q", name, *calls)
		}
		if s := out.String(); !strings.Contains(s, "claude 2.1.352; this session runs 2.1.334 (emu's pin)") {
			t.Errorf("%s: output %q", name, s)
		}
	}
}

// Equal versions, a host without the tool, and a host version the owner said to stop asking about print nothing,
// with or without a terminal.
func TestCLIHookSilentCases(t *testing.T) {
	t.Parallel()
	for name, host := range map[string]string{"equal": "2.1.334", "absent": "", "quiet": "2.1.352"} {
		var out bytes.Buffer
		h, calls := hookFor(t, sys.Console{In: failReader{t}, Out: &out}, host)
		if name == "quiet" {
			if err := h.store.Quiet(tool.ToolClaude, "2.1.352"); err != nil {
				t.Fatal(err)
			}
		}
		if err := h.run(context.Background(), tool.ToolClaude); err != nil || out.Len() > 0 || len(*calls) > 0 {
			t.Errorf("%s: %v, output %q, calls %q", name, err, out.String(), *calls)
		}
	}
}

// With cli_match = "keep" the host's CLI is not run, and nothing is asked or warned about, with or without a terminal.
// An artifact behind the pins is still offered its rebuild.
func TestCLIHookKeepSkipsTheHostCheck(t *testing.T) {
	t.Parallel()
	for _, tty := range []bool{true, false} {
		var out bytes.Buffer
		h, calls := hookFor(t, sys.Console{In: failReader{t}, Out: &out, TTY: tty}, "2.1.352")
		h.keep = true
		h.probe = func(context.Context, tool.Tool) (string, string) {
			t.Error("the host's CLI was probed")
			return "2.1.352", "/usr/local/bin/claude"
		}
		if err := h.run(context.Background(), tool.ToolClaude); err != nil || out.Len() > 0 || len(*calls) > 0 {
			t.Errorf("tty %v: %v, output %q, calls %q", tty, err, out.String(), *calls)
		}
	}
	h, calls := hookFor(t, sys.Console{In: strings.NewReader("y\n"), Out: &bytes.Buffer{}, TTY: true}, "2.1.352")
	h.keep = true
	h.route.behind = func(context.Context, clipin.Active) bool { return true }
	if err := h.run(context.Background(), tool.ToolClaude); err != nil || strings.Join(*calls, ",") != "rebuild" {
		t.Errorf("behind the pins: %v, calls %q", err, *calls)
	}
}

// The fourth answer sets cli_match. When the policy file cannot be edited, emu says so with the line to add, and the
// session still starts.
func TestCLIHookNeverAskAnswer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		says string
	}{
		{nil, "running claude 2.1.334; emu will not ask about host versions again\n  cli_match = \"keep\" in /c/policy.toml; remove it to be asked"},
		{errors.New("read-only file system"), "warning: cli_match is not set: read-only file system; running claude 2.1.334\n  fix: add cli_match = \"keep\" at the top of /c/policy.toml"},
	} {
		var out bytes.Buffer
		h, calls := hookFor(t, sys.Console{In: strings.NewReader("4\n"), Out: &out, TTY: true}, "2.1.352")
		set := 0
		h.setKeep = func() error { set++; return tc.err }
		if err := h.run(context.Background(), tool.ToolClaude); err != nil || set != 1 || len(*calls) > 0 {
			t.Errorf("err %v, set %d times, calls %q", err, set, *calls)
		}
		if s := out.String(); !strings.Contains(s, "4) Use 2.1.334 and never ask about host versions") || !strings.Contains(s, tc.says) {
			t.Errorf("output %q, want %q", s, tc.says)
		}
	}
}

// At a terminal the three other answers: keep (the default), keep while stopping the question for that host version,
// and match (the route's match with the host's version).
func TestCLIHookAnswers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		answer, call, says string
	}{
		{"\n", "", "running claude 2.1.334"},
		{"3\n", "match claude 2.1.352", "matched: this session runs claude 2.1.352 (emu pins reset removes the override)\nnote: other extensions keep theirs"},
		{"2\n", "", "will not ask about claude 2.1.352 again"},
	} {
		var out bytes.Buffer
		h, calls := hookFor(t, sys.Console{In: strings.NewReader(tc.answer), Out: &out, TTY: true}, "2.1.352")
		if err := h.run(context.Background(), tool.ToolClaude); err != nil {
			t.Fatalf("%q: %v", tc.answer, err)
		}
		if got := strings.Join(*calls, ","); got != tc.call {
			t.Errorf("%q: calls %q, want %q", tc.answer, got, tc.call)
		}
		if !strings.Contains(out.String(), tc.says) || !strings.Contains(out.String(), "2.1.334  (pinned and tested by emu)") ||
			!strings.Contains(out.String(), "3) Use 2.1.352 (not tested by emu)") {
			t.Errorf("%q: output %q", tc.answer, out.String())
		}
		st, _ := h.store.Read()
		if st.Quieted(tool.ToolClaude, "2.1.352") != (tc.answer == "2\n") {
			t.Errorf("%q: quiet %v", tc.answer, st.Quiet)
		}
	}
}

// A failed match says why and asks before the session starts on the version it had: only a yes goes on, and the
// question takes its own line of stdin and no more.
func TestCLIHookFailedMatchAsksToContinue(t *testing.T) {
	t.Parallel()
	refused, broken := clipin.MatchError{Why: "npm has no x"}, errors.New("docker went away")
	for _, tc := range []struct {
		name, answer, rest string
		matchErr           error
		why                string
		goesOn             bool
	}{
		{"yes", "y\n", "for the session\n", refused, "npm has no x", true},
		{"yes after a build failure", "y\n", "", broken, "the build failed: docker went away", true},
		{"no", "n\n", "for the shell\n", refused, "npm has no x", false},
		{"no after a build failure", "n\n", "", broken, "the build failed: docker went away", false},
		{"empty line", "\n", "", refused, "npm has no x", false},
		{"end of input", "", "", refused, "npm has no x", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			in := strings.NewReader("3\n" + tc.answer + tc.rest)
			h, _ := hookFor(t, sys.Console{In: in, Out: &out, TTY: true}, "2.1.352")
			h.route.match = func(context.Context, tool.Tool, string) error { return tc.matchErr }
			err := h.run(context.Background(), tool.ToolClaude)
			if tc.goesOn && err != nil {
				t.Errorf("err %v; want the run to go on", err)
			}
			if !tc.goesOn && (err == nil || !strings.Contains(err.Error(), "claude 2.1.352 was not matched and no session started")) {
				t.Errorf("err %v; want the run stopped, naming the match", err)
			}
			want := "claude 2.1.352 not matched: " + tc.why + "; no session has started\nContinue on claude 2.1.334? [y/N] "
			if !strings.HasSuffix(out.String(), want) {
				t.Errorf("output %q, want it to end %q", out.String(), want)
			}
			if rest, _ := io.ReadAll(in); string(rest) != tc.rest {
				t.Errorf("left %q on stdin, want %q", rest, tc.rest)
			}
		})
	}
}

// With an override active the session's version is not emu's pin, and the prompt does not call it tested; a host back
// at emu's pin is not called untested.
func TestCLIHookAskNamesAnOverride(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	h, _ := hookFor(t, sys.Console{In: strings.NewReader("\n"), Out: &out, TTY: true}, "2.1.334")
	state := t.TempDir()
	clipintest.Override(t, state, tool.ToolClaude, "2.1.352")
	h.store = clipin.Open(state)
	h.route.runs = func(tl tool.Tool, a clipin.Active, _ bool) string { return a.Manifest().Version(tl) }
	if err := h.run(context.Background(), tool.ToolClaude); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "2.1.352  (your override; not tested by emu)") || !strings.Contains(s, "3) Use 2.1.334. First") {
		t.Errorf("output %q", s)
	}
}

// An artifact behind the active pins is offered its rebuild at a terminal; the session then runs what it rebuilt.
func TestCLIHookOffersTheRouteRebuild(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	h, calls := hookFor(t, sys.Console{In: strings.NewReader("y\n"), Out: &out, TTY: true}, "")
	h.route.behind = func(context.Context, clipin.Active) bool { return true }
	if err := h.run(context.Background(), tool.ToolClaude); err != nil {
		t.Fatal(err)
	}
	if strings.Join(*calls, ",") != "rebuild" || !strings.Contains(out.String(), "rebuild it now with emu build refresh?") {
		t.Errorf("calls %q, output %q", *calls, out.String())
	}
}

// The prompt reads its one line and leaves the rest of stdin to the session the run starts.
func TestCLIHookAskLeavesTheRestOfStdin(t *testing.T) {
	t.Parallel()
	in := strings.NewReader("1\nfor the session\n")
	h, _ := hookFor(t, sys.Console{In: in, Out: &bytes.Buffer{}, TTY: true}, "2.1.352")
	if err := h.run(context.Background(), tool.ToolClaude); err != nil {
		t.Fatal(err)
	}
	if rest, _ := io.ReadAll(in); string(rest) != "for the session\n" {
		t.Errorf("left %q on stdin", rest)
	}
}
