package emu

import (
	"context"
	"fmt"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

type CleanOptions struct {
	target string // repo path or workspace name
	caches bool
	home   bool               // delete HOME instead of build output
	force  bool               // do not ask before deleting
	langs  []repo.Lang        // none: the repo's detected languages
	name   repo.WorkspaceName // --workspace: this named workspace of the repo target, a path
}

// ParseClean parses [--home | --caches | --lang NAME[,NAME]...] [--force] [--workspace NAME] [repo|workspace], flags in
// any position.
func ParseClean(args []string) (CleanOptions, error) {
	args, name, err := repo.TakeWorkspace(args, nil)
	if err != nil {
		return CleanOptions{}, err
	}
	o, err := parseClean(args)
	o.name = name
	return o, err
}

// parseClean is ParseClean without --workspace.
func parseClean(args []string) (CleanOptions, error) {
	o := CleanOptions{target: "."}
	var pos []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--caches":
			o.caches = true
		case a == "--home":
			o.home = true
		case a == "--force":
			o.force = true
		case a == "--lang":
			if i+1 >= len(args) {
				return CleanOptions{}, sys.UsageError{Msg: "--lang needs a value"}
			}
			i++
			langs, err := repo.ParseLangs(args[i])
			if err != nil {
				return CleanOptions{}, err
			}
			o.langs = langs
		case sys.IsHelp(a):
			return CleanOptions{}, sys.UsageError{Help: true}
		case strings.HasPrefix(a, "-"):
			return CleanOptions{}, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) > 1 {
		return CleanOptions{}, sys.UsageError{}
	}
	if o.home && (o.caches || o.langs != nil) {
		return CleanOptions{}, sys.UsageError{Msg: "--home deletes all of HOME; it takes no --caches or --lang"}
	}
	if len(pos) == 1 {
		o.target = pos[0]
	}
	return o, nil
}

// buildFor is the build output to clean w for: the named languages' (root-anchored), else the repo's it was seeded
// from, each with the policy's build_output for that repo when the repo is known.
func buildFor(w workspace.Info, given *repo.Path, named []repo.Lang, p *policy.Policy) (repo.Build, error) {
	src, why := sourceOf(w, given)
	var extra []string
	if why == "" {
		extra = p.Repo(src.String()).BuildOutput
	}
	if len(named) > 0 {
		return repo.NewBuild(named, extra), nil
	}
	if why != "" {
		return repo.Build{}, sys.Errorf("cannot tell which languages %s uses (%s); name them with --lang", w, why)
	}
	b := repo.BuildOf(context.Background(), src.String(), extra)
	if b.Empty() {
		return repo.Build{}, sys.Errorf("no known language or policy build_output in %s; name a language with --lang", src)
	}
	return b, nil
}

// confirmClean settles the deletion in ws before any of it goes; for --home it names what the HOME holds.
func confirmClean(o CleanOptions, ws []workspace.Info) error {
	if o.home {
		return confirmDestroy(o.force, fmt.Sprintf("Delete the HOME of %s? Its logins, tool settings, shell history and dependency caches go; the clone stays.", workspaceNames(ws)),
			fmt.Sprintf("emu clean --home deletes the HOME of %s (logins, tool settings, caches)", workspaceNames(ws)))
	}
	what := "build output"
	if o.caches {
		what += " and dependency caches"
	}
	return confirmDestroy(o.force, fmt.Sprintf("Delete the %s of %s?", what, workspaceNames(ws)),
		fmt.Sprintf("emu clean deletes the %s of %s", what, workspaceNames(ws)))
}

// Clean deletes build output (and with --caches dependency caches) from one repo's workspaces on every backend, or
// nothing: each must be idle. The clone and its commits, logins and tool config stay; the next session rebuilds.
// With --home it deletes the HOME instead (logins, tool config, caches, everything an earlier session left there)
// and keeps the clone; the next session starts with a new HOME.
func Clean(c *config.Config, o CleanOptions) error {
	inv := inventory(c, false) // only names the target; the sizes clean prints come from the reads after the lock
	printNotes(inv.Notes)
	target, slug, _, err := namedTarget(c, o.target, o.name, inv)
	if err != nil {
		return err
	}
	o.target = target
	lock, err := workspace.LockWorkspace(c, slug)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := workspace.RefuseQuarantined(c, slug); err != nil {
		return err
	}
	// Read again under the lock, as Remove does: the idle and build decisions use this read.
	fresh := inventory(c, !o.home) // the build-output path prints sizes; --home prints none
	printNotes(fresh.Notes)
	mine, given, err := lockedTarget(o.target, slug, fresh, false)
	if err != nil {
		return err
	}
	idle, builds, err := planClean(c, o, mine, given, lock)
	if err != nil {
		return err
	}
	if err := confirmClean(o, mine); err != nil {
		return err
	}
	reg := Drivers(c)
	if o.home {
		return cleanHome(c, reg, slug, mine, idle)
	}
	for i, w := range mine {
		if err := reg.Of(w.Kind).Clean(context.Background(), idle[i], builds[i], o.caches); err != nil {
			return sys.Errorf("cannot clean %s: %v", w, err)
		}
	}
	after := inventory(c, true).Of(slug)
	for _, w := range mine {
		now := "?"
		for _, a := range after {
			if a.Kind == w.Kind {
				now = a.SizeText()
			}
		}
		fmt.Printf("cleaned %s (%s -> %s)\n", w, w.SizeText(), now)
	}
	return nil
}

// cleanHome deletes the HOME of each of slug's idle workspaces, then what the host keeps about that HOME.
func cleanHome(c *config.Config, reg driver.Registry, slug repo.Slug, ws []workspace.Info, idle []workspace.Idle) error {
	for i, w := range ws {
		if err := reg.Of(w.Kind).Destroy(context.Background(), idle[i], driver.ScopeHome); err != nil {
			return sys.Errorf("cannot delete the HOME of %s: %v", w, err)
		}
		fmt.Printf("deleted the HOME of %s; the next session starts with a new one\n", w)
	}
	return workspace.ResetHome(c, slug)
}

// planClean proves each of ws idle and, unless --home, settles the build output to delete in it.
func planClean(c *config.Config, o CleanOptions, ws []workspace.Info, given *repo.Path, lock *workspace.Lock) ([]workspace.Idle, []repo.Build, error) {
	p, err := policy.Load(c)
	if err != nil {
		return nil, nil, err
	}
	idle := make([]workspace.Idle, len(ws))
	builds := make([]repo.Build, len(ws))
	for i, w := range ws {
		if idle[i], err = idleFor(c, w, lock); err != nil {
			return nil, nil, err
		}
		if o.home {
			continue
		}
		if builds[i], err = buildFor(w, given, o.langs, p); err != nil {
			return nil, nil, err
		}
	}
	return idle, builds, nil
}

// CleanTasks removes the task workspaces of the repo at root whose work the host holds, and keeps the others with the
// reason (docs/design/host-tasks.md section 4.3, D-131): one in use, quarantined, or holding work emu import has not
// brought back or that cannot be measured stays. force also removes one holding work; it is the owner's flag, which
// no task verb passes (rule R8). A removed task's imported refs, verify record and the review of an unlanded branch
// stay.
func CleanTasks(c *config.Config, root repo.Path, force bool) ([]workspace.TaskCleanup, error) {
	parent, err := repo.SlugOf(root)
	if err != nil {
		return nil, err
	}
	return workspace.CleanTasks(c, parent, taskDrivers{c: c, root: root}, force), nil
}

// TaskBackend is workspace.TaskBackend over emu's backends for the tasks of the repo at root (emu task forget, #98).
func TaskBackend(c *config.Config, root repo.Path) workspace.TaskBackend {
	return taskDrivers{c: c, root: root}
}

// taskDrivers is workspace.TaskBackend over emu's backends. Each call lists the backends again, under the task
// workspace's lock that CleanTasks holds.
type taskDrivers struct {
	c    *config.Config
	root repo.Path
}

// held is slug's workspaces on every backend; an error when a backend could not be listed.
func (d taskDrivers) held(slug repo.Slug) ([]workspace.Info, error) {
	inv := inventory(d.c, false)
	if !inv.Complete {
		return nil, sys.Errorf("cannot list every backend: %s", strings.Join(inv.Notes, "; "))
	}
	return inv.Of(slug), nil
}

func (d taskDrivers) Live(slug repo.Slug) ([]string, error) {
	ws, err := d.held(slug)
	if err != nil {
		return nil, err
	}
	var live []string
	for _, w := range ws {
		l, err := Drivers(d.c).Of(w.Kind).Live(context.Background(), slug)
		if err != nil {
			return nil, err
		}
		live = append(live, l...)
	}
	return live, nil
}

func (d taskDrivers) Work(t workspace.Task) workspace.WorkState {
	ws, err := d.held(t.Slug)
	if err != nil {
		return workspace.WorkState{Unknown: err.Error()}
	}
	var all workspace.WorkState
	root := d.root
	if root.Root == "" {
		root = repo.Path{Root: t.Repo}
	}
	for _, st := range workStates(context.Background(), d.c, ws, &root) {
		if st.Unknown != "" {
			return st
		}
		all.Commits += st.Commits
		all.Dirty = all.Dirty || st.Dirty
		all.Nested += st.Nested
	}
	return all
}

func (d taskDrivers) Destroy(idle workspace.Idle) error {
	ws, err := d.held(idle.Slug)
	if err != nil {
		return err
	}
	for _, w := range ws {
		if err := deleteWorkspace(d.c, w, idle); err != nil {
			return sys.Errorf("cannot remove %s: %v", w, err)
		}
	}
	return nil
}
