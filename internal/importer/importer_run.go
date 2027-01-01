package importer

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// mergeBase is where a branch left from (HEAD on the host; in the pre-check, the host's HEAD at session start);
// commit is false when there is no common history (or from is "", an unborn HEAD), and base is then the empty tree,
// so every file on the branch is assessed.
func mergeBase(repo, from, sha string) (base string, commit bool, err error) {
	if from != "" {
		if out, err := repopkg.Git(context.Background(), repo, "merge-base", from, sha); err == nil {
			return strings.TrimSpace(out), true, nil
		}
	}
	out, err := repopkg.Git(context.Background(), repo, "hash-object", "-t", "tree", "/dev/null")
	return strings.TrimSpace(out), false, err
}

// updateRefs applies a `git update-ref --stdin` script with hooks off.
func updateRefs(repo, script string) error {
	cmd, ctx, cancel := repopkg.GitBounded(repo, "update-ref", "--stdin")
	defer cancel()
	cmd.Stdin = strings.NewReader(script)
	return repopkg.Bounded(ctx, cmd.Run(), "git update-ref")
}

// ImportBundle is the host half of import, shared by both routes. The bundle is a plain file produced by the
// sandbox; it is verified and its objects fetched with hooks off and fsck on. Each branch is assessed against
// HEAD and its imported commits scanned for secrets; the branches are written to refs/agent/<slug>/*, under the names
// a.Source gives them, only if none changes hooks or agent/editor config that a doesn't accept or carries a secret that
// a doesn't acknowledge, or a.All is set. Nothing is checked out or merged. Once the refs are written, v's verify
// command runs against each branch tip in v.Verifier's boundary; its result flags a branch and never changes which refs
// were written.
//
// SIGINT, SIGTERM or SIGHUP before the objects are kept ends the process with nothing written. After that it never
// does: it cancels the verify run and an LFS copy in progress, and the import runs to its end.
func ImportBundle(repo string, slug repopkg.Slug, bundle string, a Acceptance, v Verification) error {
	out := io.Writer(os.Stdout)
	if a.Doc != nil {
		out = io.Discard // the report is the document, written once the import is decided
	}
	a.analyses = loadAnalyses(v.Analyses) // the document built after the refs are written reads the analyses this one made
	defer a.analyses.save()
	q, err := newQuarantine(repo)
	if err != nil {
		return err
	}
	defer q.close()
	restore := q.activate()
	defer restore()
	stop := q.cleanOnSignal(restore)
	defer stop()
	// Deferred before the record below, so it runs after it: a later signal does not cut off the record either.
	release := func() {}
	defer func() { release() }()
	heads, blocked, cause, reports, err := assessBundle(out, repo, bundle, a)
	if err != nil {
		return err
	}
	imported := false
	defer func() { a.record(reports, imported) }()
	_, _ = fmt.Fprintln(out)
	if len(blocked) > 0 {
		q.keep = true // the review command below reads the blocked branch from the quarantine
	}
	if err := refuseBlocked(out, repo, q, blocked, cause, reports, a); err != nil {
		return err
	}
	if err := q.promote(); err != nil {
		return err
	}
	q.keep = false
	restore()
	ctx, cancel := takeOverSignals(stop)
	release = cancel
	// The LFS objects are copied before the refs are written, since verify reads them.
	lfs := a.copyLFS(ctx, repo, "refs/agent/"+slug.String(), v.Workspace, heads)
	if err := writeAndReport(ctx, out, repo, slug, heads, a, v, lfs); err != nil {
		return err
	}
	imported = true
	return nil
}

// takeOverSignals ends stop's handler, which exits, in favour of a context that SIGINT, SIGTERM or SIGHUP cancels.
func takeOverSignals(stop func()) (context.Context, context.CancelFunc) {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	stop() // after the context listens, so no signal in between finds only the default action
	return ctx, cancel
}

// assessBundle fetches the bundle's objects, refuses what no import may take and writes each branch's report to out.
func assessBundle(out io.Writer, repo, bundle string, a Acceptance) ([]head, []head, blockCause, []branchReport, error) {
	heads, err := fetchBundle(repo, bundle, a.retryAdvice())
	if err == nil {
		heads, err = a.Source.named(heads)
	}
	if err != nil {
		return nil, nil, blockCause{}, nil, err
	}
	_, _ = fmt.Fprintln(out)
	if err := refuseCaseCollisions(repo, heads); err != nil {
		return nil, nil, blockCause{}, nil, err
	}
	if err := checkNewObjects(repo, heads, a.MaxNewBytes); err != nil {
		return nil, nil, blockCause{}, nil, err
	}
	if heads, err = withoutSeed(repo, heads, a.Seed); err != nil {
		return nil, nil, blockCause{}, nil, err
	}
	blocked, cause, reports, err := reportBranches(out, repo, heads, a)
	return heads, blocked, cause, reports, err
}

// refuseBlocked is ImportBundle's refusal of the blocked branches, nil when the import goes ahead: without a.All it
// writes the review commands to out and the blocked document and refuses; with a.All, a.Override may still refuse.
func refuseBlocked(out io.Writer, repo string, q *quarantine, blocked []head, cause blockCause, reports []branchReport, a Acceptance) error {
	if len(blocked) > 0 && !a.All {
		_, _ = fmt.Fprint(out, blockedText(repo, blocked, q.reviewEnv()))
		a.blockedDoc(repo, reports)
		return blockedRefusal(repo, blocked, cause, q.reviewEnv())
	}
	if len(blocked) > 0 && a.Override != nil {
		if err := a.Override(blockedLog(repo, blocked[0], q.reviewEnv())); err != nil {
			_, _ = fmt.Fprint(out, blockedText(repo, blocked, q.reviewEnv()))
			a.blockedDoc(repo, reports)
			return err
		}
	}
	return nil
}

// writeAndReport writes the refs of an import that went ahead, verifies the branches and writes the closing report to
// out, lfs (the Git LFS lines, importLFS) first, and gives a.Doc, if set, the ImportDoc. ctx ending cuts verify short.
func writeAndReport(ctx context.Context, out io.Writer, repo string, slug repopkg.Slug, heads []head, a Acceptance, v Verification, lfs string) error {
	ns := "refs/agent/" + slug.String()
	drivers, err := repopkg.DriversOff(repo)
	if err != nil {
		return err
	}
	before, err := snapshotRefs(repo, ns, a.Source)
	if err != nil {
		return err
	}
	if err := writeRefs(repo, ns, heads, a.Source); err != nil {
		return err
	}
	if err := writeSessionTips(repo, slug, heads, a.Source, a.Seed); err != nil {
		return err
	}
	_, _ = fmt.Fprint(out, lfs)
	rs, verifyNotes := verifyBranches(ctx, repo, slug, ns, heads, v)
	_, _ = fmt.Fprint(out, verifyText(heads, rs, verifyNotes, v)+"\n")
	refs := importedRefs(repo, ns, heads)
	notes := changesText(before.changesTo(heads))
	rec := loadReviewed(v.Reviewed)
	for _, h := range heads {
		notes += rec.movedNotice(h.branch, h.sha)
	}
	_, _ = fmt.Fprint(out, importedText(repo, ns, refs, scope{task: v.Task, name: v.Workspace}, parseHeadState(heads), heads, notes, drivers))
	if a.Doc == nil {
		return nil
	}
	doc, err := importedDoc(repo, ns, a, v)
	if err != nil {
		return err
	}
	a.Doc(doc)
	return nil
}

// importedRefs is the refs of heads under ns, one line each with the commit's abbreviated id and subject. A commit
// message can be as large as the bundle allows, so the output is capped; past the cap the subjects are left out.
func importedRefs(repo, ns string, heads []head) string {
	list := func(format string) (string, error) {
		args := []string{"for-each-ref", "--format=" + format}
		for _, h := range heads {
			args = append(args, ns+"/"+h.branch)
		}
		return repopkg.GitCapped(context.Background(), repo, maxHeadListLen, "the imported branches", args...)
	}
	const format = "  %(refname:short)  %(objectname:short)"
	refs, err := list(format + "  %(subject)")
	if errors.Is(err, repopkg.ErrOutputCap) {
		refs, _ = list(format)
	}
	return refs
}

// maxGitAlloc caps one allocation of the git commands that unpack the session's pack, whose deltas may expand far past
// the bundle's size. It is over bigFileThreshold, so a blob git stores whole is never refused: past that git streams it,
// and git makes no delta of one.
var maxGitAlloc = sys.GiB

// bigFileThreshold pins git's default for those commands, so the host's config cannot raise it past maxGitAlloc.
const bigFileThreshold = "core.bigFileThreshold=512m"

// allocLimit is the environment entry that holds a git command to maxGitAlloc.
func allocLimit() string { return fmt.Sprintf("GIT_ALLOC_LIMIT=%d", int64(maxGitAlloc)) }

// fetchBundle verifies the bundle and fetches its branches' objects into repo without writing refs. retry is the advice a refusal ends with.
func fetchBundle(repo, bundle, retry string) ([]head, error) {
	if _, err := repopkg.GitCapped(context.Background(), repo, maxVerifyLen, "the bundle's verification report", "bundle", "verify", bundle); err != nil {
		if errors.Is(err, repopkg.ErrOutputCap) {
			return nil, sys.Errorf("bundle has too many branches or prerequisites for emu import")
		}
		return nil, sys.Errorf("bundle failed verification\n  it is damaged, or the repo lacks commits it builds on\n  %s", retry)
	}
	list, err := repopkg.GitCapped(context.Background(), repo, maxHeadListLen, "the bundle's branch list", "bundle", "list-heads", bundle)
	if errors.Is(err, repopkg.ErrOutputCap) {
		return nil, sys.Errorf("bundle has more than %d branches\n  fix: prune the branches in the session", maxHeads)
	}
	if err != nil {
		return nil, sys.Errorf("cannot list the bundle's branches\n  %s", retry)
	}
	heads, err := parseHeads(list)
	if err != nil {
		return nil, err
	}
	if len(heads) == 0 {
		return nil, sys.Errorf("bundle has no branches")
	}
	if err := refuseThinPack(repo, bundle, retry); err != nil {
		return nil, err
	}
	sys.Info("fetching objects (hooks disabled, fsck on)")
	cmd, ctx, cancel := repopkg.GitBounded(repo, append([]string{"-c", bigFileThreshold}, fetchArgs(bundle)...)...)
	defer cancel()
	cmd.Env = append(os.Environ(), allocLimit())
	cmd.Stdin = strings.NewReader(fetchInput(heads))
	if err := cmd.Run(); err != nil {
		if err = repopkg.Bounded(ctx, err, "git fetch"); ctx.Err() != nil {
			return nil, err
		}
		return nil, sys.Errorf("fetch from bundle failed; git's message is above\n  %s", retry)
	}
	return heads, nil
}

// refuseThinPack refuses a bundle whose pack is not self-contained. git fetch completes a thin pack with the objects its
// deltas build on, copied from the repo into the pack it keeps, so a few kilobytes of bundle could make the host write
// as much as the repo holds and sys.ImportBudget, which assumes the pack is about the bundle's size, would not hold.
// emu's export makes a pack that is not thin, so this refuses only a bundle that something else made or altered. The
// pack is indexed alone in an empty repository next to the bundle, where nothing is there to complete it.
func refuseThinPack(repo, bundle, retry string) error {
	refusal := sys.Errorf("bundle's pack is not self-contained (thin, damaged, or an object over %s); not imported\n  %s", maxGitAlloc, retry)
	f, err := os.Open(bundle)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	br := bufio.NewReaderSize(f, 64<<10)
	for { // the header ends at the first empty line; the pack follows
		line, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return refusal
		}
		if len(line) == 1 {
			break
		}
	}
	format, err := repopkg.Git(context.Background(), repo, "rev-parse", "--show-object-format")
	if err != nil {
		return sys.Errorf("cannot read the object format of %s", repo)
	}
	scratch, err := os.MkdirTemp(filepath.Dir(bundle), "emu-pack-check-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	ctx, cancel := context.WithTimeout(context.Background(), repopkg.GitTimeout)
	defer cancel()
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { // the quarantine and the repo are not for this one
		return strings.HasPrefix(kv, "GIT_OBJECT_DIRECTORY=") || strings.HasPrefix(kv, "GIT_ALTERNATE_OBJECT_DIRECTORIES=") || strings.HasPrefix(kv, "GIT_DIR=")
	})
	env = append(env, allocLimit())
	git := func(stdin io.Reader, args ...string) error {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", scratch, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", bigFileThreshold}, args...)...)
		cmd.Env, cmd.Stdin, cmd.Stderr, cmd.WaitDelay = env, stdin, os.Stderr, 5*time.Second
		return cmd.Run()
	}
	if err := git(nil, "init", "-q", "--bare", "--object-format="+strings.TrimSpace(format)); err != nil {
		return repopkg.Bounded(ctx, err, "git init")
	}
	if err := git(br, "index-pack", "--stdin"); err != nil {
		if err = repopkg.Bounded(ctx, err, "git index-pack"); ctx.Err() != nil {
			return err
		}
		return refusal
	}
	return nil
}

// reportBranches prints each branch's report and returns the branches whose verdict blocks the import and why.
func reportBranches(out io.Writer, repo string, heads []head, a Acceptance) ([]head, blockCause, []branchReport, error) {
	cur := currentBranch(repo)
	var blocked []head
	var cause blockCause
	var reports []branchReport
	for _, h := range heads {
		r, err := readBranch(repo, h, cur, a)
		if err != nil {
			return nil, blockCause{}, nil, err
		}
		r.sha = h.sha
		reports = append(reports, r)
		if r.blocks() {
			blocked = append(blocked, h)
			for _, f := range r.v.block {
				cause.context = cause.context || f.context
				cause.risky = cause.risky || !f.context
			}
			cause.secret = cause.secret || r.secrets.blocks()
		}
		_, _ = fmt.Fprint(out, r.String())
	}
	return blocked, cause, reports, nil
}

// readBranch assesses h against where it left HEAD, with a's paths accepted, and scans the commits it adds for secrets.
// The count of commits ahead is the commits of the range assessed (rangeFrom's revs), so the result is a function of the
// tip and the merge bases alone and a.analyses can keep it.
func readBranch(repo string, h head, cur string, a Acceptance) (branchReport, error) {
	return readBranchFrom(repo, "HEAD", h, cur, a)
}

// scanAdditions sizes the new files of revs and scans their added lines for hidden characters, sizing first so that a
// file too large to scan is refused by name. The commit and path pairs of taken are not scanned.
func scanAdditions(repo, revs, branch string, taken map[commitPath]bool, r *branchReport) (err error) {
	if r.large, err = largeFiles(repo, revs); err != nil {
		return sys.Errorf("cannot size the new files of %s: %v", sys.SanitizeLine(branch), err)
	}
	if err := refuseUnscannable(branch, r.large); err != nil {
		return err
	}
	if r.hidden, err = scanHidden(repo, revs, taken); err != nil {
		return sys.Errorf("cannot scan the added lines of %s for hidden characters: %w", sys.SanitizeLine(branch), err)
	}
	return nil
}

// readBranchFrom is readBranch against where h left from instead of HEAD: the in-session pre-check passes the host's
// HEAD at session start, so it assesses the range emu import will.
func readBranchFrom(repo, from string, h head, cur string, a Acceptance) (branchReport, error) {
	base, revs, commit, err := rangeFrom(repo, from, h)
	bases := []string{base}
	if err == nil && commit {
		bases, err = mergeBases(repo, from, h.sha, base)
	}
	if err != nil {
		return branchReport{}, sys.Errorf("cannot find a diff base for %s", sys.SanitizeLine(h.branch))
	}
	key := a.analyses.branchKey(repo, a, h.sha, strings.Join(bases, " "), commit)
	if r, ok := a.analyses.get(key); ok {
		r.branch, r.cur, r.verify, r.status = h.branch, cur, h.verify, h.status
		r.secrets = a.acknowledge(h, r.secrets)
		return r, nil
	}
	cs, final, err := finalChanges(repo, bases, h.sha)
	if errors.Is(err, repopkg.ErrOutputCap) {
		return branchReport{}, sys.Errorf("%s: %v", sys.SanitizeLine(h.branch), err)
	}
	if err != nil {
		return branchReport{}, sys.Errorf("cannot diff %s: %v", sys.SanitizeLine(h.branch), err)
	}
	hist, taken, err := branchHistory(repo, h.branch, revs)
	if err != nil {
		return branchReport{}, err
	}
	r := branchReport{branch: h.branch, cur: cur, verify: h.verify, status: h.status}
	r.v, r.touched = assessHistory(assess(cs, a), final, hist, a)
	if err := scanAdditions(repo, revs, h.branch, taken, &r); err != nil {
		return branchReport{}, err
	}
	r.secrets = scanBranch(a.secrets(), repo, revs, hist, taken)
	if r.count, err = repopkg.Git(context.Background(), repo, "rev-list", "--count", revs); err != nil {
		r.count = "?"
	}
	r.stat, err = repopkg.Git(context.Background(), repo, "diff", "--no-ext-diff", "--no-textconv", allSubmodules, "--stat", "--stat-count=100", base, h.sha)
	r.hasStat = err == nil
	a.analyses.put(key, r)
	r.secrets = a.acknowledge(h, r.secrets)
	return r, nil
}

// branchHistory is every commit's own changes in revs, without what a merge took from the host's history, and the
// commit and path pairs so left out. Every commit's, not just base to tip: a change undone by a later commit is still
// in the history the owner merges and is checked out when they rebase, bisect or cherry-pick.
func branchHistory(repo, branch, revs string) ([]commitChange, map[commitPath]bool, error) {
	logOut, err := repopkg.GitCapped(context.Background(), repo, maxRawLen, "the commits' changed paths", "log", "--no-ext-diff", "--no-textconv",
		"--no-show-signature", logRawFormat, "--raw", "-z", "--no-renames", "--diff-merges=separate", "--root", allSubmodules, revs)
	var trunk trunkMerges
	if err == nil {
		trunk, err = readTrunkMerges(repo, revs)
	}
	if errors.Is(err, repopkg.ErrOutputCap) {
		return nil, nil, sys.Errorf("%s: %v", sys.SanitizeLine(branch), err)
	}
	if err != nil {
		return nil, nil, sys.Errorf("cannot read the commits of %s", sys.SanitizeLine(branch))
	}
	log, err := parseLogRaw(logOut)
	if err != nil {
		return nil, nil, err
	}
	hist, taken := trunk.withoutTaken(log)
	return hist, taken, nil
}

// allSubmodules goes on every diff and log that compares commits or trees. git leaves a changed submodule pointer out
// of them when .gitmodules or git config says to ignore the submodule, and the change would be imported or landed
// unseen. The option overrides both; `-c diff.ignoreSubmodules` does not override .gitmodules.
const allSubmodules = "--ignore-submodules=none"

// rawDiff is `git diff --raw -z` from base to sha, refused when it prints more than maxRawLen bytes.
func rawDiff(repo, base, sha string) (string, error) {
	return repopkg.GitCapped(context.Background(), repo, maxRawLen, "the changed paths", "diff", "--no-ext-diff", "--no-textconv", allSubmodules, "--raw", "-z",
		"--no-renames", base, sha)
}

// writeRefs makes the refs under ns that src holds exactly heads. The stale refs are deleted and the new ones written in
// one transaction, so a failed update leaves every previously imported ref in place. git cannot, in one transaction,
// create a ref under a name that is a ref (feat -> feat/a) or the reverse, nor, where the volume folds case, lock
// two names that differ only by case (Fix -> fix, Feat -> feat/a); the stale refs in that way are deleted first, and
// put back under their own spelling if the transaction then fails.
func writeRefs(repo, ns string, heads []head, src Source) error {
	out, err := repopkg.Git(context.Background(), repo, "for-each-ref", "--format=%(refname) %(objectname)", ns)
	if err != nil {
		return sys.Errorf("cannot list %s/*", ns)
	}
	var names []string
	shas := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if name, sha, ok := strings.Cut(l, " "); ok && src.holds(strings.TrimPrefix(name, ns+"/")) {
			names = append(names, name)
			shas[name] = sha
		}
	}
	stale := staleRefs(names, ns, heads)
	blocking := blockingRefs(stale, ns, heads, refsFoldCase(repo))
	if len(blocking) > 0 {
		if err := updateRefs(repo, deleteRefsScript(blocking)); err != nil {
			return sys.Errorf("cannot write %s/*; no ref was changed", ns)
		}
	}
	rest := slices.DeleteFunc(slices.Clone(stale), func(r string) bool { return slices.Contains(blocking, r) })
	if err := updateRefs(repo, deleteRefsScript(rest)+updateRefsScript(ns, heads)); err != nil {
		if len(blocking) > 0 {
			var restore strings.Builder
			for _, r := range blocking {
				fmt.Fprintf(&restore, "create %s %s\n", r, shas[r])
			}
			if rerr := updateRefs(repo, restore.String()); rerr != nil {
				return sys.Errorf("cannot write %s/*, and could not put back %s", ns, strings.Join(blocking, ", "))
			}
		}
		return sys.Errorf("cannot write %s/*; no ref was changed", ns)
	}
	return nil
}

// blockingRefs is the stale refs that cannot be deleted in the same transaction as the new refs are written: one
// that is a directory of a new ref, or a file in the way of one. With fold the names are compared with case folded,
// and a stale ref equal to a new one blocks too, since both use one lock file. The result keeps the stale spelling.
func blockingRefs(stale []string, ns string, heads []head, fold bool) []string {
	folded := func(s string) string {
		if fold {
			return strings.ToLower(s)
		}
		return s
	}
	var out []string
	for _, r := range stale {
		old := folded(r)
		if slices.ContainsFunc(heads, func(h head) bool {
			n := folded(ns + "/" + h.branch)
			return n == old || strings.HasPrefix(n, old+"/") || strings.HasPrefix(old, n+"/")
		}) {
			out = append(out, r)
		}
	}
	return out
}

// refsFoldCase reports whether repo's volume folds case, so that two ref names differing only by case share a file.
func refsFoldCase(repo string) bool {
	out, err := repopkg.Git(context.Background(), repo, "config", "--type=bool", "--get", "core.ignorecase")
	return err == nil && strings.TrimSpace(out) == "true"
}

// refuseCaseCollisions refuses a bundle whose branch names differ only by case when repo's refs live on a
// case-insensitive volume: the files ref backend maps both names to one lock file, so the update would fail on every
// import. Nothing has been written when it runs.
func refuseCaseCollisions(repo string, heads []head) error {
	if !refsFoldCase(repo) {
		return nil
	}
	return caseCollision(heads)
}

// caseCollision names two branches that are the same ref once case is folded, either equal (Fix, fix) or one a
// directory of the other (Fix, fix/a).
func caseCollision(heads []head) error {
	byFold := make(map[string]string, len(heads))
	for _, h := range heads {
		byFold[strings.ToLower(h.branch)] = h.branch
	}
	for _, h := range heads {
		fold := strings.ToLower(h.branch)
		if other := byFold[fold]; other != h.branch {
			return collisionError(h.branch, other)
		}
		for i, c := range fold {
			if c != '/' {
				continue
			}
			if other, ok := byFold[fold[:i]]; ok && other != h.branch[:i] {
				return collisionError(h.branch, other)
			}
		}
	}
	return nil
}

func collisionError(a, b string) error {
	return sys.Errorf("bundle branches %q and %q differ only by case; nothing was imported or removed\n"+
		"  this volume cannot store both\n  fix: rename one in the session", sys.SanitizeLine(a), sys.SanitizeLine(b))
}

// DropImported deletes the refs under refs/agent/<slug>/ of bs, each only while it still names the commit bs read
// (emu task forget, #98, DECISIONS D-441). A ref already gone is done. A ref that moved refuses the whole drop and
// none is deleted: the commit it names now was never checked. The deletes run in one transaction, which also refuses
// when a ref moves between the read and the write.
func DropImported(repo string, slug repopkg.Slug, bs []BranchStatus) error {
	if len(bs) == 0 {
		return nil
	}
	ns := "refs/agent/" + slug.String()
	heads, err := importedHeads(repo, ns)
	if err != nil {
		return err
	}
	var script strings.Builder
	for _, b := range bs {
		i := slices.IndexFunc(heads, func(h head) bool { return h.branch == b.Ref })
		switch {
		case i < 0:
			continue
		case heads[i].sha != b.Commit:
			return sys.Errorf("%s/%s moved from %s to %s since it was checked; no ref was deleted", ns, sys.SanitizeLine(b.Ref),
				short12(b.Commit), short12(heads[i].sha))
		}
		fmt.Fprintf(&script, "delete %s/%s %s\n", ns, b.Ref, b.Commit)
	}
	if script.Len() == 0 {
		return nil
	}
	return updateRefs(repo, script.String())
}
