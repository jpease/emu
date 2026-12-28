package emu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// landConfirmer is the confirmation every landing goes through (docs/design/host-tasks.md section 5.6): emu-confirm
// beside the running emu binary. Tests replace it with a fake; nothing a run is given (a flag, a terminal, an
// environment variable) chooses another one or skips it.
var landConfirmer = platformConfirmer

// TaskLandables reads, for emu land with no --branch, the branches of the tasks of the repo whose work tree is root
// (its main checkout's from a linked worktree, D-240): each one it may land and each one it leaves out, with why. The
// task package supplies it (task.Host.Landable), as it decides which tasks have finished and which branches another
// task's holds; nil reads no task.
type TaskLandables func(root repopkg.Path) (importer.Landables, error)

// ImportAndLand is emu land --import, and the yes at the end of a session: emu import of the workspace o names, then
// Land with the diff of each branch of the series shown before the window. It overrides nothing: a blocked import, a
// branch verify flagged and whatever Land refuses end it. imported is called once the import succeeded.
func ImportAndLand(c *config.Config, o importer.LandOptions, tasks TaskLandables, imported func(root repopkg.Path)) error {
	root, err := repopkg.ResolveRepo(context.Background(), o.RepoArg)
	if err != nil {
		return err
	}
	if err := Import(c, importer.ImportOptions{RepoArg: o.RepoArg, Workspace: o.Workspace}); err != nil {
		return err
	}
	imported(root)
	return Land(c, o, tasks)
}

// Land is emu land: one reviewed commit of the repo's own workspace, a named one or one of its tasks, or an ordered series of
// them, into the checked-out branch after one confirmation by the owner; with no --branch the series of everything
// ready to land (planLandable), the tasks' branches read by tasks; with --new-branch into a branch made for it
// (importer.SwitchNewBranch); with --import, whose import ImportAndLand ran, that series once its diffs were shown
// (showDiffs); with --push one such commit pushed to the remote the repo's policy names (landPush); or
// with --abort the undoing of a landing that was killed. An interrupted landing is dealt with first
// (importer.ResumeLand). The git directory's import lock is held while anything is checked or written, not while the
// confirmation waits for the owner; everything the confirmation showed is checked again under it, for each commit as
// it lands.
func Land(c *config.Config, o importer.LandOptions, tasks TaskLandables) (err error) {
	root, err := repopkg.ResolveRepo(context.Background(), o.RepoArg)
	if err != nil {
		return err
	}
	parent, err := repopkg.SlugOf(root)
	if err != nil {
		return err
	}
	var out io.Writer = os.Stdout
	doc := importer.NewLandDoc(root.String())
	nothing := false // emu land with no --branch found nothing to land
	if o.JSON {
		out = io.Discard
		// With --json the document is the result: written when something landed, a journal was dealt with or there
		// was nothing to land, however the command then ended. A refusal before that leaves stdout empty (D-109).
		defer func() {
			if doc.Recovery == nil && len(doc.Landed) == 0 && doc.Pushed == nil && !nothing {
				return
			}
			if werr := sys.WriteJSON(os.Stdout, doc); err == nil {
				err = werr
			}
		}()
	}
	journal := importer.LandJournalPath(c.StateDir, root.String())
	done, recovery, err := resumeLand(out, c, root, journal, o.Abort)
	doc.Recovery = recovery
	if err != nil || done {
		return err
	}
	if o.Push {
		doc.Pushed, err = landPush(out, c, root, parent, o, journal)
		return err
	}
	plan, left, err := planLand(c, root, parent, o, tasks)
	if err != nil {
		return err
	}
	if len(plan.Steps) == 0 {
		doc.LeftOut, nothing = left, true
		_, _ = fmt.Fprint(out, importer.NothingToLandText(root.String(), left))
		return nil
	}
	landed, err := landConfirmed(out, c, root, o, plan, left, journal)
	if landed != nil {
		landed.Recovery = doc.Recovery
		doc = *landed
	}
	return err
}

// landConfirmed shows plan in the window, with left the branches left out of it, and lands what the owner confirmed
// under the git directory's lock: with --new-branch into the branch planLand named, made once the owner confirmed (git
// update-ref refuses it again there if it appeared meanwhile) and removed again when nothing landed (D-539). A series
// of two or more that landed whole gets its pull request draft (importer.DraftPR, D-540); a draft that cannot be
// written is a warning on stderr and in the document's pr_draft_error, and the landing still succeeds. A conflict's fix
// names the branch landed into, so with --new-branch it is printed only once something landed there. The document is
// nil when nothing was attempted.
func landConfirmed(out io.Writer, c *config.Config, root repopkg.Path, o importer.LandOptions, plan importer.LandPlan, left []importer.LeftOutDoc,
	journal string) (*importer.LandDoc, error) {
	if !o.NewBranch {
		importer.ConflictFixes(left, plan.Confirmation.Into, root.String())
	}
	_, _ = fmt.Fprint(out, importer.LeftOutText(left)+importer.NamedText(plan))
	ok, err := landConfirmer(c).ConfirmLanding(plan.Confirmation)
	if err != nil {
		return nil, err
	}
	lock, err := workspace.TryLockGitDir(c, root)
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	from := strings.TrimPrefix(plan.Ref, "refs/heads/")
	undo := func() error { return nil }
	if o.NewBranch {
		if undo, err = importer.SwitchNewBranch(&plan, plan.Confirmation.Into, journal); err != nil {
			return nil, err
		}
	}
	landed, err := importer.LandTo(out, plan, ok, journal, func(t importer.LandTarget) error { return refuseQuarantinedLand(c, t) },
		func(j importer.LandJournal) { noteLand(c, j) })
	landed.LeftOut = left
	if len(landed.Landed) == 0 {
		err = errors.Join(err, undo())
	}
	if err == nil && len(plan.Steps) > 1 {
		var derr error
		if landed.PRDraft, derr = draftPR(out, c, root, plan, from); derr != nil {
			landed.PRDraftError = fmt.Sprintf("the series landed, but its pull request draft %s was not written: %s",
				importer.PRDraftPath(c.StateDir, strings.TrimPrefix(plan.Ref, "refs/heads/")), sys.SanitizeLine(derr.Error()))
			sys.Warn("%s", landed.PRDraftError)
		}
	}
	if o.NewBranch && len(landed.Landed) > 0 {
		importer.ConflictFixes(left, plan.Confirmation.Into, root.String()) // left is landed.LeftOut too
		fixable := slices.DeleteFunc(slices.Clone(left), func(l importer.LeftOutDoc) bool { return l.Fix == nil })
		_, _ = fmt.Fprint(out, importer.LeftOutText(fixable))
	}
	return &landed, err
}

// draftPR is importer.DraftPR for a series landed into root, told where the repo's policy tracks its issues.
func draftPR(out io.Writer, c *config.Config, root repopkg.Path, plan importer.LandPlan, from string) (*importer.PRDraftDoc, error) {
	p, err := policy.Load(c)
	if err != nil {
		return nil, err
	}
	return importer.DraftPR(out, c.StateDir, plan, from, p.Repo(root.String()).IssuesRepo, p.GHHost)
}

// landPush is emu land --push (D-194): the single branch o names, pushed to the remote the repo's policy names after
// the owner's confirmation, or printed again when emu's record shows its tip pushed and the remote branch still holds
// it. The quarantine is checked before planning and again under the lock immediately before the push; the lock is
// held while the push is worked out and from the answer until the push ends, not while the window waits.
func landPush(out io.Writer, c *config.Config, root repopkg.Path, parent repopkg.Slug, o importer.LandOptions, journal string) (*importer.PushedDoc, error) {
	ts, err := landTargets(c, root, parent, o)
	if err != nil {
		return nil, err
	}
	t := ts[0]
	if err := refuseQuarantinedLand(c, t); err != nil {
		return nil, err
	}
	p, err := policy.Load(c)
	if err != nil {
		return nil, err
	}
	k := p.Repo(root.String())
	pp := importer.PushPolicy{Remote: k.PushRemote, Repo: k.PushRepo, Host: p.GHHost, AllowCI: k.PushAllowCI, File: filepath.Join(c.ConfigDir, policy.PolicyFile)}
	if err := pp.CheckEnabled(root.String()); err != nil {
		return nil, err
	}
	v := verificationOf(c, p, root.String(), t.Slug)
	if d, done, err := importer.Republish(out, t, pp, v); err != nil || done {
		return d, err
	}
	plan, err := preparePush(c, root, t, pp, acceptanceOf(p, root.String(), false), v)
	if err != nil {
		return nil, err
	}
	ok, err := landConfirmer(c).ConfirmLanding(plan.Confirmation)
	if err != nil {
		return nil, err
	}
	lock, err := workspace.TryLockGitDir(c, root)
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	d, err := importer.PushTo(out, plan, ok, journal, pp, func(t importer.LandTarget) error { return refuseQuarantinedLand(c, t) },
		func(j importer.LandJournal) { noteLand(c, j) })
	return d.Pushed, err
}

// preparePush works out the push of t under the git directory's lock, so no import moves the refs it reads.
func preparePush(c *config.Config, root repopkg.Path, t importer.LandTarget, pp importer.PushPolicy, a importer.Acceptance, v importer.Verification) (importer.PushPlan, error) {
	lock, err := workspace.TryLockGitDir(c, root)
	if err != nil {
		return importer.PushPlan{}, err
	}
	defer lock.Release()
	return importer.PreparePush(t, pp, a, v)
}

// planLand works out the landing o asks for into the work tree at root: its targets, each checked against the
// quarantine, and the plan the owner confirms, with a series' combined verify run once the lock is released. With no
// --branch it is the series planLandable plans, and left the branches it left out ([] otherwise); a plan with no step
// is nothing to land. With --new-branch the plan lands into the branch NewBranchName names, and a branch of that name
// refuses here, before the combined verify runs and the window opens.
func planLand(c *config.Config, root repopkg.Path, parent repopkg.Slug, o importer.LandOptions, tasks TaskLandables) (
	plan importer.LandPlan, left []importer.LeftOutDoc, err error) {
	p, err := policy.Load(c)
	if err != nil {
		return importer.LandPlan{}, nil, err
	}
	if len(o.Branches) == 0 {
		plan, left, err = planLandable(c, p, root, parent, o, tasks)
	} else {
		left = []importer.LeftOutDoc{}
		var ts []importer.LandTarget
		if ts, err = landTargets(c, root, parent, o); err == nil {
			if err = refuseQuarantinedLands(c, ts); err == nil {
				plan, left, err = prepareLand(c, root, ts, p, false)
			}
		}
	}
	if err != nil {
		return importer.LandPlan{}, nil, err
	}
	if o.NewBranch && len(plan.Steps) > 0 {
		plan.Confirmation.Into = importer.NewBranchName(plan)
		if err := importer.CheckNewBranch(root.String(), plan.Confirmation.Into); err != nil {
			return importer.LandPlan{}, nil, err
		}
	}
	if o.Import {
		if err := showDiffs(c, root, &plan); err != nil {
			return importer.LandPlan{}, nil, err
		}
	}
	if len(plan.Steps) > 1 {
		importer.VerifyCombined(&plan, parent, combinedVerification(c, p, root, parent))
	}
	return plan, left, nil
}

// showDiffs runs emu review --branch on each step of plan, in order, and has the confirmation say which of them that
// recorded as read. A review that fails ends the landing.
func showDiffs(c *config.Config, root repopkg.Path, plan *importer.LandPlan) error {
	for _, s := range plan.Steps {
		b, err := repopkg.ParseBranchName(s.Target.Branch)
		if err != nil {
			return err
		}
		ro := importer.ReviewOptions{RepoArg: root.String(), Branch: &b}
		ro.Workspace = repopkg.NameIn(root.String(), s.Target.Slug)
		if s.Target.Task != "" {
			n, err := repopkg.ParseTaskName(s.Target.Task)
			if err != nil {
				return err
			}
			ro.Task = &n
		}
		if err := Review(c, ro); err != nil {
			return err
		}
	}
	plan.ReadReviewed(func(s repopkg.Slug) string { return workspace.ReviewedRecordPath(c, s) })
	return nil
}

// planLandable plans emu land with no --branch (#215, D-535): once the checked-out branch is known not to be behind
// its upstream (importer.CheckUpstream), every branch of the repo's own workspace, its named ones and its tasks (tasks) that it
// may land, in the order they land (importer.OrderLand), worked out as one series that leaves out what is already in the
// checked-out branch, conflicts or changes nothing (importer.PrepareLandable). Left is every branch left out, with
// why. A quarantined repo refuses; a quarantined task workspace's branches are left out. With --import a flagged branch
// of the imported workspace refuses too (importer.RefuseFlagged). Only refs and emu's records choose: the branch
// states, the task records and the quarantine.
func planLandable(c *config.Config, p *policy.Policy, root repopkg.Path, parent repopkg.Slug, o importer.LandOptions, tasks TaskLandables) (
	importer.LandPlan, []importer.LeftOutDoc, error) {
	if err := refuseQuarantinedLand(c, importer.LandTarget{Root: root.String(), Parent: parent, Slug: parent}); err != nil {
		return importer.LandPlan{}, nil, err
	}
	if err := importer.CheckUpstream(root.String()); err != nil {
		return importer.LandPlan{}, nil, err
	}
	l, err := ownLandables(c, p, root, parent, o)
	if err != nil {
		return importer.LandPlan{}, nil, err
	}
	if tasks != nil {
		tl, err := tasks(root)
		if err != nil {
			return importer.LandPlan{}, nil, err
		}
		l.Candidates, l.LeftOut = append(l.Candidates, tl.Candidates...), append(l.LeftOut, tl.LeftOut...)
	}
	left := append([]importer.LeftOutDoc{}, l.LeftOut...)
	var ts []importer.LandTarget
	for _, cd := range importer.OrderLand(root.String(), l.Candidates) {
		if q, ok := workspace.Quarantined(c, cd.Slug); ok {
			left = append(left, importer.LeftOutDoc{Task: cd.Task, WorkspaceName: cd.Workspace.String(), Branch: sys.SanitizeLine(cd.Branch), Commit: cd.Commit, Reason: importer.LeftQuarantined,
				Detail: workspace.QuarantineReason(cd.Slug, q), Paths: []string{}, Untrusted: true})
			continue
		}
		ts = append(ts, importer.LandTarget{Root: root.String(), Parent: parent, Slug: cd.Slug, Task: cd.Task, Branch: cd.Branch, RepoArg: o.RepoArg,
			Issues: cd.Issues})
	}
	if len(ts) == 0 {
		return importer.LandPlan{}, left, nil
	}
	plan, more, err := prepareLand(c, root, ts, p, true)
	return plan, append(left, more...), err
}

// ownLandables reads the branches of the repo's own workspace, then of its named ones by name. With --import a flagged
// branch of the imported workspace refuses.
func ownLandables(c *config.Config, p *policy.Policy, root repopkg.Path, parent repopkg.Slug, o importer.LandOptions) (importer.Landables, error) {
	names, err := workspace.Names(context.Background(), c, root)
	if err != nil {
		return importer.Landables{}, err
	}
	var l importer.Landables
	for _, name := range append([]repopkg.WorkspaceName{{}}, names...) {
		slug, err := workspace.SlugOf(c, root, name)
		if err != nil {
			return importer.Landables{}, err
		}
		states, err := importer.BranchStates(root.String(), slug, nil, verificationOf(c, p, root.String(), slug))
		if err != nil {
			return importer.Landables{}, err
		}
		if o.Import && name == o.Workspace {
			if err := importer.RefuseFlagged(states, importer.LandTarget{Parent: parent, Slug: slug, RepoArg: o.RepoArg}); err != nil {
				return importer.Landables{}, err
			}
		}
		for _, s := range states {
			l.Take(importer.LandCandidate{Workspace: name, Slug: slug, Branch: s.Ref, Commit: s.Commit}, s)
		}
	}
	return l, nil
}

// combinedVerification is the verification a series' combined tree runs with: import's for the repo's own
// workspace (importVerification), on the backend emu verify picks for the repo. A backend that cannot be picked makes
// the run not happen, with why. No backend is looked up when the policy sets no verify command.
func combinedVerification(c *config.Config, p *policy.Policy, root repopkg.Path, parent repopkg.Slug) importer.Verification {
	v := verificationOf(c, p, root.String(), parent)
	if v.Command == "" {
		return v
	}
	d, err := Drivers(c).For(context.Background(), root, false)
	if err == nil {
		var iv importer.Verification
		if iv, err = importVerification(c, p, root.String(), parent, d); err == nil {
			return iv
		}
	}
	v.Unready = err.Error()
	return v
}

// refuseQuarantinedLands refuses a landing of any of ts that a quarantined workspace holds.
func refuseQuarantinedLands(c *config.Config, ts []importer.LandTarget) error {
	for _, t := range ts {
		if err := refuseQuarantinedLand(c, t); err != nil {
			return err
		}
	}
	return nil
}

// prepareLand works out the landing of ts into the work tree at root under the git directory's lock, so no import
// moves the refs it reads: with leave the series emu land planned itself, which leaves out the targets it cannot land
// (importer.PrepareLandable), and those left out.
func prepareLand(c *config.Config, root repopkg.Path, ts []importer.LandTarget, p *policy.Policy, leave bool) (importer.LandPlan, []importer.LeftOutDoc, error) {
	lock, err := workspace.TryLockGitDir(c, root)
	if err != nil {
		return importer.LandPlan{}, nil, err
	}
	defer lock.Release()
	a, v := acceptanceOf(p, root.String(), false), func(s repopkg.Slug) importer.Verification { return verificationOf(c, p, root.String(), s) }
	if leave {
		return importer.PrepareLandable(ts, a, v)
	}
	plan, err := importer.PrepareLand(ts, a, v)
	return plan, []importer.LeftOutDoc{}, err
}

// resumeLand finishes or undoes the landing a killed emu land left in journal, under the git directory's lock, and
// reports whether that was all there was to do.
func resumeLand(out io.Writer, c *config.Config, root repopkg.Path, journal string, abort bool) (bool, *importer.RecoveryDoc, error) {
	lock, err := workspace.TryLockGitDir(c, root)
	if err != nil {
		return true, nil, err
	}
	defer lock.Release()
	return importer.ResumeLandTo(out, journal, root.String(), abort, func(j importer.LandJournal) { noteLand(c, j) })
}

// landTargets is the branches o names, in order: each the repo's own import, with its --workspace the named one's, or
// with its --task the task's, once the
// task is known to belong to the repo at root, or, when root is a linked worktree, to its main checkout (D-240).
func landTargets(c *config.Config, root repopkg.Path, parent repopkg.Slug, o importer.LandOptions) ([]importer.LandTarget, error) {
	ts := make([]importer.LandTarget, 0, len(o.Branches))
	for _, b := range o.Branches {
		slug, err := workspace.SlugOf(c, root, b.Workspace)
		if err != nil {
			return nil, err
		}
		t := importer.LandTarget{Root: root.String(), Parent: parent, Slug: slug, Branch: b.Branch.String(), RepoArg: o.RepoArg, Apply: o.Apply}
		if b.Task != nil {
			task, err := findTask(c, root, *b.Task)
			if err != nil {
				return nil, err
			}
			if _, err := taskRoot(c, task); err != nil {
				return nil, err
			}
			t.Slug, t.Task, t.Issues = task.Slug, task.Name.String(), task.Issues
		}
		ts = append(ts, t)
	}
	return ts, nil
}

// refuseQuarantinedLand refuses a landing into a quarantined repo, or from a quarantined workspace of it.
func refuseQuarantinedLand(c *config.Config, t importer.LandTarget) error {
	for _, s := range []repopkg.Slug{t.Parent, t.Slug} {
		if q, ok := workspace.Quarantined(c, s); ok {
			return sys.Refuse(workspace.QuarantineReason(s, q)+"; nothing lands from it", "emu log "+sys.ShellQuote(t.Root))
		}
	}
	return nil
}

// noteLand records j's landing as a task action (docs/design/host-tasks.md section 7): the task's, or for the repo's
// own workspace or a named one an action with no task name, which emu log shows by its branch. A push is recorded with where it went, and
// in the workspace's published record, which the branch state published reads.
func noteLand(c *config.Config, j importer.LandJournal) {
	t := workspace.Task{Repo: j.Root, Parent: repopkg.Slug{S: j.Parent}, Slug: repopkg.Slug{S: j.Slug}}
	if n, err := repopkg.ParseTaskName(j.Task); err == nil {
		t.Name = n
	}
	a := workspace.TaskAction{Root: repopkg.Path{Root: j.Root}, Task: t}
	if j.Mode == workspace.LandPush && j.Publish != nil {
		workspace.NoteTaskPush(c, a, j.ID, j.Branch, j.Commit, j.Method, j.Publish.Repo, "refs/heads/"+j.Publish.Head)
		importer.RecordPublished(workspace.PublishedRecordPath(c, t.Slug), j)
		return
	}
	workspace.NoteTaskLand(c, a, j.ID, j.Branch, j.Commit, j.Mode, j.Method, j.Series)
}
