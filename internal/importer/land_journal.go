package importer

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// The steps a landing's journal records.
const (
	landStarted = "started" // written before the index, the work tree or the branch changes
	landLanded  = "landed"  // the commit is in place; the record is still to be written
	landPushed  = "pushed"  // a push: the remote branch holds the commit; the record is still to be written
)

// LandJournal is an emu land in progress, written to $EMU_STATE/land/ before the landing changes anything and removed
// once it is recorded: what emu land --abort and a rerun need to finish it or put everything back.
type LandJournal struct {
	ID     string   `json:"id"` // names the landing: its record line carries it, so a rerun records it once
	Root   string   `json:"root"`
	Parent string   `json:"parent"`           // the repo's slug
	Slug   string   `json:"slug"`             // the workspace the branch was imported from
	Task   string   `json:"task,omitempty"`   // the task's name; "" for the repo's own workspace and a named one
	Branch string   `json:"branch"`           // the imported branch (the session's name)
	Ref    string   `json:"ref"`              // the checked-out branch landed into
	Head   string   `json:"head"`             // its commit before the landing: what an abort puts back
	Commit string   `json:"commit"`           // the commit landed
	Tree   string   `json:"tree"`             // the tree the landing leaves
	Mode   string   `json:"mode"`             // workspace.LandMerge, LandApply or LandPush
	Paths  []string `json:"paths"`            // every path the landing changes: what an abort restores; none for a push
	Method string   `json:"confirmed"`        // how the owner confirmed (workspace.Confirmed*)
	Series []string `json:"series,omitempty"` // a series: every commit its confirmation covered, in order
	// SkipWorktree is each of Paths the index marked skip-worktree before the landing, and whether the work tree held
	// its file: an abort marks it again, and writes it only if it was held.
	SkipWorktree map[string]bool `json:"skip_worktree,omitempty"`
	// OverEdits says that the work tree had uncommitted changes, and Edits are those to files in Paths.
	OverEdits bool       `json:"over_edits,omitempty"`
	Edits     []LandEdit `json:"edits,omitempty"`
	Step      string     `json:"step"`
	Result    string     `json:"result,omitempty"` // merge: the branch's commit once landed
	// Publish is where a push (mode LandPush) sends the commit, as its confirmation showed; Ref is then the
	// checked-out branch whose upstream is the base, Head the base's commit after the fetch, and Tree the commit's.
	Publish *ConfirmPublish `json:"publish,omitempty"`
	Started time.Time       `json:"started"`
}

// LandJournalPath is the journal of a landing into the work tree at root: one per work tree, so a linked worktree has
// its own.
func LandJournalPath(stateDir, root string) string {
	p, err := filepath.EvalSymlinks(root)
	if err != nil {
		p = root
	}
	sum := sha256.Sum256([]byte(p))
	return filepath.Join(stateDir, "land", hex.EncodeToString(sum[:8])+".json")
}

// landID is a fresh id for one landing.
func landID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Land is LandTo to standard output.
func Land(p LandPlan, ok Confirmed, journal string, check func(LandTarget) error, record func(LandJournal)) error {
	_, err := LandTo(os.Stdout, p, ok, journal, check, record)
	return err
}

// LandTo does p once the owner confirmed it, which ok says: each step in order, passing each finished landing to record
// before its journal goes, and writing what it did to w as text. ok must cover exactly p's commits, in order. Before
// each step check refuses what it must (a quarantine), and LandTo checks again that what lands is what the confirmation
// showed: the imported tip is still the step's commit, and the checked-out branch is where the steps before it left
// it, and clean. A step that fails partway is put back at once; one that is killed leaves the journal at journal for
// emu land --abort or a rerun. The first step refused or failed stops a series: the steps before it stay landed, the
// ones after it are not attempted. The LandDoc holds the landings that happened, and for a series that stopped, where.
func LandTo(w io.Writer, p LandPlan, ok Confirmed, journal string, check func(LandTarget) error, record func(LandJournal)) (LandDoc, error) {
	doc := newLandDoc(p.Steps[0].Target.Root, strings.TrimPrefix(p.Ref, "refs/heads/"))
	doc.CombinedVerify = combinedDoc(p)
	if err := checkCovered(p, ok); err != nil {
		return doc, err
	}
	l := lander{plan: p, method: ok.Method, journal: journal, check: check, record: record, out: w}
	if len(p.Steps) > 1 {
		l.series = p.commits()
	}
	head := p.Head
	for i, s := range p.Steps {
		j, err := l.step(s, head)
		if err != nil {
			if len(p.Steps) > 1 {
				_, _ = fmt.Fprint(w, seriesStopped(p, i))
				doc.Stopped = stoppedDoc(p, i)
			}
			return doc, err
		}
		doc.Landed = append(doc.Landed, landedDoc(j))
		head = j.Result
	}
	_, _ = fmt.Fprint(w, notPushed)
	return doc, nil
}

// lander lands the steps of one confirmed plan.
type lander struct {
	plan    LandPlan
	method  string   // how the owner confirmed
	series  []string // the commits of a series; nil for a single landing
	journal string
	check   func(LandTarget) error
	record  func(LandJournal)
	out     io.Writer
}

// interrupted is asked at each point where a killed emu land leaves its landing half done (LandPlan.interrupt).
func (l lander) interrupted(point string) error {
	if l.plan.interrupt == nil {
		return nil
	}
	return l.plan.interrupt(point)
}

// step lands s on head, the checked-out branch's commit the steps before it left, and returns its journal.
func (l lander) step(s LandStep, head string) (LandJournal, error) {
	t, repo := s.Target, s.Target.Root
	if err := l.check(t); err != nil {
		return LandJournal{}, err
	}
	edits, over, err := checkStep(l.plan, s, head, l.journal)
	if err != nil {
		return LandJournal{}, err
	}
	drivers, err := repopkg.DriversOff(repo)
	if err != nil {
		return LandJournal{}, err
	}
	id, err := landID()
	if err != nil {
		return LandJournal{}, sys.Errorf("cannot make the landing's id: %v", err)
	}
	skipped, err := skippedBefore(repo, s.Paths)
	if err != nil {
		return LandJournal{}, err
	}
	j := LandJournal{ID: id, Root: repo, Parent: t.Parent.String(), Slug: t.Slug.String(), Task: t.Task, Branch: t.Branch, Ref: l.plan.Ref,
		Head: head, Commit: s.Commit, Tree: s.Tree, Mode: t.mode(), Paths: s.Paths, Method: l.method, Series: l.series, Step: landStarted,
		SkipWorktree: skipped, OverEdits: over, Edits: edits, Started: time.Now().UTC().Truncate(time.Second)}
	if err := writeJSONFile(l.journal, j); err != nil {
		return j, sys.Errorf("cannot write the landing's journal: %v", err)
	}
	if err := l.interrupted(landStarted); err != nil {
		return j, err
	}
	if err := applyLanding(j, drivers); err != nil {
		return j, l.failed(j, t.RepoArg, err)
	}
	if err := l.interrupted("applied"); err != nil {
		return j, err
	}
	j.Step, j.Result = landLanded, resolve(repo, "HEAD")
	if err := writeJSONFile(l.journal, j); err != nil {
		return j, sys.Errorf("cannot write the landing's journal: %v", err)
	}
	if err := l.interrupted(landLanded); err != nil {
		return j, err
	}
	l.record(j)
	if err := l.interrupted("recorded"); err != nil {
		return j, err
	}
	if err := removeJournal(l.journal); err != nil {
		return j, err
	}
	_, _ = fmt.Fprint(l.out, landedText(j))
	return j, nil
}

// failed puts back what the failed landing of j wrote and returns err. Where git refused and wrote nothing there is
// nothing to put back, and an undo would remove or overwrite files the landing never touched: only the journal goes.
func (l lander) failed(j LandJournal, repoArg string, err error) error {
	if j.OverEdits || !gitWroteNothing(j, err) {
		if rerr := rollBack(j); rerr != nil {
			return errors.Join(err, sys.Errorf("the landing could not be put back (%v); this tries again\n%s", rerr, sys.TryLine("emu land --abort"+repoSuffix(repoArg))))
		}
	}
	return errors.Join(err, removeJournal(l.journal))
}

// gitWroteNothing reports whether err, from applyLanding of j, is git exiting with its own refusal (not a timeout or
// a signal, which can stop it mid-write) with the branch, the merge state and the landing's own paths, in the index and
// the work tree, as they were; the owner's other changes do not count. Only the landing that ran git may ask: after a
// kill the work tree can be half written with the index still old.
func gitWroteNothing(j LandJournal, err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() <= 0 || resolve(j.Root, "HEAD") != j.Head {
		return false
	}
	if p, err := gitPath(j.Root, "MERGE_HEAD"); err != nil || exists(p) {
		return false
	}
	changed, err := j.changedSinceHead()
	return err == nil && len(changed) == 0
}

// indexFlags is the paths repo's index marks assume-unchanged (git ls-files -v tags those in lower case) and
// skip-worktree (tagged S or s).
func indexFlags(repo string) (assume, skip map[string]bool, err error) {
	out, err := reviewOutput(repo, "ls-files", "-v", "-z")
	if err != nil {
		return nil, nil, sys.Errorf("git ls-files %s: %v", repo, err)
	}
	assume, skip = map[string]bool{}, map[string]bool{}
	for _, e := range strings.Split(string(out), "\x00") {
		tag, p, ok := strings.Cut(e, " ")
		if !ok || len(tag) != 1 {
			continue
		}
		if tag[0] >= 'a' && tag[0] <= 'z' {
			assume[p] = true
		}
		if tag == "S" || tag == "s" {
			skip[p] = true
		}
	}
	return assume, skip, nil
}

// skippedBefore is LandJournal.SkipWorktree for a landing of paths about to start in repo.
func skippedBefore(repo string, paths []string) (map[string]bool, error) {
	_, skip, err := indexFlags(repo)
	if err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, p := range paths {
		if skip[p] {
			m[p] = exists(filepath.Join(repo, p))
		}
	}
	return m, nil
}

// checkCovered refuses p unless ok covered exactly p's commits, in order, as a local landing, by a known method.
func checkCovered(p LandPlan, ok Confirmed) error {
	if want := p.commits(); !slices.Equal(ok.Commits, want) || ok.Target != TargetLocal {
		return sys.RefuseNoTry(fmt.Sprintf("the confirmation covered %s (target %q), not a landing of %s; nothing landed", shortList(ok.Commits),
			sys.SanitizeLine(ok.Target), shortList(want)))
	}
	if ok.Method != workspace.ConfirmedTouchID && ok.Method != workspace.ConfirmedPassword {
		return sys.Errorf("the confirmation reported an unknown method %q; nothing landed", sys.SanitizeLine(ok.Method))
	}
	return nil
}

// shortList is commits as a message names them.
func shortList(commits []string) string {
	if len(commits) == 0 {
		return "no commit"
	}
	s := make([]string, len(commits))
	for i, c := range commits {
		s[i] = short12(c)
	}
	return "commit " + sys.SanitizeLine(strings.Join(s, ", "))
}

// checkStep refuses s, a step of p, unless, now, the imported tip is still s's commit, p's branch is at head and clean
// (checkHostTree), no earlier landing is unfinished, and the work tree can take s (checkWorkTree). With p.overEdits it
// returns what ownerEdits found.
func checkStep(p LandPlan, s LandStep, head, journal string) (edits []LandEdit, dirty bool, err error) {
	ref := p.Ref
	t, repo := s.Target, s.Target.Root
	if tip := resolve(repo, t.ref()); tip != s.Commit {
		return nil, false, sys.Refuse(fmt.Sprintf("%s moved to %s after the confirmation, which showed %s; nothing landed",
			sys.SanitizeLine(t.Branch), short12(tip), short12(s.Commit)), t.reviewTry())
	}
	curRef, cur, err := checkHostTree(repo, head != p.Head, p.overEdits)
	if err != nil {
		return nil, false, err
	}
	if curRef != ref || cur != head {
		return nil, false, sys.Refuse(fmt.Sprintf("the checked-out branch of %s changed after the confirmation; nothing landed\n  confirmed %s at %s, now %s at %s",
			repo, strings.TrimPrefix(ref, "refs/heads/"), short12(head), strings.TrimPrefix(curRef, "refs/heads/"), short12(cur)),
			"emu land "+t.landArgs()+repoSuffix(t.RepoArg))
	}
	if exists(journal) {
		return nil, false, sys.Refuse("an interrupted landing into "+repo+" is not finished", "emu land --abort"+repoSuffix(t.RepoArg))
	}
	if p.overEdits {
		if edits, dirty, err = ownerEdits(t, head, s.Tree); err != nil {
			return nil, false, err
		}
	}
	return edits, dirty, checkWorkTree(repo, head, s.Tree, s.Paths, edits)
}

// notPushed is what stays the owner's once emu land is done.
const notPushed = "Nothing was pushed: git push stays yours.\n"

// landedText says what the landing left.
func landedText(j LandJournal) string {
	into := strings.TrimPrefix(j.Ref, "refs/heads/")
	if j.Mode == workspace.LandApply {
		return fmt.Sprintf("Applied %s to %s in %s as staged changes.\n  HEAD is still %s; commit (and sign) them with git commit\n",
			short12(j.Commit), into, j.Root, short12(j.Head))
	}
	text := fmt.Sprintf("Landed %s in %s of %s by merge, hooks off; %s is now %s.\n", short12(j.Commit), into, j.Root, into, short12(j.Result))
	if j.OverEdits {
		text += "  your uncommitted changes are still in the work tree\n"
	}
	return text
}

// seriesStopped says where a series stopped at step i: what landed before it, what was not attempted, and the emu
// land that lands the rest behind a new confirmation.
func seriesStopped(p LandPlan, i int) string {
	s := p.Steps[i]
	b := fmt.Sprintf("The series stopped at %s (%s), commit %d of %d: ", sys.SanitizeLine(s.Target.Branch), short12(s.Commit), i+1, len(p.Steps))
	if i == 0 {
		b += "nothing landed.\n"
	} else {
		b += fmt.Sprintf("the %d before it landed and stay.\n", i)
	}
	if rest := p.Steps[i+1:]; len(rest) > 0 {
		var names []string
		for _, r := range rest {
			names = append(names, sys.SanitizeLine(r.Target.Branch)+" ("+short12(r.Commit)+")")
		}
		b += "Not attempted: " + strings.Join(names, ", ") + ".\n"
	}
	args := make([]string, 0, len(p.Steps)-i)
	for _, r := range p.Steps[i:] {
		args = append(args, r.Target.landArgs())
	}
	// With nothing landed, the new branch is removed again, and the retry has to make it.
	newBranch := ""
	if p.NewBranch && i == 0 {
		newBranch = "--new-branch "
	}
	b += "Once that is fixed, land the rest (with a new confirmation):\n" +
		sys.TryLine("emu land "+newBranch+strings.Join(args, " ")+repoSuffix(s.Target.RepoArg)) + "\n"
	if i > 0 {
		b += notPushed
	}
	return b
}

// seriesNote says where an interrupted landing stood in its series, "" when it was a single landing: the commits
// before it stay landed, and the ones after it, with it unless landed, need a new emu land.
func seriesNote(j LandJournal, landed bool) string {
	k := slices.Index(j.Series, j.Commit)
	if len(j.Series) < 2 || k < 0 {
		return ""
	}
	b := fmt.Sprintf("It was commit %d of %d in a series one confirmation covered", k+1, len(j.Series))
	if k > 0 {
		b += fmt.Sprintf("; the %d before it landed and stay", k)
	}
	rest := j.Series[k:]
	if landed {
		rest = rest[1:]
	}
	if len(rest) > 0 {
		b += "; " + shortList(rest) + " did not land and need a new emu land"
	}
	return b + ".\n"
}

// applyLanding changes the work tree, the index and (merging) the branch to land j with drivers (repo.DriversOff) off,
// and checks that it left j.Tree, each landed file as its blob.
func applyLanding(j LandJournal, drivers []string) error {
	if j.Mode == workspace.LandApply {
		if err := gitRun(j.Root, drivers, "read-tree", "-m", "-u", j.Head, j.Tree); err != nil {
			return sys.Errorf("git read-tree %s: %w; nothing landed", short12(j.Tree), err)
		}
		if out, err := reviewOutput(j.Root, "write-tree"); err != nil || strings.TrimSpace(string(out)) != j.Tree {
			return sys.Errorf("the staged tree is not the one confirmed; nothing landed")
		}
		return checkLandedFiles(j, drivers)
	}
	if j.OverEdits {
		return landOverEdits(j, drivers)
	}
	if err := gitRun(j.Root, drivers, "merge", "--no-edit", "--no-verify", "--no-stat", "-q", j.Commit); err != nil {
		return sys.Errorf("git merge %s: %w; nothing landed", short12(j.Commit), err)
	}
	cur := resolve(j.Root, "HEAD")
	if !landedOn(j, cur) || treeOf(j.Root, cur) != j.Tree {
		return sys.Errorf("the merge left a tree other than the one confirmed; nothing landed")
	}
	return checkLandedFiles(j, drivers)
}

// gitRun runs a git command that writes repo, with hooks, fsmonitor and drivers (repo.DriversOff; nil for a command that
// writes no file) off and no editor.
func gitRun(repo string, drivers []string, args ...string) error {
	cmd, ctx, cancel := repopkg.GitBounded(repo, append(configArgs(drivers), args...)...)
	defer cancel()
	cmd.Env = append(os.Environ(), "GIT_MERGE_AUTOEDIT=no", "GIT_EDITOR=true")
	return repopkg.Bounded(ctx, cmd.Run(), "git "+args[0])
}

// landedOn reports whether cur is what a merge of j leaves: j.Commit fast-forwarded, or a merge commit of j.Head and
// j.Commit.
func landedOn(j LandJournal, cur string) bool {
	if cur == j.Commit {
		return true
	}
	out, err := reviewOutput(j.Root, "rev-list", "--parents", "-n", "1", cur)
	f := strings.Fields(string(out))
	return err == nil && len(f) == 3 && f[1] == j.Head && f[2] == j.Commit
}

// OnlyLandings reports whether every commit of head that neither held nor a commit of landed reaches is a merge a
// landing of one of landed makes: two parents, the second that commit, and the tree a clean merge of the two leaves.
// landed is the commits emu's record says were landed. False when git cannot say.
func OnlyLandings(repo, held, head string, landed []string) bool {
	revs := head + "\n^" + held + "\n"
	commits := map[string]bool{}
	for _, c := range landed {
		if objectID.MatchString(c) {
			commits[c] = true
			revs += "^" + c + "\n"
		}
	}
	// A recorded commit the repo no longer holds reaches nothing.
	out, err := gitOutput(repo, strings.NewReader(revs), []string{"rev-list", "--parents", "--ignore-missing", "--stdin"}, "rev-list")
	if err != nil {
		return false
	}
	var drivers []string
	for i, line := range strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' }) {
		f := strings.Fields(line)
		if len(f) != 3 || !commits[f[2]] {
			return false
		}
		if i == 0 {
			if drivers, err = repopkg.DriversOff(repo); err != nil {
				return false
			}
		}
		m, err := mergeTree(repo, drivers, "", f[1], f[2])
		if err != nil || m.conflicted || m.tree != treeOf(repo, f[0]) {
			return false
		}
	}
	return true
}

// landComplete reports whether j's landing is wholly in place: the branch at the merge, or (apply) HEAD where it was
// with the index holding j.Tree, and the work tree matching the index. Only j's paths are compared in the index and
// the work tree, so the owner's other changes do not count. Submodule checkouts, which no landing writes, are not
// compared. A landing over uncommitted changes is in place once its journal says so: before that, some of them can
// still be set aside.
func landComplete(j LandJournal) bool {
	ref, err := reviewOutput(j.Root, "symbolic-ref", "-q", "HEAD")
	if err != nil || strings.TrimSpace(string(ref)) != j.Ref {
		return false
	}
	if j.OverEdits {
		return j.Step == landLanded && resolve(j.Root, "HEAD") == j.Result
	}
	return landInPlace(j)
}

// landInPlace is landComplete for a landing into a clean tree, with the branch checked out.
func landInPlace(j LandJournal) bool {
	cur, own := resolve(j.Root, "HEAD"), j.pathSet()
	if dirty, err := changedAmong(j.Root, own, ignoreSubmodules); err != nil || len(dirty) > 0 {
		return false
	}
	// against is the tree the index must hold on the landing's paths.
	against := j.Tree
	if j.Mode == workspace.LandApply {
		// With an operation of the owner's in progress, the staged tree is that operation's.
		if cur != j.Head || checkOwnOperation(j) != nil {
			return false
		}
	} else {
		if p, err := gitPath(j.Root, "MERGE_HEAD"); err != nil || exists(p) {
			return false
		}
		if cur == j.Head || !landedOn(j, cur) || treeOf(j.Root, cur) != j.Tree {
			return false
		}
		against = "HEAD"
	}
	off, err := changedAmong(j.Root, own, "--cached", allSubmodules, against)
	return err == nil && len(off) == 0 && landedBytesHeld(j)
}

// target is the imported branch j lands, as its commands name it.
func (j LandJournal) target() LandTarget {
	return LandTarget{Root: j.Root, Parent: repopkg.Slug{S: j.Parent}, Slug: repopkg.Slug{S: j.Slug}, Task: j.Task, Branch: j.Branch}
}

// pathSet is j.Paths as a set.
func (j LandJournal) pathSet() map[string]bool {
	m := make(map[string]bool, len(j.Paths))
	for _, p := range j.Paths {
		m[p] = true
	}
	return m
}

// changedSinceHead is those of j's paths that the work tree holds other than the index, or the index other than HEAD.
// Submodule checkouts are left out: a commit of the series before j's may have moved one.
func (j LandJournal) changedSinceHead() ([]string, error) {
	own := j.pathSet()
	unstaged, err := changedAmong(j.Root, own, ignoreSubmodules)
	if err != nil {
		return nil, err
	}
	staged, err := changedAmong(j.Root, own, "--cached", ignoreSubmodules)
	return append(unstaged, staged...), err
}

// changedAmong is those of paths that git diff with args names in repo. The paths are matched here, as a landing can
// have more than a command line holds and a pathspec also matches what is below it.
func changedAmong(repo string, paths map[string]bool, args ...string) ([]string, error) {
	out, err := reviewOutput(repo, append([]string{"diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-textconv"}, args...)...)
	if err != nil {
		return nil, sys.Errorf("git diff %s: %v", repo, err)
	}
	var changed []string
	for _, p := range strings.Split(string(out), "\x00") {
		if paths[p] {
			changed = append(changed, p)
		}
	}
	return changed, nil
}

// landedBytesHeld reports whether the work tree holds each landed file as its blob (checkLandedFiles), the check a
// landing makes before it is recorded and a rerun after a kill between the merge and that check must make too: a
// landing that fails it is not complete, and ResumeLand puts it back.
func landedBytesHeld(j LandJournal) bool {
	drivers, err := repopkg.DriversOff(j.Root)
	return err == nil && checkLandedFiles(j, drivers) == nil
}

// objectID is a git object id: SHA-1 or SHA-256, in lower case.
var objectID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// unusableJournal is a journal file that holds no landing emu can act on; why says what is wrong with it.
type unusableJournal struct{ why string }

func (e unusableJournal) Error() string { return e.why }

// validate refuses a journal with a field no landing writes. The fields reach git as arguments (a ref or an id that
// starts with "-" would be an option) and the file system as paths (one with ".." leaves the work tree), and the file
// is read back from disk: emu writes it as the owner, so any other process running as the owner can write it too.
func (j LandJournal) validate() error {
	branch, ok := strings.CutPrefix(j.Ref, "refs/heads/")
	if _, err := repopkg.ParseBranchName(branch); !ok || err != nil {
		return fmt.Errorf("its ref %q is not a branch", j.Ref)
	}
	for _, f := range []struct{ name, id string }{{"head", j.Head}, {"commit", j.Commit}, {"tree", j.Tree}, {"result", j.Result}} {
		if !objectID.MatchString(f.id) && (f.id != "" || f.name != "result") {
			return fmt.Errorf("its %s %q is not an object id", f.name, f.id)
		}
	}
	for _, p := range j.Paths {
		if p == "." || !fs.ValidPath(p) {
			return fmt.Errorf("its path %q is not inside the work tree", p)
		}
	}
	for _, e := range j.Edits {
		if err := e.validate(); err != nil {
			return err
		}
	}
	return j.validatePublish()
}

// validatePublish is validate's check of the publish block: a push has one, and lists no paths.
func (j LandJournal) validatePublish() error {
	switch {
	case j.Mode != workspace.LandPush && j.Publish != nil:
		return fmt.Errorf("a %s landing has a publish block", j.Mode)
	case j.Mode != workspace.LandPush:
		return nil
	case j.Publish == nil:
		return errors.New("a push has no publish block")
	case len(j.Paths) > 0:
		return errors.New("a push lists paths")
	}
	return j.Publish.check(j.Task, j.Commit)
}

// readJournal is the journal at path, nil when there is none. A file that holds no landing emu can act on (empty, not
// JSON, or failing validate) is an unusableJournal.
func readJournal(path string) (*LandJournal, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, unusableJournal{"the file is empty"}
	}
	var j LandJournal
	if err := json.Unmarshal(b, &j); err != nil {
		return nil, unusableJournal{"it is not a journal: " + err.Error()}
	}
	if err := j.validate(); err != nil {
		return nil, unusableJournal{err.Error()}
	}
	return &j, nil
}

func removeJournal(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return sys.Errorf("cannot remove the landing's journal %s: %v", path, err)
	}
	return nil
}

// ResumeLand deals with the landing an earlier emu land into the work tree at repo left in the journal at path, if
// any, and reports whether that was all there was to do. With abort it puts the landing back (and refuses when there
// is none). Otherwise a landing that is wholly in place, or in place with the branch moved on past it, is passed to
// record, and one that is not is put back so a new one can start. Where the branch is neither where the landing
// began nor where it ended, or the owner has a merge, cherry-pick or revert of their own in progress, nothing can be
// put back: a rerun refuses, and abort drops the journal and changes nothing else. A journal file that holds no
// landing is removed either way.
func ResumeLand(path, repo string, abort bool, record func(LandJournal)) (bool, error) {
	done, _, err := ResumeLandTo(os.Stdout, path, repo, abort, record)
	return done, err
}

// RecoveryDoc is what emu land did about an interrupted landing: Outcome is recorded (it had completed; now recorded),
// undone (put back), dropped (its journal dropped, nothing undone) or journal_removed (a journal that held no landing).
// Message is the text emu land prints, on one line.
type RecoveryDoc struct {
	Outcome   string `json:"outcome"`
	Commit    string `json:"commit,omitempty"`
	Branch    string `json:"branch"` // the imported branch of the landing, sanitized; "" for a journal that held no landing
	Message   string `json:"message"`
	Untrusted bool   `json:"untrusted"` // Branch and Message may carry the session's text
}

// ResumeLandTo is ResumeLand writing what it did to w, and returning it as a RecoveryDoc (nil when there was no
// journal).
func ResumeLandTo(w io.Writer, path, repo string, abort bool, record func(LandJournal)) (done bool, rec *RecoveryDoc, err error) {
	say := func(outcome string, j *LandJournal, msg string) {
		_, _ = fmt.Fprint(w, msg)
		rec = &RecoveryDoc{Outcome: outcome, Message: sys.SanitizeLine(strings.TrimSpace(msg)), Untrusted: true}
		if j != nil {
			rec.Commit, rec.Branch = j.Commit, sys.SanitizeLine(j.Branch)
		}
	}
	j, done, err := pendingLanding(path, repo, abort, say)
	switch {
	case j == nil:
	case j.Mode == workspace.LandPush:
		done, err = resumePush(path, repo, *j, abort, record, say)
	default:
		done, err = resumeLanding(path, repo, j, abort, record, say)
	}
	return done, rec, err
}

// resumeLanding is ResumeLandTo for j, a local landing: it records j when it is in place, and otherwise puts it back
// or, with the branch elsewhere, refuses or (abort) drops the journal.
func resumeLanding(path, repo string, j *LandJournal, abort bool, record func(LandJournal), say func(string, *LandJournal, string)) (bool, error) {
	branch := strings.TrimPrefix(j.Ref, "refs/heads/")
	tip, built := builtOn(*j)
	if !abort && (built || landComplete(*j)) {
		if !built {
			fillResult(j)
		}
		record(*j)
		if err := removeJournal(path); err != nil {
			return true, err
		}
		if built {
			say("recorded", j, fmt.Sprintf("The interrupted landing of %s into %s had completed; it is now recorded.\n  %s has moved on to %s since\n%s%s",
				short12(j.Commit), branch, branch, short12(tip), seriesNote(*j, true), notPushed))
		} else {
			say("recorded", j, "An interrupted landing had completed; it is now recorded.\n"+landedText(*j)+seriesNote(*j, true)+notPushed)
		}
		return true, nil
	}
	if err := rollBack(*j); err != nil {
		var moved branchMoved
		if !errors.As(err, &moved) {
			return true, err
		}
		switch {
		case built:
			return true, sys.Refuse(fmt.Sprintf("%s moved on to %s since the landing of %s; nothing undone\n"+
				"  that landing is in place; emu land records it", branch, short12(tip), short12(j.Commit)),
				"emu land "+j.target().landArgs()+repoSuffix(repo))
		case !abort:
			return true, sys.Refuse(moved.what+"; nothing undone\n  --abort drops the landing's journal and leaves the work tree as it is",
				"emu land --abort"+repoSuffix(repo))
		}
		if err := removeJournal(path); err != nil {
			return true, err
		}
		say("dropped", j, fmt.Sprintf("Dropped the journal of the interrupted landing of %s into %s; nothing was undone.\n"+
			"  %s\n  files the landing wrote may still be in the work tree\n%s%s\n%s", short12(j.Commit), branch,
			moved.what, editsText(*j), sys.TryLine("git -C "+sys.ShellQuote(repo)+" status"), seriesNote(*j, false)))
		return true, nil
	}
	if err := removeJournal(path); err != nil {
		return true, err
	}
	say("undone", j, fmt.Sprintf("Undid the interrupted landing of %s: %s is back at %s, and so are the paths it changed.\n%s", short12(j.Commit),
		branch, short12(j.Head), seriesNote(*j, false)))
	return abort, nil
}

// fillResult sets the merge result of a landing that is complete, from a journal killed before it reached landed
// and so has none: the merge is where HEAD is.
func fillResult(j *LandJournal) {
	if j.Mode == workspace.LandMerge && j.Result == "" {
		j.Result = resolve(j.Root, "HEAD")
	}
}

// pendingLanding is the landing the journal at path holds for ResumeLandTo to resume. When there is none it is nil,
// with ResumeLandTo's done and error: a journal that holds no landing is removed and reported through say, and abort
// refuses when there is no journal.
func pendingLanding(path, repo string, abort bool, say func(outcome string, j *LandJournal, msg string)) (*LandJournal, bool, error) {
	j, err := readJournal(path)
	var unusable unusableJournal
	switch {
	case errors.As(err, &unusable):
		if err := removeJournal(path); err != nil {
			return nil, true, err
		}
		say("journal_removed", nil, fmt.Sprintf("Removed the landing journal %s: %s\n"+
			"  nothing in it can be undone or recorded\n  if an emu land into %s was killed, see what it left:\n%s\n",
			path, unusable.why, repo, sys.TryLine("git -C "+sys.ShellQuote(repo)+" status")))
		return nil, abort, nil
	case err != nil:
		return nil, true, sys.Errorf("cannot read the landing's journal: %v", err)
	case j == nil && abort:
		return nil, true, sys.RefuseNoTry("no interrupted landing to undo in " + repo)
	}
	return j, false, nil
}

// builtOn reports whether j's landing is in place and the branch has moved on past it, and the branch's commit. A
// merge is in place when j.Commit is in the branch (the merge's own result is not moved on past: landComplete judges
// it). An apply never puts j.Commit in the branch; it is in place once the journal reached landed, which is written
// after the staged tree was checked, and the owner's commit on j.Head moves the branch on. A landing over uncommitted
// changes needs its journal at landed too, as some of them can still be set aside before that.
func builtOn(j LandJournal) (tip string, ok bool) {
	tip = resolve(j.Root, j.Ref)
	switch {
	case tip == "" || tip == j.Head:
		return tip, false
	case j.OverEdits && j.Step != landLanded:
		return tip, false
	case j.Mode == workspace.LandApply:
		return tip, j.Step == landLanded && isAncestor(j.Root, j.Head, tip)
	}
	return tip, isAncestor(j.Root, j.Commit, tip) && !landedOn(j, tip)
}

// branchMoved is rollBack's refusal when the branch is neither where the landing began nor, merging, where it ended,
// or an operation other than the landing's is in progress; what says which.
type branchMoved struct{ what string }

func (e branchMoved) Error() string { return e.what + "; nothing undone" }

// rollBack puts back what j's landing changed, however far it got: the branch moves back to j.Head when it is at the
// landing's merge, a merge in progress is forgotten, and every path the landing changes is reset to j.Head in the
// index and written from it, or removed when j.Head lacks it, and then has the owner's uncommitted change again
// (LandJournal.Edits). No other path is touched, in the index or the work tree.
// It refuses with a branchMoved when the branch has moved on from the landing, so a commit made since is never thrown
// away, and when a merge, cherry-pick or revert that is not the landing's is in progress, so its state and staged
// work stay. It refuses, changing nothing, while another file is in the way of one it has to write (checkInTheWay).
func rollBack(j LandJournal) error {
	repo := j.Root
	drivers, err := repopkg.DriversOff(repo)
	if err != nil {
		return err
	}
	cur, err := landingHead(j)
	if err != nil {
		return err
	}
	head, err := treeEntries(repo, j.Head)
	if err != nil {
		return err
	}
	own := j.pathSet()
	if err := checkInTheWay(j, own, head); err != nil {
		return err
	}
	if p, err := gitPath(repo, "MERGE_HEAD"); err == nil && exists(p) {
		if err := gitRun(repo, nil, "merge", "--quit"); err != nil {
			return sys.Errorf("git merge --quit: %v", err)
		}
	}
	if cur != j.Head {
		if err := gitRun(repo, nil, "update-ref", "-m", "emu land --abort", j.Ref, j.Head, cur); err != nil {
			return sys.Errorf("cannot move %s back to %s: %v", j.Ref, short12(j.Head), err)
		}
	}
	if err := resetPaths(j, own, head); err != nil {
		return err
	}
	if err := restorePaths(j, head, drivers); err != nil {
		return err
	}
	changed, err := j.changedSinceHead()
	if err != nil {
		return err
	}
	if len(changed) > 0 {
		return sys.Errorf("%s still differs from %s after the undo\n%s", repo, short12(j.Head), sys.TryLine("git -C "+sys.ShellQuote(repo)+" status"))
	}
	return putBack(j)
}

// treeEntries is each file of commit's tree in repo, as "mode id".
func treeEntries(repo, commit string) (map[string]string, error) {
	out, err := reviewOutput(repo, "ls-tree", "-r", "-z", "--full-tree", commit)
	if err != nil {
		return nil, sys.Errorf("git ls-tree %s: %v", short12(commit), err)
	}
	m := map[string]string{}
	for _, e := range strings.Split(string(out), "\x00") {
		meta, p, ok := strings.Cut(e, "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 {
			m[p] = f[0] + " " + f[2]
		}
	}
	return m, nil
}

// checkInTheWay refuses the undo of j while writing a landed path of head back would remove a file or a staged entry
// outside the landing: one standing where the path needs a directory, or one below a directory standing at the path.
func checkInTheWay(j LandJournal, own map[string]bool, head map[string]string) error {
	dirs := map[string]bool{} // the directories the landed paths of head need
	for p := range own {
		entry, ok := head[p]
		if !ok {
			continue
		}
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
		if strings.HasPrefix(entry, "160000 ") {
			continue
		}
		q, err := fileBelow(j.Root, p, own)
		if err != nil {
			return err
		}
		if q != "" {
			return inTheWay(j.Root, q)
		}
	}
	for d := range dirs {
		if st, err := os.Lstat(filepath.Join(j.Root, d)); err == nil && !st.IsDir() && !own[d] {
			return inTheWay(j.Root, d)
		}
	}
	return checkIndexInTheWay(j.Root, own, head, dirs)
}

// checkIndexInTheWay is checkInTheWay for the index of repo: an entry outside own at one of dirs, or below a path of
// own that head has as a file.
func checkIndexInTheWay(repo string, own map[string]bool, head map[string]string, dirs map[string]bool) error {
	out, err := reviewOutput(repo, "ls-files", "-z")
	if err != nil {
		return sys.Errorf("git ls-files %s: %v", repo, err)
	}
	for _, q := range strings.Split(string(out), "\x00") {
		if q == "" || own[q] {
			continue
		}
		if dirs[q] {
			return inTheWay(repo, q)
		}
		for d := path.Dir(q); d != "."; d = path.Dir(d) {
			if _, ok := head[d]; ok && own[d] {
				return inTheWay(repo, q)
			}
		}
	}
	return nil
}

// fileBelow is a file outside own in the directory standing at rel in the work tree at root, "" when there is none or
// rel is no directory.
func fileBelow(root, rel string, own map[string]bool) (found string, err error) {
	full := filepath.Join(root, rel)
	if st, err := os.Lstat(full); err != nil || !st.IsDir() {
		return "", nil
	}
	err = filepath.WalkDir(full, func(f string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		q, err := filepath.Rel(root, f)
		if q = filepath.ToSlash(q); err != nil || own[q] {
			return err
		}
		found = q
		return fs.SkipAll
	})
	return found, err
}

// inTheWay is the refusal of an undo in repo while p is in the way.
func inTheWay(repo, p string) error {
	return sys.Refuse(fmt.Sprintf("%s in %s is in the way of a file the undo writes back; nothing undone\n"+
		"  move it away, then run emu land again", sys.SanitizeLine(p), repo), "git -C "+sys.ShellQuote(repo)+" status")
}

// resetPaths sets the index of each of j's paths that differs from head, j.Head's entries, to its entry there, and
// drops those head lacks. No other entry is written.
func resetPaths(j LandJournal, own map[string]bool, head map[string]string) error {
	changed, err := changedAmong(j.Root, own, "--cached", allSubmodules, j.Head)
	if err != nil {
		return err
	}
	lines := make([]string, len(changed))
	for i, p := range changed {
		entry, ok := head[p]
		if !ok {
			entry = "0 " + strings.Repeat("0", len(j.Head))
		}
		lines[i] = entry + "\t" + p
	}
	if err := gitFeed(j.Root, nil, lines, "update-index", "-z", "--index-info"); err != nil {
		return sys.Errorf("cannot reset the index to %s: %v", short12(j.Head), err)
	}
	return nil
}

// landingHead is the commit j's branch is at, refusing with a branchMoved unless HEAD is on that branch, no
// operation other than the landing's own merge is in progress (checkOwnOperation), and the branch is at j.Head or,
// merging, at the landing.
func landingHead(j LandJournal) (string, error) {
	repo := j.Root
	ref, err := reviewOutput(repo, "symbolic-ref", "-q", "HEAD")
	if err != nil || strings.TrimSpace(string(ref)) != j.Ref {
		return "", branchMoved{fmt.Sprintf("HEAD of %s is no longer on %s, where the landing was", repo, strings.TrimPrefix(j.Ref, "refs/heads/"))}
	}
	if err := checkOwnOperation(j); err != nil {
		return "", err
	}
	cur := resolve(repo, "HEAD")
	if cur != j.Head && (j.Mode != workspace.LandMerge || !landedOn(j, cur)) {
		return "", branchMoved{fmt.Sprintf("%s moved to %s, which is not the landing of %s", strings.TrimPrefix(j.Ref, "refs/heads/"),
			short12(cur), short12(j.Commit))}
	}
	return cur, nil
}

// checkOwnOperation refuses with a branchMoved while a merge, cherry-pick or revert is in progress in j.Root that is
// not j's own: only a merging landing's MERGE_HEAD, holding j.Commit and nothing else, is the landing's.
func checkOwnOperation(j LandJournal) error {
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD"} {
		p, err := gitPath(j.Root, name)
		if err != nil {
			return sys.Errorf("git rev-parse --git-path %s: %v", name, err)
		}
		b, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if name != "MERGE_HEAD" || j.Mode != workspace.LandMerge || strings.TrimSpace(string(b)) != j.Commit {
			return branchMoved{fmt.Sprintf("%s has a merge, cherry-pick or revert of its own in progress (%s)", j.Root, name)}
		}
	}
	return nil
}

// restorePaths writes each of j's paths that j.Head has (head, its entries) from the index, already reset, with
// drivers (repo.DriversOff) off, and removes the others from the work tree, with the directories only they needed. A path
// the sparse checkout leaves out stays out of the work tree and is marked skip-worktree again (splitSkipped).
func restorePaths(j LandJournal, head map[string]string, drivers []string) error {
	repo := j.Root
	dirs := map[string]bool{}
	for p := range head {
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	var restore []string
	for _, p := range j.Paths {
		if _, ok := head[p]; ok {
			restore = append(restore, p)
		} else if err := removeLanded(repo, p, dirs); err != nil {
			return err
		}
	}
	_, skip, err := indexFlags(repo)
	if err != nil {
		return err
	}
	write, unmark, mark := splitSkipped(j, restore, skip)
	// checkout-index refuses a marked path, so those to write lose the mark until they are written.
	if err := gitFeed(repo, nil, unmark, "update-index", "--no-skip-worktree", "-z", "--stdin"); err != nil {
		return sys.Errorf("cannot unmark the skip-worktree paths: %v", err)
	}
	if err := gitFeed(repo, drivers, write, "checkout-index", "-f", "-u", "-z", "--stdin"); err != nil {
		return sys.Errorf("cannot write the landed paths back from %s: %v", short12(j.Head), err)
	}
	if err := gitFeed(repo, nil, mark, "update-index", "--skip-worktree", "-z", "--stdin"); err != nil {
		return sys.Errorf("cannot mark the skip-worktree paths again: %v", err)
	}
	return nil
}

// splitSkipped sorts restore, the landed paths j.Head has, by skip-worktree, before the landing (j.SkipWorktree) or
// in the index now (skip): write is those to write back, unmark those of them marked now, and mark those to be marked
// once written. A marked path the work tree did not hold is not written; for a mark the journal does not know, that
// is read from the work tree now.
func splitSkipped(j LandJournal, restore []string, skip map[string]bool) (write, unmark, mark []string) {
	for _, p := range restore {
		held, before := j.SkipWorktree[p]
		if before || skip[p] {
			mark = append(mark, p)
		}
		if (before && !held) || (!before && skip[p] && !exists(filepath.Join(j.Root, p))) {
			continue
		}
		write = append(write, p)
		if skip[p] {
			unmark = append(unmark, p)
		}
	}
	return write, unmark, mark
}

// gitFeed runs a git command that writes repo, with drivers off and paths (or index-info lines) NUL-terminated on its
// stdin; with none it runs nothing.
func gitFeed(repo string, drivers, paths []string, args ...string) error {
	if len(paths) == 0 {
		return nil
	}
	cmd, ctx, cancel := repopkg.GitBounded(repo, append(configArgs(drivers), args...)...)
	defer cancel()
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\x00") + "\x00")
	return repopkg.Bounded(ctx, cmd.Run(), "git "+args[0])
}

// removeLanded removes rel, a file the landing added, from the work tree at root, then each directory above it that
// headDirs lacks once it is empty. A path below anything but a real directory is left alone: it is not the landing's,
// and following a link there could remove a file outside the repo.
func removeLanded(root, rel string, headDirs map[string]bool) error {
	dir := root
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, part)
		if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
			return nil
		}
	}
	full := filepath.Join(root, rel)
	st, err := os.Lstat(full)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case st.IsDir():
		return nil
	}
	if err := os.Remove(full); err != nil {
		return sys.Errorf("cannot remove %s, which the landing added: %v", sys.SanitizeLine(rel), err)
	}
	for d := filepath.Dir(rel); d != "." && !headDirs[d]; d = filepath.Dir(d) {
		if os.Remove(filepath.Join(root, d)) != nil {
			break
		}
	}
	return nil
}
