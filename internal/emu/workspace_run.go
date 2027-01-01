package emu

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/transcripts"
	"github.com/jpease/emu/internal/workspace"
)

// inventory lists every backend's workspaces with what the host recorded about each. Sizes are measured only with
// needSizes: a backend may make that costly (docker system df -v), and only ls, gc and the sizes rm and clean print
// use them.
func inventory(c *config.Config, needSizes bool) workspace.Inventory {
	inv := workspace.Inventory{Complete: true}
	recs, tasks := workspace.LoadRecords(c), workspace.LoadTasks(c)
	for _, d := range Drivers(c).All() {
		ws, other, err := d.Inventory(context.Background(), needSizes)
		if err != nil {
			inv.Notes, inv.Complete = append(inv.Notes, err.Error()), false
			continue
		}
		inv.WS = append(inv.WS, workspace.WithOwners(workspace.WithRecords(ws, recs), tasks)...)
		if d.Kind().VM() {
			inv.OtherDirs = append(inv.OtherDirs, other...)
		} else {
			inv.Other = append(inv.Other, other...)
		}
	}
	workspace.SortWorkspaces(inv.WS)
	return inv
}

// sourceOf is the repo to compare w with: the one rm was given, else the recorded one, which must still be a work
// tree with w's slug, or with the slug of the repo that a task workspace or a named one belongs to.
func sourceOf(w workspace.Info, given *repopkg.Path) (repopkg.Path, string) {
	if given != nil {
		return *given, ""
	}
	if w.Repo == "" {
		return repopkg.Path{}, "source repo not recorded"
	}
	root, err := repopkg.ResolveRepo(context.Background(), w.Repo)
	if err != nil {
		return repopkg.Path{}, "repo moved or deleted"
	}
	if slug, err := repopkg.SlugOf(root); err != nil || slug != w.Slug && slug != w.Parent {
		return repopkg.Path{}, "repo moved or deleted"
	}
	return root, ""
}

// readHost reads repo's ref tips, a bounded sample of its commits and the trees of slug's imported WIP branches into a
// HostView and the haves for a status probe (see workspace.ReadHostView). hostHead is the host commit the workspace was
// last seeded or synced at, "" when not recorded.
func readHost(ctx context.Context, repo repopkg.Path, slug repopkg.Slug, hostHead string) (workspace.HostView, []string, error) {
	wip := append(importer.WipRefs("refs/agent/"+slug.String()+"/"), importer.WipRefs(workspace.SessionTips(slug)+"/")...)
	return workspace.ReadHostView(ctx, workspace.GitOn(repo.String()), slug, wip, hostHead)
}

// hostProbe is the host's side of one workspace's status probe.
type hostProbe struct {
	host workspace.HostView
	job  driver.StatusJob
}

// readHostProbe reads the host repo to compare w with; unknown says why it cannot. p is the policy, nil when it
// cannot be read.
func readHostProbe(ctx context.Context, w workspace.Info, given *repopkg.Path, p *policy.Policy) (hp hostProbe, unknown string) {
	src, why := sourceOf(w, given)
	if why != "" {
		return hostProbe{}, why
	}
	if p == nil {
		return hostProbe{}, "cannot read " + policy.PolicyFile
	}
	host, hv, err := readHost(ctx, src, w.Slug, w.HostHead)
	if err != nil {
		return hostProbe{}, "cannot read the repo's refs"
	}
	job := driver.StatusJob{Slug: w.Slug, Patterns: notWork(src.String(), p.Repo(src.String())), Haves: hv}
	return hostProbe{host: host.SeededWith(w.WorkSeed), job: job}, ""
}

// notWork is what export and the status probe leave out of a workspace of repo (driver.NotWork), from its policy.
func notWork(repo string, k policy.RepoKeys) []string {
	return driver.NotWork(repo, k.BuildOutput, k.Context)
}

// workOf measures what deleting w would lose.
func workOf(ctx context.Context, c *config.Config, w workspace.Info, given *repopkg.Path) workspace.WorkState {
	return workStates(ctx, c, []workspace.Info{w}, given)[0]
}

// workStates measures each workspace as workOf does. The status probe runs where export does, because git on the
// workspace runs agent-controlled config: each backend gets its workspaces' jobs in one Status call.
func workStates(ctx context.Context, c *config.Config, ws []workspace.Info, given *repopkg.Path) []workspace.WorkState {
	return workStatesOn(ctx, c, Drivers(c).All(), ws, given)
}

// workStatesOn is workStates with the backends to probe on.
func workStatesOn(ctx context.Context, c *config.Config, backends []driver.Driver, ws []workspace.Info, given *repopkg.Path) []workspace.WorkState {
	states := make([]workspace.WorkState, len(ws))
	hosts := make([]hostProbe, len(ws))
	ready := make([]bool, len(ws))
	p, err := policy.Load(c)
	if err != nil {
		sys.Warn("%v", err)
		p = nil
	}
	for i, w := range ws {
		hp, why := readHostProbe(ctx, w, given, p)
		if why != "" {
			states[i] = workspace.WorkState{Unknown: why}
			continue
		}
		hosts[i], ready[i] = hp, true
	}
	for _, d := range backends {
		var at []int
		var jobs []driver.StatusJob
		for i, w := range ws {
			if ready[i] && w.Kind == d.Kind() {
				at, jobs = append(at, i), append(jobs, hosts[i].job)
			}
		}
		if len(jobs) == 0 {
			continue
		}
		runs, err := d.Status(context.WithoutCancel(ctx), jobs) // ctx only parents the trace
		for k, i := range at {
			if err != nil {
				states[i] = workspace.WorkState{Unknown: err.Error()}
				continue
			}
			if runs[k].Why != "" {
				states[i] = workspace.WorkState{Unknown: runs[k].Why}
				continue
			}
			states[i] = workspace.ProbeOutcome(runs[k].Out, runs[k].RC, hosts[i].host)
		}
	}
	return states
}

// idleFor proves w idle: the caller holds the repo's lock and w's backend reports nothing live.
func idleFor(c *config.Config, w workspace.Info, lock *workspace.Lock) (workspace.Idle, error) {
	live, err := Drivers(c).Of(w.Kind).Live(context.Background(), w.Slug)
	if err != nil {
		return workspace.Idle{}, err
	}
	return workspace.ProveIdle(lock, live)
}

func deleteWorkspace(c *config.Config, w workspace.Info, idle workspace.Idle) error {
	return Drivers(c).Of(w.Kind).Destroy(context.Background(), idle, driver.ScopeAll)
}

func printNotes(notes []string) {
	for _, n := range notes {
		sys.Note("%s", n)
	}
}

// List is emu ls: a table, or with asJSON a ListDoc.
func List(c *config.Config, asJSON bool) error {
	inv := inventory(c, true)
	inv.Notes = append(inv.Notes, stagingNotes(c)...)
	printNotes(inv.Notes)
	if asJSON {
		return listJSON(c, inv)
	}
	if len(inv.WS) == 0 {
		fmt.Println("no workspaces")
	} else {
		states := workStates(context.Background(), c, inv.WS, nil)
		rows := make([]workspace.ListRow, len(inv.WS))
		for i, w := range inv.WS {
			rows[i] = workspace.ListRow{W: w, St: states[i]}
		}
		fmt.Print(workspace.RenderWorkspaces(rows, time.Now()))
		fmt.Print(imagesText(c, inv.WS))
		branches, notes := workspaceBranches(c, inv.WS)
		printNotes(notes)
		fmt.Print(branchesText(inv.WS, branches))
	}
	fmt.Print(workspace.OtherStorageText(inv.Other, inv.OtherDirs))
	if Drivers(c).Container != nil && docker.NeedDocker(context.Background()) == nil {
		fmt.Println("running containers:")
		for _, c := range runningContainers() {
			fmt.Print(sys.Sanitize("  " + c.Name + "  " + c.Status + "\n"))
		}
	}
	sessions, notes := vmSessions(context.Background(), Drivers(c), inv.WS)
	printNotes(notes)
	fmt.Print(sessionsText(sessions))
	capacity, notes := listCapacity(c)
	printNotes(notes)
	if capacity != nil {
		fmt.Print(capacityText(*capacity))
	}
	return nil
}

// sessionsText is ls's list of the live sessions that are no container (macOS and Linux VMs, by route); "" when there
// are none.
func sessionsText(ss []SessionDoc) string {
	if len(ss) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("running VM sessions:\n")
	for _, s := range ss {
		fmt.Fprintf(&b, "  %s  %s  %s\n", s.Route, s.Workspace, sys.SanitizeLine(s.Name))
	}
	return b.String()
}

// namedTarget is resolveTarget of rm's or clean's target with its --workspace name, which names a workspace of the repo
// at target: again is then that workspace's slug, the target to resolve again under the lock, and target without a name.
// It says when the target is a repo's own workspace and the repo has named ones.
func namedTarget(c *config.Config, target string, name repopkg.WorkspaceName, inv workspace.Inventory) (
	again string, slug repopkg.Slug, given *repopkg.Path, err error) {
	if name != (repopkg.WorkspaceName{}) {
		root, err := repopkg.ResolveRepo(context.Background(), target)
		if err != nil {
			return "", slug, nil, err
		}
		slug, err = workspace.SlugOf(c, root, name)
		return slug.String(), slug, nil, err
	}
	if slug, given, err = resolveTarget(target, inv); err == nil {
		noteNamed(slug, inv)
	}
	return target, slug, given, err
}

// noteNamed says that rm or clean of slug, a repo's own workspace, leaves the named ones inv lists.
func noteNamed(slug repopkg.Slug, inv workspace.Inventory) {
	var names []repopkg.WorkspaceName
	for _, w := range inv.WS {
		if w.Parent == slug && w.Task == "" && !slices.Contains(names, w.Name) {
			names = append(names, w.Name)
		}
	}
	if len(names) > 0 {
		workspace.NoteNamed(slug, names)
	}
}

// resolveTarget reads a repo target (rm, clean): a directory names its repo (which is then also the repo to compare
// with); otherwise a workspace name; otherwise the basename of the one repo whose workspaces were seeded from a path
// ending in it, as for a repo that was moved or deleted. Several repos with that basename are listed, not guessed.
func resolveTarget(arg string, inv workspace.Inventory) (repopkg.Slug, *repopkg.Path, error) {
	if st, err := os.Stat(arg); err == nil && st.IsDir() {
		root, err := repopkg.ResolveRepo(context.Background(), arg)
		if err != nil {
			return repopkg.Slug{}, nil, err
		}
		if err := refuseAmbiguousDir(arg, root, inv); err != nil {
			return repopkg.Slug{}, nil, err
		}
		slug, err := repopkg.SlugOf(root)
		return slug, &root, err
	}
	if slug, err := repopkg.ParseSlug(arg); err == nil {
		return slug, nil, nil
	}
	matches := reposNamed(arg, inv.WS)
	switch len(matches) {
	case 0:
		return repopkg.Slug{}, nil, sys.Refuse(fmt.Sprintf("%s is neither a directory, a workspace name, nor a repo name", arg), "emu ls")
	case 1:
		return matches[0].Slug, nil, nil
	}
	var lines []string
	for _, m := range matches {
		lines = append(lines, fmt.Sprintf("  %s  %s", m.Slug, m.Repo))
	}
	return repopkg.Slug{}, nil, sys.Refuse(fmt.Sprintf("%s names %d repos; give a path or a workspace name:\n%s", arg, len(matches), strings.Join(lines, "\n")), "emu ls")
}

// refuseAmbiguousDir refuses a bare name that is a directory inside a larger work tree (not a work-tree root) while
// it also names a workspace or a known repo: it could delete the enclosing repo's workspace or the named one's.
// A name with a separator, "." / "..", or a directory that is a work-tree root keeps the directory meaning.
func refuseAmbiguousDir(arg string, root repopkg.Path, inv workspace.Inventory) error {
	if arg == "." || arg == ".." || strings.ContainsRune(arg, filepath.Separator) || strings.Contains(arg, "/") {
		return nil
	}
	if abs, err := filepath.Abs(arg); err == nil && sameDir(abs, root.Root) {
		return nil
	}
	var other []string
	if slug, err := repopkg.ParseSlug(arg); err == nil && len(inv.Of(slug)) > 0 {
		other = append(other, fmt.Sprintf("  the workspace %s:\n%s", slug, sys.TryLine("emu rm "+slug.String())))
	} else {
		for _, m := range reposNamed(arg, inv.WS) {
			other = append(other, fmt.Sprintf("  the repo %s (%s):\n%s", m.Repo, m.Slug, sys.TryLine("emu rm "+m.Slug.String())))
		}
	}
	if len(other) == 0 {
		return nil
	}
	msg := fmt.Sprintf("nothing deleted: %s is a directory and also names something else\n  the repo of that directory, %s:\n%s\n%s",
		arg, root.Root, sys.TryLine("emu rm ./"+arg), strings.Join(other, "\n"))
	return sys.Refuse(msg, "emu ls")
}

// sameDir reports whether a and b are the same directory, symlinks resolved.
func sameDir(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

// repoMatch is one repo that has a workspace, and the path its workspaces were seeded from.
type repoMatch struct {
	Slug repopkg.Slug
	Repo string
}

// reposNamed lists each distinct repo among ws whose recorded path ends in name, in ws's order. A task workspace and a
// named one count as their repo.
func reposNamed(name string, ws []workspace.Info) []repoMatch {
	seen := map[repopkg.Slug]bool{}
	var out []repoMatch
	for _, w := range ws {
		slug := cmp.Or(w.Parent, w.Slug)
		if w.Repo == "" || filepath.Base(w.Repo) != name || seen[slug] {
			continue
		}
		seen[slug] = true
		out = append(out, repoMatch{Slug: slug, Repo: w.Repo})
	}
	return out
}

// lockedTarget checks rm's or clean's target again against fresh, an inventory read with the repo's lock held. It
// must still name slug and slug must still have workspaces; those workspaces, the ones the destructive decisions use,
// come from fresh only.
func lockedTarget(target string, slug repopkg.Slug, fresh workspace.Inventory, haveTasks bool) ([]workspace.Info, *repopkg.Path, error) {
	again, given, err := resolveTarget(target, fresh)
	if err != nil {
		return nil, nil, err
	}
	if again != slug {
		return nil, nil, sys.Refuse(fmt.Sprintf("%s now names %s, not %s; nothing deleted", target, again, slug), "emu ls")
	}
	mine := fresh.Of(slug)
	if len(mine) == 0 && !haveTasks {
		return nil, nil, sys.Refuse(fmt.Sprintf("no workspace for %s", target), "emu ls")
	}
	return mine, given, nil
}

// Remove deletes every workspace of one repo, on both routes, or nothing: each must be idle and, unless forced,
// hold no work the host lacks. The repo's named workspaces stay (D-726). Its task workspaces go with them, their quarantine marks included, but not
// even --force discards a task's unimported work, and a running task stops the removal (D-156). --archive first
// writes every one of those workspaces' branches into a directory as bundles, and then removes them as --force does,
// tasks with work included; a path it is given is not checked against the workspace's recorded identity. Once all is
// removed it exits ExitArchiveIncomplete when a bundle needs commits it does not hold (D-320).
func Remove(c *config.Config, o workspace.RmOptions) error {
	inv := inventory(c, false) // only names the target; the sizes rm prints come from the read under the lock
	printNotes(inv.Notes)
	target, slug, given, err := namedTarget(c, o.Target, o.Workspace, inv)
	if err != nil {
		return err
	}
	o.Target = target
	if given != nil && o.Archive == "" {
		if err := workspace.CheckRecorded(c, slug, *given); err != nil {
			return err
		}
	}
	lock, err := workspace.LockWorkspace(c, slug)
	if err != nil {
		return err
	}
	defer lock.Release()
	// Everything the destructive decisions use is read again now the lock is held: a session that ended after the
	// first read must not leave work the removal then deletes.
	fresh := inventory(c, true)
	printNotes(fresh.Notes)
	haveTasks := len(workspace.TasksOf(c, slug)) > 0
	mine, given, err := lockedTarget(o.Target, slug, fresh, haveTasks)
	if err != nil {
		return err
	}
	idle, err := removableIdle(c, mine, lock, o.Force, given)
	if err != nil {
		return err
	}
	plan, err := confirmRemoval(c, o, slug, given, mine)
	if err != nil {
		return err
	}
	defer plan.Release()
	var incomplete []string
	if o.Archive != "" {
		if incomplete, err = archiveWorkspaces(c, o.Archive, o.Target, mine, idle, plan); err != nil {
			return err
		}
	}
	archive := transcripts.OwnerOf(c, slug) // before a task's record, which names its repo, goes
	if err := removeTasks(plan); err != nil {
		return err
	}
	if err := removeWorkspaces(c, mine, idle); err != nil {
		return err
	}
	if inv.Complete {
		workspace.DropRecords(c, slug)
	}
	fmt.Printf("reclaimed %s\n", workspace.Reclaimed(mine))
	fmt.Print(keptTranscripts(c, archive))
	return archiveIncomplete(incomplete)
}

// removeWorkspaces deletes each of mine, idle as idle says, and says so.
func removeWorkspaces(c *config.Config, mine []workspace.Info, idle []workspace.Idle) error {
	for i, w := range mine {
		if err := deleteWorkspace(c, w, idle[i]); err != nil {
			return sys.Errorf("cannot remove %s: %v", w, err)
		}
		fmt.Printf("removed %s (%s)\n", w, w.SizeText())
	}
	return nil
}

// removableIdle proves each of mine idle under lock and, without force, holding no work the host lacks (rmRemovable).
func removableIdle(c *config.Config, mine []workspace.Info, lock *workspace.Lock, force bool, given *repopkg.Path) ([]workspace.Idle, error) {
	idle := make([]workspace.Idle, len(mine))
	for i, w := range mine {
		var err error
		if idle[i], err = idleFor(c, w, lock); err != nil {
			return nil, err
		}
		if force {
			continue
		}
		if err := rmRemovable(c, w, workOf(context.Background(), c, w, given), given); err != nil {
			return nil, err
		}
	}
	return idle, nil
}

// rmRemovable is rm's work check of w without --force. Work in a workspace whose record names another repository
// than the one now at its path cannot be imported, so that refusal names --archive instead of emu import (D-320).
func rmRemovable(c *config.Config, w workspace.Info, s workspace.WorkState, given *repopkg.Path) error {
	err := workspace.Removable(w, s, false, sys.Rerun("--force"))
	if err == nil || !s.Importable() {
		return err
	}
	root, why := sourceOf(w, given)
	if why != "" {
		return err
	}
	other, oerr := workspace.OtherRepo(c, w.Slug, root)
	if oerr != nil || other == "" {
		return err
	}
	return otherRepoRefusal(w, s, other)
}

// otherRepoRefusal is rm's refusal of w, which holds work s of the repository at other that emu import cannot bring
// into the one there now.
func otherRepoRefusal(w workspace.Info, s workspace.WorkState, other string) error {
	return sys.Refuse(fmt.Sprintf("%s holds work (%s) from a different repository than the one now at %s\n"+
		"  emu import cannot bring it back\n  --archive DIR saves it as a bundle first; --force deletes it", w, s, other),
		sys.Rerun("--archive", "<dir>"))
}

// confirmRemoval plans the repo's task workspaces' removal, which refuses while one runs or, unless archived, holds
// unimported work, and settles the question for them and mine before any of it goes. The caller releases the plan.
func confirmRemoval(c *config.Config, o workspace.RmOptions, slug repopkg.Slug, given *repopkg.Path, mine []workspace.Info) (*workspace.TaskRemoval, error) {
	plan, err := workspace.PlanTaskRemoval(c, slug, taskDrivers{c: c, root: givenOrZero(given)}, o.Archive != "")
	if err != nil {
		return nil, err
	}
	names := namesWithTasks(mine, plan.Tasks())
	if err := confirmDestroy(o.Force, fmt.Sprintf("Delete %s (%s)? Their clones and HOMEs (logins, caches) go with them.", names, workspace.Reclaimed(mine)),
		"emu rm deletes "+names); err != nil {
		plan.Release()
		return nil, err
	}
	return plan, nil
}

// namesWithTasks lists ws and then the tasks, for the question rm asks.
func namesWithTasks(ws []workspace.Info, tasks []workspace.Task) string {
	parts := []string{}
	if len(ws) > 0 {
		parts = append(parts, workspaceNames(ws))
	}
	for _, t := range tasks {
		parts = append(parts, "task "+t.Name.String()+" ("+t.Slug.String()+")")
	}
	return strings.Join(parts, ", ")
}

// removeTasks removes the planned task workspaces and says so; the error names each that stayed.
func removeTasks(plan *workspace.TaskRemoval) error {
	var failed error
	for _, r := range plan.Remove() {
		if r.Err != nil {
			failed = errors.Join(failed, sys.Errorf("cannot remove task %s (workspace %s): %v", r.Task.Name, r.Task.Slug, r.Err))
			continue
		}
		fmt.Printf("removed task %s (%s)\n", r.Task.Name, r.Task.Slug)
	}
	return failed
}

// givenOrZero is the repo path rm was given, or the zero Path when it named a workspace.
func givenOrZero(p *repopkg.Path) repopkg.Path {
	if p == nil {
		return repopkg.Path{}
	}
	return *p
}

// workspaceNames lists ws for a question or refusal.
func workspaceNames(ws []workspace.Info) string {
	names := make([]string, len(ws))
	for i, w := range ws {
		names[i] = w.String()
	}
	return strings.Join(names, ", ")
}

// keptForWork starts the reason gc keeps a workspace for the work in it.
const keptForWork = "unimported work: "

// GC reports, or with --delete removes, the workspaces the policy selects that are idle and hold no work the host
// lacks. Anything else is kept and listed with the reason. The same goes for the files of archived transcripts older
// than the policy's transcript_max_age. --delete also prunes the Go module proxy's cache.
func GC(c *config.Config, o workspace.GCOptions) error {
	inv := inventory(c, true)
	printNotes(inv.Notes)
	now := time.Now()
	old, failed := agedTranscripts(c, now)
	if err := confirmGC(inv.WS, old, o, now); err != nil {
		return err
	}
	var taken []workspace.Info
	doc := workspace.NewGCDoc(o.Delete)
	left := map[repopkg.Slug]int{}
	for _, w := range inv.WS {
		left[w.Slug]++
	}
	for _, w := range inv.WS {
		if !o.Policy.Selects(w, now) {
			continue
		}
		// Dropping the records with the slug's last workspace happens inside collect, under its locks.
		kept, err := collect(c, w, o, now, left[w.Slug] == 1 && inv.Complete)
		line, took := workspace.GCLine(w, kept, err, o.Delete, now)
		if o.JSON {
			doc.Add(w, kept, err, took)
		} else {
			fmt.Print(line)
			if strings.HasPrefix(kept, keptForWork) {
				if _, gone := sourceOf(w, nil); gone != "" {
					fmt.Println(sys.TryLine(removeOrphan(w.Slug)))
				}
			}
		}
		if err != nil {
			failed = sys.Errorf("some workspaces could not be removed")
		}
		if !took {
			continue
		}
		taken = append(taken, w)
		left[w.Slug]--
	}
	anyOld, err := gcTranscripts(c, old, o, &doc, now)
	failed = errors.Join(failed, err)
	if !o.JSON {
		printGCSummary(taken, o.Delete, anyOld)
	}
	failed = errors.Join(failed, gcPrune(c, o, &doc, now))
	if o.JSON {
		failed = errors.Join(failed, sys.WriteJSON(os.Stdout, doc))
	}
	return failed
}

// printGCSummary is gc's closing line. With no workspace taken, old transcripts alone still ask for --delete, and
// their own lines have said what it did.
func printGCSummary(taken []workspace.Info, del, anyOld bool) {
	switch {
	case len(taken) > 0 || !anyOld:
		fmt.Print(workspace.GCSummary(taken, del))
	case !del:
		fmt.Println("rerun with --delete to remove them")
	}
}

// gcPrune is --delete's last step, the Go module cache's pruning, reported on stdout or, with --json, in doc; it does
// nothing without --delete.
func gcPrune(c *config.Config, o workspace.GCOptions, doc *workspace.GCDoc, now time.Time) error {
	if !o.Delete {
		return nil
	}
	pruned, err := pruneGoModCache(c, now)
	if o.JSON {
		doc.GoModCache = pruned
	} else if pruned != nil {
		fmt.Printf("pruned the Go module cache: %d files (%s)\n", pruned.Files, sys.Size(pruned.Bytes).Short())
	}
	return err
}

// pruneGoModCache bounds the Go module proxy's cache, as the proxy does after every write (DECISIONS D-111): least
// recently used first, to goproxy.DefaultCap.
func pruneGoModCache(c *config.Config, now time.Time) (*workspace.GCPrunedDoc, error) {
	got, err := goproxy.Prune(proxy.GoModCacheDir(c), goproxy.DefaultCap, now)
	if err != nil {
		return nil, sys.Errorf("pruning the Go module cache: %v", err)
	}
	if got.Files == 0 {
		return nil, nil
	}
	return &workspace.GCPrunedDoc{Files: got.Files, Bytes: got.Bytes}, nil
}

// confirmGC settles --delete before anything goes: nothing is asked when no workspace matches and no transcript is
// old, or gc only reports.
func confirmGC(all []workspace.Info, old oldTranscripts, o workspace.GCOptions, now time.Time) error {
	if !o.Delete {
		return nil
	}
	var picked []workspace.Info
	for _, w := range all {
		if o.Policy.Selects(w, now) {
			picked = append(picked, w)
		}
	}
	var questions, effects []string
	if len(picked) > 0 {
		questions = append(questions, fmt.Sprintf("Delete the idle workspaces among %s (%s) that hold no unimported work?", workspaceNames(picked), workspace.Reclaimed(picked)))
		effects = append(effects, workspaceNames(picked)+" if idle")
	}
	if total := old.removable(); total.Snapshots > 0 {
		files := fmt.Sprintf("the archived transcript files older than %s (%s)", old.maxAgeText, transcripts.Usage{Snapshots: total.Snapshots, Size: total.Size})
		questions = append(questions, "Delete "+files+"? No session could change that copy.")
		effects = append(effects, files)
	}
	if len(questions) == 0 {
		return nil
	}
	return confirmDestroy(o.Force, strings.Join(questions, " "), "emu gc --delete deletes "+strings.Join(effects, ", and "))
}

// collect is gc for one workspace: the reason it is kept, or "" once it is removed (only reported without --delete).
// w is as gc listed it, so its record is read again with the lock held. drop says w is its slug's last workspace, whose
// records go with it.
func collect(c *config.Config, w workspace.Info, o workspace.GCOptions, now time.Time, drop bool) (kept string, err error) {
	lock, err := workspace.LockWorkspace(c, w.Slug)
	var live workspace.LiveError
	if errors.As(err, &live) {
		return "in use", nil
	}
	if err != nil {
		return "", err
	}
	defer lock.Release()
	idle, err := idleFor(c, w, lock)
	if errors.As(err, &live) {
		return "in use", nil
	}
	if err != nil {
		return "", err
	}
	w = workspace.Refresh(c, w)
	switch {
	case w.Quarantined:
		return "quarantined", nil
	case !o.Policy.Selects(w, now):
		return "used since it was listed", nil
	}
	if st := workOf(context.Background(), c, w, nil); !st.Clean() {
		return keptForWork + st.String(), nil
	}
	if !o.Delete {
		return "", nil
	}
	quarantined, err := workspace.RemoveUnquarantined(c, w, func() error { return deleteWorkspace(c, w, idle) }, drop)
	if quarantined {
		return "quarantined", nil
	}
	return "", err
}
