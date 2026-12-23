package task

import (
	"fmt"
	"strings"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// ConflictsOptions is a parsed emu task conflicts.
type ConflictsOptions struct {
	RepoArg string
	JSON    bool
}

// ConflictSide is one side of a merge the conflict check works out: the repo's checked-out branch (Host), which emu
// land lands into, or a branch imported from a task's workspace.
type ConflictSide struct {
	Host   bool   `json:"host"`
	Task   string `json:"task"`   // the task the branch was imported from; "" for the checked-out branch
	Branch string `json:"branch"` // sanitized; a task branch's name is the session's
	Commit string `json:"commit"`
}

// Conflict is a pair of sides whose merge conflicts, with the paths it conflicts on (sanitized, at most
// importer.MaxConflictPaths of them) and how many there are.
type Conflict struct {
	A         ConflictSide `json:"a"`
	B         ConflictSide `json:"b"` // the checked-out branch when one side is
	Paths     []string     `json:"paths"`
	PathCount int          `json:"path_count"`
}

// ConflictsDoc is `emu task conflicts --json` (#42, D-193): each branch imported from a finished task's workspace and
// not yet in the checked-out branch, merged against the checked-out branch and against each other with git
// merge-tree, as emu land works a merge out. Branch names and paths are the sessions' text, so the object is marked
// untrusted.
type ConflictsDoc struct {
	Repo string `json:"repo"`
	// Host is the checked-out branch; null when HEAD is not on a branch with a commit (Notes says so), and then no
	// branch is merged against it.
	Host     *ConflictSide  `json:"host"`
	Branches []ConflictSide `json:"branches"` // every branch checked
	// Seeds are the branches left out because their tip is still a commit their task was seeded with
	// (workspace.Task.AtSeed): the task's base branch or the trunk as it came in, none of the task's work.
	Seeds []ConflictSide `json:"seeds"`
	// Superseded are the branches left out because another finished task's branch holds their work under the same
	// patch ids at the same place, measured against the checked-out branch: rebased or squashed into it (#71, D-301).
	// None without Host.
	Superseded []Superseded `json:"superseded"`
	Conflicts  []Conflict   `json:"conflicts"`
	Untrusted  bool         `json:"untrusted"`
	Notes      []string     `json:"notes"`
}

// Superseded is a task branch whose work another finished task's branch, By, holds under the same patch ids
// (importer.PatchesIn): each of its own commits has a copy there, or one commit there is their squash, with the change
// at the same place. When two branches hold each other's work, the one of the task emu recorded a state for last (then
// the later name) is By.
type Superseded struct {
	ConflictSide
	By ConflictSide `json:"by"`
}

// conflictScan is the conflict check of a repo's tasks with what each task's summary needs: which tasks were checked
// and the notes about each.
type conflictScan struct {
	doc ConflictsDoc
	// read holds each finished task whose branches were read; tried and worked count, by task, the merges of its
	// branches that were run and that git worked out. A task's conflicts are known when its branches were read and
	// it had no merge to run or one of them worked out. A queued or running task is never read. A task whose
	// branches were read in sided has its superseded branches known, whatever its merges did.
	read, sided   map[string]bool
	tried, worked map[string]int
	notes         map[string][]string // the doc's notes about a task's own branches, by task
	repo          []string            // the doc's notes about the repo as a whole
	updated       map[string]time.Time
	sides         []ConflictSide // the branches to merge: neither landed, at a seed nor superseded
	pushed        map[ConflictSide]bool
}

// branchReader is h.Branches read at most once for each task of one answer, the git reads the tasks have in common
// (importer.Reads) made once for the answer too.
func (h Host) branchReader() func(workspace.Task) ([]importer.BranchStatus, error) {
	type read struct {
		bs  []importer.BranchStatus
		err error
	}
	seen := map[repo.TaskName]read{}
	reads := importer.NewReads()
	return func(t workspace.Task) ([]importer.BranchStatus, error) {
		r, ok := seen[t.Name]
		if !ok {
			r.bs, r.err = h.Branches(t, reads)
			seen[t.Name] = r
		}
		return r.bs, r.err
	}
}

// scanConflicts merges, at now, the branches imported from the tasks of the repo at root (slug parent) that are
// neither queued nor running against the repo's checked-out branch and against each other, with git merge-tree, its
// answers kept in the repo's conflict cache: no session runs, and no ref, index or work tree is written. only, when
// not "", names the one task whose conflicts are wanted: then only the merges of its own branches run.
//
// Left out (scanSides): a landed branch, which the checked-out branch holds; a branch still at its task's seed
// commit, listed in the doc's Seeds; a branch another task's branch holds, listed in Superseded; and a pushed one (in
// the upstream) that the checked-out branch holds too, which its merge against the checked-out branch finds.
func (h Host) scanConflicts(root repo.Path, parent repo.Slug, now time.Time, branches func(workspace.Task) ([]importer.BranchStatus, error),
	only string) conflictScan {
	s := h.scanSides(root, parent, now, branches)
	sides := s.sides
	if len(sides) == 0 {
		return s
	}
	m, err := importer.NewMerger(root.String(), workspace.ConflictsCachePath(h.C, parent))
	if err != nil {
		s.note("no merge was worked out: " + sys.SanitizeLine(err.Error()))
		s.read = map[string]bool{}
		return s
	}
	lc := importer.LoadLandedCache(workspace.PushedLandedCachePath(h.C, parent))
	defer func() { m.Save(only == ""); lc.Save(only == "") }()
	wanted := func(a ConflictSide) bool { return only == "" || a.Task == only }
	if s.doc.Host != nil {
		sides = s.mergeHost(m, lc, root.String(), sides, s.pushed, wanted)
	}
	s.doc.Branches = append(s.doc.Branches, sides...)
	for i, a := range sides {
		for _, b := range sides[i+1:] {
			if wanted(a) || wanted(b) {
				s.merge(m, a, b)
			}
		}
	}
	return s
}

// scanSides is the part of scanConflicts that runs no merge: it reads the branches of the repo's finished tasks, the
// checked-out branch, and which branches are landed, at a seed or superseded; s.sides are the rest. emu task status
// needs no more.
func (h Host) scanSides(root repo.Path, parent repo.Slug, now time.Time, branches func(workspace.Task) ([]importer.BranchStatus, error)) conflictScan {
	s := conflictScan{doc: ConflictsDoc{Repo: root.String(), Branches: []ConflictSide{}, Seeds: []ConflictSide{}, Superseded: []Superseded{},
		Conflicts: []Conflict{}, Untrusted: true, Notes: []string{}}, read: map[string]bool{}, sided: map[string]bool{}, tried: map[string]int{},
		worked: map[string]int{}, notes: map[string][]string{}, updated: map[string]time.Time{}}
	s.sides, s.pushed = s.collect(workspace.TasksOf(h.C, parent), now, branches)
	if branch, commit, ok := importer.HostBranch(root.String()); ok {
		s.doc.Host = &ConflictSide{Host: true, Branch: sys.SanitizeLine(branch), Commit: commit}
		s.sides = s.supersede(root.String(), workspace.PatchesCachePath(h.C, parent), s.sides)
	} else {
		s.note(fmt.Sprintf("HEAD of %s is not on a branch with a commit, so no branch was merged against it or checked for work another task's branch holds", root))
	}
	for t := range s.read {
		s.sided[t] = true
	}
	return s
}

// collect is the branches of the finished tasks of ts to merge, with which of them are pushed, reading each task's
// branches; it leaves out landed branches and lists those still at their task's seed in the doc's Seeds.
func (s *conflictScan) collect(ts []workspace.Task, now time.Time, branches func(workspace.Task) ([]importer.BranchStatus, error)) (
	sides []ConflictSide, pushed map[ConflictSide]bool) {
	pushed = map[ConflictSide]bool{}
	for _, t := range ts {
		if Active(StateAt(t, now)) {
			continue
		}
		name := t.Name.String()
		bs, err := branches(t)
		if err != nil {
			s.note(fmt.Sprintf("the branches of task %s could not be read: %s", name, sys.SanitizeLine(err.Error())))
			continue
		}
		s.read[name], s.updated[name] = true, t.Status.Updated
		for _, b := range bs {
			side := ConflictSide{Task: name, Branch: b.Branch, Commit: b.Commit}
			switch {
			case b.State == importer.StateLanded:
			case t.AtSeed(b.Commit):
				s.doc.Seeds = append(s.doc.Seeds, side)
			default:
				sides = append(sides, side)
				pushed[side] = b.State == importer.StatePushed
			}
		}
	}
	return sides, pushed
}

// supersede leaves out of sides each branch whose work a branch of another task among them holds as other commits
// under the same patch ids at the same place (importer.PatchesIn), both measured against the checked-out branch
// (importer.BranchPatches), and lists it in the
// doc's Superseded (#71, D-301): a rebased or squashed copy. A branch the other's tip reaches is not superseded by it:
// that branch is stacked on it, the same commits. Of two branches that hold each other's work, the newer task's
// (newer) supersedes. A branch whose patches git could not work out is a note, and is neither superseded nor
// superseding. The patches are kept in the repo's patch-id cache at cache.
func (s *conflictScan) supersede(repo, cache string, sides []ConflictSide) []ConflictSide {
	tasks := map[string]bool{}
	for _, a := range sides {
		tasks[a.Task] = true
	}
	if len(tasks) < 2 {
		return sides
	}
	ps := s.patches(repo, cache, sides)
	holds := func(j, i int) bool { // sides[j] holds the work of sides[i] as other commits
		return ps[i] != nil && ps[j] != nil && sides[i].Task != sides[j].Task &&
			importer.PatchesIn(repo, sides[i].Commit, *ps[i], ps[j].Commits) &&
			!importer.IsAncestor(repo, sides[i].Commit, sides[j].Commit)
	}
	by := make([]int, len(sides))
	for i := range sides {
		by[i] = -1
		for j := range sides {
			if holds(j, i) && (!holds(i, j) || s.newer(sides[j].Task, sides[i].Task)) {
				by[i] = j
				break
			}
		}
	}
	kept := make([]ConflictSide, 0, len(sides))
	for i, a := range sides {
		if by[i] < 0 {
			kept = append(kept, a)
		} else {
			s.doc.Superseded = append(s.doc.Superseded, Superseded{ConflictSide: a, By: sides[by[i]]})
		}
	}
	return kept
}

// patches is the patches of each of sides against the checked-out branch, read from and kept in the patch-id cache at
// cache (keyed by the checked-out tip and the branch tip, D-301); nil, and a note, for one git could not work out.
func (s *conflictScan) patches(repo, cache string, sides []ConflictSide) []*importer.Patches {
	pc := importer.LoadPatchCache(cache)
	defer pc.Save()
	ps := make([]*importer.Patches, len(sides))
	for i, a := range sides {
		p, err := pc.BranchPatches(repo, s.doc.Host.Commit, a.Commit)
		if err != nil {
			s.note(fmt.Sprintf("whether another task's branch holds the work of %s could not be worked out: %s", a.noted(), sys.SanitizeLine(err.Error())), a.Task)
			continue
		}
		ps[i] = &p
	}
	return ps
}

// newer reports whether task a is newer than task b: emu recorded a state of a's last (its latest session ended
// later), or both at once and a's name sorts after b's.
func (s *conflictScan) newer(a, b string) bool {
	if ua, ub := s.updated[a], s.updated[b]; !ua.Equal(ub) {
		return ua.After(ub)
	}
	return a > b
}

// mergeHost merges each wanted side against the checked-out branch, and each pushed one, to know whether the
// checked-out branch holds it: such a pushed side is left out of the sides it returns. A pushed side is held when the
// merge leaves the checked-out branch's tree or, failing that, under the landed check's patch-id rule (D-301), which
// finds a squash merge the checked-out branch changed again since, or its closing-reference rule (D-440), which finds a
// squash of a version the host rebased; it is then not merged, so no conflict is reported.
func (s *conflictScan) mergeHost(m *importer.Merger, lc importer.LandedCache, repo string, sides []ConflictSide, pushed map[ConflictSide]bool,
	wanted func(ConflictSide) bool) []ConflictSide {
	kept := sides[:0]
	host := *s.doc.Host
	for _, a := range sides {
		if pushed[a] {
			if r, err := m.Merge(host.Commit, a.Commit); (err == nil && r.Held) || lc.Landed(repo, a.Branch, a.Commit, host.Commit) {
				continue
			}
		}
		if wanted(a) || pushed[a] {
			s.merge(m, a, host)
		}
		kept = append(kept, a)
	}
	return kept
}

// note adds n to the doc's notes, about tasks (none: the repo as a whole).
func (s *conflictScan) note(n string, tasks ...string) {
	s.doc.Notes = append(s.doc.Notes, n)
	if len(tasks) == 0 {
		s.repo = append(s.repo, n)
	}
	for i, t := range tasks {
		if t != "" && (i == 0 || t != tasks[0]) {
			s.notes[t] = append(s.notes[t], n)
		}
	}
}

// merge works out the merge of a into b, as a landing of a into the checked-out branch b would, adding the pair to
// the doc's conflicts when it conflicts. One git could not work out is a note.
func (s *conflictScan) merge(m *importer.Merger, a, b ConflictSide) {
	for _, t := range []string{a.Task, b.Task} {
		if t != "" {
			s.tried[t]++
		}
	}
	r, err := m.Merge(b.Commit, a.Commit)
	if err != nil {
		s.note(fmt.Sprintf("the merge of %s with %s could not be worked out: %s", a.noted(), b.noted(), sys.SanitizeLine(err.Error())), a.Task, b.Task)
		return
	}
	for _, t := range []string{a.Task, b.Task} {
		if t != "" {
			s.worked[t]++
		}
	}
	if r.Conflicted {
		c := Conflict{A: a, B: b, Paths: make([]string, 0, len(r.Paths)), PathCount: r.Count}
		for _, p := range r.Paths {
			c.Paths = append(c.Paths, sys.SanitizeLine(p))
		}
		s.doc.Conflicts = append(s.doc.Conflicts, c)
	}
}

// of is the conflicts of task name's branches; nil when they are not known: the task was not read, or every merge of
// its branches failed.
func (s conflictScan) of(name string) []Conflict {
	if !s.read[name] || (s.tried[name] > 0 && s.worked[name] == 0) {
		return nil
	}
	out := []Conflict{}
	for _, c := range s.doc.Conflicts {
		if c.A.Task == name || c.B.Task == name {
			out = append(out, c)
		}
	}
	return out
}

// supersededOf is the superseded branches of task name; nil when they are not known: the task was not read.
func (s conflictScan) supersededOf(name string) []Superseded {
	if !s.sided[name] {
		return nil
	}
	out := []Superseded{}
	for _, c := range s.doc.Superseded {
		if c.Task == name {
			out = append(out, c)
		}
	}
	return out
}

// Conflicts prints, for the repo's finished tasks, which of their branches conflict with the checked-out branch or
// with each other, and on which paths.
func Conflicts(h Host, o ConflictsOptions) error {
	r, err := h.locate(o.RepoArg)
	if err != nil {
		return err
	}
	d := h.scanConflicts(r.root, r.parent, time.Now(), h.branchReader(), "").doc
	if o.JSON {
		return sys.WriteJSON(h.Out, d)
	}
	_, err = fmt.Fprint(h.Out, d.text())
	return err
}

// text names a side in a line: the checked-out branch, or a task's branch.
func (c ConflictSide) text() string {
	if c.Host {
		return "the checked-out branch " + c.Branch
	}
	return "task " + c.Task + " branch " + c.Branch
}

// noted names a side in a note, which is printed outside the fence: by its commit, not the session's branch name.
func (c ConflictSide) noted() string {
	if c.Host {
		return fmt.Sprintf("the checked-out branch %s (%s)", c.Branch, shortSHA(c.Commit))
	}
	return fmt.Sprintf("a branch of task %s (%s)", c.Task, shortSHA(c.Commit))
}

// line is the conflict as one line of text.
func (c Conflict) line() string {
	paths := strings.Join(c.Paths, ", ")
	if more := c.PathCount - len(c.Paths); more > 0 {
		paths += fmt.Sprintf(" and %d more", more)
	}
	return fmt.Sprintf("%s (%s) conflicts with %s (%s) in %s\n", c.A.text(), shortSHA(c.A.Commit), c.B.text(), shortSHA(c.B.Commit), paths)
}

// line is the superseded branch as one line of text.
func (c Superseded) line() string {
	return fmt.Sprintf("%s (%s) is held by %s (%s)\n", c.text(), shortSHA(c.Commit), c.By.text(), shortSHA(c.By.Commit))
}

func (d ConflictsDoc) text() string {
	var out, lines strings.Builder
	against := "each other"
	if d.Host != nil {
		against = fmt.Sprintf("the checked-out branch %s (%s) and each other", d.Host.Branch, shortSHA(d.Host.Commit))
	}
	fmt.Fprintf(&out, "checked %s of finished tasks against %s\n", branchCount(len(d.Branches)), against)
	if len(d.Seeds) > 0 {
		var seeds strings.Builder
		for _, c := range d.Seeds {
			fmt.Fprintf(&seeds, "%s (%s)\n", c.text(), shortSHA(c.Commit))
		}
		fmt.Fprintf(&out, "left out %s still at the commit their task was seeded from (none of the task's work):\n", branchCount(len(d.Seeds)))
		out.WriteString(sessionText("TASK SEED BRANCHES", seeds.String()))
	}
	if len(d.Superseded) > 0 {
		var sup strings.Builder
		for _, c := range d.Superseded {
			sup.WriteString(c.line())
		}
		fmt.Fprintf(&out, "left out %s whose work another task's branch holds (rebased or squashed into it):\n", branchCount(len(d.Superseded)))
		out.WriteString(sessionText("TASK SUPERSEDED BRANCHES", sup.String()))
	}
	for _, c := range d.Conflicts {
		lines.WriteString(c.line())
	}
	out.WriteString(sessionText("TASK CONFLICTS", lines.String()))
	if len(d.Conflicts) == 0 {
		out.WriteString("no conflicts\n")
	}
	out.WriteString(notesText(d.Notes))
	return out.String()
}
