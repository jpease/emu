package emu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"unicode/utf8"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// Import brings an agent workspace's commits back into the host repo as refs/agent/<slug>/*: the repo's own
// workspace, or with --task one of its tasks'. It holds the workspace lock, so it is refused while another emu
// command uses the workspace.
func Import(c *config.Config, o importer.ImportOptions) error {
	root, err := repopkg.ResolveRepo(context.Background(), o.RepoArg)
	if err != nil {
		return err
	}
	c = tickConfig(c, root)
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		return err
	}
	var doc io.Writer
	if o.JSON {
		doc = os.Stdout
	}
	if o.Task == nil {
		return importWorkspace(c, root, slug, o.AcceptRisky, doc)
	}
	t, err := findTask(c, root, *o.Task)
	if err != nil {
		return err
	}
	if err := importTask(c, t, o.AcceptRisky, doc); err != nil {
		return err
	}
	// The owner's import ends the pause a refused automatic import put the task in (docs/design/host-tasks.md 4.4).
	_, err = workspace.UpdateTaskStatus(c, t, func(s *workspace.TaskStatus) {
		if !s.Live() {
			*s = workspace.TaskStatus{State: workspace.TaskImported, Exit: s.Exit}
		}
	})
	return err
}

// ImportTask brings task t's work back as refs/agent/<t.Slug>/* (docs/design/host-tasks.md section 4.3) with every
// check emu import runs and no override: a blocked branch is refused (rule R8). The task must still exist and the
// repo at t.Repo must still be the one it belongs to.
func ImportTask(c *config.Config, t workspace.Task) error {
	return importTask(c, t, false, nil)
}

// importTask imports task t's workspace; acceptRisky is emu import --task --accept-risky, the owner's override, and doc
// the writer of --json's document (nil: the text report).
func importTask(c *config.Config, t workspace.Task, acceptRisky bool, doc io.Writer) error {
	root, err := taskRoot(c, t)
	if err != nil {
		return err
	}
	return importWorkspace(c, root, t.Slug, acceptRisky, doc)
}

// taskRoot is the root of the repo task t belongs to, once it is known that the task still exists and the repo at
// t.Repo is still that repo.
func taskRoot(c *config.Config, t workspace.Task) (repopkg.Path, error) {
	return taskRootBy(c, t, resolveRepo)
}

func resolveRepo(arg string) (repopkg.Path, error) {
	return repopkg.ResolveRepo(context.Background(), arg)
}

// taskRootBy is taskRoot with the task's repo resolved by resolve.
func taskRootBy(c *config.Config, t workspace.Task, resolve func(string) (repopkg.Path, error)) (repopkg.Path, error) {
	if _, ok := workspace.TaskOf(c, t.Slug); !ok {
		return repopkg.Path{}, sys.Errorf("task %s (workspace %s) no longer exists", t.Name, t.Slug)
	}
	root, err := resolve(t.Repo)
	if err != nil {
		return repopkg.Path{}, err
	}
	if parent, err := repopkg.SlugOf(root); err != nil || parent != t.Parent {
		return repopkg.Path{}, sys.Errorf("task %s belongs to workspace %s, and %s is no longer that repo", t.Name, t.Parent, t.Repo)
	}
	return root, nil
}

// findTask is task name of the repo whose tasks the work tree at root names: root's own, or its main checkout's when
// root is a linked worktree with no [repo] table of its own (Policy.TaskRepo, D-240).
func findTask(c *config.Config, root repopkg.Path, name repopkg.TaskName) (workspace.Task, error) {
	p, err := policy.Load(c)
	if err != nil {
		return workspace.Task{}, err
	}
	owner := p.TaskRepo(context.Background(), root)
	parent, err := repopkg.SlugOf(owner)
	if err != nil {
		return workspace.Task{}, err
	}
	t, ok := workspace.FindTask(c, parent, name)
	if !ok {
		return workspace.Task{}, sys.Errorf("%s has no task %s", owner, name)
	}
	return t, nil
}

// importWorkspace imports slug's workspace, the repo's own or one of its tasks', into the repo at root. It holds the
// workspace's lock throughout, and the git directory's lock while it writes there, so imports from several
// workspaces into one git directory take turns.
func importWorkspace(c *config.Config, root repopkg.Path, slug repopkg.Slug, acceptRisky bool, doc io.Writer) error {
	repo := root.String()
	lock, err := workspace.LockWorkspace(c, slug)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := workspace.Admit(context.Background(), c, slug, root, false, false); err != nil {
		return err
	}
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	job := importer.ExportJob{Repo: repo, Slug: slug, Patterns: notWork(repo, p.Repo(repo))}
	head, _ := workspace.HostHead(c, slug)
	if _, job.Haves, err = workspace.ReadHostView(context.Background(), workspace.GitOn(repo), slug, nil, head); err != nil {
		return sys.Errorf("cannot read the refs of %s: %v", repo, err)
	}
	c.SweepTemp()
	if job.Out, err = c.MkTemp(config.TempExport, 0o700); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(job.Out) }()
	if job.Limit, err = exportLimit(c, job.Out, repo); err != nil {
		return err
	}
	d, err := export(c, job, root, lock)
	if err != nil {
		return err
	}
	if st, err := os.Stat(job.Bundle()); err != nil || st.Size() == 0 {
		return sys.Errorf("no bundle produced")
	}
	v, err := importVerification(c, p, repo, slug, d)
	if err != nil {
		return err
	}
	v = withOwner(c, root, slug, v)
	a := importAcceptance(p, repo, slug, acceptRisky, job.Limit, doc, d)
	rec := &importRecord{c: c, e: workspace.SessionEvent{Event: workspace.EventImport, Repo: repo, Slug: slug.String(), AcceptRisky: acceptRisky}}
	a.Record = rec.branches
	gitDir, err := workspace.LockGitDir(c, root)
	if err != nil {
		return err
	}
	defer gitDir.Release()
	err = importer.ImportBundle(repo, slug, job.Bundle(), a, v)
	rec.write(err)
	return err
}

// withOwner is v for whose workspace slug is: a task's, which it names, or that of the repo at root itself, whose
// conversation the owner resumes.
func withOwner(c *config.Config, root repopkg.Path, slug repopkg.Slug, v importer.Verification) importer.Verification {
	if t, ok := workspace.TaskOf(c, slug); ok {
		v.Task = t.Name.String()
		return v
	}
	v.Resume = func(text string) string { return resumeCommand(c, root, slug, text) }
	return v
}

// importAcceptance is the acceptance an import of d's bundle is held to: the policy's for repo, capped at limit new
// bytes, with doc as its document, the retry hint a macOS session needs, --accept-risky's override, and slug's
// workspace on d as the source of the Git LFS objects the imported commits add.
func importAcceptance(p *policy.Policy, repo string, slug repopkg.Slug, acceptRisky bool, limit sys.Size, doc io.Writer, d driver.Driver) importer.Acceptance {
	a := acceptanceOf(p, repo, acceptRisky)
	a.MaxNewBytes = limit
	a.Doc = doc
	if d.Kind().VM() {
		a.Retry = "importing again cannot fix this: start another session, then import\n" + sys.TryLine("emu run")
	}
	a.Override = AcceptRiskyOverride(sys.StdConsole(), p, repo)
	a.LFS = func(ctx context.Context, oids []string, w io.Writer) error { return d.ExportLFS(ctx, slug, oids, w) }
	return a
}

// importRecord is an import's line in the session record: what it assessed and whether it imported.
type importRecord struct {
	c *config.Config
	e workspace.SessionEvent
}

// branches is the import's Acceptance.Record.
func (r *importRecord) branches(bs []importer.BranchRecord, imported bool) {
	r.e.Imported = imported
	for _, b := range bs {
		r.e.Branches = append(r.e.Branches, workspace.ImportedBranch{Branch: b.Branch, Commit: b.Commit, Accepted: b.Accepted,
			Blocked: b.Blocked, SecretScan: b.SecretScan, Untrusted: true})
	}
	r.e.Branches = capPaths(r.e.Branches, recordPathBytes)
}

// The limits of an import's line in the session record, which keep it under 4 MiB whatever the session committed: its
// paths, counted as JSON writes them (a control character takes six bytes), each branch's name and its error.
const (
	recordPathBytes = 256 << 10
	recordPaths     = 100 // of each branch's accepted and blocked paths
	recordName      = 512
	recordError     = 4 << 10
)

// capPaths is bs as the record keeps it: each branch with the first recordPaths accepted and blocked paths while the
// paths of all branches fit budget bytes, and the count of those left out.
func capPaths(bs []workspace.ImportedBranch, budget int) []workspace.ImportedBranch {
	out := slices.Clone(bs)
	for i := range out {
		b := &out[i]
		b.Branch = cutRecord(b.Branch, recordName)
		b.Accepted, b.AcceptedMore = keepPaths(b.Accepted, &budget)
		b.Blocked, b.BlockedMore = keepPaths(b.Blocked, &budget)
	}
	return out
}

// keepPaths is the first paths that fit both recordPaths and budget, which it takes them from, and how many are left.
// The first path that does not fit ends the budget.
func keepPaths(paths []string, budget *int) ([]string, int) {
	n := 0
	for ; n < len(paths) && n < recordPaths; n++ {
		b, _ := json.Marshal(paths[n]) // a string always marshals
		if len(b) > *budget {
			*budget = 0
			break
		}
		*budget -= len(b)
	}
	return paths[:n], len(paths) - n
}

// cutRecord is s cut to at most n bytes on a rune boundary and marked, or s when it fits.
func cutRecord(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + " (cut)"
}

// write appends the line, with err when the import stopped.
func (r *importRecord) write(err error) {
	if err != nil {
		r.e.Error = cutRecord(err.Error(), recordError)
	}
	workspace.NoteSession(r.c, r.e)
}

// AcceptRiskyOverride is the check emu import --accept-risky passes before it lets a blocked branch through: a person
// at con's terminal, or the repo's unattended_overrides naming accept-risky. review names the blocked branch's log.
func AcceptRiskyOverride(con sys.Console, p *policy.Policy, repo string) func(review string) error {
	unattended := p.Unattended(repo, policy.OverrideAcceptRisky)
	return func(review string) error { return con.Override("emu import --accept-risky", unattended, review) }
}

// exportLimit caps the bundle, agent-controlled data written to the owner's disk, before it can fill that disk.
func exportLimit(c *config.Config, out, repo string) (sys.Size, error) {
	tmpFree, err := sys.VolumeFree(out)
	if err != nil {
		return 0, err
	}
	repoFree, err := sys.VolumeFree(repo)
	if err != nil {
		return 0, err
	}
	limit := sys.ImportBudget(tmpFree, repoFree, sys.DefaultMinFree)
	if limit <= 0 {
		return 0, sys.Errorf("not enough free space to import: %s and %s must each keep %s free", c.TmpDir, repo, sys.DefaultMinFree)
	}
	return limit, nil
}

// export writes job.bundle() from the first backend in exportOrder that holds a clone of the slug, once that
// backend proves the workspace idle, and returns that backend.
func export(c *config.Config, job importer.ExportJob, root repopkg.Path, lock *workspace.Lock) (driver.Driver, error) {
	ctx := context.Background()
	order, err := Drivers(c).ExportOrder(root)
	if err != nil {
		return nil, err
	}
	for _, d := range order {
		live, err := d.Live(ctx, job.Slug)
		if err != nil {
			return nil, err
		}
		idle, err := workspace.ProveIdle(lock, live)
		if err != nil {
			return nil, err
		}
		if err := d.Export(ctx, idle, job); !errors.Is(err, driver.ErrNoClone) {
			if err == nil { // recorded only now: a repo with no workspace is refused above and gets no record
				err = workspace.Admit(ctx, c, job.Slug, root, false, true)
			}
			return d, err
		}
	}
	return nil, sys.Refuse(fmt.Sprintf("no workspace for %s (nothing to import)", job.Repo), "emu ls")
}
