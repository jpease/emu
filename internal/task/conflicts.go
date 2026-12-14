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
// not yet landed, merged against the checked-out branch and against each other with git merge-tree, as emu land works
// a merge out. Branch names and paths are the sessions' text, so the object is marked untrusted.
type ConflictsDoc struct {
	Repo string `json:"repo"`
	// Host is the checked-out branch; null when HEAD is not on a branch with a commit (Notes says so), and then no
	// branch is merged against it.
	Host      *ConflictSide  `json:"host"`
	Branches  []ConflictSide `json:"branches"` // every branch checked
	Conflicts []Conflict     `json:"conflicts"`
	Untrusted bool           `json:"untrusted"`
	Notes     []string       `json:"notes"`
}

// conflictScan is the conflict check of a repo's tasks with what each task's summary needs: which tasks were checked
// and the notes about each.
type conflictScan struct {
	doc ConflictsDoc
	// checked holds each finished task whose branches were read and merged (a merge that failed is a note): its
	// conflicts are known. A queued or running task, and one whose branches could not be read, is not checked.
	checked map[string]bool
	notes   map[string][]string // the doc's notes about a task's own branches, by task
	repo    []string            // the doc's notes about the repo as a whole
}

// branchReader is h.Branches read at most once for each task of one answer.
func (h Host) branchReader() func(workspace.Task) ([]importer.BranchStatus, error) {
	type read struct {
		bs  []importer.BranchStatus
		err error
	}
	seen := map[repo.TaskName]read{}
	return func(t workspace.Task) ([]importer.BranchStatus, error) {
		r, ok := seen[t.Name]
		if !ok {
			r.bs, r.err = h.Branches(t)
			seen[t.Name] = r
		}
		return r.bs, r.err
	}
}

// scanConflicts merges, at now, each branch imported from a task of the repo at root (slug parent) that is neither
// queued nor running, and that is neither landed nor pushed, against the repo's checked-out branch and against each
// other branch. It runs git merge-tree only, its answers kept in the repo's conflict cache: no session, and no ref,
// index or work tree is written. A landed or pushed branch is in the checked-out branch already, so a branch that
// conflicts with it conflicts with the checked-out branch.
func (h Host) scanConflicts(root repo.Path, parent repo.Slug, now time.Time, branches func(workspace.Task) ([]importer.BranchStatus, error)) conflictScan {
	s := conflictScan{doc: ConflictsDoc{Repo: root.String(), Branches: []ConflictSide{}, Conflicts: []Conflict{}, Untrusted: true, Notes: []string{}},
		checked: map[string]bool{}, notes: map[string][]string{}}
	read := map[string]bool{}
	for _, t := range workspace.TasksOf(h.C, parent) {
		if Active(StateAt(t, now)) {
			continue
		}
		name := t.Name.String()
		bs, err := branches(t)
		if err != nil {
			s.note(fmt.Sprintf("the branches of task %s could not be read: %s", name, sys.SanitizeLine(err.Error())))
			continue
		}
		read[name] = true
		for _, b := range bs {
			if b.State != importer.StateLanded && b.State != importer.StatePushed {
				s.doc.Branches = append(s.doc.Branches, ConflictSide{Task: name, Branch: b.Branch, Commit: b.Commit})
			}
		}
	}
	if branch, commit, ok := importer.HostBranch(root.String()); ok {
		s.doc.Host = &ConflictSide{Host: true, Branch: sys.SanitizeLine(branch), Commit: commit}
	} else {
		s.note(fmt.Sprintf("HEAD of %s is not on a branch with a commit, so no branch was merged against it", root))
	}
	sides := s.doc.Branches
	if len(sides) == 0 {
		s.checked = read
		return s
	}
	m, err := importer.NewMerger(root.String(), workspace.ConflictsCachePath(h.C, parent))
	if err != nil {
		s.note("no merge was worked out: " + sys.SanitizeLine(err.Error()))
		return s
	}
	defer m.Save()
	if s.doc.Host != nil {
		for _, a := range sides {
			s.merge(m, a, *s.doc.Host)
		}
	}
	for i, a := range sides {
		for _, b := range sides[i+1:] {
			s.merge(m, a, b)
		}
	}
	s.checked = read
	return s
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
// the doc's conflicts when it conflicts.
func (s *conflictScan) merge(m *importer.Merger, a, b ConflictSide) {
	paths, n, err := m.Conflicts(b.Commit, a.Commit)
	if err != nil {
		s.note(fmt.Sprintf("the merge of %s with %s could not be worked out: %s", a.noted(), b.noted(), sys.SanitizeLine(err.Error())), a.Task, b.Task)
		return
	}
	if paths == nil {
		return
	}
	c := Conflict{A: a, B: b, Paths: make([]string, 0, len(paths)), PathCount: n}
	for _, p := range paths {
		c.Paths = append(c.Paths, sys.SanitizeLine(p))
	}
	s.doc.Conflicts = append(s.doc.Conflicts, c)
}

// of is the conflicts of task name's branches; nil when the task was not checked.
func (s conflictScan) of(name string) []Conflict {
	if !s.checked[name] {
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

// Conflicts prints, for the repo's finished tasks, which of their branches conflict with the checked-out branch or
// with each other, and on which paths.
func Conflicts(h Host, o ConflictsOptions) error {
	root, parent, err := repoOf(o.RepoArg)
	if err != nil {
		return err
	}
	d := h.scanConflicts(root, parent, time.Now(), h.branchReader()).doc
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

func (d ConflictsDoc) text() string {
	var out, lines strings.Builder
	against := "each other"
	if d.Host != nil {
		against = fmt.Sprintf("the checked-out branch %s (%s) and each other", d.Host.Branch, shortSHA(d.Host.Commit))
	}
	fmt.Fprintf(&out, "checked %s of finished tasks against %s\n", branchCount(len(d.Branches)), against)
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
