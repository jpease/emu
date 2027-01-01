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
// workspace, with --workspace a named one or with --task one of its tasks', on every route that holds one. It holds the workspace lock, so it is
// refused while another emu command uses the workspace.
func Import(c *config.Config, o importer.ImportOptions) error {
	root, err := repopkg.ResolveRepo(context.Background(), o.RepoArg)
	if err != nil {
		return err
	}
	c = tickConfig(c, root)
	slug, err := workspace.SlugOf(c, root, o.Workspace)
	if err != nil {
		return err
	}
	var doc io.Writer
	if o.JSON {
		doc = os.Stdout
	}
	if o.Task == nil {
		return importWorkspace(c, root, slug, o.Accept, doc)
	}
	t, err := findTask(c, root, *o.Task)
	if err != nil {
		return err
	}
	if err := importTask(c, t, o.Accept, doc); err != nil {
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
	return importTask(c, t, importer.Overrides{}, nil)
}

// importTask imports task t's workspace; accept is the owner's overrides given to emu import --task, and doc
// the writer of --json's document (nil: the text report).
func importTask(c *config.Config, t workspace.Task, accept importer.Overrides, doc io.Writer) error {
	root, err := taskRoot(c, t)
	if err != nil {
		return err
	}
	return importWorkspace(c, root, t.Slug, accept, doc)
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

// importWorkspace imports slug's workspace, the repo's own or one of its tasks', into the repo at root from every
// backend that holds one (onRoutes). It holds the workspace's lock throughout, and the git directory's lock while it
// writes there, so imports from several workspaces into one git directory take turns.
func importWorkspace(c *config.Config, root repopkg.Path, slug repopkg.Slug, accept importer.Overrides, doc io.Writer) error {
	repo := root.String()
	lock, err := workspace.LockWorkspace(c, slug)
	if err != nil {
		return err
	}
	defer lock.Release()
	ctx := context.Background()
	if err := workspace.Admit(ctx, c, slug, root, false, false); err != nil {
		return err
	}
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	c.SweepTemp()
	im := routeImport{c: c, p: p, root: root, slug: slug, accept: accept}
	var docs []importer.ImportDoc
	if doc != nil {
		im.doc = func(d importer.ImportDoc) { docs = append(docs, d) }
	}
	err = onRoutes(ctx, c, root, slug, lock, "imported", im.from)
	if errors.Is(err, driver.ErrNoClone) {
		return sys.Refuse(fmt.Sprintf("no workspace for %s (nothing to import)", repo), "emu ls")
	}
	if len(docs) == 0 {
		return err
	}
	merged := importer.MergeImportDocs(docs)
	merged.WorkspaceName = repopkg.NameIn(repo, slug).String()
	merged.Imported = merged.Imported && err == nil // a route that failed before its branches were known has no document
	if werr := sys.WriteJSON(doc, merged); err == nil {
		err = werr
	}
	return err
}

// routeImport is an import of slug's workspaces into the repo at root, one backend's at a time; doc, when set, is given
// each one's document.
type routeImport struct {
	c      *config.Config
	p      *policy.Policy
	root   repopkg.Path
	slug   repopkg.Slug
	accept importer.Overrides
	doc    func(importer.ImportDoc)
}

// from imports the workspace d holds, idle as idle says; own says that d is the repo's own route.
func (im routeImport) from(d driver.Driver, idle workspace.Idle, own bool) error {
	c, p, root, slug, repo := im.c, im.p, im.root, im.slug, im.root.String()
	src := importer.Source{Route: d.Kind(), Other: !own}
	job := importer.ExportJob{Repo: repo, Slug: slug, Patterns: notWork(repo, p.Repo(repo))}
	var err error
	if _, job.Haves, err = workspace.ReadHostView(context.Background(), workspace.GitOn(repo), slug, nil, workspace.HostHead(c, slug, d.Kind())); err != nil {
		return sys.Errorf("cannot read the refs of %s: %v", repo, err)
	}
	if job.Out, err = c.MkTemp(config.TempExport, 0o700); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(job.Out) }()
	if job.Limit, err = exportLimit(c, job.Out, repo); err != nil {
		return err
	}
	if err := d.Export(context.Background(), idle, job); err != nil {
		return err
	}
	// Recorded only now: a repo with no workspace is refused above and gets no record.
	if err := workspace.Admit(context.Background(), c, slug, root, false, true); err != nil {
		return err
	}
	if st, err := os.Stat(job.Bundle()); err != nil || st.Size() == 0 {
		return sys.Errorf("no bundle produced")
	}
	v, err := importVerification(c, p, repo, slug, d)
	if err != nil {
		return err
	}
	v = withOwner(c, root, slug, src, v)
	a := importAcceptance(p, repo, slug, im.accept, job.Limit, d)
	a.Doc, a.Source, a.Seed = im.doc, src, workspace.WorkSeed(c, slug, d.Kind())
	rec := &importRecord{c: c, e: workspace.SessionEvent{Event: workspace.EventImport, Repo: repo, Slug: slug.String(),
		AcceptRisky: im.accept.Risky, AcceptSecrets: im.accept.Secrets}}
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

// withOwner is v for whose workspace slug is: a task's, which it names, or one of the repo at root's own and named ones,
// whose conversation on src's route the owner resumes.
func withOwner(c *config.Config, root repopkg.Path, slug repopkg.Slug, src importer.Source, v importer.Verification) importer.Verification {
	if t, ok := workspace.TaskOf(c, slug); ok {
		v.Task = t.Name.String()
		return v
	}
	v.Workspace = repopkg.NameIn(root.String(), slug)
	v.Resume = func(text string) string { return resumeCommand(c, root, slug, src, text) }
	return v
}

// importAcceptance is the acceptance an import of d's bundle is held to: the policy's for repo, capped at limit new
// bytes, with the retry hint a macOS session needs, accept and its terminal check, and slug's workspace on d as the source
// of the Git LFS objects the imported commits add.
func importAcceptance(p *policy.Policy, repo string, slug repopkg.Slug, accept importer.Overrides, limit sys.Size, d driver.Driver) importer.Acceptance {
	a := acceptanceOf(p, repo)
	a.Accept = accept
	a.MaxNewBytes = limit
	if d.Kind().VM() {
		a.Retry = "importing again cannot fix this: start another session, then import\n" + sys.TryLine("emu run"+repopkg.NameIn(repo, slug).Flag())
	}
	a.Override = ImportOverride(sys.StdConsole(), p, repo)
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
			Blocked: b.Blocked, SecretScan: b.SecretScan, SecretsAcknowledged: b.Acknowledged, Untrusted: true})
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

// ImportOverride is the check emu import passes before its flags let a blocked branch through: a person at con's
// terminal. The repo's unattended_overrides naming accept-risky stands in for the person for --accept-risky, and nothing
// does for --accept-secrets. need is the overrides the branch needs, and review names its log.
func ImportOverride(con sys.Console, p *policy.Policy, repo string) func(need importer.Overrides, review string) error {
	unattended := p.Unattended(repo, policy.OverrideAcceptRisky)
	return func(need importer.Overrides, review string) error {
		if !need.Secrets {
			return con.Override("emu import "+need.Flags(), unattended, review)
		}
		need.Risky = need.Risky && !unattended
		return con.OverrideAttended("emu import "+need.Flags(),
			"no policy allows --accept-secrets unattended; a finding you reviewed can go in acknowledged_secrets instead", review)
	}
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
