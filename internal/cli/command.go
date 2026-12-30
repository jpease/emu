// Package cli implements the emu host CLI: the command table, parsing, completion, usage text and
// Execute.
package cli

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/schedule"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/task"
	"github.com/jpease/emu/internal/workspace"
)

// Command is a parsed emu command line. ParseCommand has no effects and needs
// no config or Docker, so help and usage errors never run, build or stop anything; Exec does the work.
type Command interface {
	Exec(c *config.Config) error
}

// ParseCommand parses the arguments after `emu` against the command table. Every error is a UsageError whose Usage
// is the text for the command named, not the whole list. It runs and builds nothing; it only records the global
// --no-input and the command line, which later refusals quote.
func ParseCommand(args []string) (Command, error) {
	args, noInput := stripNoInput(args)
	sys.SetNoInput(noInput)
	return parseGroup(nil, commandRoot, args)
}

// stripNoInput removes the global --no-input, which every command takes, wherever it stands before a "--" (what
// follows that is a tool's own command line). It reports whether it was there.
func stripNoInput(args []string) ([]string, bool) {
	out, found := make([]string, 0, len(args)), false
	for i, a := range args {
		switch a {
		case "--":
			return append(out, args[i:]...), found
		case noInputFlag:
			found = true
		default:
			out = append(out, a)
		}
	}
	return out, found
}

// standalone marks a Command that needs no config (no asset files, no state directories); Exec gets a nil Config.
type standalone interface{ standalone() }

// noAssets marks a Command that reads none of the embedded assets: Execute resolves its config without writing them.
// The reaper is one, and a LaunchAgent starts it every 10 s.
type noAssets interface{ noAssets() }

// anyPorts marks a Command that uses neither the proxy's ports nor the network pools: Execute runs it for a named
// instance whose settings for them are missing (proxy.CheckInstance).
type anyPorts interface{ anyPorts() }

// userOnly marks a Command that must not run as root: Execute refuses with RootRefusal before it loads the config, so
// a root run writes nothing under the invoking user's state directory.
type userOnly interface{ RootRefusal() string }

// refuseRoot is the refusal of cmd when it is userOnly and euid is root's.
func refuseRoot(cmd Command, euid int) error {
	if u, ok := cmd.(userOnly); ok && euid == 0 {
		return sys.Errorf("%s", u.RootRefusal())
	}
	return nil
}

// session marks a Command that runs a session: Execute traces its run in the session phases (driver.StartPhases)
// and hands it ctx.
type session interface {
	ExecSession(ctx context.Context, c *config.Config) error
}

// Span names of Execute's steps.
const spanConfigLoad sys.SpanName = "config.load"

// Execute runs cmd. The config, which writes the embedded assets to disk, is loaded only for commands that use it, so
// a standalone command has no side effects, and one that reads no asset (noAssets) leaves them be. ctx is the trace
// parent of the run.
func Execute(ctx context.Context, cmd Command) error {
	if err := refuseRoot(cmd, os.Geteuid()); err != nil {
		return err
	}
	if _, ok := cmd.(standalone); ok {
		return cmd.Exec(nil)
	}
	s, isSession := cmd.(session)
	if isSession {
		ctx = driver.StartPhases(ctx)
	}
	_, span := sys.StartSpan(ctx, spanConfigLoad)
	load := config.LoadConfig
	if _, ok := cmd.(noAssets); ok {
		load = config.LoadLocations
	}
	cfg, err := load()
	if _, ok := cmd.(anyPorts); err == nil && !ok {
		err = proxy.CheckInstance(os.Getenv) // a named instance's own ports and pools, before anything uses them
	}
	span.End(err)
	if err == nil {
		if isSession {
			err = s.ExecSession(ctx, cfg)
		} else {
			err = cmd.Exec(cfg)
		}
	}
	if isSession {
		driver.EndPhases(ctx, sessionFailure(err))
	}
	return err
}

// sessionFailure is err unless it only carries the tool's exit status, which is the session's outcome, not a failure
// of emu's.
func sessionFailure(err error) error {
	var ee sys.ExitError
	if errors.As(err, &ee) {
		return nil
	}
	return err
}

// parseUsing parses args for the command words names (e.g. run, or vm doctor). --help carries the whole usage. A
// typo'd option gets one line pointing at the command's help; any other usage error carries the brief usage.
func parseUsing(words []string, usage string, args []string, parse func([]string) (Command, error)) (Command, error) {
	cmd, err := parse(args)
	if err == nil {
		return cmd, nil
	}
	ue, ok := err.(sys.UsageError)
	switch {
	case !ok:
		return nil, err
	case ue.Help:
		ue.Usage = usage
	case strings.HasPrefix(ue.Msg, "unknown option: "):
		ue.Msg += "\n" + helpPointer(words)
	default:
		ue.Usage = briefUsage(words, usage)
	}
	return nil, ue
}

// briefUsage is what a usage error prints for the command words names: the synopsis of its usage (the lines before
// the first blank one) and a pointer to the whole text, which --help prints.
func briefUsage(words []string, usage string) string {
	synopsis, _, _ := strings.Cut(usage, "\n\n")
	return strings.TrimSuffix(synopsis, "\n") + "\n" + helpPointer(words) + "\n"
}

// helpPointer is the line that names the command's --help.
func helpPointer(words []string) string {
	return sys.TryLine("emu " + strings.Join(words, " ") + " --help")
}

// operands returns args when they are at most limit operands. Help and options (none of these commands has any)
// are refused first.
func operands(args []string, limit int) ([]string, error) {
	for _, a := range args {
		switch {
		case sys.IsHelp(a):
			return nil, sys.UsageError{Help: true}
		case strings.HasPrefix(a, "-"):
			return nil, sys.UsageError{Msg: "unknown option: " + a}
		}
	}
	if len(args) > limit {
		return nil, sys.UsageError{Msg: "unexpected argument: " + args[limit]}
	}
	return args, nil
}

// bare parses a command that takes no arguments.
func bare(cmd Command) func([]string) (Command, error) {
	return func(args []string) (Command, error) {
		if _, err := operands(args, 0); err != nil {
			return nil, err
		}
		return cmd, nil
	}
}

func parseRunCommand(args []string) (Command, error) {
	o, err := emu.ParseRun(args)
	return runCommand{o}, err
}

func parseImportCommand(args []string) (Command, error) {
	o, err := importer.ParseImport(args)
	return importCommand(o), err
}

func parseLandCommand(args []string) (Command, error) {
	o, err := importer.ParseLand(args)
	return landCommand(o), err
}

func parseSyncCommand(args []string) (Command, error) {
	args, name, err := repo.TakeWorkspace(args, nil)
	if err != nil {
		return nil, err
	}
	o, err := repo.ParseSync(args)
	o.Workspace = name
	return syncCommand(o), err
}

func parseVerifyCommand(args []string) (Command, error) {
	o, err := importer.ParseVerify(args)
	return verifyCommand(o), err
}

func parseRmCommand(args []string) (Command, error) {
	o, err := workspace.ParseRm(args)
	return rmCommand(o), err
}

func parseGCCommand(args []string) (Command, error) {
	o, err := workspace.ParseGC(args)
	return gcCommand(o), err
}

func parseCleanCommand(args []string) (Command, error) {
	o, err := emu.ParseClean(args)
	return cleanCommand(o), err
}

// defaultProxyLines is how many log lines denied and allowed show.
const defaultProxyLines = 40

func parseProxyLog(kind string) func([]string) (Command, error) {
	return func(args []string) (Command, error) { return parseLogArgs(kind, args) }
}

// parseLogArgs parses `[--json] [N]` of emu denied and emu allowed.
func parseLogArgs(kind string, args []string) (proxyLogCommand, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	pos, err := operands(rest, 1)
	if err != nil {
		return proxyLogCommand{}, err
	}
	n := defaultProxyLines
	if len(pos) == 1 {
		if n, err = strconv.Atoi(pos[0]); err != nil || n < 1 {
			return proxyLogCommand{}, sys.UsageError{Msg: "bad count: " + pos[0]}
		}
	}
	return proxyLogCommand{kind: kind, lines: n, json: asJSON}, nil
}

// parseLs parses `emu ls [--json]`.
func parseLs(args []string) (Command, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	if _, err := operands(rest, 0); err != nil {
		return nil, err
	}
	return lsCommand{json: asJSON}, nil
}

func first(s []string) string {
	if len(s) > 0 {
		return s[0]
	}
	return ""
}

type runCommand struct{ *driver.RunOptions }

type importCommand importer.ImportOptions

type landCommand importer.LandOptions

type syncCommand repo.SyncOptions

type verifyCommand importer.VerifyOptions

// buildCommand holds emu build's targets (DECISIONS D-120): all or refresh alone, or base and extension names. local
// builds the base image from the embedded assets instead of pulling the published one (DECISIONS D-162). print shows an
// extension's Dockerfile instead of building it.
type buildCommand struct {
	all, refresh, base, local, print bool

	names []string // extension names, in the order given
}

type upCommand struct{}

type downCommand struct{}

// purgeCommand is emu down --purge.
type purgeCommand struct{}

func (purgeCommand) anyPorts() {}

func (purgeCommand) Exec(c *config.Config) error { return emu.Purge(c) }

func parseDown(args []string) (Command, error) {
	rest, purge := sys.TakeFlag(args, "--purge")
	if _, err := operands(rest, 0); err != nil {
		return nil, err
	}
	if purge {
		return purgeCommand{}, nil
	}
	return downCommand{}, nil
}

type reloadCommand struct{}

type proxyLogCommand struct {
	kind  string // squid access.log result code: TCP_DENIED or TCP_TUNNEL
	lines int
	json  bool // print the entries as a JSON array
	// emu denied only: the session and repo the entries are limited to ("" for any), and whether the macOS VM's
	// background traffic is dropped (everything but --all).
	session, repo  string
	hideBackground bool
}

type lsCommand struct{ json bool }

type diskCommand struct{}

type rmCommand workspace.RmOptions

type gcCommand workspace.GCOptions

type cleanCommand emu.CleanOptions

type reapCommand struct{}

func (reapCommand) noAssets() {}

func (o runCommand) Exec(c *config.Config) error { return o.ExecSession(context.Background(), c) }

// Span names of emu run's steps around the session.
const (
	spanReapCheck   sys.SpanName = "reap.check"
	spanOutboxOffer sys.SpanName = "outbox.offer"
)

func (o runCommand) ExecSession(ctx context.Context, c *config.Config) error {
	_, span := sys.StartSpan(ctx, spanReapCheck)
	warnReapNotLoaded(c.StateDir)
	span.End(nil)
	err := emu.Run(ctx, c, o.RunOptions, func(repoArg string, name repo.WorkspaceName) error {
		return landCommand{RepoArg: repoArg, Workspace: name, Import: true}.Exec(c)
	})
	_, span = sys.StartSpan(driver.ToolExited(ctx), spanOutboxOffer)
	afterSession(c, o.RepoArg, o.Workspace, err, sys.StdConsole())
	span.End(nil)
	return err
}

// resumesSchedules is whether a successful import o ends a schedule's refused-import pause: a schedule imports the
// repo's own workspace, so a task's or a named workspace's import deals with nothing it refused.
func resumesSchedules(o importCommand) bool {
	return o.Task == nil && o.Workspace == (repo.WorkspaceName{})
}

// noteOwn says which workspace a command on the repo at arg uses when it names none and the repo has others.
func noteOwn(c *config.Config, arg string, name repo.WorkspaceName, task *repo.TaskName) {
	if name != (repo.WorkspaceName{}) || task != nil {
		return
	}
	if root, err := repo.ResolveRepo(context.Background(), arg); err == nil {
		workspace.NoteOwn(context.Background(), c, root)
	}
}

// Exec imports, then, for an import of the repo's own workspace, lets the schedules of that repo that a refused import
// paused run again: the owner has dealt with what the import refused.
func (o importCommand) Exec(c *config.Config) error {
	noteOwn(c, o.RepoArg, o.Workspace, o.Task)
	if err := emu.Import(c, importer.ImportOptions(o)); err != nil || !resumesSchedules(o) {
		return err
	}
	if root, err := repo.ResolveRepo(context.Background(), o.RepoArg); err == nil {
		schedule.ClearRefused(c.StateDir, root.String())
	}
	return nil
}
func (o syncCommand) Exec(c *config.Config) error {
	noteOwn(c, o.RepoArg, o.Workspace, nil)
	return emu.Sync(c, repo.SyncOptions(o))
}
func (o verifyCommand) Exec(c *config.Config) error {
	if o.Branch != nil { // HEAD is the host's
		noteOwn(c, o.RepoArg, o.Workspace, o.Task)
	}
	return emu.Verify(c, importer.VerifyOptions(o))
}
func (o landCommand) Exec(c *config.Config) error {
	if o.Import || slices.ContainsFunc(o.Branches, importer.LandBranch.Own) {
		noteOwn(c, o.RepoArg, o.Workspace, nil)
	}
	tasks := func(root repo.Path) (importer.Landables, error) {
		h, err := task.StdHost(c)
		if err != nil {
			return importer.Landables{}, err
		}
		return h.Landable(root, time.Now())
	}
	if o.Import {
		return emu.ImportAndLand(c, importer.LandOptions(o), tasks, func(root repo.Path) {
			if resumesSchedules(importCommand{Workspace: o.Workspace}) {
				schedule.ClearRefused(c.StateDir, root.String())
			}
		})
	}
	return emu.Land(c, importer.LandOptions(o), tasks)
}
func (o rmCommand) Exec(c *config.Config) error    { return emu.Remove(c, workspace.RmOptions(o)) }
func (o gcCommand) Exec(c *config.Config) error    { return emu.GC(c, workspace.GCOptions(o)) }
func (o cleanCommand) Exec(c *config.Config) error { return emu.Clean(c, emu.CleanOptions(o)) }
func (o lsCommand) Exec(c *config.Config) error    { return emu.List(c, o.json) }
func (diskCommand) Exec(c *config.Config) error    { return emu.Disk(c) }
func (reapCommand) Exec(c *config.Config) error {
	return reapErrToShow(c.StateDir, reap(c), sys.StdConsole().CanAsk())
}

// reap runs every backend's backstop, reporting every failure.
func reap(c *config.Config) error {
	var errs []error
	for _, d := range emu.Drivers(c).All() {
		errs = append(errs, d.Reap(context.Background()))
	}
	return errors.Join(errs...)
}

type watchCommand dockerdriver.WatchOptions

func parseWatchCommand(args []string) (Command, error) {
	o, err := dockerdriver.ParseWatch(args)
	return watchCommand(o), err
}

func (o watchCommand) Exec(c *config.Config) error {
	return dockerdriver.Watch(c, dockerdriver.WatchOptions(o))
}

// Exec builds o's targets: on macOS into emu's image store, in a build VM (D-512); on a Linux host in its Docker.
func (o buildCommand) Exec(c *config.Config) error {
	if !o.makesBase() && len(o.names) == 0 {
		return noTarget(c)
	}
	if o.print {
		return o.printExtension(c, os.Stdout)
	}
	if o.all || o.refresh || o.buildsApt() { // a bad apt list stops the build before anything is built
		if _, err := policy.Load(c); err != nil {
			return err
		}
	}
	build := o.dockerBuild
	if macOSHost {
		build = o.vmBuild
	}
	err := build(c)
	if o.base {
		if left, lerr := outdatedDefined(c, imageext.HostImages(c.HostStateDir), false); lerr == nil && len(left) > 0 {
			sys.Note("image extensions on an earlier base until rebuilt: %s\n%s", strings.Join(left, ", "), sys.TryLine("emu build refresh"))
		}
	}
	return err
}

// vmBuild is Exec on a macOS host, in a build VM.
func (o buildCommand) vmBuild(c *config.Config) error {
	apt := o.buildsApt() // the golden it goes into needs a base from this binary's sources, which the host may lack
	return vmdriver.BuildImages(context.Background(), c, vmdriver.ImageBuild{
		Base: o.makesBase() || apt, Refresh: o.refresh || apt && !o.base, Local: o.local,
		Extensions: func(im imageext.Images, baseChanges bool) ([]string, error) { return o.extensions(c, im, baseChanges) },
		Each:       buildEach,
		WarnRestart: func() {
			warnLiveSessions(os.Stderr, vmdriver.New(c).LiveSessions, "build", "restarts")
		},
	})
}

// dockerBuild is Exec on a Linux host: the base, then the extensions, in the host's Docker.
func (o buildCommand) dockerBuild(c *config.Config) error {
	if err := docker.NeedDocker(context.Background()); err != nil {
		return err
	}
	if o.makesBase() {
		if err := buildBase(c, o.refresh, o.local); err != nil {
			return err
		}
	}
	names, err := o.extensions(c, imageext.Images{}, false)
	if err != nil {
		return err
	}
	return buildEach(names, func(n imageext.Name) error { return dockerdriver.BuildExtension(c, n) })
}

// extensions is what o builds after the base: every defined extension for all, the outdated ones in im for refresh
// (see outdatedDefined for baseChanges), else the names given.
func (o buildCommand) extensions(c *config.Config, im imageext.Images, baseChanges bool) ([]string, error) {
	switch {
	case o.all:
		return policy.DefinedExtensions(c)
	case o.refresh:
		names, err := outdatedDefined(c, im, baseChanges)
		if err == nil && len(names) == 0 {
			sys.Say(os.Stdout, sys.NoteLine, "no image extension needs a rebuild")
		}
		return names, err
	}
	return o.names, nil
}

// macOSHost is whether this host runs macOS: its sessions leave through the proxy VM and it has no Docker stack; a
// Linux host's leave through the Docker stack (D-512).
var macOSHost = runtime.GOOS == "darwin"

// runningProxyDigest is the digest of the files this host's running proxy serves: the proxy VM's on macOS, the proxy
// container's label on Linux.
func runningProxyDigest(ctx context.Context, c *config.Config) (digest string, up bool) {
	if macOSHost {
		return vmdriver.ProxyVMDigest(c)
	}
	return proxy.RunningDigest(ctx)
}

func (upCommand) Exec(c *config.Config) error {
	if macOSHost {
		if err := vmdriver.StartProxyVM(context.Background(), c); err != nil {
			return err
		}
		sys.Say(os.Stdout, sys.StepLine, "proxy VM up")
		return nil
	}
	if err := docker.NeedDocker(context.Background()); err != nil {
		return err
	}
	if err := dockerdriver.EnsureProxy(context.Background(), c, dockerdriver.CountLive); err != nil {
		return err
	}
	for _, h := range dockerdriver.HelperImages {
		if _, err := h.Ensure(context.Background()); err != nil {
			return err
		}
	}
	sys.Say(os.Stdout, sys.StepLine, "proxy up")
	return nil
}

func (downCommand) Exec(c *config.Config) error {
	if macOSHost {
		warnLiveSessions(os.Stderr, vmdriver.New(c).LiveSessions, "down", "stops")
		// A running VM session's watch does not start it again (DECISIONS D-467).
		ran, err := vmdriver.StopProxyVM(c, true)
		if ran {
			sys.Say(os.Stdout, sys.StepLine, "proxy VM stopped\n  running VM sessions have no proxy until emu run or emu up")
		}
		return err
	}
	if err := docker.NeedDocker(context.Background()); err != nil {
		return err
	}
	warnLiveSessions(os.Stderr, dockerdriver.CountLive, "down", "stops")
	return proxy.DockerCompose(c, "down")
}

// warnLiveSessions says how many sessions are live (live is the count of the sessions that leave through this host's
// proxy) and what stopping or restarting it does to them: each loses its open connections and the proxy is
// unreachable meanwhile. On macOS a VM session's tunnel reaches the proxy VM again by itself once it is back; on Linux
// a container session's network is rejoined to the proxy (`emu reload` does so itself, `emu up` after `emu down`),
// and its disk floor is measured through a helper container meanwhile: a session whose free space stays unmeasured for
// sys.UnmeasuredBound is stopped, so the command still runs.
func warnLiveSessions(w io.Writer, live func(context.Context) (int, error), cmd, verb string) {
	n, err := live(context.Background())
	if err != nil {
		sys.Say(w, sys.WarnLine, "%v", err)
		return
	}
	if n == 0 {
		return
	}
	if macOSHost {
		sys.Say(w, sys.WarnLine, "%d VM(s) live: `emu %s` %s the proxy VM\n  their open connections are reset; new ones fail until it is back", n, cmd, verb)
		return
	}
	sys.Say(w, sys.WarnLine, "%d session(s) live: `emu %s` %s the proxy\n  their open connections are reset; new ones fail until it is back\n  a session whose free disk stays unmeasured for %s is stopped", n, cmd, verb, sys.UnmeasuredBound)
}

func (reloadCommand) Exec(c *config.Config) error {
	if macOSHost {
		warnLiveSessions(os.Stderr, vmdriver.New(c).LiveSessions, "reload", "restarts")
		// The proxy VM renders its files at each boot: stopping it is its reload. A live VM session boots it again at
		// once (D-464), the next one otherwise.
		ran, err := vmdriver.StopProxyVM(c, false)
		if ran {
			sys.Say(os.Stdout, sys.StepLine, "proxy VM stopped; it boots again with the current policy")
		}
		return err
	}
	if err := docker.NeedDocker(context.Background()); err != nil {
		return err
	}
	if err := dockerdriver.SetGoProxyImage(context.Background()); err != nil {
		return err
	}
	warnLiveSessions(os.Stderr, dockerdriver.CountLive, "reload", "restarts")
	if err := proxy.Recreate(c, func() error { return policy.RenderProxyConfig(c) }); err != nil {
		return err
	}
	return dockerdriver.ReconnectProxy(context.Background())
}

// Exec prints the proxy log with the session that had each client address, limited to --session and --repo. A session
// record it cannot read leaves the sessions unknown, which the filters cannot do without.
func (o proxyLogCommand) Exec(c *config.Config) error {
	evs, err := workspace.ReadSessions(c, repo.Slug{})
	filtered := o.session != "" || o.repo != ""
	if err != nil {
		if filtered {
			return err
		}
		sys.Warn("cannot read the session record: %v", err)
	}
	q := proxy.LogQuery{Kind: o.kind, Count: o.lines, JSON: o.json, HideBackground: o.hideBackground}
	if filtered {
		var slug repo.Slug
		if o.repo != "" {
			root, err := repo.ResolveRepo(context.Background(), o.repo)
			if err != nil {
				return err
			}
			if slug, err = repo.SlugOf(root); err != nil {
				return err
			}
		}
		q.Sessions = workspace.FilterSessions(evs, o.session, slug, o.repo != "")
	}
	// A macOS host's sessions leave through the proxy VM, whose tunnels reach Squid from its egress network's gateway
	// (D-511); a Linux host's through the Docker stack (D-512).
	if !macOSHost {
		return proxy.ProxyLog(q, proxy.DockerLog(o.kind, workspace.Resolver(evs, proxy.EgressGateway())))
	}
	s, ok := vmdriver.ProxyVMLog(c, o.kind, workspace.Resolver(evs, proxy.VMEgressGateway.String()))
	if !ok {
		return sys.Refuse("the proxy VM is not running, so there is no proxy log to read", "emu up")
	}
	return proxy.ProxyLog(q, s)
}

type logCommand struct {
	repo string
	json bool
}

// parseLogCommand parses `emu log [--json] [repo]`.
func parseLogCommand(args []string) (Command, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	pos, err := operands(rest, 1)
	if err != nil {
		return nil, err
	}
	return logCommand{repo: cmp.Or(first(pos), "."), json: asJSON}, nil
}

func (o logCommand) Exec(c *config.Config) error { return emu.Log(c, o.repo, o.json) }

type quarantineCommand emu.QuarantineOptions

// parseQuarantineCommand parses `emu quarantine [--lift] [repo]`.
func parseQuarantineCommand(args []string) (Command, error) {
	rest, lift := sys.TakeFlag(args, "--lift")
	pos, err := operands(rest, 1)
	if err != nil {
		return nil, err
	}
	return quarantineCommand{RepoArg: cmp.Or(first(pos), "."), Lift: lift}, nil
}

func (o quarantineCommand) Exec(c *config.Config) error {
	return emu.Quarantine(c, emu.QuarantineOptions(o))
}
