package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/wsscript"
)

// sessionHooks are the host hooks a repo's policy keys stand in for in a session (DECISIONS D-133), commit-msg first:
// the order the commit hooks note suggests them in (D-545). arg is what the key's command adds for git's argument.
var sessionHooks = []struct{ hook, key, arg string }{
	{"commit-msg", "commit_msg_hook", ` "$1"`},
	{"pre-commit", "commit_hook", ""},
}

// hostHook is a git hook the host repo runs at commit, which a session's clone lacks (D-545).
type hostHook struct {
	name string // git's name for it: pre-commit or commit-msg
	path string // the hook file
	// script is the repo-relative path of the file the hook runs: the hook itself when it lies in the work tree, else
	// what its symlink reaches or the first path in its text that names a file of the repo; "" when none does.
	script string
	// untracked is the topmost path of script that git does not track, which a clone lacks and the policy's include
	// copies in; "" when script is tracked.
	untracked string
}

// hookPolicy is what the repo's policy sets for commits in its sessions: the two hook keys and the include paths.
type hookPolicy struct {
	commitHook, commitMsgHook string
	include                   []string
}

// hookPolicyOf is what policy.Apply set in o for the repo's commits.
func hookPolicyOf(o *driver.RunOptions) hookPolicy {
	return hookPolicy{commitHook: o.CommitHook, commitMsgHook: o.CommitMsgHook, include: o.RepoInclude}
}

// keyOfHook is the policy key that runs the hook named hook in a session.
func keyOfHook(hook string) string {
	for _, s := range sessionHooks {
		if s.hook == hook {
			return s.key
		}
	}
	return ""
}

// command is the policy's command for the key, "" when unset.
func (hp hookPolicy) command(key string) string {
	if key == "commit_hook" {
		return hp.commitHook
	}
	return hp.commitMsgHook
}

// hookCheck is the commit hooks note of `emu doctor --task` (D-545): the hooks the host repo runs at commit whose
// policy key is unset, with the include and key lines that run them in a session, commit_msg_hook first. No line when
// every hook found has its key. The note is advice: a hook runs with the session image's tools, so one copied
// blindly can refuse every commit a worker makes.
func hookCheck(hooks []hostHook, readErr error, hp hookPolicy, root, table string) []doctorCheck {
	c := doctorCheck{Route: doctorTasks, Name: "commit hooks"}
	if readErr != nil {
		c.State, c.Detail = checkSkipped, "cannot read the repo's git hooks: "+firstLine(readErr.Error())
		return []doctorCheck{c}
	}
	include := slices.Clone(hp.include)
	var found, keys, lines []string
	msg, pre := false, false
	for _, s := range sessionHooks {
		i := slices.IndexFunc(hooks, func(h hostHook) bool { return h.name == s.hook })
		if i < 0 || hp.command(s.key) != "" {
			continue
		}
		h := hooks[i]
		found, keys = append(found, describeHook(h, root)), append(keys, s.key)
		lines = append(lines, s.key+" = "+tomlString(hookCommand(h.script)+s.arg))
		if h.untracked != "" && !slices.ContainsFunc(include, func(p string) bool { return within(h.script, p) }) {
			include = append(include, h.untracked)
		}
		msg, pre = msg || s.hook == "commit-msg", pre || s.hook == "pre-commit"
	}
	if len(found) == 0 {
		return nil
	}
	if len(include) > len(hp.include) {
		quoted := make([]string, len(include))
		for i, p := range include {
			quoted[i] = strconv.Quote(p)
		}
		lines = append([]string{"include = [" + strings.Join(quoted, ", ") + "]"}, lines...)
	}
	c.State = checkMissing
	c.Brief = "commit hooks: skipped in tasks"
	c.Detail = fmt.Sprintf("the host runs %s at commit; a session's clone has no hooks and the policy sets no %s, so a worker's commits skip them. "+
		"A hook runs in the session image, with that image's tools: one that calls a tool the image lacks refuses every commit the worker makes",
		strings.Join(found, " and "), strings.Join(keys, " or "))
	if msg {
		c.Detail += ". Add commit_msg_hook first: a commit-msg hook that only rewrites the message is the safe first step"
	}
	if pre {
		c.Detail += fmt.Sprintf(". Once commit_hook is set, emu doctor --task %s --hooks tries it in a session", root)
	}
	c.Fix = strings.Join(lines, "; ") + " in " + table
	return []doctorCheck{c}
}

// describeHook names h for the note: its path (relative to root when inside it), and the script it runs when that
// is another file, or that it runs nothing a session has.
func describeHook(h hostHook, root string) string {
	where := h.path
	if rel, err := filepath.Rel(root, h.path); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
		where = filepath.ToSlash(rel)
	}
	switch {
	case h.script == "":
		return where + " (it runs no file of the repo, so copy its script into the repo for the key to run)"
	case h.untracked != "" && h.script != where:
		return fmt.Sprintf("%s (it runs %s, which git does not track: %s)", where, h.script, h.untracked)
	case h.untracked != "":
		return fmt.Sprintf("%s (git does not track %s)", where, h.untracked)
	case h.script != where:
		return fmt.Sprintf("%s (it runs %s)", where, h.script)
	}
	return where
}

// hookCommand is script as a command line bash runs from the work tree's top: a bare name gets ./ so bash does not
// look it up on PATH, and a path with characters the shell reads is single-quoted.
func hookCommand(script string) string {
	switch {
	case script == "":
		return "<path of the hook script in the repo>"
	case !strings.Contains(script, "/"):
		script = "./" + script
	}
	if shellSafe.MatchString(script) {
		return script
	}
	return "'" + strings.ReplaceAll(script, "'", `'\''`) + "'"
}

// shellSafe matches a word bash reads as itself.
var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./@%+=:,-]+$`)

// tomlString is s as a TOML string: a literal string ('...') when s holds no single quote or newline, so a command's
// double quotes stay readable, else a basic one.
func tomlString(s string) string {
	if !strings.ContainsAny(s, "'\n") {
		return "'" + s + "'"
	}
	return strconv.Quote(s)
}

// within reports whether rel is p or lies under it; both are slash-separated and relative to the repo.
func within(rel, p string) bool {
	p = strings.TrimSuffix(filepath.ToSlash(filepath.Clean(p)), "/")
	return rel == p || strings.HasPrefix(rel, p+"/")
}

// relInside is path relative to root, slash-separated, when it lies inside root and outside its .git.
func relInside(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || rel == ".git" || strings.HasPrefix(rel, ".git/") {
		return "", false
	}
	return rel, true
}

// hookPathRef matches a path in a hook's text: at least two components, as a shim names the script it execs
// ("$(git rev-parse --show-toplevel)/.raven/git-hooks/commit-msg", "./scripts/lint").
var hookPathRef = regexp.MustCompile(`[A-Za-z0-9_.@+-]*(?:/[A-Za-z0-9_.@+-]+)+`)

// hookScriptOf picks the script a hook runs, as a path relative to root: the hook's own path when it lies in the work
// tree, else the file its symlinks reach, else the first path in its text that isFile says names a file of the repo
// (read relative to the work tree's top, as a shim built on git rev-parse --show-toplevel does). "" when none does.
func hookScriptOf(root, path, target, text string, isFile func(rel string) bool) string {
	cands := []string{path, target}
	for _, ref := range hookPathRef.FindAllString(text, -1) {
		if !strings.HasPrefix(ref, root+"/") {
			ref = filepath.Join(root, strings.TrimLeft(ref, "/"))
		}
		cands = append(cands, ref)
	}
	for _, p := range cands {
		if rel, ok := relInside(root, filepath.Clean(p)); ok && isFile(rel) {
			return rel
		}
	}
	return ""
}

// topUntracked is the topmost path of rel (a slash-separated path relative to the repo) that tracked says git does
// not track: the directory, or file, a clone lacks. "" when rel itself is tracked.
func topUntracked(rel string, tracked func(prefix string) bool) string {
	parts := strings.Split(rel, "/")
	for i := 1; i <= len(parts); i++ {
		if p := strings.Join(parts[:i], "/"); !tracked(p) {
			return p
		}
	}
	return ""
}

// hookTextLimit is how much of a hook file readHostHooks reads to find the script it runs; a shim is a few lines.
const hookTextLimit = 64 << 10

// readHostHooks finds the hooks git runs at commit in the repo at root: pre-commit and commit-msg in the directory
// core.hooksPath names in any config scope (relative to the work tree's top), else in .git/hooks, each an executable
// file as git requires (a .sample is not one). It reads their paths and text to find the script each runs, and never
// runs one.
func readHostHooks(ctx context.Context, root string) ([]hostHook, error) {
	dir := ""
	if out, err := repo.Git(ctx, root, "config", "--path", "--get", "core.hooksPath"); err == nil {
		dir = strings.TrimRight(out, "\n") // exit 1: unset
	}
	if dir == "" {
		out, err := repo.Git(ctx, root, "rev-parse", "--git-common-dir")
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(strings.TrimRight(out, "\n"), "hooks")
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, dir)
	}
	isFile := func(rel string) bool {
		st, err := os.Stat(filepath.Join(root, rel))
		return err == nil && st.Mode().IsRegular()
	}
	tracked := func(prefix string) bool {
		out, err := repo.Git(ctx, root, "--literal-pathspecs", "ls-files", "-z", "--", prefix)
		return err == nil && out != ""
	}
	var out []hostHook
	for _, s := range sessionHooks {
		p := filepath.Join(dir, s.hook)
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
			continue
		}
		target, _ := filepath.EvalSymlinks(p)
		h := hostHook{name: s.hook, path: p, script: hookScriptOf(root, p, target, readHead(p, hookTextLimit), isFile)}
		if h.script != "" {
			h.untracked = topUntracked(h.script, tracked)
		}
		out = append(out, h)
	}
	return out, nil
}

// readHead is the first limit bytes of the file at path, "" when it cannot be read.
func readHead(path string, limit int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	b, _ := io.ReadAll(io.LimitReader(f, limit))
	return string(b)
}

// hookTrialArgs are the emu run arguments of `emu doctor --task REPO --hooks` (D-546): a shell session of the repo
// at root that runs wsscript.HookTrialScript on the hooks the policy sets, with its include paths. A policy that sets
// neither key has nothing to try.
//
// Each hook may run hookLimit before the script stops it; the session itself is stopped at hookSessionLimit, so a
// trial that hangs somewhere else cannot hang emu doctor.
func hookTrialArgs(root string, hp hookPolicy) ([]string, error) {
	var want []string
	if hp.commitHook != "" {
		want = append(want, "pre-commit")
	}
	if hp.commitMsgHook != "" {
		want = append(want, "commit-msg")
	}
	if len(want) == 0 {
		return nil, sys.Refuse("the policy of "+root+" sets neither commit_hook nor commit_msg_hook, so a session runs no commit hook to try; emu doctor --task names the lines to set",
			"emu doctor --task "+sys.ShellQuote(root))
	}
	args := []string{"--timeout", "10m", string(tool.ToolShell), root, "--", "bash", "-c", wsscript.HookTrialScript,
		"emu-doctor-hooks", strings.Join(want, " "), strconv.Itoa(max(1, int(hookLimit/time.Second)))}
	for _, p := range hp.include {
		args = append(args, filepath.ToSlash(filepath.Clean(p)))
	}
	return args, nil
}

// hookLimit is how long the trial lets one hook run (a variable so a test need not wait for it).
var hookLimit = 2 * time.Minute

// hookSessionLimit ends the whole trial session: the clone, both hooks at their limit and the commit.
const hookSessionLimit = 10 * time.Minute // passed to emu run as "10m"

// hookRun is one hook the trial ran: its exit status, how long it took and the last lines of its output. missing is
// a hook emu did not install in the session.
type hookRun struct {
	hook    string
	missing bool
	// timedOut says the script stopped the hook after limit.
	timedOut bool
	limit    string
	exit     int
	took     time.Duration
	tail     []string
}

// hookTrial is what HookTrialScript reported.
type hookTrial struct {
	runs []hookRun
	// outcome is committed (every hook passed and the scratch clone took the commit), refused (a hook failed; message
	// is the message as the hooks left it) or failed (git commit itself failed; message is its output).
	outcome string
	message []string
	// changed says the workspace's refs, HEAD or status differ from before the trial.
	changed bool
	// problem is the step the script could not run; the report has nothing else.
	problem string
	// done says the report reached its last line.
	done bool
}

// parseHookTrial reads HookTrialScript's report from the session's output. Lines outside its blocks (a terminal's
// output, the session's own) are skipped. The mark is matched on the line as read, as the script prefixes only lines
// that start with it: a line sanitized first could lose a leading control byte and become a mark. What is kept is then
// sys.Sanitized: the hooks are repo code, so their output, the message they leave and the script's own fields are
// session text that must not reach the owner's terminal as escapes. A report without its last line is an error: the session ended before the trial did.
func parseHookTrial(out string) (hookTrial, error) {
	var t hookTrial
	var block *[]string
	for _, line := range strings.Split(out, "\n") {
		rest, marked := strings.CutPrefix(line, wsscript.HookTrialMark+" ")
		if !marked {
			if block != nil {
				*block = append(*block, sys.Sanitize(line))
			}
			continue
		}
		var err error
		if block, err = t.take(sys.Sanitize(rest)); err != nil {
			return hookTrial{}, err
		}
		if t.problem != "" {
			return t, nil
		}
	}
	if !t.done {
		return hookTrial{}, sys.Errorf("the session ended before the hooks trial finished")
	}
	for len(t.message) > 0 && strings.TrimSpace(t.message[len(t.message)-1]) == "" {
		t.message = t.message[:len(t.message)-1]
	}
	return t, nil
}

// take reads one marked line of the report, rest being what follows the mark, and returns the block its next lines
// fill: a hook's output tail or the message; nil for none.
func (t *hookTrial) take(rest string) (*[]string, error) {
	f := strings.Fields(rest)
	if len(f) == 0 {
		return nil, nil
	}
	switch f[0] {
	case "hook":
		r, err := parseHookRun(f)
		if err != nil {
			return nil, err
		}
		t.runs = append(t.runs, r)
		return &t.runs[len(t.runs)-1].tail, nil
	case "timeout":
		t.markTimeout(f)
	case "missing":
		if len(f) == 2 {
			t.runs = append(t.runs, hookRun{hook: f[1], missing: true})
		}
	case "message":
		if len(f) == 2 {
			t.outcome = f[1]
			return &t.message, nil
		}
	case "workspace":
		t.changed = len(f) == 2 && f[1] == "changed"
	case "error":
		t.problem = strings.TrimSpace(strings.TrimPrefix(rest, "error"))
	case "done":
		t.done = true
	}
	return nil, nil
}

// markTimeout reads a `timeout NAME SECONDS` line: the script stopped that hook.
func (t *hookTrial) markTimeout(f []string) {
	if len(f) != 3 {
		return
	}
	for i := range t.runs {
		if t.runs[i].hook == f[1] {
			t.runs[i].timedOut, t.runs[i].limit = true, f[2]
		}
	}
}

// parseHookRun reads a `hook NAME RC START END` line.
func parseHookRun(f []string) (hookRun, error) {
	if len(f) != 5 {
		return hookRun{}, sys.Errorf("the hooks trial reported %q", strings.Join(f, " "))
	}
	rc, err := strconv.Atoi(f[2])
	start, err2 := strconv.ParseFloat(strings.ReplaceAll(f[3], ",", "."), 64)
	end, err3 := strconv.ParseFloat(strings.ReplaceAll(f[4], ",", "."), 64)
	if err != nil || err2 != nil || err3 != nil {
		return hookRun{}, sys.Errorf("the hooks trial reported %q", strings.Join(f, " "))
	}
	return hookRun{hook: f[1], exit: rc, took: time.Duration((end - start) * float64(time.Second))}, nil
}

// writeHookTrial writes the trial's report: per hook its key and command, exit status, time and output tail; the
// message as committed (or as the hooks left it, when one refused the commit); and whether the workspace stayed
// as it was.
func writeHookTrial(w io.Writer, hp hookPolicy, t hookTrial) {
	for _, r := range t.runs {
		key := keyOfHook(r.hook)
		if r.missing {
			_, _ = fmt.Fprintf(w, "  %s (%s %s): %s\n", r.hook, key, hp.command(key), sys.Mark(w, sys.ErrorLine, "not installed in the session"))
			continue
		}
		if r.timedOut {
			_, _ = fmt.Fprintf(w, "  %s (%s %s): %s\n", r.hook, key, hp.command(key), sys.Mark(w, sys.ErrorLine, "still running after "+r.limit+"s, stopped"))
		} else {
			kind := sys.StepLine
			if r.exit != 0 {
				kind = sys.ErrorLine
			}
			_, _ = fmt.Fprintf(w, "  %s (%s %s): %s after %s\n", r.hook, key, hp.command(key), sys.Mark(w, kind, "exit "+strconv.Itoa(r.exit)), r.took.Round(100*time.Millisecond))
		}
		for _, l := range r.tail {
			_, _ = fmt.Fprintf(w, "    | %s\n", l)
		}
	}
	switch t.outcome {
	case "committed":
		_, _ = fmt.Fprintln(w, "  message as committed:")
	case "refused":
		_, _ = fmt.Fprintln(w, "  no commit: a hook refused it; the message as the hooks left it:")
	default:
		_, _ = fmt.Fprintln(w, "  no commit: git commit failed after the hooks passed:")
	}
	for _, l := range t.message {
		_, _ = fmt.Fprintf(w, "    | %s\n", l)
	}
	if t.changed {
		_, _ = fmt.Fprintln(w, "  the workspace's refs or files changed while the trial ran: a hook wrote outside its scratch clone")
	} else {
		_, _ = fmt.Fprintln(w, "  the workspace is as it was: the trial ran in a scratch clone, now deleted, and nothing was imported")
	}
}

// trialError is the error `emu doctor --hooks` exits with: the first hook that failed (git refuses every commit a
// worker makes the same way), a commit git refused, or a workspace that changed. nil when the trial commit went through.
func trialError(root string, t hookTrial) error {
	for _, r := range t.runs {
		key := keyOfHook(r.hook)
		switch {
		case r.missing:
			return sys.Errorf("the session has no %s hook although the policy sets %s", r.hook, key)
		case r.timedOut:
			return sys.Refuse(fmt.Sprintf("the repo's %s did not finish within %ss in the session and was stopped, so a commit a worker makes there would hang (its output so far is above); "+
				"fix the command and try again", key, r.limit),
				"emu doctor --task "+sys.ShellQuote(root)+" --hooks")
		case r.exit != 0:
			return sys.Refuse(fmt.Sprintf("the repo's %s exited %d in the session, so git refuses every commit a worker makes there (its output is above); "+
				"fix the command, installing first any tool it needs that the session image lacks, and try again", key, r.exit),
				"emu doctor --task "+sys.ShellQuote(root)+" --hooks")
		}
	}
	switch {
	case t.outcome != "committed":
		return sys.Errorf("git commit failed in the session after the hooks passed (its output is above)")
	case t.changed:
		return sys.Refuse("the workspace changed while the hooks trial ran", "emu run shell "+sys.ShellQuote(root)+" -- git status")
	}
	return nil
}

// tryHooks is `emu doctor --task REPO --hooks` after the checks (D-546): it runs the trial session through run (emu
// run with args and the tool's output to out, returning the tool's exit status) and writes its report to w.
func tryHooks(w io.Writer, td taskDoctor, run func(args []string, out io.Writer) (int, error)) error {
	args, err := hookTrialArgs(td.root, td.hookPolicy)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(w, "\ncommit hooks of %s, tried in a shell session:\n", td.root)
	var out bytes.Buffer
	rc, err := run(args, &out)
	if err != nil {
		return err
	}
	t, err := parseHookTrial(out.String())
	switch {
	case err != nil && driver.SessionStartFailed(rc):
		return sys.Errorf("the hooks trial's session did not start (exit %d)", rc)
	case err != nil:
		return sys.Errorf("%v (exit %d); the trial session is stopped after %s", err, rc, hookSessionLimit)
	case t.problem != "":
		return sys.Errorf("the hooks trial could not run: %s", t.problem)
	}
	writeHookTrial(w, td.hookPolicy, t)
	return trialError(td.root, t)
}
