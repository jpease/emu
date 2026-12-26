package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// ReviewOptions is the parsed emu review command line.
type ReviewOptions struct {
	RepoArg string
	Task    *repopkg.TaskName   // --task: review the branches of this task's workspace instead of the repo's own
	Branch  *repopkg.BranchName // nil: list the imported branches
	JSON    bool                // print a ReviewDoc instead of text
}

// ParseReview parses `emu review [--json] [--task NAME] [--branch NAME] [repo]`.
func ParseReview(args []string) (ReviewOptions, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	rest, task, err := takeTask(rest)
	if err != nil {
		return ReviewOptions{}, err
	}
	s, err := repopkg.ParseSync(rest) // same shape: --branch NAME and an optional repo
	return ReviewOptions{RepoArg: s.RepoArg, Task: task, Branch: s.Branch, JSON: asJSON}, err
}

// takeTask removes --task NAME from args and returns the task, nil without one. A repeated option is refused.
func takeTask(args []string) ([]string, *repopkg.TaskName, error) {
	rest := make([]string, 0, len(args))
	var task *repopkg.TaskName
	for i := 0; i < len(args); i++ {
		if args[i] != "--task" {
			rest = append(rest, args[i])
			continue
		}
		if i+1 >= len(args) {
			return nil, nil, sys.UsageError{Msg: "--task needs a value"}
		}
		if task != nil {
			return nil, nil, sys.UsageError{Msg: "--task given twice"}
		}
		i++
		n, err := repopkg.ParseTaskName(args[i])
		if err != nil {
			return nil, nil, sys.UsageError{Msg: err.Error()}
		}
		task = &n
	}
	return rest, task, nil
}

// taskFlag is the --task option that addresses task t in a command line, with its leading space; "" for the repo's own.
func taskFlag(t *repopkg.TaskName) string {
	if t == nil {
		return ""
	}
	return " --task " + t.String()
}

// reviewArgv is the git command line for a read-only command on repo with everything that could run repo-controlled
// code turned off. Diffs between commits read attributes from the host's work tree, not the agent's commits; the
// flags still keep a driver configured anywhere from running.
func reviewArgv(repo string, args ...string) []string {
	return append([]string{"-C", repo, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "--no-pager"}, args...)
}

// waitDelay is how long a killed command may keep our pipes open (a grandchild holding one) before Wait gives up.
const waitDelay = 5 * time.Second

func repoContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), repopkg.GitTimeout)
}

// reviewOutput runs a read-only git command on repo and returns its stdout, killing it after repo.GitTimeout.
func reviewOutput(repo string, args ...string) ([]byte, error) {
	return gitOutput(repo, nil, args, args[0])
}

// Review prints the import report of each imported branch, or, for one branch, its report, commits and diff, of the
// repo's own workspace or, with o.Task, of that task's. accept gives the host policy's Acceptance for the resolved
// repo root, so accepted paths show as import showed them; verify gives the repo's verify command and results file,
// whose result for each branch tip the report shows; taskSlug is the workspace slug of the task name of the repo whose
// tasks the work tree at root names.
func Review(o ReviewOptions, accept func(root string) Acceptance, verify func(root string, slug repopkg.Slug) Verification,
	taskSlug func(root repopkg.Path, name repopkg.TaskName) (repopkg.Slug, error)) error {
	root, err := repopkg.ResolveRepo(context.Background(), o.RepoArg)
	if err != nil {
		return err
	}
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		return err
	}
	if o.Task != nil {
		if slug, err = taskSlug(root, *o.Task); err != nil {
			return err
		}
	}
	repo, ns := root.String(), "refs/agent/"+slug.String()
	a := accept(repo)
	heads, err := importedHeads(repo, ns)
	if err != nil {
		return err
	}
	if len(heads) == 0 {
		return sys.Refuse(fmt.Sprintf("nothing imported for %s yet (%s/* is empty)", repo, ns), "emu import"+taskFlag(o.Task)+repoSuffix(o.RepoArg))
	}
	v := verify(repo, slug)
	a.analyses = loadAnalyses(v.Analyses)
	defer a.analyses.save()
	heads = withVerify(heads, v)
	cur := currentBranch(repo)
	rec := loadReviewed(v.Reviewed)
	sc := taskScope(o.Task)
	sc.records(v)
	heads = withStatus(repo, heads, rec, sc)
	if o.Branch == nil {
		if o.JSON {
			return reviewJSON(os.Stdout, repo, cur, heads, a, rec, sc)
		}
		for _, h := range heads {
			r, err := readBranch(repo, h, cur, a)
			if err != nil {
				return err
			}
			fmt.Print(r.String() + rec.movedNotice(h.branch, h.sha))
		}
		fmt.Printf("\nShow one:\n%s\n", sys.TryLine("emu review"+taskFlag(o.Task)+" --branch "+sys.ShellQuote(heads[0].branch)+repoSuffix(o.RepoArg)))
		return nil
	}
	want := o.Branch.String()
	for _, h := range heads {
		if h.branch == want {
			return reviewBranch(o, repo, cur, h, a, v, rec, sc)
		}
	}
	return sys.Refuse(fmt.Sprintf("no imported branch %s under %s/*", sys.SanitizeLine(want), ns), "emu review"+taskFlag(o.Task)+repoSuffix(o.RepoArg))
}

// currentBranch is the host's checked-out branch, or HEAD when detached or unreadable.
func currentBranch(repo string) string {
	if b := repopkg.CurrentBranch(context.Background(), repo); b != "" {
		return b
	}
	return "HEAD"
}

// reviewBranch shows h; on a terminal it then records h's tip as the reviewed commit, after noting a tip that
// moved since the last record.
func reviewBranch(o ReviewOptions, repo, cur string, h head, a Acceptance, v Verification, rec *reviewedRecord, sc scope) error {
	if o.JSON {
		return reviewJSON(os.Stdout, repo, cur, []head{h}, a, rec, sc)
	}
	notice := rec.movedNotice(h.branch, h.sha)
	write, err := prepareReview(repo, h, cur, a, reviewLandLine(sc, repo, h))
	if err != nil {
		return err
	}
	if err := PageStream(repo, func(w io.Writer) error {
		if _, err := io.WriteString(w, notice); err != nil {
			return err
		}
		return write(w)
	}); err != nil {
		return err
	}
	if sys.IsTTY(os.Stdout) {
		saveReviewed(v.Reviewed, h.branch, h.sha, time.Now())
	}
	return nil
}

func repoSuffix(arg string) string {
	if arg == "." {
		return ""
	}
	return " " + sys.ShellQuote(arg)
}

// importedHeads lists the branches under ns.
func importedHeads(repo, ns string) ([]head, error) {
	out, err := repopkg.Git(context.Background(), repo, "for-each-ref", "--format=%(objectname) %(tree) %(refname)", ns)
	if err != nil {
		return nil, sys.Errorf("cannot list %s/*", ns)
	}
	var hs []head
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.SplitN(l, " ", 3)
		if len(f) != 3 {
			continue
		}
		hs = append(hs, head{sha: f[0], tree: f[1], branch: strings.TrimPrefix(f[2], ns+"/")})
	}
	return hs, nil
}

// reviewRange is the diff base for h and the `git log` revision argument that lists h's commits: base..sha when h
// left HEAD at a commit, else (no common history) the empty tree as base and every commit reachable from sha.
func reviewRange(repo string, h head) (base, revs string, commit bool, err error) {
	return rangeFrom(repo, "HEAD", h)
}

// rangeFrom is reviewRange against from instead of HEAD ("" for an unborn one).
func rangeFrom(repo, from string, h head) (base, revs string, commit bool, err error) {
	base, commit, err = mergeBase(repo, from, h.sha)
	if err != nil {
		return "", "", false, err
	}
	if !commit {
		return base, h.sha, false, nil
	}
	return base, base + ".." + h.sha, true, nil
}

// prepareReview reads h's report and commit list, and returns what writes them and then streams the diff, so a pager
// is started only once the slow reads have succeeded. land is the line above the merge command (reviewLandLine).
func prepareReview(repo string, h head, cur string, a Acceptance, land string) (func(io.Writer) error, error) {
	r, err := readBranch(repo, h, cur, a)
	if err != nil {
		return nil, err
	}
	base, revs, commit, err := reviewRange(repo, h)
	if err != nil {
		return nil, err
	}
	log, err := reviewOutput(repo, "log", "--no-decorate", "--format=%h %an %ad %s", "--date=short", revs)
	if err != nil {
		return nil, sys.Errorf("git log %s: %v", sys.SanitizeLine(h.branch), err)
	}
	drivers, err := hostDrivers(repo)
	if err != nil {
		return nil, err
	}
	from := base[:min(12, len(base))]
	if !commit {
		from = "empty-tree (no common history with HEAD)"
	}
	// The commit list, the reverted paths and the diff are the session's text: fenced when stdout is read by a program.
	f := sys.OutputFence()
	head := r.String() + "\n== commits\n" + f.Wrap("COMMITS", sys.Sanitize(string(log))) + revertedText(repo, revs, reverted(r.touched)) +
		"\n== diff " + from + ".." + h.sha + "\n"
	return func(w io.Writer) error {
		if _, err := io.WriteString(w, head); err != nil {
			return err
		}
		if err := streamDiff(w, f, repo, base, h.sha); err != nil {
			if errors.Is(err, syscall.EPIPE) {
				return err
			}
			return sys.Errorf("git diff %s: %v", sys.SanitizeLine(h.branch), err)
		}
		merge := "Merge:   " + mergeCommand(repo, h.sha, drivers) + "    # this commit, as reviewed\n"
		_, err := io.WriteString(w, "\n"+land+merge)
		return err
	}, nil
}

// writeReview writes h's report, commit list and diff from where it left HEAD, sanitized, to w. h's status decides
// the land line and is not shown. The diff is streamed from git through the sanitizer, never held whole.
func writeReview(w io.Writer, repo string, h head, cur string, a Acceptance, sc scope) error {
	land := reviewLandLine(sc, repo, h)
	h.status = nil
	write, err := prepareReview(repo, h, cur, a, land)
	if err != nil {
		return err
	}
	return write(w)
}

// ReviewPath is a file or directory of a repo, from its root, that narrows a branch's review to the diff of that path.
// The zero value narrows nothing.
type ReviewPath struct{ p string }

// maxReviewPath is the longest ReviewPath in bytes.
const maxReviewPath = 4096

// ParseReviewPath is s as a ReviewPath, refused when it cannot name something inside the repo. git reads it
// literally, so a glob or pathspec magic in it means itself.
func ParseReviewPath(s string) (ReviewPath, error) {
	var why string
	switch {
	case s == "":
		why = "is empty"
	case len(s) > maxReviewPath:
		why = fmt.Sprintf("is longer than %d bytes", maxReviewPath)
	case strings.ContainsFunc(s, unicode.IsControl):
		why = "has a control character"
	case strings.HasPrefix(s, "/"):
		why = "is absolute: name it from the repo's root"
	case slices.Contains(strings.Split(s, "/"), ".."):
		why = `has a ".." element`
	default:
		return ReviewPath{p: s}, nil
	}
	return ReviewPath{}, sys.RefuseNoTry("path " + why)
}

func (p ReviewPath) String() string { return p.p }

// WriteTaskBranch writes imported branch b of the task workspace slug of the repo at repo to w: its report, commit
// list and diff from where it left HEAD, sanitized. It is emu review --task --branch without the state line and the
// verify result, which the caller has from TaskReport; the status they make up still decides the land line. With path
// it writes only the diff of that path, and refuses a path the diff does not touch. It never records the tip as
// reviewed: only a person reading the branch at a terminal does.
func WriteTaskBranch(w io.Writer, repo string, slug repopkg.Slug, task repopkg.TaskName, b repopkg.BranchName,
	path ReviewPath, a Acceptance, v Verification) error {
	ns := "refs/agent/" + slug.String()
	heads, err := importedHeads(repo, ns)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(heads, func(h head) bool { return h.branch == b.String() })
	if i < 0 {
		return sys.Errorf("no imported branch %s under %s/*", sys.SanitizeLine(b.String()), ns)
	}
	if path != (ReviewPath{}) {
		return writePathDiff(w, repo, heads[i], path)
	}
	a.analyses = loadAnalyses(v.Analyses) // the caller's TaskReport has just kept this branch's
	sc := taskScope(&task)
	sc.records(v)
	// The status of every head, as in Review: saving the landed cache drops the pairs a run did not ask about.
	h := withStatus(repo, withVerify(heads, v), loadReviewed(v.Reviewed), sc)[i]
	h.verify = nil
	return writeReview(w, repo, h, currentBranch(repo), a, sc)
}

// writePathDiff writes the diff of path alone, from where h left HEAD, to w, sanitized.
func writePathDiff(w io.Writer, repo string, h head, path ReviewPath) error {
	base, _, _, err := reviewRange(repo, h)
	if err != nil {
		return err
	}
	spec := ":(top,literal)" + path.p
	// --quiet exits 1 when the two differ.
	_, err = reviewOutput(repo, "diff", "--quiet", "--no-ext-diff", "--no-textconv", allSubmodules,
		base, h.sha, "--", spec)
	var exit *exec.ExitError
	switch {
	case err == nil:
		return sys.RefuseNoTry(fmt.Sprintf("the diff of branch %s does not touch %s",
			sys.SanitizeLine(h.branch), sys.SanitizeLine(path.p)))
	case !errors.As(err, &exit) || exit.ExitCode() != 1:
		return sys.Errorf("git diff %s: %v", sys.SanitizeLine(h.branch), err)
	}
	if err := streamDiff(w, sys.OutputFence(), repo, base, h.sha, spec); err != nil {
		return sys.Errorf("git diff %s: %v", sys.SanitizeLine(h.branch), err)
	}
	return nil
}

// diffIdle is how long git may go without producing a byte of the diff before it is killed. Time spent writing to the
// pager (a person reading) does not count.
func diffIdle() time.Duration { return repopkg.GitTimeout }

// idleReader restarts a timer around each Read of the child's output, so the child is only timed while it is the one
// being waited for.
type idleReader struct {
	r io.Reader
	t *time.Timer
	d time.Duration
}

func (i *idleReader) Read(p []byte) (int, error) {
	i.t.Reset(i.d)
	n, err := i.r.Read(p)
	i.t.Stop()
	return n, err
}

// streamDiff writes `git diff --stat --patch base sha -- paths` to w, sanitized, inside the fence f.
func streamDiff(w io.Writer, f sys.Fence, repo, base, sha string, paths ...string) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	args := append([]string{"diff", "--no-color", "--text", "--no-ext-diff", "--no-textconv",
		allSubmodules, "--stat", "--stat-count=100", "--patch", base, sha, "--"}, paths...)
	cmd := exec.CommandContext(ctx, "git", reviewArgv(repo, args...)...)
	cmd.WaitDelay = waitDelay
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var idle atomic.Bool
	timer := time.AfterFunc(time.Hour, func() { idle.Store(true); cancel() })
	timer.Stop()
	copyErr := sanitizeStream(w, f, &idleReader{r: out, t: timer, d: diffIdle()})
	if copyErr != nil {
		cancel() // a write error leaves git blocked on its pipe
	}
	waitErr := cmd.Wait()
	switch {
	case idle.Load():
		return sys.Errorf("git diff timed out: no output for %s", diffIdle())
	case copyErr != nil:
		return copyErr
	}
	return waitErr
}

// sanitizeStream copies r to w as sys.Sanitize would the whole text, wrapped by f, holding one chunk at a time.
func sanitizeStream(w io.Writer, f sys.Fence, r io.Reader) error {
	begin, end, _ := strings.Cut(f.Wrap("DIFF", "\x00"), "\x00")
	if _, err := io.WriteString(w, begin); err != nil {
		return err
	}
	var carry []byte
	buf := make([]byte, 64<<10)
	lastNL := true
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			data := append(carry[:0:0], carry...)
			data = append(data, buf[:n]...)
			data, carry = splitPartialRune(data, nil)
			if len(data) > 0 {
				lastNL = data[len(data)-1] == '\n'
				if _, err := io.WriteString(w, sys.Sanitize(string(data))); err != nil {
					return err
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if len(carry) > 0 {
		lastNL = false
		if _, err := io.WriteString(w, sys.Sanitize(string(carry))); err != nil {
			return err
		}
	}
	if end != "" && !lastNL {
		if _, err := io.WriteString(w, "\n"); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, end)
	return err
}

// revertedText lists the paths some commit changed that the final diff does not show, with the commits and the
// command that shows each one's history; "" when there are none. At most maxRevertedPaths paths and maxPathCommits
// commits of each are named: the rest are counted.
func revertedText(repo, revs string, ts []touched) string {
	if len(ts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n== changed in a commit, absent from the diff below\n")
	for i, t := range ts {
		if i == maxRevertedPaths {
			fmt.Fprintf(&b, "... and %d more paths; to list them all:\n%s\n", len(ts)-i,
				sys.TryLine(fmt.Sprintf("git -C %s log --raw --root --diff-merges=separate %s %s", sys.ShellQuote(repo), allSubmodules, revs)))
			break
		}
		shown, more := capCommits(t.commits)
		cs := make([]string, len(shown))
		for j, c := range shown {
			cs[j] = short(c)
		}
		list := strings.Join(cs, ", ")
		if more > 0 {
			list += fmt.Sprintf(", and %d more", more)
		}
		fmt.Fprintf(&b, "%s  (commit %s)\n    git -C %s log -p --root --diff-merges=separate %s --text --no-ext-diff --no-textconv %s -- %s\n",
			sys.SanitizeLine(t.path), list, sys.ShellQuote(repo), allSubmodules, revs, sys.ShellQuote(t.path))
	}
	return sys.Sanitize(b.String())
}

// maxRevertedPaths and maxPathCommits bound the reverted section and the JSON arrays of paths and commits.
const (
	maxRevertedPaths = 100
	maxPathCommits   = 10
)

// capCommits is the first maxPathCommits of cs (newest first) and how many were left out.
func capCommits(cs []string) (shown []string, more int) {
	if len(cs) <= maxPathCommits {
		return cs, 0
	}
	return cs[:maxPathCommits], len(cs) - maxPathCommits
}

// Page writes text through git's configured pager when stdout is a terminal, else straight to stdout.
func Page(repo, text string) error {
	return PageStream(repo, func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	})
}

// PageStream is Page for text produced as it is written: write receives the pager's stdin, or stdout when it is not
// a terminal. A pager the person quits before the end is not an error.
func PageStream(repo string, write func(io.Writer) error) error {
	if !sys.IsTTY(os.Stdout) {
		return write(os.Stdout)
	}
	pager := "less"
	if out, err := repopkg.Git(context.Background(), repo, "var", "GIT_PAGER"); err == nil && strings.TrimSpace(out) != "" {
		pager = strings.TrimSpace(out)
	}
	if pager == "cat" {
		return write(os.Stdout)
	}
	cmd := exec.Command("/bin/sh", "-c", pager)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = os.Environ()
	if os.Getenv("LESS") == "" {
		cmd.Env = append(cmd.Env, "LESS=FRX") // git's default: quit if one screen, no init/deinit
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	werr := write(in)
	_ = in.Close()
	if err := cmd.Wait(); err != nil {
		return err
	}
	if errors.Is(werr, syscall.EPIPE) {
		return nil
	}
	return werr
}

// ImportedBranches lists the branches under slug's namespace in repo, the ones `emu review --branch` can show.
func ImportedBranches(repo string, slug repopkg.Slug) ([]string, error) {
	heads, err := importedHeads(repo, "refs/agent/"+slug.String())
	if err != nil {
		return nil, err
	}
	names := make([]string, len(heads))
	for i, h := range heads {
		names[i] = h.branch
	}
	return names, nil
}

// reviewLandLine is the land line under a review, unless h's status withholds the land action (landed, pushed, a
// flagged verify result), the same rule allowed_actions follows. A head without a status has none to withhold.
func reviewLandLine(sc scope, repo string, h head) string {
	if h.status != nil && !slices.ContainsFunc(h.status.AllowedActions, func(a sys.Action) bool { return a.Action == "land" }) {
		return ""
	}
	return landLine(sc, repo, h.branch)
}
