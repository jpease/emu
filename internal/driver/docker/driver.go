// Package docker is the container backend: per-repo Docker volumes for the clone and HOME, one hardened
// container per session behind the egress proxy.
package docker

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/transcripts"
	"github.com/jpease/emu/internal/workspace"
)

// Driver is the container backend of a Linux host (D-512): per-repo Docker volumes for the clone and HOME, one
// hardened container per session behind the egress proxy.
type Driver struct {
	Config *config.Config
}

func (Driver) Kind() workspace.Kind { return workspace.KindContainer }
func (Driver) Defaults() driver.Defaults {
	return driver.Defaults{Mem: containerMem, Shm: containerShm}
}
func (Driver) RegistryURL() string { return proxy.GoProxyURL }

// Span names of the container route's Doctor, Seed and Run steps.
const (
	spanImageEnsure  sys.SpanName = "image.ensure"
	spanProxyEnsure  sys.SpanName = "proxy.ensure"
	spanNetSweep     sys.SpanName = "net.sweep"
	spanEngineCheck  sys.SpanName = "engine.check"
	spanDiskProbe    sys.SpanName = "disk.probe"
	spanVolumeEnsure sys.SpanName = "volume.ensure"
	spanVolumeCreate sys.SpanName = "volume.create"
	spanInclude      sys.SpanName = "include"
	spanContext      sys.SpanName = "context"
	spanHomeSeed     sys.SpanName = "home-seed"
	spanChanges      sys.SpanName = "changes"
	spanSiblings     sys.SpanName = "siblings"
	spanWatched      sys.SpanName = "watched"
	spanWelcome      sys.SpanName = "claude-welcome"
	spanPlan         sys.SpanName = "plan"
	// The steps of plan (planRun).
	spanPlanEnv         sys.SpanName = "plan.env"
	spanPlanSiblings    sys.SpanName = "plan.siblings"
	spanPlanCredentials sys.SpanName = "plan.credentials"
	spanPlanKeyImage    sys.SpanName = "plan.key-image"
	spanPlanCPUSet      sys.SpanName = "plan.cpuset"
	spanPlanMCP         sys.SpanName = "plan.mcp"
	spanPlanHooks       sys.SpanName = "plan.hooks"
	spanPlanPrecheck    sys.SpanName = "plan.precheck"
	spanPlanContainer   sys.SpanName = "plan.container"
	spanPublishStart    sys.SpanName = "publish.start"
	spanNetCreate       sys.SpanName = "net.create"
	spanSessionHosts    sys.SpanName = "proxy.session-hosts"
	spanKeysNetCreate   sys.SpanName = "keysnet.create"
	spanKeysStart       sys.SpanName = "keys.start"
	spanMCPStart        sys.SpanName = "mcp.start"
	spanNetCheck        sys.SpanName = "net.check"
	spanImageID         sys.SpanName = "image.id"
	spanContainerUp     sys.SpanName = "container.started"
	spanTranscripts     sys.SpanName = "transcripts" // a step of session.end
)

// Doctor refuses a session when the policy's container runtime, the image, proxy or Docker's free space (startRoom) is not ready. ctx is the trace
// parent of its steps.
func (d Driver) Doctor(ctx context.Context, _ repo.Path, minFree sys.Size) error {
	if err := checkRuntime(ctx, d.Config); err != nil {
		return err
	}
	sctx, span := sys.StartSpan(ctx, spanImageEnsure)
	err := ensureImage(sctx, d.Config)
	span.End(err)
	if err != nil {
		return err
	}
	sctx, span = sys.StartSpan(ctx, spanProxyEnsure)
	err = EnsureProxy(sctx, d.Config, CountLive)
	span.End(err)
	if err != nil {
		return err
	}
	sctx, span = sys.StartSpan(ctx, spanNetSweep)
	_, err = sweepSessionNetworks(sctx, instanceOf(d.Config.StateDir), time.Now())
	span.End(err)
	if err != nil {
		sys.Warn("%v", err)
	}
	sctx, span = sys.StartSpan(ctx, spanEngineCheck)
	noteUnverifiedEngine(sctx, d.Config.StateDir)
	span.End(nil)
	sctx, span = sys.StartSpan(ctx, spanDiskProbe)
	err = startRoom(sctx, d.Config.Image, minFree)
	span.End(err)
	return err
}

// startRoom refuses a new session unless Docker's disk has room beside the live ones (sys.DiskProbe.CheckStart).
func startRoom(ctx context.Context, image string, minFree sys.Size) error {
	live, err := CountLive(ctx)
	if err != nil {
		return err
	}
	return tracedDisk(ctx, image).CheckStart(minFree, live)
}

// Inventory lists the container workspaces; sizes are measured only when needSizes (see containerInventory).
func (Driver) Inventory(_ context.Context, needSizes bool) ([]workspace.Info, []string, error) {
	if err := dockercli.NeedDocker(context.Background()); err != nil {
		return nil, nil, sys.Errorf("container workspaces not listed: %v", err)
	}
	ws, other, err := containerInventory(cliOutput, needSizes)
	if err != nil {
		return nil, nil, sys.Errorf("container workspaces not listed: %v", err)
	}
	return ws, other, nil
}

// Live lists the running containers labelled with slug.
func (Driver) Live(ctx context.Context, slug repo.Slug) ([]string, error) {
	if err := dockercli.NeedDocker(ctx); err != nil {
		return nil, err
	}
	return liveSessions(ctx, slug)
}

// StopSessions stops slug's running session containers (emu quarantine): stop, then rm -f when the stop fails. The
// volumes stay. Docker must be running. It returns the names it stopped; an error names the ones it could not.
func StopSessions(slug repo.Slug) ([]string, error) {
	live, err := liveSessions(context.Background(), slug)
	if err != nil {
		return nil, err
	}
	var stopped []string
	var errs []error
	for _, name := range live {
		if err := stopContainer(name); err != nil {
			errs = append(errs, err)
			continue
		}
		stopped = append(stopped, name)
	}
	return stopped, errors.Join(errs...)
}

// InspectCommand is a shell for reading slug's workspace and HOME volumes: read-only mounts, no network, the
// hardening and runtime of every helper, and nothing of the workspace run (bash without startup files, in /).
func InspectCommand(c *config.Config, slug repo.Slug) (string, error) {
	rt, err := containerRuntime(c)
	if err != nil {
		return "", err
	}
	args := append([]string{"run", "--rm", "-it", "--network", "none"}, HardenArgs()...)
	args = append(args, "-v", workspaceVolume(slug)+":/inspect/work:ro", "-v", homeVolume(slug)+":/inspect/home:ro",
		"-w", "/", "--entrypoint", "bash", c.Image, "--norc", "--noprofile")
	quoted := []string{"docker"}
	for _, a := range inRuntime(rt, args) {
		quoted = append(quoted, sys.ShellQuote(a))
	}
	return strings.Join(quoted, " "), nil
}

// Seed seeds the workspace volume, creates HOME, copies the include paths and refreshes the context paths and the
// home_seed copies in HOME. seeded says this call made the clone. ctx is the trace parent of its steps.
func (d Driver) Seed(ctx context.Context, _ workspace.Idle, s driver.SeedSpec) (seeded bool, err error) {
	ws, home := workspaceVolume(s.Slug), homeVolume(s.Slug)
	// Cover only the steps that write temp files and workspace state. The session itself handles signals in passthrough.
	ctx, release := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer release()
	if _, err := siblingPaths(s.Siblings.Rels); err != nil {
		return false, err
	}
	archiveTranscripts(ctx, d.Config, s.Slug) // a killed session's, before this one writes to its HOME
	sctx, span := sys.StartSpan(ctx, spanVolumeEnsure)
	seeded, err = ensureSeeded(d.Config, sctx, ws, s)
	span.End(err)
	if err != nil {
		return seeded, err
	}
	sctx, span = sys.StartSpan(ctx, spanVolumeCreate)
	err = ensureHome(sctx, d.Config, home, s)
	span.End(err)
	if err != nil {
		return seeded, err
	}
	sctx, span = sys.StartSpan(ctx, spanChanges)
	noteChanges(d.Config, sctx, s.Slug, seeded)
	span.End(nil)
	if len(s.Include) > 0 {
		sctx, span = sys.StartSpan(ctx, spanInclude)
		err = includeVolume(d.Config, sctx, s.Root, ws, s.Include)
		span.End(err)
		if err != nil {
			return seeded, sys.InterruptOr(ctx, err)
		}
	}
	sctx, span = sys.StartSpan(ctx, spanContext)
	err = refreshContext(d.Config, sctx, s.Root, s.Slug, s.Context)
	span.End(err)
	if err != nil {
		return seeded, sys.InterruptOr(ctx, err)
	}
	sctx, span = sys.StartSpan(ctx, spanHomeSeed)
	err = refreshHomeSeed(d.Config, sctx, s.Slug, s.HomeSeed)
	span.End(err)
	if err != nil {
		return seeded, sys.InterruptOr(ctx, err)
	}
	sctx, span = sys.StartSpan(ctx, spanSiblings)
	err = refreshSiblings(d.Config, sctx, s.Slug, s.Siblings)
	span.End(err)
	return seeded, sys.InterruptOr(ctx, err)
}

// ensureHome creates slug's HOME volume when it is missing, with no home_seed record: a new HOME holds nothing an
// earlier refresh placed.
func ensureHome(ctx context.Context, c *config.Config, home string, s driver.SeedSpec) error {
	exists, err := dockercli.VolumeExists(ctx, home)
	if err != nil || exists {
		return err
	}
	if err := sys.RunCmd(ctx, dockercli.Docker(volumeCreateArgs(home, s.Root, s.Slug)...)); err != nil {
		return err
	}
	return homeseed.WriteRecord(homeSeedRecord(c, s.Slug), nil)
}

func (d Driver) Sync(ctx context.Context, idle workspace.Idle, repo repo.Path, src repo.SeedSource, reset string) error {
	ctx, release := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer release()
	return sys.InterruptOr(ctx, syncVolume(d.Config, ctx, repo.String(), src, reset, idle))
}

// Run holds the session's memory (sessionMem) and starts its container on its own network, stopping it at --timeout and
// killing it when Docker's disk drops below --min-free. When the env file holds a key the forwarder takes, or the
// tool's shared login is one the forwarder holds, the forwarder starts first and holds them outside the session; when
// emu run planned an MCP gateway, the gateway starts first too. A session container that cannot be shown to be removed
// is left to the watcher. ctx is the trace parent of its steps; it marks the session phases (driver.ToolSpawned,
// driver.ToolExited).
func (d Driver) Run(ctx context.Context, _ workspace.Idle, s driver.Session) (int, error) {
	o := s.Opts
	if o.Golden != "" {
		return 0, sys.RefuseNoTry("--golden is for macOS VM sessions and this one runs in a container; drop it")
	}
	// Before the plan, whose deadline must not count a wait. Given up last, once the container is gone: one that is left
	// keeps its memory for as long as the watcher, which has the slot's file open too.
	gone := true
	mem, err := d.sessionMem(ctx, s.Slug, o)
	if err != nil {
		return 0, err
	}
	defer func() {
		if gone {
			mem.Unlock()
		} else {
			mem.Release()
		}
	}()
	sctx, span := sys.StartSpan(ctx, spanPlan)
	p, h, release, err := d.planRun(sctx, s)
	span.End(err)
	defer release()
	if err != nil {
		return 0, err
	}
	if p.keys != nil && p.keys.keys.SkipsClaudeWelcome(o.Tool) {
		sctx, span = sys.StartSpan(ctx, spanWelcome)
		skipClaudeWelcome(sctx, d.Config, s.Slug)
		span.End(nil)
	}
	sctx, span = sys.StartSpan(ctx, spanWatched)
	recordWatched(sctx, d.Config, s.Slug, sessionImage(d.Config.Image, o.Image), h.ghContext)
	span.End(nil)
	// Ended last, after the defers below have removed the network and key forwarder: only a normal return reaches it,
	// so a SIGKILLed emu run leaves the watcher to take over, as does one that cannot remove the session container.
	endWatch := startWatcher(ctx, p, o, mem, os.Stderr)
	defer func() {
		if gone {
			endWatch()
		} else {
			sys.Warn("%s", leftBehind(p.id))
		}
	}()
	_, span = sys.StartSpan(ctx, spanPublishStart)
	pub, err := startPublish(ctx, s.Publish, execRelay(p.id.String()))
	span.End(err)
	if err != nil {
		return 0, err
	}
	defer pub.Close()
	var rc int
	rc, gone, err = d.runOnNetwork(ctx, p, h, s)
	if err == nil {
		end, span := sys.StartSpan(driver.ToolExited(ctx), spanTranscripts)
		archiveTranscripts(end, d.Config, s.Slug)
		span.End(nil) // failures are reported, not returned
	}
	return rc, err
}

// runOnNetwork creates the session's networks, starts its key forwarder and MCP gateway when it has them, checks its
// egress and runs its container. gone is false only when that container was made and may still be there. ctx is Run's.
func (d Driver) runOnNetwork(ctx context.Context, p containerPlan, h containerHost, s driver.Session) (rc int, gone bool, err error) {
	o := s.Opts
	sctx, span := sys.StartSpan(ctx, spanNetCreate)
	subnet, err := createSessionNet(sctx, o.Net, o.HasRegistry(), p.class, p.id, s.Slug, p.deadline, h.pid)
	span.End(err)
	if err != nil {
		return 0, true, err
	}
	defer func() { _ = removeSessionNet(driver.ToolExited(ctx), p.id.Network()) }()
	// Before the egress check below asks the proxy from the subnet: emu denied ends here the record of a session that
	// was killed on it.
	workspace.NoteSession(d.Config, workspace.SessionEvent{Event: workspace.EventSlot, Addr: subnet.String(), Purpose: "session"})
	endHosts, err := d.startSessionHosts(ctx, p.id.Network(), subnet, o.RepoHosts())
	if err != nil {
		return 0, true, err
	}
	defer endHosts() // runs before the network's removal above (defers run last in, first out)
	if p.keys != nil {
		stopKeys, err := startKeysOnNet(ctx, p, h, s)
		if err != nil {
			return 0, true, err
		}
		defer stopKeys()
	}
	if p.mcp != nil {
		sctx, span = sys.StartSpan(ctx, spanMCPStart)
		stop, err := runMCP(sctx, p, s.Slug, h.pid)
		span.End(err)
		if err != nil {
			return 0, true, err
		}
		defer func() { stop(driver.ToolExited(ctx)) }()
	}
	if err := sys.InSpan(ctx, spanNetCheck, func(ctx context.Context) error {
		return checkSessionNetwork(ctx, h.runtime, p.id.Network(), sessionImage(d.Config.Image, o.Image), o.Net, o.HasRegistry(), p.class, o.AllowedHosts())
	}); err != nil {
		return 0, true, err
	}
	sys.Info("%s", p.banner)
	if b := s.Publish.Banner(); b != "" {
		sys.Info("%s", b)
	}
	sctx, span = sys.StartSpan(ctx, spanImageID)
	id := imageID(sctx, sessionImage(d.Config.Image, o.Image))
	span.End(nil)
	// OnStart must return within seconds: the key forwarder and MCP gateway have no session container to belong to until
	// superviseContainer creates it, and emu reap removes a sidecar in that state after startGrace.
	s.Notes.Started(driver.SessionStart{ID: p.id.String(), Addr: subnet.String(), Image: id,
		Deadline: time.Unix(int64(p.deadline), 0)})
	markTranscripts(d.Config, transcripts.SourceOf(d.Config, p.id.String(), s.Slug, d.Kind()))
	rc, gone = superviseContainer(ctx, p, p.env, dockerDisk(d.Config.Image), o, s.Notes)
	return rc, gone, nil
}

// sessionHostsEndWait bounds the end of a session's wait for the sessions lock, which a booting proxy VM holds.
const sessionHostsEndWait = 15 * time.Second

// startSessionHosts allows the repo's own hosts (D-182) from the session's subnet before anything runs on it, and drops
// a rule a dead session left on the subnet; a failure refuses the session. end drops the session's hosts again, and
// does nothing for a session without any. ctx is runOnNetwork's.
func (d Driver) startSessionHosts(ctx context.Context, network string, subnet netip.Prefix, hosts []proxy.Host) (end func(), err error) {
	if err := sys.InSpan(ctx, spanSessionHosts, func(ctx context.Context) error {
		return proxy.StartSessionHosts(ctx, d.Config, network, subnet, hosts)
	}); err != nil {
		return nil, err
	}
	if len(hosts) == 0 {
		return func() {}, nil
	}
	return func() {
		// A signal cancels ctx before the end runs, which must still wait for the lock, within its own limit.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(driver.ToolExited(ctx)), sessionHostsEndWait)
		defer cancel()
		if err := proxy.EndSessionHosts(ctx, d.Config, network); err != nil {
			sys.Warn("the repo's hosts are still allowed on the session's subnet\n"+
				"  they stay until a session takes that subnet again: %v", err)
		}
	}, nil
}

// startKeysOnNet creates the session's key forwarder network and starts the forwarder on it. stop stops the forwarder
// and then, once it has left the network, removes the network; a failed start removes the network itself. ctx is
// runOnNetwork's.
func startKeysOnNet(ctx context.Context, p containerPlan, h containerHost, s driver.Session) (stop func(), err error) {
	if err := sys.InSpan(ctx, spanKeysNetCreate, func(ctx context.Context) error {
		return createKeysNet(ctx, s.Opts.Net, p.id, s.Slug, p.deadline, h.pid)
	}); err != nil {
		return nil, err
	}
	removeNet := func() { _ = removeSessionNet(driver.ToolExited(ctx), p.id.KeysNetwork()) }
	sctx, span := sys.StartSpan(ctx, spanKeysStart)
	keys, err := startKeys(sctx, p.keys)
	span.End(err)
	if err != nil {
		removeNet()
		return nil, err
	}
	return func() {
		keys.stop(driver.ToolExited(ctx))
		removeNet()
	}, nil
}

// planHost reads what the plan needs from the host before anything is staged: the provider environment, the
// sibling mounts, the host credentials, when a forwarder will hold keys, its image, and the cores the session is
// pinned to. ctx is the trace parent of each step.
func (d Driver) planHost(ctx context.Context, s driver.Session) (containerHost, error) {
	o := s.Opts
	sctx, span := sys.StartSpan(ctx, spanPlanEnv)
	env, err := tool.ProviderEnv(sctx, d.Config, o.Tool)
	span.End(err)
	if err != nil {
		return containerHost{}, err
	}
	rt, err := containerRuntime(d.Config)
	if err != nil {
		return containerHost{}, err
	}
	h := containerHost{env: env, runtime: rt, term: config.EnvOr("TERM", "xterm-256color"), tty: sys.IsTTY(os.Stdin) && sys.IsTTY(os.Stdout), pid: os.Getpid()}
	h.ghContext, h.login, h.loginKey = s.GitHubContext, s.Login, s.LoginKey
	if h.ghContext != "" { // emu run has written everything it puts there
		if err := shareTree(h.ghContext); err != nil {
			return h, err
		}
	}
	_, span = sys.StartSpan(ctx, spanPlanSiblings)
	h.siblings, err = siblingArgsFor(d.Config, s.Slug, o.Siblings)
	span.End(err)
	if err != nil {
		return h, err
	}
	sctx, span = sys.StartSpan(ctx, spanPlanCredentials)
	h.creds, err = driver.HoldCredentials(sctx, d.Config, driver.SessionCredentials(o))
	span.End(err)
	if err != nil {
		return h, err
	}
	if held, _ := tool.HoldKeys(o.Tool, env, s.LoginKey); len(held) > 0 || len(h.creds) > 0 {
		sctx, span = sys.StartSpan(ctx, spanPlanKeyImage)
		h.keyImage, err = keyproxyImage(sctx)
		span.End(err)
		if err != nil {
			return h, sys.Errorf("key forwarder image: %v", err)
		}
	}
	sctx, span = sys.StartSpan(ctx, spanPlanCPUSet)
	h.cpus, err = cpusetFor(sctx, o.CPUs)
	span.End(err)
	return h, err
}

// planRun reads what the session's plan needs from the host and plans it; with held keys, it also stages the files
// that point the tool at the forwarder into the session's login directory. release removes the MCP settings, commit
// hooks and import pre-check directories it made; it is never nil. ctx is the trace parent of its docker runs.
func (d Driver) planRun(ctx context.Context, s driver.Session) (containerPlan, containerHost, func(), error) {
	o, release := s.Opts, func() {}
	h, err := d.planHost(ctx, s)
	if err != nil {
		return containerPlan{}, h, release, err
	}
	sctx, span := sys.StartSpan(ctx, spanPlanMCP)
	release, err = d.mcpHost(sctx, s, &h)
	span.End(err)
	if err != nil {
		return containerPlan{}, h, release, err
	}
	unMCP := release
	var unHooks, unPrecheck func()
	_, span = sys.StartSpan(ctx, spanPlanHooks)
	h.hooks, unHooks, err = stageHooks(d.Config, o)
	span.End(err)
	release = func() { unHooks(); unMCP() }
	if err != nil {
		return containerPlan{}, h, release, err
	}
	image := sessionImage(d.Config.Image, o.Image)
	sctx, span = sys.StartSpan(ctx, spanPlanPrecheck)
	h.precheck, unPrecheck, err = stagePrecheck(sctx, d.Config, s.Precheck, image)
	span.End(err)
	release = func() { unPrecheck(); unHooks(); unMCP() }
	if err != nil {
		return containerPlan{}, h, release, err
	}
	_, span = sys.StartSpan(ctx, spanPlanContainer)
	// Read now: every image is built, and time spent building one does not count against --timeout.
	h.now = time.Now()
	p, err := planContainer(o, s.Slug, image, h)
	if err == nil && p.keys != nil {
		err = driver.StageKeyFiles(s.Login, p.keys.keys, p.keys.url)
	}
	span.End(err)
	if err != nil {
		return containerPlan{}, h, release, err
	}
	return p, h, release, nil
}

// mcpHost sets h's MCP gateway, image and settings directory when emu run planned a gateway. The returned function
// removes the directory; it is never nil.
func (d Driver) mcpHost(ctx context.Context, s driver.Session, h *containerHost) (func(), error) {
	if s.MCP == nil {
		return func() {}, nil
	}
	var err error
	if h.mcpImage, err = gatewayImage(ctx); err != nil {
		return func() {}, sys.Errorf("MCP gateway image: %v", err)
	}
	if h.mcpDir, err = d.Config.MkTemp(config.TempMCP, 0o755); err != nil {
		return func() {}, err
	}
	h.mcp = s.MCP
	dir := h.mcpDir
	return func() { _ = os.RemoveAll(dir) }, nil
}

// imageID is image's id as Docker reports it, or its name when Docker cannot say: the session record's image. ctx is
// the trace parent of its docker inspect.
func imageID(ctx context.Context, image string) string {
	if info, err := dockercli.InspectImage(ctx, image); err == nil && info.ID != "" {
		return info.ID
	}
	return image
}

func (d Driver) Export(_ context.Context, _ workspace.Idle, job importer.ExportJob) error {
	return containerExport(d.Config, job)
}

// Status probes each job in a network-less container of its own (runProbes). A workspace without a workspace volume
// (HOME only) holds nothing to lose, and is not mounted: `docker run -v` would create the volume.
func (d Driver) Status(ctx context.Context, jobs []driver.StatusJob) ([]workspace.ProbeRun, error) {
	existing, err := volumeNames(ctx)
	if err != nil {
		return nil, sys.Errorf("cannot list docker volumes")
	}
	runs := make([]workspace.ProbeRun, len(jobs))
	var probes []ProbeJob
	var at []int
	for i, j := range jobs {
		v := workspaceVolume(j.Slug)
		if !existing[v] {
			runs[i] = workspace.ProbeRun{RC: workspace.ProbeUnseeded}
			continue
		}
		probes, at = append(probes, ProbeJob{volume: v, Patterns: j.Patterns, Haves: j.Haves}), append(at, i)
	}
	for k, r := range runProbes(ctx, d.Config, probes) {
		runs[at[k]] = r
	}
	return runs, nil
}

func (d Driver) Size(ctx context.Context, slug repo.Slug, b repo.Build) (sys.Size, error) {
	return buildSizeContainer(ctx, d.Config, slug, b)
}

func (d Driver) Clean(_ context.Context, idle workspace.Idle, b repo.Build, caches bool) error {
	return cleanContainer(d.Config, idle, b, caches)
}

func (d Driver) Destroy(ctx context.Context, idle workspace.Idle, scope driver.Scope) error {
	if scope == driver.ScopeClone {
		return discardWorkspace(idle)
	}
	archiveTranscripts(ctx, d.Config, idle.Slug)
	if err := removeVolumes(stateVolumes(idle.Slug, scope)); err != nil {
		return err
	}
	if scope == driver.ScopeAll {
		if err := os.RemoveAll(siblingStage(d.Config, idle.Slug)); err != nil {
			return err
		}
	}
	return homeseed.WriteRecord(homeSeedRecord(d.Config, idle.Slug), nil)
}

func (d Driver) Reap(context.Context) error { return Reap(d.Config.Image, d.Config.StateDir) }
