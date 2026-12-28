package vm

import (
	"context"
	"errors"
	"io/fs"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/workspace"
)

// What emu setup and emu upgrade ask of the VM routes to choose their steps, beyond emu doctor's checks.

// HasBuildBundle reports whether vm_dir holds a build bundle that a build VM of this emu can clone. Without one, emu vm
// golden linux comes before emu build.
func HasBuildBundle(c *config.Config) bool {
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil {
		return false
	}
	b, err := newestBuildBundle(images{dir: p.VMDir})
	return err == nil && b != "" && checkVsock(b) == nil
}

// PFHelperInstalled reports whether emu vm install has run on this host, whatever version of vm-pf it installed.
func PFHelperInstalled() bool { return exists(helperPath) }

// UnexportedClone is a stopped session's clone whose work no export brought into the store.
type UnexportedClone struct {
	Workspace workspace.Info
	// Clone is the clone's path, or why it cannot be looked at when Away.
	Clone string
	Away  bool
	// Unrecorded says that the store has no record of the session's start: it was killed before its workspace was in, or
	// an emu that kept no such record ran it. This emu's reaper deletes such a clone.
	Unrecorded bool
}

// UnexportedClones are the clones of both VM routes that hold, or may hold, work the store lacks.
func UnexportedClones(ctx context.Context, c *config.Config) ([]UnexportedClone, error) {
	return unexportedClones(ctx, c, New(c), NewLinux(c))
}

func unexportedClones(ctx context.Context, c *config.Config, ds ...*Driver) ([]UnexportedClone, error) {
	tasks := workspace.LoadTasks(c)
	var out []UnexportedClone
	for _, d := range ds {
		ws, _, err := d.Inventory(ctx, false)
		if err != nil {
			return nil, err
		}
		for i, w := range ws {
			ws[i] = workspace.Refresh(c, w)
		}
		for _, w := range workspace.WithOwners(ws, tasks) {
			sc, err := d.clonesFor(w.Slug)
			if err != nil {
				return nil, err
			}
			for _, p := range sc.leftover {
				out = append(out, UnexportedClone{Workspace: w, Clone: p})
			}
			for _, p := range sc.discard {
				out = append(out, UnexportedClone{Workspace: w, Clone: p, Unrecorded: true})
			}
			if sc.away != "" {
				out = append(out, UnexportedClone{Workspace: w, Clone: sc.away, Away: true})
			}
		}
	}
	return out, nil
}

// MacGoldenStale reports whether emu vm golden provision would replace the host's newest macOS golden: one of its
// inputs changed, such as emu's guest scripts, an agent CLI's pin or the host's Xcode. A host with no macOS golden has
// none to replace. It boots nothing.
func MacGoldenStale(ctx context.Context, c *config.Config) (bool, error) {
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil {
		return false, err
	}
	gs, err := images{dir: p.VMDir}.goldens()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if len(gs) == 0 {
		return false, nil
	}
	e, err := loadEnv(c)
	if err != nil {
		return false, err
	}
	return e.goldenStale(ctx, gs)
}

// goldenStale is MacGoldenStale over the goldens gs, judged as runProvision judges them.
func (e *env) goldenStale(ctx context.Context, gs []string) (bool, error) {
	admin, err := e.keys.readAdminUser()
	if err != nil {
		return false, err
	}
	in, err := e.inputs(ctx, admin)
	if err != nil {
		return false, err
	}
	return withDigest(gs, in.digest()) == "", nil
}
