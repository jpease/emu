package vm

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// Driver is a VM backend (docs/design-vm-driver.md, section 4): one clone of the newest golden image per session,
// booted by emu-vm, reached over ssh as the guest user agent, its egress confined to the session's proxy profile by an
// ssh -R tunnel and the vm-pf anchor. Between sessions the workspace lives in the host store (store.go) and the clone
// is deleted. New's is the macOS VM route, which emu.Drivers puts in Registry.MacOS: Apple-platform repos take it by
// default. NewLinux's is the Linux VM route (platform.go, D-400), Registry.LinuxVM.
type Driver struct {
	c           *config.Config
	plat        *platform // the guest OS: macOS or linux
	fx          effects
	pfHelper    string                                                   // vm-pf as installed
	pfToken     string                                                   // the file vm-pf keeps its enable reference in while its rules are loaded; "" for none
	pfPoll      time.Duration                                            // the session's vm-pf check interval; zero is 5 s
	idLimit     time.Duration                                            // the wait for the guest's session identity; zero is sessionIDWait
	verifyLimit time.Duration                                            // a verify command's time limit; zero is the job's driver.VerifyLimit
	ensureProxy func(ctx context.Context, c *config.Config) error        // starts the shared proxy and sets its host-port variables
	reconfigure func(ctx context.Context, files map[string]string) error // applies a change to the VM slots' repo hosts (proxy.Reconfigure)
	vmTool      func(ctx context.Context, exe string) []string           // emu-vm's install and entitlement problems
	getenv      func(key string) string                                  // the proxy's host-port variables EnsureProxy set
	assets      func() (string, error)                                   // the digest of this binary's embedded assets, as emu version prints it
	pid         int                                                      // names this process's clones
}

// New is the VM driver on this host.
func New(c *config.Config) *Driver {
	d := &Driver{c: c, plat: &macOS, fx: hostEffects(), pfHelper: helperPath, pfToken: pfTokenPath,
		vmTool: emuVMProblems, getenv: os.Getenv, pid: os.Getpid(), reconfigure: proxy.Reconfigure,
		assets: func() (string, error) { return config.AssetDigest(shipped.Assets) }}
	d.ensureProxy = func(ctx context.Context, c *config.Config) error {
		return dockerdriver.EnsureProxy(ctx, c, dockerdriver.CountLive(d.LiveSessions))
	}
	return d
}

var _ driver.Driver = (*Driver)(nil)

func (d *Driver) Kind() workspace.Kind { return d.plat.kind }

// Defaults is empty for the macOS VMs, which have no built-in --mem or --cpus (DECISIONS D-043); a Linux VM gets the
// container route's memory (D-403) and, for the session's container in it, the container route's /dev/shm (D-411).
func (d *Driver) Defaults() driver.Defaults {
	if d.plat.linux {
		return driver.Defaults{Mem: linuxDefaultMem, Shm: dockerdriver.Driver{}.Defaults().Shm}
	}
	return driver.Defaults{}
}

func (d *Driver) exe() string          { return filepath.Join(d.c.ExeDir, "emu-vm") }
func (d *Driver) keys() keys           { return keys{dir: filepath.Join(d.c.ConfigDir, "vm")} }
func (d *Driver) store() store         { return newStore(d.c.StateDir, d.plat.storeDir) }
func (d *Driver) ws(s repo.Slug) wsDir { return d.store().ws(s) }

// StorePath is the directory of slug's VM workspace in the host's store (repo.tar, home.tar, the export); a session's
// clone lives in vm_dir only while it runs or awaits recovery.
func (d *Driver) StorePath(s repo.Slug) string { return string(d.ws(s)) }

// vmDir is policy.toml's vm_dir, "" when unset. It reads only the global keys, so a [repo] table cannot fail it (and
// with it the reaper's VM pass).
func (d *Driver) vmDir() (string, error) {
	p, err := policy.LoadGlobalPolicy(d.c.ConfigDir)
	if err != nil {
		return "", err
	}
	return p.VMDir, nil
}

// golden is the newest golden image in vmDir, which sessions clone, or the trial golden of that name when trial is set.
func golden(vmDir, trial string) (string, error) {
	if trial != "" {
		g := images{dir: vmDir}.golden(trialBundle(trial))
		if !exists(g) {
			return "", sys.Refuse(fmt.Sprintf("no trial golden %s in %s", trial, vmDir), "emu vm golden provision --trial "+trial)
		}
		return g, nil
	}
	gs, err := images{dir: vmDir}.goldens()
	if err != nil {
		return "", err
	}
	g := newest(gs)
	if g == "" {
		return "", sys.Refuse(fmt.Sprintf("no golden image in %s (emu vm golden provision publishes one after emu vm golden create)", vmDir), "emu vm golden create")
	}
	return images{dir: vmDir}.golden(g), nil
}

// sessionGolden is golden for a session's fresh clone: the newest golden, a macOS one refused when it lacks the
// identity daemon (#187). A Linux guest's identity comes over ssh (guest.sh session-id, D-393), which every Linux
// golden has.
func (d *Driver) sessionGolden(vmDir, trial string) (string, error) {
	g, err := d.golden(vmDir, trial)
	if err != nil {
		return g, err
	}
	if d.plat.linux {
		return g, checkGoldenImages(g)
	}
	return g, checkSessionIDGolden(g)
}

// Doctor refuses unless a session can start now (design 4.3 step 2): the proxy is up, emu-vm is installed and
// entitled, vm_dir holds a golden image (on macOS with the identity daemon, #187), the agent key and the host key pin
// exist, vm-pf answers `check`, and --min-free holds on vm_dir's volume and on the state directory's.
func (d *Driver) Doctor(ctx context.Context, p repo.Path, minFree sys.Size) error {
	if err := hostSupport(d.plat.linux); err != nil {
		return err
	}
	return d.doctor(ctx, p, minFree)
}

func (d *Driver) doctor(ctx context.Context, _ repo.Path, minFree sys.Size) error {
	vmDir, err := d.vmDir()
	if err != nil {
		return err
	}
	if err := d.beforeProxy(ctx, vmDir); err != nil {
		return err
	}
	if err := sys.InSpan(ctx, "proxy.ensure", func(ctx context.Context) error { return d.ensureProxy(ctx, d.c) }); err != nil {
		return err
	}
	problems, err := d.sessionHostProblems(ctx, vmDir)
	if err != nil {
		return err
	}
	g := ""
	if len(problems) == 0 {
		if err := sys.InSpan(ctx, "golden.session", func(context.Context) (err error) { g, err = d.sessionGolden(vmDir, ""); return err }); err != nil {
			problems = append(problems, err.Error())
		}
	}
	for _, f := range d.setUpFiles(g) {
		if !exists(f) {
			problems = append(problems, f+" is missing (run: "+d.plat.setUp+")")
		}
	}
	if rc, out := d.pfc().run(ctx, "check"); rc != 0 && rc != 3 {
		problems = append(problems, fmt.Sprintf("sudo -n %s check exited %d: %s (run: emu vm doctor)", d.pfHelper, rc, strings.TrimSpace(out)))
	}
	if len(problems) > 0 {
		return sys.Refuse("the "+d.plat.name+" VM route cannot start a session:\n  "+strings.Join(problems, "\n  "), "emu vm doctor")
	}
	return d.checkFree(vmDir, minFree)
}

// beforeProxy refuses before the proxy starts: a route that is not set up (vm_dir or its golden missing), so a repo
// that only needs another route does not wait for compose first; and on the Linux VM route, whose proxy is a VM that
// starting boots, an outdated vm-pf or sudoers rule (pfSetUp).
func (d *Driver) beforeProxy(ctx context.Context, vmDir string) error {
	if why := d.notSetUp(vmDir); why != "" {
		if d.plat.linux {
			return sys.Refuse("the Linux VM route (linux_route = \"vm\") is not set up: "+why+"\n  or turn it off: linux_route = \"container\" in policy.toml", d.plat.setUp)
		}
		return sys.Refuse("the macOS VM route is not set up: "+why+"\n  or run it in a Linux container: emu run --force-linux ...", "emu vm doctor")
	}
	if d.plat.linux {
		return d.pfSetUp(ctx)
	}
	return nil
}

// sessionHostProblems are what keeps a session from starting on the host once the proxy runs: vm_dir's checks,
// entries of another account in it, emu-vm's install and entitlement, and on the macOS VM route vm-pf's drift (the
// Linux VM route checked it before its proxy started).
func (d *Driver) sessionHostProblems(ctx context.Context, vmDir string) ([]string, error) {
	problems := vmDirProblems(vmDir, statfsInfo)
	if foreign, err := foreignEntries(vmDir); err == nil && len(foreign) > 0 {
		problems = append(problems, fmt.Sprintf("vm_dir holds entries owned by another account: %s (remove them or chown them to you)", strings.Join(foreign, ", ")))
	}
	problems = append(problems, d.vmTool(ctx, d.exe())...)
	if d.plat.linux {
		return problems, nil
	}
	hp, err := d.helperDrift(ctx)
	return append(problems, hp...), err
}

// setUpFiles are the host-side files a session needs that the golden's making wrote: the agent's key and the host key
// pin of golden ("" when there is none yet); on Linux also the admin's key.
func (d *Driver) setUpFiles(golden string) []string {
	if !d.plat.linux {
		return []string{d.agent().key, d.keys().known()}
	}
	admin, _ := d.admin()
	files := []string{d.agent().key, admin.key}
	if golden != "" {
		files = append(files, d.goldenKnown(golden))
	}
	return files
}

// checkFree refuses when vm_dir's volume or the state directory's holds less than minFree.
func (d *Driver) checkFree(vmDir string, minFree sys.Size) error {
	for _, p := range []sys.DiskProbe{
		{Where: "vm_dir's volume (" + vmDir + ")", Free: func() (sys.Size, error) { return d.fx.free(vmDir) }},
		{Where: "the state directory's volume (" + d.c.StateDir + ")", Free: func() (sys.Size, error) { return d.fx.free(d.c.StateDir) }},
	} {
		if err := p.Check(minFree); err != nil {
			return err
		}
	}
	return nil
}

// helperDrift names the installed vm-pf when it is missing or differs from the copy this binary ships, the comparison
// emu vm doctor makes: a session must not run on a root helper older than the binary.
func (d *Driver) helperDrift(ctx context.Context) (_ []string, err error) {
	_, span := sys.StartSpan(ctx, "helper.drift")
	defer func() { span.End(err) }()
	shippedPath := filepath.Join(d.c.Root, shippedDir, helperName)
	sh, err := driver.FileDigest(shippedPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", shippedPath, err)
	}
	in, err := driver.FileDigest(d.pfHelper)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", d.pfHelper, err)
	}
	drift := driver.HelperDrift([]driver.HelperPair{{Name: d.pfHelper, Installed: in, Shipped: sh}})
	for i := range drift {
		drift[i] += " (run: emu vm install)"
	}
	return drift, nil
}

// pfSetUp refuses, naming emu vm install, when the installed vm-pf is not this emu's or sudo does not grant exactly its
// commands, `vm-pf proxy` among them (DECISIONS D-466): the Linux VM route's doctor checks it before it boots the proxy
// VM.
func (d *Driver) pfSetUp(ctx context.Context) error {
	problems, err := d.helperDrift(ctx)
	if err != nil {
		return err
	}
	list, err := pfGrants(ctx, d.fx.r)
	if err != nil {
		problems = append(problems, err.Error())
	} else {
		problems = append(problems, grantProblems(parseSudoList(list))...)
	}
	if len(problems) == 0 {
		return nil
	}
	return sys.Refuse("the vm-pf setup is not this emu's:\n  "+strings.Join(problems, "\n  "), "emu vm install")
}

// Inventory lists the store's workspaces and what the store and vm_dir hold that belongs to no workspace: the entries
// of vm_dir/sessions that are no clone, and the scratch bundles a provision or doctor made, which `emu vm golden ls`
// lists with their state. A workspace with an unexported clone is not sized: what the clone holds is unknown until it is
// recovered. Sizing a store is a directory read, so needSizes is ignored.
func (d *Driver) Inventory(_ context.Context, _ bool) ([]workspace.Info, []string, error) {
	fail := func(err error) ([]workspace.Info, []string, error) {
		return nil, nil, sys.Errorf("%s VM workspaces not listed: %v", d.plat.name, err)
	}
	slugs, others, err := d.store().slugs()
	if err != nil {
		return fail(err)
	}
	vmDir, err := d.vmDir()
	if err != nil {
		return fail(err)
	}
	cl, strays, err := d.clones(vmDir).list()
	if err != nil {
		return fail(err)
	}
	others = append(others, strays...)
	if !d.plat.linux { // the scratch bundles are vm_dir's, listed once
		scratch, err := scratchPaths(vmDir)
		if err != nil {
			return fail(err)
		}
		others = append(others, scratch...)
	}
	for s := range cl {
		if !slices.Contains(slugs, s) {
			slugs = append(slugs, s)
		}
	}
	if len(slugs) == 0 && len(others) == 0 {
		return nil, nil, nil
	}
	var out []workspace.Info
	for _, s := range slugs {
		w := d.ws(s)
		info := workspace.Info{Kind: d.plat.kind, Slug: s, Sized: true}
		if exists(string(w)) {
			m, err := w.readMeta()
			if err != nil {
				return fail(err)
			}
			if info.Size, info.LastUsed, err = w.size(); err != nil {
				return fail(err)
			}
			info.Repo = m.Repo
		}
		sc, err := d.slugClones(s, cl[s])
		if err != nil {
			return fail(err)
		}
		info.Sized = len(sc.leftover) == 0
		out = append(out, info)
	}
	return out, others, nil
}

// scratchPaths are the scratch bundles in vmDir, which `emu vm golden ls` lists too; none when vm_dir is unset or absent.
func scratchPaths(vmDir string) ([]string, error) {
	if vmDir == "" {
		return nil, nil
	}
	im := images{dir: vmDir}
	names, err := im.scratches()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	paths := make([]string, len(names))
	for i, n := range names {
		paths[i] = im.golden(n)
	}
	return paths, nil
}

// Live names the clones of slug whose VM is still running: emu-vm holds the bundle's lock until it has exited.
func (d *Driver) Live(_ context.Context, slug repo.Slug) ([]string, error) {
	sc, err := d.clonesFor(slug)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(sc.live))
	for i, c := range sc.live {
		names[i] = "VM " + filepath.Base(c)
	}
	return names, nil
}

// LiveSessions is the number of VMs running now that emu booted, over every workspace of either OS: the session clones
// of both VM routes and the provision, doctor and verify scratch bundles (scratch.go) whose bundle lock emu-vm still
// holds. The proxy counts them (with the container sessions' networks) before it restarts, since a restart drops a
// VM's tunnel. A scratch bundle whose lock is free (a stray) is not live.
func (d *Driver) LiveSessions(_ context.Context) (int, error) {
	vmDir, err := d.vmDir()
	if err != nil {
		return 0, err
	}
	var bundles []string
	for _, p := range []*platform{&macOS, &linux} {
		all, _, err := p.clones(vmDir).list()
		if err != nil {
			return 0, err
		}
		for _, bs := range all {
			bundles = append(bundles, bs...)
		}
	}
	m := images{dir: vmDir}
	names, err := m.scratches()
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	for _, n := range names {
		bundles = append(bundles, m.golden(n))
	}
	live := 0
	for _, b := range bundles {
		held, err := lockHeld(b)
		if err != nil {
			return 0, err
		}
		if held {
			live++
		}
	}
	return live, nil
}

// Seed writes, host side only, what the next session needs that the store does not hold (design 4.3 step 3): the
// seed bundle (with the policy's base) when the store has no workspace for the slug, and each time the include tar,
// the context refresh and the home_seed refresh. The guest applies them at the session's start.
func (d *Driver) Seed(ctx context.Context, idle workspace.Idle, s driver.SeedSpec) error {
	if _, err := d.plat.lay.siblingPaths(s.Siblings.Rels); err != nil {
		return err
	}
	w := d.ws(s.Slug)
	if err := w.ensure(); err != nil {
		return err
	}
	m, err := w.readMeta()
	if err != nil {
		return err
	}
	sc, err := d.clonesFor(idle.Slug)
	if err != nil {
		return err
	}
	if err := sys.InSpan(ctx, "identity", func(ctx context.Context) error { return d.recordIdentity(ctx, w, &m, s, len(sc.leftover) > 0) }); err != nil {
		return err
	}
	switch {
	case w.seeded() || len(sc.leftover) > 0:
		if s.Branch != nil {
			sys.Info("--branch %s ignored: %s is already seeded (emu sync refreshes it, --fresh re-clones)", s.Branch, s.Slug)
		}
	default:
		if err := sys.InSpan(ctx, "queue.seed", func(ctx context.Context) error {
			return d.queueSeed(ctx, w, s.Root.String(), s.Branch, s.Base, s.BaseFrom)
		}); err != nil {
			return sys.InterruptOr(ctx, err)
		}
	}
	if len(s.Include) > 0 {
		sys.Info("copying into the workspace at the session's start: %s", strings.Join(repo.IncludeArgs(s.Include), " "))
		if err := sys.InSpan(ctx, "queue.include", func(ctx context.Context) error { return d.queueTar(ctx, w, s.Root, s.Include, includeTar) }); err != nil {
			return sys.Errorf("include failed: %v", err)
		}
	}
	if err := sys.InSpan(ctx, "queue.context", func(ctx context.Context) error { return d.queueContext(ctx, w, s.Root, s.Context) }); err != nil {
		return err
	}
	if err := sys.InSpan(ctx, "queue.home-seed", func(context.Context) error { return queueHomeSeed(w, s.HomeSeed) }); err != nil {
		return err
	}
	_ = sys.InSpan(ctx, "watch-home", func(context.Context) error { d.watchHome(w, s.Slug); return nil })
	return sys.InSpan(ctx, "queue.siblings", func(context.Context) error { return d.plat.lay.queueSiblings(w, s.Siblings) })
}

// recordIdentity refuses a store whose clone came from another repository than s.Root, then writes the meta with
// s.Root's identity. With no clone (first run, --fresh) the store takes the new identity.
func (d *Driver) recordIdentity(ctx context.Context, w wsDir, m *meta, s driver.SeedSpec, leftover bool) error {
	roots, err := repo.RootCommits(ctx, s.Root.String())
	if err != nil {
		return err
	}
	if w.seeded() || leftover {
		if _, err := repo.CheckIdentity(s.Slug, m.Repo, m.Roots, roots); err != nil {
			return err
		}
	}
	m.Repo, m.Roots = s.Root.String(), roots
	return w.writeMeta(*m)
}

func (d *Driver) queueSeed(ctx context.Context, w wsDir, root string, branch, base *repo.BranchName, baseFrom string) error {
	if repo.HasUncommitted(ctx, root) {
		sys.Info("note: %s has uncommitted changes; only commits are cloned", root)
	}
	src, err := repo.ResolveSeedSource(ctx, root, branch)
	if err != nil {
		return err
	}
	if src, err = src.WithBaseFrom(ctx, root, base, baseFrom); err != nil {
		return err
	}
	info := seedInfo{Branch: src.Branch(), Name: repo.GitConfigOr(ctx, root, "user.name", "agent"),
		Email: repo.GitConfigOr(ctx, root, "user.email", "agent@localhost"), Base: src.Base()}
	b, err := jsonLine(info)
	if err != nil {
		return err
	}
	if err := config.WriteAtomic(w.pending(seedFile), b, 0o600); err != nil {
		return err
	}
	sys.Info("seeding %s from %s (%s, commits only) at the session's start", filepath.Base(string(w)), root, src.BundleRef())
	repo.NoteSeedLimits(ctx, root, src)
	repo.StageLFS(ctx, root, src.Tips(), w.pending(lfsTar), filepath.Base(string(w)))
	tmp := w.pending(seedBundle + ".tmp")
	if err := repo.MakeBundle(ctx, root, src, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, w.pending(seedBundle)) // its presence marks the store seeded
}

// queueTar tars paths, rechecked against what was approved, into pending/name.
func (d *Driver) queueTar(ctx context.Context, w wsDir, root repo.Path, paths []repo.IncludePath, name string) error {
	if err := repo.RecheckIncludes(root, paths); err != nil {
		return err
	}
	tmp := w.pending(name + ".tmp")
	if err := d.tarFiles(ctx, root.String(), repo.IncludeArgs(paths), tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, w.pending(name))
}

// tarFiles writes the tar of names, relative to dir, to file with the system's tar, without extended attributes or
// AppleDouble files.
func (d *Driver) tarFiles(ctx context.Context, dir string, names []string, file string) error {
	args := append([]string{"--no-xattrs", "-C", dir, "-cf", file, "--"}, names...)
	return d.fx.r.run(ctx, "/usr/bin/env", append([]string{"COPYFILE_DISABLE=1", "/usr/bin/tar"}, args...), cmdIO{})
}

// queueContext queues the refresh of the policy's context paths (#94) for the session's start: their tar and their
// list. A repo with no context paths now and none in the clone's record queues nothing.
func (d *Driver) queueContext(ctx context.Context, w wsDir, root repo.Path, paths []repo.IncludePath) error {
	prev, err := driver.ReadPathRecord(w.path(contextDone))
	if err != nil {
		return err
	}
	for _, f := range []string{contextTar, contextList} {
		if err := os.Remove(w.pending(f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if len(paths) == 0 && len(prev) == 0 {
		return nil
	}
	rels := repo.IncludeArgs(paths)
	if len(paths) > 0 {
		sys.Info("refreshing context in the workspace at the session's start: %s", strings.Join(rels, " "))
		if err := d.queueTar(ctx, w, root, paths, contextTar); err != nil {
			return sys.Errorf("context copy failed: %v", err)
		}
	}
	return config.WriteAtomic(w.pending(contextList), []byte(strings.Join(append(rels, ""), "\n")), 0o600)
}

// Sync queues a bundle of src for the next session, which fetches it into refs/host/ before the tool starts (design
// 4.4): the clone does not exist between sessions. With reset (a commit src's bundle holds, "" for none) that session
// also resets the clone's checked-out branch to it (wsscript.SyncScript).
func (d *Driver) Sync(ctx context.Context, idle workspace.Idle, root repo.Path, src repo.SeedSource, reset string) error {
	w := d.ws(idle.Slug)
	sc, err := d.clonesFor(idle.Slug)
	if err != nil {
		return err
	}
	if !w.seeded() && len(sc.leftover) == 0 {
		return sys.Refuse(fmt.Sprintf("no workspace for %s", root), "emu run")
	}
	if err := w.ensure(); err != nil {
		return err
	}
	name := syncName(d.fx.clk.now())
	tmp := w.pending(name + ".tmp")
	if err := repo.MakeBundle(ctx, root.String(), src, tmp); err != nil {
		_ = os.Remove(tmp)
		return sys.InterruptOr(ctx, err)
	}
	// The objects are in place before the bundle that names them, whose presence queues the sync.
	repo.StageLFS(ctx, root.String(), src.Tips(), syncLFS(w.pending(name)), idle.Slug.String())
	spec := w.pending(strings.TrimSuffix(name, syncSuffix) + ".refspec")
	specs := src.Refspec() + "\n"
	if src.Base() != "" {
		specs += src.BaseRefspec() + "\n"
	}
	if err := config.WriteAtomic(spec, []byte(specs), 0o600); err != nil {
		return err
	}
	if reset != "" {
		if err := config.WriteAtomic(syncReset(w.pending(name)), []byte(reset+"\n"), 0o600); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, w.pending(name)); err != nil {
		return err
	}
	if reset != "" {
		sys.Info("queued %s for the next session of %s: it is fetched into %s and the checked-out branch is reset to %s before the tool starts",
			src.BundleRef(), idle.Slug, src.HostRef(), reset)
	} else {
		sys.Info("queued %s for the next session of %s: it is fetched into %s before the tool starts; the agent merges it with: git merge %s",
			src.BundleRef(), idle.Slug, src.HostRef(), src.HostRef())
	}
	if src.Base() != "" {
		sys.Info("the base refs/heads/%s is refreshed as %s with it", src.Base(), src.BaseRef())
	}
	return nil
}

// Run runs one session (design 4.3 step 4): see runSession for the order.
func (d *Driver) Run(ctx context.Context, _ workspace.Idle, s driver.Session) (int, error) {
	var p sessionPlan
	if err := sys.InSpan(ctx, "plan", func(ctx context.Context) (err error) { p, err = d.sessionPlan(ctx, s); return err }); err != nil {
		return 0, err
	}
	sys.Info("%s", p.banner())
	return d.runSession(ctx, p)
}

// Export writes the store's export.bundle to the job, capped at job.Limit. An unexported clone a session left
// behind is booted and exported into the store first (design 4.7); a clone killed before its workspace was in is not
// booted, and the store's export is read as it is. ErrNoClone when the store holds no export.
func (d *Driver) Export(ctx context.Context, idle workspace.Idle, job importer.ExportJob) error {
	sc, err := d.clonesFor(idle.Slug)
	if err != nil {
		return err
	}
	if len(sc.leftover) > 0 {
		p, err := d.recoveryPlan(job.Slug, job.Repo, job.Patterns)
		if err != nil {
			return err
		}
		if err := d.recoverClone(ctx, p, sc.leftover[0]); err != nil {
			if ctx.Err() != nil {
				return err
			}
			return leftoverFailure(sc.leftover[0], "its recovery failed", err, "emu import tries it again")
		}
	}
	w := d.ws(job.Slug)
	if !w.has(w.path(exportBundle)) {
		return driver.ErrNoClone
	}
	sys.Info("exporting from %s", w.path(exportBundle))
	over, err := copyCapped(w.path(exportBundle), job.Bundle(), job.Limit)
	if over {
		return job.TooBig(d.c.TmpDir)
	}
	return err
}

// ExportLFS streams to w the Git LFS objects named by oids from the stored clone (repo.tar, written with the export
// bundle), each renamed from repo/.git/lfs/objects/aa/bb/<oid> to aa/bb/<oid>; nothing boots. emu import checks every
// entry against its pointer (D-185). A store without repo.tar sends an empty stream.
func (d *Driver) ExportLFS(_ context.Context, slug repo.Slug, oids []string, w io.Writer) error {
	f, err := os.Open(d.ws(slug).path(repoTar))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return lfsFromRepoTar(f, oids, w)
}

// lfsFromRepoTar copies the regular-file entries of the clone's tar r that are the objects of oids, renamed to their
// place in the store, as a tar to w.
func lfsFromRepoTar(r io.Reader, oids []string, w io.Writer) error {
	want := make(map[string]string, len(oids))
	for _, oid := range oids {
		rel := repo.LFSObjectRel(oid)
		want["repo/.git/lfs/objects/"+rel] = rel
	}
	tr, tw := tar.NewReader(r), tar.NewWriter(w)
	for len(want) > 0 {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, tar.ErrInsecurePath) {
			continue // no object's name
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(h.Name, "./")
		rel, ok := want[name]
		if !ok || h.Typeflag != tar.TypeReg {
			continue
		}
		delete(want, name)
		if err := tw.WriteHeader(&tar.Header{Name: rel, Mode: 0o644, Size: h.Size, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		if _, err := io.Copy(tw, tr); err != nil {
			return err
		}
	}
	return tw.Close()
}

// copyCapped copies src to dst, stopping once more than limit bytes would be written; over reports that.
func copyCapped(src, dst string, limit sys.Size) (over bool, err error) {
	in, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return false, err
	}
	cw := &sys.CappedWriter{W: out, Left: limit}
	_, err = io.Copy(cw, in)
	return cw.Over, errors.Join(err, out.Close())
}

// Status answers from the store, without booting anything: the probe the last export stored, compared by the
// workflow with the host as it is now.
func (d *Driver) Status(_ context.Context, jobs []driver.StatusJob) ([]workspace.ProbeRun, error) {
	runs := make([]workspace.ProbeRun, len(jobs))
	for i, j := range jobs {
		sc, err := d.clonesFor(j.Slug)
		if err != nil {
			return nil, err
		}
		if len(sc.leftover) > 0 {
			runs[i] = workspace.ProbeRun{RC: workspace.ProbeUnexported}
			continue
		}
		r, ok, err := d.ws(j.Slug).readStatus()
		switch {
		case err != nil:
			return nil, err
		case ok:
			runs[i] = r
		default:
			runs[i] = workspace.ProbeRun{RC: workspace.ProbeUnseeded}
		}
	}
	return runs, nil
}

// Size is what Clean with caches frees: the cache directories in home.tar. Build output is never stored: the export
// removes it before the clone is taken, and the guest exists only during a session. Between sessions its size is 0,
// and no VM is booted to measure it (emu ls, emu clean), so the start-time warning covers the caches only;
// session.warnBuildSize measures build output at the export.
func (d *Driver) Size(_ context.Context, slug repo.Slug, b repo.Build) (sys.Size, error) {
	w := d.ws(slug)
	return cacheSize(w.path(homeTar), b.HomeDirs())
}

// Clean rewrites home.tar without the cache directories when caches is set; without it there is nothing to free.
func (d *Driver) Clean(_ context.Context, idle workspace.Idle, b repo.Build, caches bool) error {
	if !caches {
		return nil
	}
	w := d.ws(idle.Slug)
	return stripTar(w.path(homeTar), b.HomeDirs())
}

// Destroy deletes the slug's stopped clones, and the store's clone files (ScopeClone, --fresh: home.tar stays), its
// HOME (ScopeHome, clean --home: the clone stays) or the whole workspace (ScopeAll).
func (d *Driver) Destroy(_ context.Context, idle workspace.Idle, scope driver.Scope) error {
	sc, err := d.clonesFor(idle.Slug)
	if err != nil {
		return err
	}
	if len(sc.live) > 0 {
		return workspace.LiveError{Slug: idle.Slug, Sessions: sc.live}
	}
	// A leftover clone holds a newer HOME and unimported work; the next import or run recovers both into the store.
	if scope == driver.ScopeHome && len(sc.leftover) > 0 {
		return sys.Errorf("%s has a stopped clone not yet recovered into the store (%s); run emu import first", idle.Slug, strings.Join(sc.leftover, ", "))
	}
	if err := d.removeUnstarted(sc.discard); err != nil {
		return err
	}
	for _, c := range slices.Concat(sc.leftover, sc.exported) {
		if err := d.fx.removeAll(c); err != nil {
			return err
		}
	}
	// Only a started, never exported clone held work the store lacks; its name, which carries the pid of the session
	// that made it, is all the record keeps of that session.
	for _, c := range sc.leftover {
		sys.Info("discarded %s: the clone of an earlier session that was never exported; the work it held is gone", c)
	}
	w := d.ws(idle.Slug)
	switch scope {
	case driver.ScopeClone:
		return w.dropClone()
	case driver.ScopeHome:
		return w.dropHome()
	}
	return os.RemoveAll(string(w))
}

// pollEvery is the interval of the session's vm-pf check; the zero value is the default of 5 seconds.
func (d *Driver) pollEvery() time.Duration {
	if d.pfPoll > 0 {
		return d.pfPoll
	}
	return 5 * time.Second
}

// idWait is how long a session waits for the guest's session identity once ssh answers; zero is sessionIDWait.
func (d *Driver) idWait() time.Duration {
	if d.idLimit > 0 {
		return d.idLimit
	}
	return sessionIDWait
}

// tunnelPort is the host listener a tunnel from VM slot slot forwards to (design 5.5, #186, D-188): the proxy's VM
// listener of that slot for profile n and class c, published from EMU_PORT_BASE as EnsureProxy published it.
func tunnelPort(slot int, n proxy.NetProfile, c proxy.Class, getenv func(string) string) (int, error) {
	h, err := proxy.HostPortsFromEnv(getenv)
	if err != nil {
		return 0, err
	}
	return h.Of(proxy.VMListener(slot, n, c)), nil
}

// keysPort is the host port of the proxy's keys listener, the host key forwarder's egress.
func keysPort(getenv func(string) string) (int, error) {
	h, err := proxy.HostPortsFromEnv(getenv)
	if err != nil {
		return 0, err
	}
	return h.Of(proxy.ListenerKeys), nil
}

// vmSizeFor is the VM size of a session on repoRoot: --mem and --cpus from the flags or policy. The VMs have no
// built-in size (DECISIONS D-043), so the --cpus default emu run fills in for containers does not count.
func vmSizeFor(c *config.Config, o driver.RunOptions, repoRoot string) (vmSize, error) {
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		return vmSize{}, err
	}
	for _, e := range p.Apply(&o, repoRoot, driver.Defaults{}) {
		if e.Key == "cpus" && e.Source == policy.FromDefault {
			o.CPUs = ""
		}
	}
	return sizeFrom(o.Mem, o.CPUs)
}

func jsonLine(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	return append(b, '\n'), err
}
