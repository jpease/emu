package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/wsscript"
)

// hookRepo is a git repo with one commit, at its resolved path, for the commit hooks tests.
func hookRepo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(dir, "README"), "app\n", 0o600)
	gitIn(t, dir, "add", "README")
	gitIn(t, dir, "commit", "-q", "-m", "init")
	return dir
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// hooksNote is the commit hooks check of emu doctor --task for the repo at root under the policy text, read from the
// host as hostTaskDoctor reads it; ok is false when there is none.
func hooksNote(t *testing.T, root, text string) (doctorCheck, bool) {
	t.Helper()
	td := taskDoctorFor(t, root, "tool = \"claude\"\n[repo.%[1]q]\ntask_net = \"dev\"\nverify = \"true\"\n"+text)
	td.hooks, td.hooksErr = readHostHooks(context.Background(), root)
	c, ok := checksByName(t, taskChecks(td))["commit hooks"]
	if ok && (c.State != checkMissing || c.Required) {
		t.Errorf("the commit hooks line is advice: %+v", c)
	}
	return c, ok
}

// An executable .git/hooks/commit-msg with no commit_msg_hook gets the note, naming the hook and the key; with the key
// set it does not. A .sample alone, or a hook git would not run (not executable), gives none.
func TestDoctorTaskCommitMsgHookNote(t *testing.T) {
	root := hookRepo(t)
	if c, ok := hooksNote(t, root, ""); ok {
		t.Fatalf("a repo with only git's samples: %+v", c)
	}
	writeFile(t, filepath.Join(root, ".git", "hooks", "commit-msg.sample"), "#!/bin/sh\nexit 1\n", 0o755)
	writeFile(t, filepath.Join(root, ".git", "hooks", "commit-msg"), "#!/bin/sh\nexit 1\n", 0o644)
	if c, ok := hooksNote(t, root, ""); ok {
		t.Errorf("a .sample and a hook git does not run (not executable): %+v", c)
	}
	if err := os.Chmod(filepath.Join(root, ".git", "hooks", "commit-msg"), 0o755); err != nil {
		t.Fatal(err)
	}
	c, ok := hooksNote(t, root, "")
	if !ok || !strings.Contains(c.Detail, ".git/hooks/commit-msg") || !strings.Contains(c.Detail, "copy its script into the repo") ||
		!strings.Contains(c.Fix, `commit_msg_hook = '<path of the hook script in the repo> "$1"'`) || strings.Contains(c.Fix, "commit_hook =") ||
		!strings.Contains(c.Fix, fmt.Sprintf("[repo.%q]", root)) {
		t.Errorf("an executable .git/hooks/commit-msg: %+v", c)
	}
	if c, ok := hooksNote(t, root, "commit_msg_hook = 'check-msg \"$1\"'\n"); ok {
		t.Errorf("commit_msg_hook set: %+v", c)
	}
}

// core.hooksPath, in the repo's config or the global one, names the directory git runs hooks from: a pre-commit there
// gets the note for commit_hook alone, and commit_hook set clears it.
func TestDoctorTaskHooksPathNote(t *testing.T) {
	root := hookRepo(t)
	writeFile(t, filepath.Join(root, ".githooks", "pre-commit"), "#!/bin/sh\njust lint\n", 0o755)
	gitIn(t, root, "add", ".githooks/pre-commit")
	gitIn(t, root, "config", "core.hooksPath", ".githooks")
	c, ok := hooksNote(t, root, "")
	if !ok || !strings.Contains(c.Detail, ".githooks/pre-commit") || !strings.Contains(c.Fix, "commit_hook = '.githooks/pre-commit'") ||
		strings.Contains(c.Fix, "commit_msg_hook") || strings.Contains(c.Fix, "include") || !strings.Contains(c.Detail, "--hooks") {
		t.Errorf("a tracked pre-commit in core.hooksPath: %+v", c)
	}
	if c, ok := hooksNote(t, root, "commit_hook = \"just lint\"\n"); ok {
		t.Errorf("commit_hook set: %+v", c)
	}

	gitIn(t, root, "config", "--unset", "core.hooksPath")
	global := filepath.Join(t.TempDir(), "gitconfig")
	hooks := filepath.Join(t.TempDir(), "githooks")
	writeFile(t, filepath.Join(hooks, "pre-commit"), "#!/bin/sh\nexit 0\n", 0o755)
	writeFile(t, global, "[core]\n\thooksPath = "+hooks+"\n", 0o600)
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	if c, ok := hooksNote(t, root, ""); !ok || !strings.Contains(c.Detail, filepath.Join(hooks, "pre-commit")) || !strings.Contains(c.Fix, "commit_hook = ") {
		t.Errorf("core.hooksPath in the global config: %+v, %v", c, ok)
	}
}

// statebloom's case: .git/hooks shims exec scripts under the gitignored .raven. The note names both hooks,
// commit_msg_hook first, the include line for .raven, and that hooks run with the session image's tools; an include
// that already copies .raven is not repeated, and a repo whose policy sets both keys gets no note.
func TestDoctorTaskUntrackedHookScriptNote(t *testing.T) {
	root := hookRepo(t)
	writeFile(t, filepath.Join(root, ".gitignore"), "/.raven/\n", 0o600)
	gitIn(t, root, "add", ".gitignore")
	gitIn(t, root, "commit", "-q", "-m", "ignore")
	for _, h := range []string{"pre-commit", "commit-msg"} {
		shim := "#!/bin/sh\nhook=\"$(git rev-parse --show-toplevel 2>/dev/null)/.raven/git-hooks/" + h + "\"\n" +
			"if [ -x \"$hook\" ]; then\n    exec \"$hook\" \"$@\"\nfi\nexit 0\n"
		writeFile(t, filepath.Join(root, ".git", "hooks", h), shim, 0o755)
		writeFile(t, filepath.Join(root, ".raven", "git-hooks", h), "#!/bin/sh\nexit 0\n", 0o755)
	}
	c, ok := hooksNote(t, root, "")
	want := `include = [".raven"]; commit_msg_hook = '.raven/git-hooks/commit-msg "$1"'; commit_hook = '.raven/git-hooks/pre-commit' in `
	if !ok || !strings.HasPrefix(c.Fix, want) {
		t.Fatalf("raven shims: fix %q, want it to start %q", c.Fix, want)
	}
	for _, s := range []string{".git/hooks/commit-msg (it runs .raven/git-hooks/commit-msg, which git does not track: .raven)", ".git/hooks/pre-commit",
		"with that image's tools", "refuses every commit the worker makes", "Add commit_msg_hook first", "emu doctor --task " + root + " --hooks"} {
		if !strings.Contains(c.Detail, s) {
			t.Errorf("detail lacks %q: %s", s, c.Detail)
		}
	}
	if strings.Index(c.Detail, "commit-msg") > strings.Index(c.Detail, "pre-commit") {
		t.Errorf("commit-msg is not named first: %s", c.Detail)
	}
	c, _ = hooksNote(t, root, "include = [\"docs\", \".raven\"]\ncommit_msg_hook = '.raven/git-hooks/commit-msg \"$1\"'\n")
	if c.Fix != "commit_hook = '.raven/git-hooks/pre-commit' in "+fmt.Sprintf("[repo.%q] of policy.toml", root) || strings.Contains(c.Detail, "commit_msg_hook first") {
		t.Errorf("include and commit_msg_hook set: %+v", c)
	}
	c, ok = hooksNote(t, root, "commit_hook = \"just lint\"\ncommit_msg_hook = 'm \"$1\"'\n")
	if ok {
		t.Errorf("both keys set: %+v", c)
	}

	var out bytes.Buffer
	td := taskDoctorFor(t, root, "tool = \"claude\"\n")
	td.hooks, td.hooksErr = readHostHooks(context.Background(), root)
	if err := leadPreflight(&out, taskChecks(td)); err != nil || !strings.Contains(out.String(), "emu lead: note: commit hooks: the host runs .git/hooks/commit-msg") {
		t.Errorf("emu lead's notes: %v\n%s", err, out.String())
	}
}

// The script a hook runs is found without running it: its own path in the work tree, then its symlink's target,
// then the first path in its text that names a file of the repo.
func TestHookScriptOf(t *testing.T) {
	const root = "/r/app"
	files := map[string]bool{"tools/hook": true, ".raven/git-hooks/pre-commit": true, "hooks/pre-commit": true}
	isFile := func(rel string) bool { return files[rel] }
	for _, tc := range []struct{ name, path, target, text, want string }{
		{"in the work tree", "/r/app/hooks/pre-commit", "/r/app/hooks/pre-commit", "", "hooks/pre-commit"},
		{"symlink into the repo", "/r/app/.git/hooks/pre-commit", "/r/app/tools/hook", "", "tools/hook"},
		{"shim", "/r/app/.git/hooks/pre-commit", "/r/app/.git/hooks/pre-commit",
			"#!/bin/sh\nexec \"$(git rev-parse --show-toplevel)/.raven/git-hooks/pre-commit\" 2>/dev/null \"$@\"\n", ".raven/git-hooks/pre-commit"},
		{"relative and absolute refs", "/r/app/.git/hooks/pre-commit", "", "/usr/bin/env sh ./tools/hook; /r/app/hooks/pre-commit", "tools/hook"},
		{"nothing of the repo", "/r/app/.git/hooks/pre-commit", "", "#!/bin/sh\n../outside/x; /bin/true\n", ""},
	} {
		if got := hookScriptOf(root, tc.path, tc.target, tc.text, isFile); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	tracked := func(p string) bool { return p == "tools" || p == "tools/hook" }
	if got := topUntracked("tools/hook", tracked); got != "" {
		t.Errorf("tracked script: %q", got)
	}
	if got := topUntracked(".raven/git-hooks/pre-commit", tracked); got != ".raven" {
		t.Errorf("untracked script: %q", got)
	}
	if got := hookCommand("my hooks/pre commit"); got != `'my hooks/pre commit'` {
		t.Errorf("hookCommand quoting: %s", got)
	}
	if got := hookCommand("pre-commit"); got != "./pre-commit" {
		t.Errorf("hookCommand of a bare name: %s", got)
	}
}

// localTrial stands in for the session of emu doctor --hooks: it runs the trial's command (what follows -- in its emu
// run arguments) in a workspace that holds the untracked .raven/git-hooks/commit-msg, which strips trailers, with
// emu's commit hooks installed for hp the way a session does. It returns the workspace.
func localTrial(t *testing.T, hp hookPolicy) (string, func(args []string, out io.Writer) (int, error)) {
	t.Helper()
	ws := hookRepo(t)
	writeFile(t, filepath.Join(ws, ".raven", "git-hooks", "commit-msg"),
		"#!/bin/sh\ngrep -v '^Co-Authored-By:' \"$1\" >\"$1.tmp\" && mv \"$1.tmp\" \"$1\"\n", 0o755)
	hooks := t.TempDir()
	for _, h := range sessionHooks {
		if cmd := hp.command(h.key); cmd != "" {
			writeFile(t, filepath.Join(hooks, h.hook), wsscript.CommitHookScript, 0o555)
			writeFile(t, filepath.Join(hooks, h.key), cmd, 0o444)
		}
	}
	return ws, func(args []string, out io.Writer) (int, error) {
		o, err := emu.ParseRun(args)
		if err != nil {
			return 0, err
		}
		if o.Tool != tool.ToolShell || o.RepoArg != "/r/app" {
			t.Errorf("the trial runs %s on %s", o.Tool, o.RepoArg)
		}
		cmd := exec.Command(o.Extra[0], o.Extra[1:]...)
		cmd.Dir, cmd.Stdout, cmd.Stderr = ws, out, out
		cmd.Env = append(os.Environ(), "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0="+hooks)
		return 0, cmd.Run()
	}
}

// emu doctor --hooks reports a commit_hook that calls a tool the image lacks with its exit status and output, and
// fails; with a commit_msg_hook that strips trailers it shows the committed message without them. The workspace keeps
// no commit either way.
func TestDoctorHooksTrial(t *testing.T) {
	msgHook := `.raven/git-hooks/commit-msg "$1"`
	hp := hookPolicy{commitHook: "no-such-tool-in-the-image check-fast", commitMsgHook: msgHook, include: []string{".raven"}}
	ws, run := localTrial(t, hp)
	var out bytes.Buffer
	err := tryHooks(&out, taskDoctor{root: "/r/app", hookPolicy: hp}, run)
	if err == nil || !strings.Contains(err.Error(), "commit_hook exited 127") || !strings.Contains(err.Error(), "emu doctor --task /r/app --hooks") {
		t.Errorf("a commit_hook that calls a missing tool: %v", err)
	}
	for _, want := range []string{"pre-commit (commit_hook no-such-tool-in-the-image check-fast): exit 127 after ", "not found",
		"commit-msg (commit_msg_hook " + msgHook + "): exit 0 after", "no commit: a hook refused it",
		"    | chore: try the commit hooks (emu doctor --hooks)\n", "nothing was imported"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
	if n := gitIn(t, ws, "rev-list", "--count", "--all"); n != "1" {
		t.Errorf("the workspace holds %s commits after the trial, want 1", n)
	}

	hp.commitHook = "true"
	ws, run = localTrial(t, hp)
	out.Reset()
	if err := tryHooks(&out, taskDoctor{root: "/r/app", hookPolicy: hp}, run); err != nil {
		t.Errorf("passing hooks: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "message as committed:\n    | chore: try the commit hooks (emu doctor --hooks)\n  the workspace") ||
		strings.Contains(out.String(), "Co-Authored-By") {
		t.Errorf("the committed message keeps its trailer or is missing:\n%s", out.String())
	}
	if n := gitIn(t, ws, "rev-list", "--count", "--all"); n != "1" {
		t.Errorf("the workspace holds %s commits after the trial, want 1", n)
	}
}

// A policy without either key has nothing to try and starts no session; the trial's arguments are an emu run of the
// shell tool on the repo with the hooks to run and the include paths.
func TestHookTrialArgs(t *testing.T) {
	ran := false
	err := tryHooks(io.Discard, taskDoctor{root: "/r/app"}, func([]string, io.Writer) (int, error) { ran = true; return 0, nil })
	if err == nil || ran || !strings.Contains(err.Error(), "sets neither commit_hook nor commit_msg_hook") {
		t.Errorf("no keys: %v, ran %v", err, ran)
	}
	args, err := hookTrialArgs("/r/app", hookPolicy{commitMsgHook: "m", include: []string{"./.raven/", "docs"}})
	if err != nil {
		t.Fatal(err)
	}
	o, err := emu.ParseRun(args)
	if err != nil {
		t.Fatal(err)
	}
	if o.Tool != tool.ToolShell || o.RepoArg != "/r/app" || o.Extra[0] != "bash" || o.Extra[2] != wsscript.HookTrialScript ||
		strings.Join(o.Extra[4:], ",") != "commit-msg,120,.raven,docs" || o.Timeout.Duration() != hookSessionLimit {
		t.Errorf("trial run options: %s %s %q", o.Tool, o.RepoArg, o.Extra[3:])
	}
}

// The report is read from the session's output whatever surrounds it, terminal carriage returns included; a session
// that ends before the report does, or never starts, is an error.
func TestParseHookTrial(t *testing.T) {
	m := wsscript.HookTrialMark
	out := "banner\r\n" + m + " hook pre-commit 2 10.5 12.0\r\nlint failed\r\n" + m + " end\r\n" + m + " message refused\r\nfix: x\r\n\r\n" +
		m + " end\r\n" + m + " workspace unchanged\r\n" + m + " done\r\n"
	tr, err := parseHookTrial(out)
	if err != nil || len(tr.runs) != 1 || tr.runs[0].exit != 2 || tr.runs[0].took.Seconds() != 1.5 || strings.Join(tr.runs[0].tail, "|") != "lint failed" ||
		tr.outcome != "refused" || strings.Join(tr.message, "|") != "fix: x" || tr.changed {
		t.Errorf("parsed %+v, %v", tr, err)
	}
	if _, err := parseHookTrial(strings.TrimSuffix(out, m+" done\r\n")); err == nil {
		t.Error("a report without its last line parsed")
	}
	hostile := m + " hook pre-commit\x1b 1 1 2\n\x1b]52;c;cGF5\x07\x1b[2Jout\n" + m + " end\n" + m + " message committed\n\x1b[31mfix\n" +
		m + " end\n" + m + " workspace unchanged\n" + m + " done\n"
	tr, err = parseHookTrial(hostile)
	var report strings.Builder
	writeHookTrial(&report, hookPolicy{}, tr)
	if err != nil || strings.ContainsAny(report.String(), "\x1b\x07") || !strings.Contains(report.String(), "| [31mfix") {
		t.Errorf("the hooks' escapes reached the report (%v):\n%q", err, report.String())
	}
	if tr, _ := parseHookTrial(m + " error clone \x1b[2Jfailed\n"); tr.problem != "clone [2Jfailed" {
		t.Errorf("the script's error text was not sanitised: %q", tr.problem)
	}
	err = tryHooks(io.Discard, taskDoctor{root: "/r/app", hookPolicy: hookPolicy{commitHook: "x"}},
		func([]string, io.Writer) (int, error) { return 125, nil })
	if err == nil || !strings.Contains(err.Error(), "did not start (exit 125)") {
		t.Errorf("a session that did not start: %v", err)
	}
}

// --hooks needs --task and prints text: --json and --legacy are refused with it.
func TestParseDoctorHooks(t *testing.T) {
	for _, args := range [][]string{{"--hooks"}, {"--hooks", "--task", "r", "--json"}, {"--hooks", "--legacy"}} {
		if _, err := parseDoctor(args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	if c, err := parseDoctor([]string{"--task", "r", "--hooks"}); err != nil || c != (doctorCommand{taskRepo: "r", hooks: true}) {
		t.Errorf("--task r --hooks: %v %v", c, err)
	}
}

// A hook that never ends is stopped at the limit and reported as such, and the trial still finishes.
func TestDoctorHooksTrialTimesOut(t *testing.T) {
	defer func(l time.Duration) { hookLimit = l }(hookLimit)
	hookLimit = time.Second
	hp := hookPolicy{commitHook: "sleep 600"}
	_, run := localTrial(t, hp)
	var out bytes.Buffer
	start := time.Now()
	err := tryHooks(&out, taskDoctor{root: "/r/app", hookPolicy: hp}, run)
	if err == nil || !strings.Contains(err.Error(), "did not finish within 1s") {
		t.Errorf("a hook that sleeps forever: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "still running after 1s, stopped") {
		t.Errorf("report: %s", out.String())
	}
	if d := time.Since(start); d > 30*time.Second {
		t.Errorf("the trial took %s", d)
	}
}

// Hook output that starts with the report's mark cannot set the trial's problem or end it early.
func TestDoctorHooksTrialIgnoresForgedMarks(t *testing.T) {
	m := wsscript.HookTrialMark
	hp := hookPolicy{commitHook: "printf '%s\\n' '" + m + " error forged' '" + m + " workspace changed' '" + m + " done'"}
	_, run := localTrial(t, hp)
	var out bytes.Buffer
	if err := tryHooks(&out, taskDoctor{root: "/r/app", hookPolicy: hp}, run); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "| "+m+" error forged") || strings.Contains(out.String(), "changed while the trial ran") {
		t.Errorf("a forged line took effect:\n%s", out.String())
	}

	// A control byte before the mark gets it past the script's prefix; the parser must not strip it into a mark.
	for _, b := range []string{`\001`, `\033`, `\r`} {
		hp = hookPolicy{commitHook: "printf '" + b + m + " error forged\\n" + b + m + " workspace changed\\n" + b + m + " done\\n'"}
		_, run = localTrial(t, hp)
		out.Reset()
		if err := tryHooks(&out, taskDoctor{root: "/r/app", hookPolicy: hp}, run); err != nil {
			t.Errorf("%s: %v\n%s", b, err, out.String())
		}
		if strings.Contains(out.String(), "changed while the trial ran") {
			t.Errorf("%s: a forged line took effect:\n%s", b, out.String())
		}
	}
}

// Every try line of the hooks trial quotes the repo path, so one with a space still parses.
func TestHookTrialTryLinesQuoteTheRepo(t *testing.T) {
	const root = "/r/my app"
	_, noHooks := hookTrialArgs(root, hookPolicy{})
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"no hook set": {noHooks, "emu doctor --task '/r/my app'"},
		"timed out":   {trialError(root, hookTrial{runs: []hookRun{{hook: "pre-commit", timedOut: true, limit: "120"}}}), "emu doctor --task '/r/my app' --hooks"},
		"failed":      {trialError(root, hookTrial{runs: []hookRun{{hook: "pre-commit", exit: 2}}}), "emu doctor --task '/r/my app' --hooks"},
	} {
		var r sys.Refusal
		if !errors.As(tc.err, &r) || r.Try != tc.want {
			t.Errorf("%s: %v; want try: %s", name, tc.err, tc.want)
		}
	}
}
