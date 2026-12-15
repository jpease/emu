// Package driver is the interface between the workflow and a backend, the Registry that picks one, and the
// helpers the backends share.
package driver

import (
	"context"
	"errors"
	"io"

	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/login"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/siblings"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// StageKeyFiles writes the files the held keys ks give a session whose forwarder is at url (omp's models.yml)
// into dir, the session's staged login directory, before the route delivers it. A key with files comes from a shared
// login, so dir exists whenever there are files.
func StageKeyFiles(dir string, ks tool.HeldKeys, url string) error {
	files := ks.SessionFiles(url)
	if len(files) == 0 {
		return nil
	}
	if dir == "" {
		return sys.Errorf("%s needs a staged login directory for its files", ks.Names())
	}
	return login.Stage(dir, files)
}

// Defaults are a backend's run defaults that policy show prints when no flag or policy sets them.
type Defaults struct {
	Mem sys.Mem
	Shm sys.Mem // 0: not enforced on this route
}

// SeedSpec is what a session needs in the workspace before the tool starts.
type SeedSpec struct {
	Root   repo.Path
	Slug   repo.Slug
	Branch *repo.BranchName // seed from this branch instead of the checked-out one; ignored once seeded
	Base   *repo.BranchName // the policy's base: bundled by a seed and written as refs/remotes/origin/<base>
	// BaseFrom is what named Base, which a seed's refusal of a base the host lacks names: "" or repo.BaseFromPolicy
	// for the policy's base key, repo.BaseFromOriginHead for a task's default trunk (D-330).
	BaseFrom string
	Include  []repo.IncludePath // policy include and --include paths, copied after the seed
	Context  []repo.IncludePath // the policy's context paths, refreshed at every session start (container route)
	// HomeSeed is the policy's home_seed, checked on the host: written into HOME fresh at every session start.
	HomeSeed homeseed.Seed
	// Siblings is the policy's siblings key, checked on the host: copied read-only outside the workspace and HOME at
	// every session start, at the repo root's own relative position.
	Siblings siblings.Plan
}

// Session is one resolved emu run, after flags and policy.
type Session struct {
	Opts *RunOptions
	Slug repo.Slug
	// GitHubContext is the host directory emu run staged --issue, --pr and --issues into, which the container
	// route mounts read-only at ghctx.SessionDir; "" for none.
	GitHubContext string
	// Login is the host directory emu run staged the tool's shared login files into (#181, login.Stage): an access
	// token, never a refresh token or the store. The container route mounts it read-only at /emu-login, the macOS VM
	// route installs it root-owned at /private/var/emu-login, and both link the files into HOME. "" for none.
	Login string
	// LoginKey is the shared login's access token when the key forwarder holds it instead of the session (omp's
	// ChatGPT login): the route's forwarder holds it beside any env-file key, and the files that point the tool
	// at the forwarder go into Login (StageKeyFiles). nil for none.
	LoginKey *tool.HeldKey
	// Publish is the session's published ports on its leased address (emu run --publish, policy publish); the zero
	// value for none. The backend stops publishing them when the session ends.
	Publish Published
	// MCP is the session's MCP gateway as emu run decided it (docs/design-mcp-gateway.md, section 5); nil when the
	// repo's policy enables no server with a valid login. The backend starts the gateway, points the tool at it and
	// stops it when the session ends.
	MCP *mcprun.Plan
	// Notes takes the session's id, address and image before the tool starts, and why the backend ended it; nil
	// records nothing.
	Notes *SessionNotes
	// Precheck is the host policy of the session's import pre-check (#281, PrecheckFor): the backend delivers the
	// helper for its platform with it, read-only. nil: no pre-check.
	Precheck *importer.PrecheckPolicy
}

// StatusJob asks for one workspace's unimported work.
type StatusJob struct {
	Slug     repo.Slug
	Patterns []string // build-output patterns that are not work
	Haves    []string // host commits, see haves
}

// Scope selects what Destroy removes.
type Scope int

const (
	ScopeClone Scope = iota // the clone only (--fresh); HOME and logins stay
	ScopeAll                // clone and HOME (rm, gc --delete, --fresh over another repository's workspace)
	ScopeHome               // HOME only (clean --home); the clone stays
)

// ErrNoClone is Export's answer when its backend holds no clone of the slug; Import then exports from the next
// backend in Registry.exportOrder.
var ErrNoClone = errors.New("no clone")

// Driver is one backend: where a repo's workspace lives and its sessions run. The workflow (Run, Import, Sync, ls,
// rm, gc, clean, reap, policy show) keeps policy, the per-repo lock, records and the host half of import, and calls
// a Driver for everything else.
type Driver interface {
	Kind() workspace.Kind
	Defaults() Defaults

	// Doctor refuses unless a session on repo can start now, including the --min-free floor on the disk the
	// session writes to. It never falls back to another backend.
	Doctor(ctx context.Context, repo repo.Path, minFree sys.Size) error

	// Inventory lists this backend's workspaces and the names of its emu storage that belongs to no workspace;
	// (nil, nil, nil) when the backend is not set up on this host. Its error says which backend was not listed.
	// Sizes may be costly to measure: only with needSizes must each workspace's Size and Sized be set; otherwise a
	// backend may leave them unmeasured (Sized false).
	Inventory(ctx context.Context, needSizes bool) ([]workspace.Info, []string, error)

	// Live names what is still using slug's workspace beyond the per-repo lock (running containers).
	Live(ctx context.Context, slug repo.Slug) ([]string, error)

	Seed(ctx context.Context, idle workspace.Idle, s SeedSpec) error
	// Sync fetches src into the workspace's clone under refs/host/ (emu sync), or queues it for the next session.
	// With reset, a commit src holds ("" for none), the clone's checked-out branch is then reset to it (emu task send
	// --base, D-300).
	Sync(ctx context.Context, idle workspace.Idle, repo repo.Path, src repo.SeedSource, reset string) error

	// Run runs one session to its end and returns the tool's exit status. err is set only when the tool never
	// started. The backend enforces the session's caps.
	Run(ctx context.Context, idle workspace.Idle, s Session) (rc int, err error)

	// Export writes job.bundle() from the workspace, capped at job.limit; errNoClone when this backend holds no
	// clone of job.slug.
	Export(ctx context.Context, idle workspace.Idle, job importer.ExportJob) error

	// ExportLFS writes to w a tar of the Git LFS objects named by oids (sha256, lowercase hex) that slug's clone
	// holds, each named aa/bb/<oid> as in .git/lfs/objects; objects it lacks are left out. emu import calls it after
	// Export, with the workspace still idle, and checks each entry against the pointer that names it (D-185).
	ExportLFS(ctx context.Context, slug repo.Slug, oids []string, w io.Writer) error

	// Verify runs job's command (the repo's policy verify) against one imported commit inside this backend's
	// boundary, with emu's read-only registry proxy as its only network (D-181), and returns its result. It never runs
	// anything on the host. A backend that cannot run it returns job.NotRun with the reason, so the owner sees the
	// branch was not verified.
	Verify(ctx context.Context, job importer.VerifyJob) importer.VerifyResult

	// Status runs each job's status probe; one run per job, in order. An error means none could run and says why.
	Status(ctx context.Context, jobs []StatusJob) ([]workspace.ProbeRun, error)

	// Size is what Clean with the same languages and caches would free.
	Size(ctx context.Context, slug repo.Slug, b repo.Build) (sys.Size, error)
	Clean(ctx context.Context, idle workspace.Idle, b repo.Build, caches bool) error
	Destroy(ctx context.Context, idle workspace.Idle, scope Scope) error

	// Reap is the backstop `emu reap` runs every 10 s from the com.emu.reap LaunchAgent.
	Reap(ctx context.Context) error
}

// Registry picks backends. For is the only place a repo's platform turns into a backend. Container is the docker
// driver, MacOS the macOS VM driver and LinuxVM the Linux VM driver (nil where there is none).
type Registry struct {
	Container, MacOS, LinuxVM Driver
	// Pinned is the route the policy's route key gives p, and whether it sets one; nil: no key. An unreadable or
	// invalid policy is an error, never a fall back to detection, which could pick the wrong route's workspace.
	Pinned func(p repo.Path) (repo.Route, bool, error)
	// LinuxVMRoute is the route switch (D-400): whether the Linux route runs its sessions in Linux VMs (LinuxVM) instead
	// of containers. nil is off.
	LinuxVMRoute func() (bool, error)
}

// For is the backend a session on p takes: --force-linux (forceLinux) wins, then the policy's route key, then
// detection (MacOS for Apple-platform repos). Every caller goes through it, so a repo never splits across routes. ctx
// is the trace parent of detection's git. The Linux route is Container, or LinuxVM with the route switch on.
func (r Registry) For(ctx context.Context, p repo.Path, forceLinux bool) (Driver, error) {
	if forceLinux {
		return r.linux()
	}
	route, ok, err := r.pinned(p)
	if err != nil {
		return nil, err
	}
	if !ok {
		route = repo.RouteOf(ctx, p.String())
	}
	if route == repo.RouteApple {
		return r.MacOS, nil
	}
	return r.linux()
}

// linux is the Linux route's backend: LinuxVM while the route switch is on, else Container.
func (r Registry) linux() (Driver, error) {
	if r.LinuxVM == nil || r.LinuxVMRoute == nil {
		return r.Container, nil
	}
	on, err := r.LinuxVMRoute()
	if err != nil {
		return nil, err
	}
	if on {
		return r.LinuxVM, nil
	}
	return r.Container, nil
}

func (r Registry) pinned(p repo.Path) (repo.Route, bool, error) {
	if r.Pinned == nil {
		return repo.RouteLinux, false, nil
	}
	return r.Pinned(p)
}

// All is every backend, in the order ls lists them. The Linux VM backend is listed whether the route switch is on or
// not, so its workspaces stay listed, imported, cleaned and reaped once it is turned off.
func (r Registry) All() []Driver {
	if r.LinuxVM == nil {
		return []Driver{r.Container, r.MacOS}
	}
	return []Driver{r.Container, r.MacOS, r.LinuxVM}
}

// Of is the backend that listed a workspace of kind k.
func (r Registry) Of(k workspace.Kind) Driver {
	for _, d := range r.All() {
		if d.Kind() == k {
			return d
		}
	}
	panic("emu: no backend of kind " + string(k))
}

// ExportOrder is the backends emu import tries for p: its own, then the container backend, then, for a repo on the
// Linux route, the Linux VM backend, which holds its workspace when the route switch was on at its last session.
func (r Registry) ExportOrder(p repo.Path) ([]Driver, error) {
	d, err := r.For(context.Background(), p, false)
	if err != nil {
		return nil, err
	}
	out := []Driver{d}
	if d != r.Container {
		out = append(out, r.Container)
	}
	if r.LinuxVM != nil && d != r.MacOS && d != r.LinuxVM {
		out = append(out, r.LinuxVM)
	}
	return out, nil
}
