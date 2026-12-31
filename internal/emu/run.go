// Package emu is the workflow behind the commands: run, import, sync, ls, rm, gc and clean. It keeps policy,
// the per-repo lock, the workspace records and the session-end notes, and calls a driver.Driver for the rest.
package emu

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/siblings"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// Drivers is the host's backends (D-512): on macOS the macOS VM driver runs Apple-platform repos and the Linux VM
// driver the Linux route; on Linux the docker driver runs the Linux route, and the macOS VM driver only refuses.
func Drivers(c *config.Config) driver.Registry { return hostDrivers(c) }

// hostDrivers makes Drivers' registry; a test of a whole command replaces it with stand-in backends.
var hostDrivers = func(c *config.Config) driver.Registry {
	vm := vmdriver.New(c)
	if runtime.GOOS == "darwin" {
		return driver.Registry{MacOS: vm, LinuxVM: vmdriver.NewLinux(c), Pinned: pinnedRoute(c)}
	}
	return driver.Registry{Container: dockerdriver.Driver{Config: c}, MacOS: vm, Pinned: pinnedRoute(c)}
}

// pinnedRoute reads the policy's route key for a repo; a policy that cannot be loaded is the caller's error.
func pinnedRoute(c *config.Config) func(repopkg.Path) (repopkg.Route, bool, error) {
	return func(p repopkg.Path) (repopkg.Route, bool, error) {
		if c.ConfigDir == "" {
			return repopkg.RouteLinux, false, nil
		}
		pol, err := policy.Load(c)
		if err != nil {
			return repopkg.RouteLinux, false, err
		}
		r, ok := pol.RepoRoute(p.String())
		return r, ok, nil
	}
}

const RunUsage = `usage: emu run [options] [claude|codex|gemini|omp|shell] [repo] [-- tool args...]

Runs an agent, or a shell, on a clone of the repo; your repo is never touched, and emu import brings the work back.
Arguments after -- go to the tool; for shell they are the command to run instead of bash.

  tool             optional when policy.toml sets tool; a lone argument that is not a tool name is the repo
  repo             the git repository (default: the one containing the current directory)
  --net llm|dev    egress profile: llm = model APIs only; dev = + registries and GitHub, read-only (default dev)
  --mem SIZE       memory (and swap) cap            (default 6g, less under a vm_mem below 8g;
                   a macOS VM takes the policy's mem, at least 4g)
  --shm SIZE       /dev/shm size                    (default 1g; not used on the macOS VM route)
  --cpus N         CPU cap                          (default 3; a macOS VM takes the policy's cpus)
  --timeout DUR    stop the session after DUR       (default 8h; e.g. 90m). Only the
                   time the Mac is awake counts
  --idle-timeout DUR|off
                   stop the session when the tool writes nothing to stdout or stderr for DUR (default off)
  --min-free SIZE  stop the session when free space on its disk drops below SIZE (default 10g)
  --max-build SIZE warn when the repo's build output and caches exceed SIZE (default 5g; deletes nothing)
  --max-home SIZE  macOS VM route: warn when the stored HOME is larger than SIZE (default 1g; 0 turns it off)
  --workspace NAME run in the repo's workspace NAME, made at its first run, with a clone and a HOME of its own, instead
                   of the repo's own workspace: for a second session at the same time
  --yolo           pass the tool's "skip permission prompts" flag (the sandbox is the permission boundary)
  --branch NAME    seed the workspace from this branch instead of the checked-out one (first run or --fresh only)
  --uncommitted    seed the uncommitted changes to tracked files too (first run or --fresh only); emu import leaves
                   them out again
  --fresh          discard this repo's workspace and re-clone from the host repo, after asking
  --force          with --fresh: discard the workspace even when it holds unimported work, and do not ask
  --include PATH   copy an untracked or ignored path into the workspace (repeatable)
  --force-linux    run an Apple-platform repo on the Linux route instead of a macOS VM
  --wait           queue instead of refusing when the host has no VM slot or memory for the session
  --golden NAME    macOS VM route: clone the trial golden NAME instead of the newest golden
  --issue N        stage issue N of the policy's issues_repo at $EMU_CONTEXT/issue-N.md, read-only (repeatable)
  --pr N           the same for pull request N, as $EMU_CONTEXT/pr-N.md (repeatable)
  --issues         the open issues of issues_repo as $EMU_CONTEXT/issues.md and issues.json
  --publish PORT   publish the session's PORT at http://127.0.0.N:PORT and nowhere else (repeatable)

Docs: {docs}/reference/running.md#options
`

// ScheduleTickEnv is set in the environment of the emu run a schedule's tick starts; such a run defaults
// --idle-timeout to ScheduleIdleTimeout. A flag or the policy's idle_timeout still wins.
const ScheduleTickEnv = "EMU_SCHEDULE_TICK"

// ScheduleIdleTimeout is a schedule tick's --idle-timeout default.
const ScheduleIdleTimeout = sys.Timeout(20 * time.Minute)

// tickConfig is c scoped to the policy of the repo at root (config.Config.PolicyRepo) when a schedule's tick started
// this command, so another repo's faulty [repo] table does not stop it; else c.
func tickConfig(c *config.Config, root repopkg.Path) *config.Config {
	if os.Getenv(ScheduleTickEnv) == "" {
		return c
	}
	scoped := *c
	scoped.PolicyRepo = root.String()
	return &scoped
}

// idleDefault sets a schedule tick's --idle-timeout default when no flag gave one (tick: ScheduleTickEnv is set), and
// notes that the limit is ignored at a terminal when the flag gave one there. tl is the tool the run takes; one that
// buffers its output (tool.BuffersOutput: claude -p, gemini -p -o json) gets no default: its silence is its whole run,
// and --timeout still ends a hung one. It runs before the policy is applied, which then overwrites the default with the
// policy's idle_timeout, "off" included.
func idleDefault(o *driver.RunOptions, tl tool.Tool, tick, tty bool) {
	switch {
	case o.Given["--idle-timeout"] && tty && o.IdleTimeout > 0:
		sys.Note("--idle-timeout ignored: this session is at a terminal")
	case tick && !o.Given["--idle-timeout"] && !tool.BuffersOutput(tl, o.Extra):
		o.IdleTimeout = ScheduleIdleTimeout
	}
}

// toolOf is the tool p names for the repo at root, "" for none.
func toolOf(p *policy.Policy, root string) tool.Tool {
	probe := driver.RunOptions{Given: map[string]bool{}}
	p.Apply(&probe, root, driver.Defaults{})
	return probe.Tool
}

// policyTool is the tool a run of the repo at root takes: the one named on the command line, else the policy's; "" for
// none, which resolveRun refuses.
func policyTool(c *config.Config, o *driver.RunOptions, root string) (tool.Tool, error) {
	if o.Tool != "" {
		return o.Tool, nil
	}
	p, err := policy.Load(c)
	if err != nil {
		return "", err
	}
	return toolOf(p, root), nil
}

// repoIdleDefault is idleDefault for a run of the repo at root. Only a schedule tick's default depends on the tool, so
// only a tick reads the policy for it.
func repoIdleDefault(c *config.Config, o *driver.RunOptions, root string) error {
	tick := os.Getenv(ScheduleTickEnv) != ""
	tl := o.Tool
	if tick {
		var err error
		if tl, err = policyTool(c, o, root); err != nil {
			return err
		}
	}
	idleDefault(o, tl, tick, sys.IsTTY(os.Stdin) && sys.IsTTY(os.Stdout))
	return nil
}

// runFlag is one emu run option. set returns o with the option applied; v is "" for an option without a value.
type runFlag struct {
	Valued bool
	set    func(o driver.RunOptions, v string) (driver.RunOptions, error)
}

func valued(set func(o driver.RunOptions, v string) (driver.RunOptions, error)) runFlag {
	return runFlag{Valued: true, set: set}
}

func toggle(set func(o driver.RunOptions) driver.RunOptions) runFlag {
	return runFlag{set: func(o driver.RunOptions, _ string) (driver.RunOptions, error) { return set(o), nil }}
}

var helpFlag = runFlag{set: func(driver.RunOptions, string) (driver.RunOptions, error) {
	return driver.RunOptions{}, sys.UsageError{Help: true}
}}

// RunFlags is every emu run option. Never written after initialisation.
var RunFlags = map[string]runFlag{
	// Validated by finishRun, after the positionals, so a bad tool is reported before a bad --net.
	"--net": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		o.Net = proxy.NetProfile(v)
		return o, nil
	}),
	"--mem": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		m, err := sys.ParseMem(v)
		if err != nil {
			return o, err
		}
		o.Mem = &m
		return o, nil
	}),
	"--shm": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		m, err := sys.ParseMem(v)
		if err != nil {
			return o, err
		}
		o.Shm = &m
		return o, nil
	}),
	"--cpus": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		o.CPUs = v
		return o, nil
	}),
	"--timeout": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		t, err := sys.ParseTimeout(v)
		o.Timeout = t
		return o, err
	}),
	"--idle-timeout": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		t, err := driver.ParseIdleTimeout(v)
		o.IdleTimeout = t
		return o, err
	}),
	"--min-free": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		s, err := sys.ParseSize(v)
		o.MinFree = s
		return o, err
	}),
	"--max-build": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		s, err := sys.ParseSize(v)
		o.MaxBuild = s
		return o, err
	}),
	"--max-home": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		s, err := sys.ParseSizeOrOff(v)
		o.MaxHome = s
		return o, err
	}),
	"--branch": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		b, err := repopkg.ParseBranchName(v)
		if err != nil {
			return o, err
		}
		o.Branch = &b
		return o, nil
	}),
	"--include": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		o.Include = append(slices.Clip(o.Include), v)
		return o, nil
	}),
	"--publish": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		n, err := driver.ParsePort("--publish", v)
		if err != nil {
			return o, err
		}
		if slices.Contains(o.Publish, n) {
			return o, sys.Errorf("--publish %d is given twice", n)
		}
		o.Publish = append(slices.Clip(o.Publish), n)
		return o, nil
	}),
	"--golden": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		o.Golden = v
		return o, driver.CheckTrialName("--golden", v)
	}),
	"--workspace": valued(func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		n, err := repopkg.ParseWorkspaceName(v)
		o.Workspace = n
		return o, err
	}),
	"--issue":       valued(numberFlag("--issue", func(o *driver.RunOptions) *[]int { return &o.Issues })),
	"--pr":          valued(numberFlag("--pr", func(o *driver.RunOptions) *[]int { return &o.PRs })),
	"--issues":      toggle(func(o driver.RunOptions) driver.RunOptions { o.IssueList = true; return o }),
	"--yolo":        toggle(func(o driver.RunOptions) driver.RunOptions { o.Yolo = true; return o }),
	"--uncommitted": toggle(func(o driver.RunOptions) driver.RunOptions { o.Uncommitted = true; return o }),
	"--fresh":       toggle(func(o driver.RunOptions) driver.RunOptions { o.Fresh = true; return o }),
	"--force":       toggle(func(o driver.RunOptions) driver.RunOptions { o.Force = true; return o }),
	"--force-linux": toggle(func(o driver.RunOptions) driver.RunOptions { o.ForceLinux = true; return o }),
	"--wait":        toggle(func(o driver.RunOptions) driver.RunOptions { o.Wait = true; return o }),
	"-h":            helpFlag,
	"--help":        helpFlag,
}

// ParseRun parses flags (accepted before or after the positionals, like the Bash version) and positionals.
func ParseRun(args []string) (*driver.RunOptions, error) {
	o, pos, err := ScanRunArgs(args)
	if err != nil {
		return nil, err
	}
	return finishRun(o, pos)
}

// ScanRunArgs applies the flags in order and collects the positionals; everything after "--" is for the tool.
func ScanRunArgs(args []string) (driver.RunOptions, []string, error) {
	o := driver.RunOptions{Net: proxy.NetDev, CPUs: "3", Timeout: driver.DefaultTimeout, MinFree: sys.DefaultMinFree, MaxBuild: defaultMaxBuild, MaxHome: defaultMaxHome,
		Given: map[string]bool{}}
	var pos []string
	for i := 0; i < len(args); i++ {
		a, v := args[i], ""
		f, isFlag := RunFlags[a]
		switch {
		case a == "--":
			o.Extra = append(o.Extra, args[i+1:]...)
			return o, pos, nil
		case !isFlag && strings.HasPrefix(a, "-"):
			return o, nil, sys.UsageError{Msg: "unknown option: " + a}
		case !isFlag:
			pos = append(pos, a)
			continue
		case f.Valued:
			if i+1 >= len(args) {
				return o, nil, sys.UsageError{Msg: a + " needs a value"}
			}
			i++
			v = args[i]
		}
		var err error
		if o, err = f.set(o, v); err != nil {
			return o, nil, err
		}
		if f.Valued {
			o.Given[a] = true
		}
	}
	return o, pos, nil
}

// finishRun checks the flags against each other and reads the positionals: the tool, then an optional repo. A lone
// positional that is not a tool name is the repo; the policy then has to name the tool (Config.Run).
func finishRun(o driver.RunOptions, pos []string) (*driver.RunOptions, error) {
	if o.Force && !o.Fresh {
		return nil, sys.UsageError{Msg: "--force applies only to --fresh"}
	}
	if o.Uncommitted && o.Branch != nil {
		return nil, sys.UsageError{Msg: "--uncommitted seeds the checked-out branch and takes no --branch"}
	}
	if len(pos) > 2 {
		return nil, sys.UsageError{Msg: fmt.Sprintf("too many arguments: %s (emu run takes a tool and a repo)", strings.Join(pos, " "))}
	}
	o.RepoArg = "."
	if o.Given == nil {
		o.Given = map[string]bool{}
	}
	if o.Uncommitted {
		o.Given["--uncommitted"] = true
	}
	if len(pos) > 0 {
		tool, err := tool.ParseTool(pos[0])
		switch {
		case err == nil:
			o.Tool, o.Given["tool"] = tool, true
			pos = pos[1:]
		case len(pos) == 2:
			return nil, err
		}
	}
	if len(pos) == 1 {
		o.RepoArg = pos[0]
		if err := nearTool(pos[0]); err != nil {
			return nil, err
		}
	}
	var err error
	if o.Net, err = proxy.ParseNetProfile(string(o.Net)); err != nil {
		return nil, err
	}
	return &o, nil
}

// nearTool is the error for a lone positional arg that is no directory but is a typo of a tool name, which would
// otherwise surface as "no such directory". Anything else, including a real directory, is nil.
func nearTool(arg string) error {
	if st, err := os.Stat(arg); err == nil && st.IsDir() {
		return nil
	}
	var names []string
	for _, spec := range tool.ToolTable() {
		names = append(names, string(spec.Tool))
	}
	if sys.Nearest(arg, names) == "" {
		return nil
	}
	return sys.UsageError{Msg: fmt.Sprintf("%s is not a tool (%s), and no such directory", arg, strings.Join(names, ", "))}
}

// Span names of a session run's orchestration. Each is a step of session.start unless it says otherwise.
const (
	spanTempSweep     sys.SpanName = "temp.sweep"
	spanRepoResolve   sys.SpanName = "repo.resolve"
	spanSlug          sys.SpanName = "slug"
	spanRoute         sys.SpanName = "route"
	spanDockerNeed    sys.SpanName = "docker.need"
	spanResolveRun    sys.SpanName = "resolve.run"
	spanLock          sys.SpanName = "workspace.lock"
	spanAdmit         sys.SpanName = "admit"
	spanPreflight     sys.SpanName = "preflight"
	spanLive          sys.SpanName = "live"
	spanProveIdle     sys.SpanName = "prove-idle"
	spanDoctor        sys.SpanName = "doctor"
	spanImageCheck    sys.SpanName = "image.check"
	spanFresh         sys.SpanName = "fresh"
	spanPublishLease  sys.SpanName = "publish.lease"
	spanGitHubContext sys.SpanName = "github.context"
	spanLoginStage    sys.SpanName = "login.stage"
	spanSeed          sys.SpanName = "seed"
	spanUseNote       sys.SpanName = "use.note"
	spanBuildSize     sys.SpanName = "buildsize.warn"
	spanMCPSession    sys.SpanName = "mcp.session"
	spanGuideStage    sys.SpanName = "guide.stage"
	spanVerifyStage   sys.SpanName = "verify.stage"
	spanPrecheck      sys.SpanName = "precheck.policy"
	spanSessionRecord sys.SpanName = "session.record"
	// Steps of session.end.
	spanRecordEnd sys.SpanName = "session.record.end"
	spanWorkCheck sys.SpanName = "work.check"
	spanHandoff   sys.SpanName = "handoff.read"
	spanOfferLand sys.SpanName = "land.offer"
)

// LandFlow is emu land --import on the workspace name of the repo repoArg names (ImportAndLand), as emu run's end
// starts it.
type LandFlow func(repoArg string, name repopkg.WorkspaceName) error

// Run starts an agent session. Apple-platform repos take the macOS VM backend and never fall back to another. ctx is
// the trace parent of its steps (the run's session.start, driver.StartPhases). land is what a yes at its end runs.
func Run(ctx context.Context, c *config.Config, o *driver.RunOptions, land LandFlow) error {
	o.Held = tickSlot() // first, so that no process started before the session inherits the slot
	defer o.Held.Release()
	rc, err := runRepo(ctx, c, o, land)
	if err != nil {
		return err
	}
	return sys.ExitError{Code: rc}
}

// RunTrial runs o's session in the workspace o names as emu run does, without emu run's end: it names no import,
// shows no handoff note and offers nothing, and returns the tool's exit status. `emu doctor --task REPO --hooks` runs
// its trial commit through it (DECISIONS D-546).
func RunTrial(ctx context.Context, c *config.Config, o *driver.RunOptions) (int, error) {
	return runRepo(ctx, c, o, nil)
}

// runRepo runs a session of the repo o names in the workspace o names (runIn) and returns the tool's exit status.
func runRepo(ctx context.Context, c *config.Config, o *driver.RunOptions, land LandFlow) (int, error) {
	ctx = docker.WithFacts(ctx) // the engine's version and the session image are asked of the daemon once per start
	_, span := sys.StartSpan(ctx, spanTempSweep)
	c.SweepTemp()
	span.End(nil)
	sctx, span := sys.StartSpan(ctx, spanRepoResolve)
	root, err := repopkg.ResolveRepo(sctx, o.RepoArg)
	span.End(err)
	if err != nil {
		return 0, err
	}
	c = tickConfig(c, root)
	if err := repoIdleDefault(c, o, root.String()); err != nil {
		return 0, err
	}
	_, span = sys.StartSpan(ctx, spanSlug)
	slug, err := workspace.SlugOf(c, root, o.Workspace)
	span.End(err)
	if err != nil {
		return 0, err
	}
	if err := refuseQuarantinedRepo(c, root); err != nil { // before a new workspace gets a record
		return 0, err
	}
	rc, _, err := runIn(ctx, c, o, root, slug, land)
	return rc, err
}

// refuseQuarantinedRepo refuses while the repo at root is quarantined, whichever of its workspaces a session names.
func refuseQuarantinedRepo(c *config.Config, root repopkg.Path) error {
	own, err := repopkg.SlugOf(root)
	if err != nil {
		return err
	}
	return workspace.RefuseQuarantined(c, own)
}

// RunTask runs task t's session in the task's own workspace (docs/design/host-tasks.md section 4.3), seeded from the
// task's base on its first run, with o as TaskOptions made it. It returns the tool's exit status and why the backend
// ended the session (a driver.End* reason, "" when the tool exited on its own); nothing is asked and nothing imported
// here.
func RunTask(ctx context.Context, c *config.Config, t workspace.Task, o *driver.RunOptions) (int, string, error) {
	c.SweepTemp()
	root, err := taskRoot(c, t)
	if err != nil {
		return 0, "", err
	}
	base, err := repopkg.ParseBranchName(t.Base)
	if err != nil {
		return 0, "", err
	}
	o.Branch = &base
	return runIn(ctx, c, o, root, t.Slug, nil)
}

// runIn runs a session of the repo at root in the workspace slug: the repo's own, a named one or one of its tasks'.
// When that one is busy, an emu run may take another (claimOther), which o.Workspace then names. land is set
// for an emu run, which at its end names emu import and may offer land; nil is an unattended run.
func runIn(ctx context.Context, c *config.Config, o *driver.RunOptions, root repopkg.Path, slug repopkg.Slug, land LandFlow) (int, string, error) {
	d, rp, err := pickRun(ctx, c, o, root, slug)
	if err != nil {
		return 0, "", err
	}
	// Before the workspace lock: a prompt, or the rebuild a match makes, must not hold it (D-556).
	if land != nil {
		if err := offerHomeSeed(c, o, &rp); err != nil {
			return 0, "", err
		}
		if err := cliCheck(ctx, c, d, o, root); err != nil {
			return 0, "", err
		}
		if err := offerApt(ctx, c, d.Kind(), root.String(), o.Image); err != nil {
			return 0, "", err
		}
	}
	slug, lock, idle, err := claimRun(ctx, c, d, o, root, slug, land != nil)
	if err != nil {
		return 0, "", err
	}
	defer lock.Release()
	rp.slug = slug
	prevHead := workspace.HostHead(c, slug, d.Kind())
	sctx, span := sys.StartSpan(ctx, spanAdmit)
	err = workspace.Admit(sctx, c, slug, root, o.Fresh, true)
	span.End(err)
	if err != nil {
		return 0, "", err
	}
	// Again after Admit: a quarantine marks the repo first and then each workspace that has a record, so it either marked
	// this one or is seen here.
	if err := refuseQuarantinedRepo(c, root); err != nil {
		return 0, "", err
	}
	w := workspace.Info{Kind: d.Kind(), Slug: slug}
	sctx, span = sys.StartSpan(ctx, spanPreflight)
	err = preflight(c, sctx, d, o, root, w, idle, lock)
	span.End(err)
	if err != nil {
		return 0, "", err
	}
	// Read before the seed: a commit made meanwhile then gives a needless note rather than a missing one.
	heads := hostHeads{now: hostHead(ctx, root), prev: prevHead}
	rc, reason, err := runSession(c, ctx, d, o, root, rp, idle, heads)
	if err != nil {
		return 0, "", err
	}
	if land != nil && !driver.SessionStartFailed(rc) {
		if reason == driver.EndDeadline {
			sys.Note("%s", deadlineNote(o, root))
		}
		endRun(driver.ToolExited(ctx), c, d, w, root, lock, land)
	}
	return rc, reason, nil
}

// claim takes slug's lock without waiting and proves the workspace idle on d. A busy one is a workspace.LiveError.
func claim(ctx context.Context, c *config.Config, d driver.Driver, slug repopkg.Slug) (*workspace.Lock, workspace.Idle, error) {
	_, span := sys.StartSpan(ctx, spanLock)
	lock, err := workspace.LockWorkspace(c, slug)
	span.End(err)
	if err != nil {
		return nil, workspace.Idle{}, err
	}
	sctx, span := sys.StartSpan(ctx, spanLive)
	live, err := d.Live(sctx, slug)
	span.End(err)
	if err == nil {
		_, span = sys.StartSpan(ctx, spanProveIdle)
		var idle workspace.Idle
		idle, err = workspace.ProveIdle(lock, live)
		span.End(err)
		if err == nil {
			return lock, idle, nil
		}
	}
	lock.Release()
	return nil, workspace.Idle{}, err
}

// claimRun claims the workspace a session of o runs in: slug, or for an emu run that finds it busy the one claimOther
// gives. An emu run in the repo's own workspace says so when the repo has others.
func claimRun(ctx context.Context, c *config.Config, d driver.Driver, o *driver.RunOptions, root repopkg.Path, slug repopkg.Slug, emuRun bool) (
	repopkg.Slug, *workspace.Lock, workspace.Idle, error) {
	lock, idle, err := claim(ctx, c, d, slug)
	if !emuRun {
		return slug, lock, idle, err
	}
	var busy workspace.LiveError
	if errors.As(err, &busy) {
		return claimOther(ctx, c, d, o, root, busy)
	}
	if err == nil && o.Workspace == (repopkg.WorkspaceName{}) {
		workspace.NoteOwn(ctx, c, root)
	}
	return slug, lock, idle, err
}

// claimOther is an emu run that found its workspace busy (D-726). It claims the workspace with the lowest number from 2
// that is free, and takes it once the person at the terminal agrees; o.Workspace then names it. Where it cannot ask, it
// refuses and names the flag. With --fresh it offers none: the flags that discard the busy workspace would then discard
// the other one.
func claimOther(ctx context.Context, c *config.Config, d driver.Driver, o *driver.RunOptions, root repopkg.Path, busy workspace.LiveError) (
	repopkg.Slug, *workspace.Lock, workspace.Idle, error) {
	fail := func(err error) (repopkg.Slug, *workspace.Lock, workspace.Idle, error) {
		return repopkg.Slug{}, nil, workspace.Idle{}, err
	}
	if err := refuseQuarantinedRepo(c, root); err != nil {
		return fail(err)
	}
	if o.Fresh {
		return fail(busy)
	}
	name, slug, lock, idle, err := claimFree(ctx, c, d, root)
	if err != nil {
		return fail(err)
	}
	con := console()
	if !con.CanAsk() {
		lock.Release()
		try := "emu ls"
		if o.Workspace == (repopkg.WorkspaceName{}) {
			try = sys.Rerun(name.Args()...)
		}
		return fail(sys.Refuse(fmt.Sprintf("workspace %s is in use\n  --workspace %s runs a second session, in a workspace of its own", busy.Slug, name), try))
	}
	about := "it has a clone and a HOME of its own"
	if _, made := workspace.LoadRecords(c)[slug]; !made {
		about = "it is new: a clone and a HOME of its own, with no logins yet"
	}
	sys.Note("workspace %s is in use\n  workspace %s is free; %s", busy.Slug, name, about)
	yes, err := con.Ask("Start in workspace " + name.String() + "?")
	if err == nil && !yes {
		err = busy
	}
	if err != nil {
		lock.Release()
		return fail(err)
	}
	o.Workspace = name
	return slug, lock, idle, nil
}

// claimFree claims the repo's workspace with the lowest number from 2 that is free: not busy, not quarantined and not
// another repo's.
func claimFree(ctx context.Context, c *config.Config, d driver.Driver, root repopkg.Path) (
	name repopkg.WorkspaceName, slug repopkg.Slug, lock *workspace.Lock, idle workspace.Idle, err error) {
	for n := 2; ; n++ {
		if name, err = repopkg.ParseWorkspaceName(strconv.Itoa(n)); err != nil {
			return name, slug, nil, idle, err
		}
		if slug, err = workspace.SlugOf(c, root, name); err != nil {
			var foreign sys.Refusal
			if errors.As(err, &foreign) {
				continue
			}
			return name, slug, nil, idle, err
		}
		if _, q := workspace.Quarantined(c, slug); q {
			continue
		}
		var busy workspace.LiveError
		if lock, idle, err = claim(ctx, c, d, slug); !errors.As(err, &busy) {
			return name, slug, lock, idle, err
		}
	}
}

// needDocker is pickRun's Docker probe; tests replace it.
var needDocker = docker.NeedDocker

// pickRun picks the backend of a session on root, checks Docker when the backend is the container route's (a VM
// session needs none, D-512), and applies the policy to o (resolveRun).
func pickRun(ctx context.Context, c *config.Config, o *driver.RunOptions, root repopkg.Path, slug repopkg.Slug) (driver.Driver, resolvedRun, error) {
	sctx, span := sys.StartSpan(ctx, spanRoute)
	d, err := Drivers(c).For(sctx, root, o.ForceLinux)
	span.End(err)
	if err != nil {
		return nil, resolvedRun{}, err
	}
	if !d.Kind().VM() {
		if err := sys.InSpan(ctx, spanDockerNeed, needDocker); err != nil {
			return nil, resolvedRun{}, err
		}
	}
	sctx, span = sys.StartSpan(ctx, spanResolveRun)
	rp, err := resolveRun(sctx, c, o, root, d)
	span.End(err)
	rp.slug = slug
	return d, rp, err
}

// endRun is an attended session's end: it says how to bring the work back, shows the agent's handoff note and may
// offer to land it. ctx is the trace parent of its steps (the run's session.end).
func endRun(ctx context.Context, c *config.Config, d driver.Driver, w workspace.Info, root repopkg.Path, lock *workspace.Lock, land LandFlow) {
	wctx, span := sys.StartSpan(ctx, spanWorkCheck)
	st := sessionEnded(wctx, c, w, root)
	span.End(nil)
	con := console()
	sctx, span := sys.StartSpan(ctx, spanHandoff)
	showHandoff(con, func() ([]byte, error) { return ReadHandoff(sctx, c, d, w.Slug) })
	span.End(nil)
	_, span = sys.StartSpan(ctx, spanOfferLand)
	offerLand(root, repopkg.NameIn(root.String(), w.Slug), lock.Release, st, con, land)
	span.End(nil)
}

// noteUse records how this session opens the repo's HOME and its clone on route k, which this start made or not, and
// warns, without refusing, when an earlier session on untrusted input (--net llm or staged GitHub text) may have left
// something in either for this wider one to load. A failure to record is a warning: the session is not the record's to
// stop.
func noteUse(c *config.Config, slug repopkg.Slug, k workspace.Kind, made bool, o *driver.RunOptions) {
	github := !(ghctx.Request{Issues: o.Issues, PRs: o.PRs, List: o.IssueList}).Empty()
	home, herr := workspace.NoteHomeUse(c, slug, o.Net, github, o.Yolo)
	clone, cerr := workspace.NoteCloneUse(c, slug, k, made, o.Net, github, o.Yolo)
	if err := errors.Join(herr, cerr); err != nil {
		sys.Warn("cannot record how the workspace and HOME are used: %v", err)
	}
	if w := workspace.TaintWarning(c, slug, home.WarnsFor(o.Net), clone.WarnsFor(o.Net)); w != "" {
		sys.Warn("%s", w)
	}
}

// runSession runs the session on its idle workspace: it leases the address of its published ports, stages its GitHub
// context and its tool's shared login, seeds the workspace, records or notes the host's HEAD (noteHostHead), notes how
// the workspace and HOME are used (noteUse), warns about build size, then runs the tool, with the policy of its import
// pre-check and its emu-verify, and returns its status.
func runSession(c *config.Config, ctx context.Context, d driver.Driver, o *driver.RunOptions, root repopkg.Path, rp resolvedRun, idle workspace.Idle, heads hostHeads) (int, string, error) {
	_, span := sys.StartSpan(ctx, spanPublishLease)
	pub, unlease, err := leasePublish(c, o)
	span.End(err)
	if err != nil {
		return 0, "", err
	}
	defer unlease()
	o.OwnLogin = ownLogin(o, os.Getenv(ScheduleTickEnv) != "")
	sctx, span := sys.StartSpan(ctx, spanGitHubContext)
	ghDir, unstage, err := stageGitHubContext(sctx, c, o, ghctx.HostGH{Dir: os.TempDir(), Host: o.GHHost}, !sys.StdConsole().CanAsk())
	span.End(err)
	if err != nil {
		return 0, "", err
	}
	defer unstage()
	sctx, span = sys.StartSpan(ctx, spanLoginStage)
	staged, unstageLogin, err := stageLogin(c, sctx, o, time.Now())
	span.End(err)
	if err != nil {
		return 0, "", err
	}
	defer unstageLogin()
	if err := requireClaudeKey(c, o); err != nil {
		return 0, "", err
	}
	noteNoCredential(c, o, staged)
	buildSize, seeded, err := seedSession(ctx, d, o, root, rp, idle)
	if err == nil || seeded != nil {
		noteHostHead(ctx, c, o, root, rp.slug, d.Kind(), heads.now, heads.prev, seeded)
		_, span = sys.StartSpan(ctx, spanUseNote)
		noteUse(c, rp.slug, d.Kind(), seeded != nil, o)
		span.End(nil)
	}
	if err != nil {
		return 0, "", err
	}
	if err := checkHomeLogin(ctx, c, d, o, rp.slug, staged); err != nil {
		return 0, "", err
	}
	return runTool(c, ctx, d, root, idle, driver.Session{Opts: o, Slug: rp.slug, GitHubContext: ghDir, Login: staged.dir,
		LoginKey: staged.key, LoginExpires: staged.expires, Publish: pub}, buildSize)
}

// seedSession seeds the workspace for the session and starts measuring its build size in the background; the returned
// buildSizeWarn prints the warning. The seed bundles the policy base, else a task's default trunk (o.Trunk). seeded is
// the clone Driver.Seed made, nil for none, also with an error.
func seedSession(ctx context.Context, d driver.Driver, o *driver.RunOptions, root repopkg.Path, rp resolvedRun, idle workspace.Idle) (size *buildSizeWarn, seeded *newClone, err error) {
	slug := rp.slug
	spec := driver.SeedSpec{Root: root, Slug: slug, Branch: o.Branch, Base: o.Base, Include: rp.include, Context: rp.context,
		HomeSeed: rp.homeSeed, Siblings: rp.siblings, HostIdentity: o.HostGitIdentity, Depth: o.SeedDepth}
	if o.Base == nil && o.Trunk != nil {
		spec.Base, spec.BaseFrom = o.Trunk, repopkg.BaseFromOriginHead
	}
	var clone newClone
	if o.Uncommitted {
		spec.WorkCommit = &clone.workSeed
	}
	err = sys.InSpan(ctx, spanSeed, func(ctx context.Context) error {
		made, err := d.Seed(ctx, idle, spec)
		if made {
			seeded = &clone
		}
		return err
	})
	if err != nil {
		return nil, seeded, err
	}
	return startBuildSizeWarn(ctx, slug, rp.build, o.MaxBuild, func(ctx context.Context, b repopkg.Build) (sys.Size, error) { return d.Size(ctx, slug, b) }), seeded, nil
}

// runTool stages the session's MCP gateway, guide and emu-verify and reads its import pre-check's policy into s, then
// runs the tool and records the session's start and end.
func runTool(c *config.Config, ctx context.Context, d driver.Driver, root repopkg.Path, idle workspace.Idle, s driver.Session, buildSize *buildSizeWarn) (int, string, error) {
	defer buildSize.finish() // a start that ends before the tool starts drops the measurement
	o := s.Opts
	sctx, span := sys.StartSpan(ctx, spanMCPSession)
	mcp, ghDir, markMCPStaged, unstageMCP, err := sessionMCP(c, sctx, o, root, s.Slug, s.GitHubContext)
	span.End(err)
	if err != nil {
		return 0, "", err
	}
	defer unstageMCP()
	_, span = sys.StartSpan(ctx, spanGuideStage)
	ghDir, unstageGuide, err := stageGuide(c, d.Kind(), ghDir)
	span.End(err)
	if err != nil {
		return 0, "", err
	}
	defer unstageGuide()
	_, span = sys.StartSpan(ctx, spanVerifyStage)
	err = stageVerify(ghDir, d.RegistryURL(), o)
	span.End(err)
	if err != nil {
		return 0, "", err
	}
	sctx, span = sys.StartSpan(ctx, spanPrecheck)
	pre, err := precheckPolicy(sctx, c, root, s.Slug, d.Kind())
	span.End(err)
	if err != nil {
		return 0, "", err
	}
	rec := newSessionRecord(ctx, c, d.Kind(), o, root, s.Slug)
	started := rec.notes.OnStart
	rec.notes.OnStart = func(st driver.SessionStart) {
		buildSize.atStart() // the warning goes out ahead of the tool when the measurement is in
		markMCPStaged()
		started(st)
	}
	s.GitHubContext, s.MCP, s.Notes, s.Precheck = ghDir, mcp, rec.notes, pre
	rc, err := d.Run(ctx, idle, s)
	o.OOMCap, o.GuestOOM = rec.notes.OOMCap(), rec.notes.GuestOOM()
	_, span = sys.StartSpan(driver.ToolExited(ctx), spanRecordEnd)
	rec.ended(rc, err)
	span.End(nil)
	return rc, rec.notes.Reason(), err
}

// resolvedRun is what resolveRun decides for a session beyond o: the workspace, the checked include and context
// paths, the repo's build output and the checked home_seed.
type resolvedRun struct {
	slug             repopkg.Slug
	include, context []repopkg.IncludePath
	build            repopkg.Build
	homeSeed         homeseed.Seed
	siblings         siblings.Plan
}

// refuseShellFlags refuses a shell session whose first argument after -- starts with "-": for the shell tool what
// follows -- is the command to run, not arguments for bash, so `-- -c '...'` would try to run a program named -c.
func refuseShellFlags(o *driver.RunOptions) error {
	if o.Tool != tool.ToolShell || len(o.Extra) == 0 || !strings.HasPrefix(o.Extra[0], "-") {
		return nil
	}
	return sys.Refuse("for shell, what follows -- is the command to run, and "+o.Extra[0]+" is not one",
		"emu run shell -- bash "+o.Extra[0]+" '<command>'")
}

// resolveRun applies policy and the host's COLORTERM to o, refuses a repo whose policy turns docker on off the Linux VM
// route (DECISIONS D-360, D-470), reads the host's commit-attribution keys for a claude session (claudeSettings), and
// checks the include paths (the policy's, then --include) and context paths against the repo: inside it, not build
// output, and no path both included and context. It checks the policy's home_seed and siblings against the host and then
// scans what the start would copy (checkCopies), so a refusal stops the run before anything is seeded or copied.
func resolveRun(ctx context.Context, c *config.Config, o *driver.RunOptions, root repopkg.Path, d driver.Driver) (resolvedRun, error) {
	repo := root.String()
	def := d.Defaults()
	if err := policy.ApplyPolicy(c, o, repo, def); err != nil {
		return resolvedRun{}, err
	}
	noteSmallMem(o, def)
	o.ColorTerm = driver.HostColorTerm(os.Getenv("COLORTERM"))
	if err := refuseRoute(c, o, repo, d.Kind()); err != nil {
		return resolvedRun{}, err
	}
	if err := refuseShellFlags(o); err != nil {
		return resolvedRun{}, err
	}
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		return resolvedRun{}, err
	}
	if o.Tool == tool.ToolClaude {
		if o.ClaudeSettings, err = claudeSettings(repo); err != nil {
			return resolvedRun{}, err
		}
	}
	r := resolvedRun{slug: slug, build: repopkg.BuildOf(ctx, repo, o.BuildOutput)}
	if r.include, err = checkedIncludes(root, o, r.build); err != nil {
		return resolvedRun{}, err
	}
	if r.context, err = repopkg.ParseContextPaths(ctx, root, o.Context); err != nil {
		return resolvedRun{}, err
	}
	for _, cp := range r.context {
		for _, ip := range r.include {
			if cp.Overlaps(ip) {
				return resolvedRun{}, sys.Errorf("%s %s overlaps include path %s\n  fix: keep the path in only one of the two", repopkg.ContextLabel, cp, ip)
			}
		}
	}
	if r.homeSeed, err = checkHomeSeed(c, o.HomeSeed); err != nil {
		return resolvedRun{}, err
	}
	if r.siblings, err = checkSiblings(c, repo, o.Siblings); err != nil {
		return resolvedRun{}, err
	}
	return r, checkCopies(c, root, r)
}

// refuseRoute refuses what o's session of the repo at root cannot have on a backend of kind: the repo's docker key
// (policy.DockerRefusal), and a codex run that could run no command (refuseStuckCodex).
func refuseRoute(c *config.Config, o *driver.RunOptions, root string, kind workspace.Kind) error {
	if o.Docker {
		if err := policy.DockerRefusal("docker", len(o.Services) > 0, kind); err != nil {
			return err
		}
	}
	return refuseStuckCodex(c, o, root, kind)
}

// noteSmallMem notes a default mem that the host made smaller, when o's session gets it.
func noteSmallMem(o *driver.RunOptions, def driver.Defaults) {
	if o.Mem == nil && def.MemNote != "" {
		sys.Note("%s", def.MemNote)
	}
}

// checkedIncludes are the include paths of a session of root (the policy's, then --include), checked against the
// repo and its build output; a path given twice is kept once.
func checkedIncludes(root repopkg.Path, o *driver.RunOptions, build repopkg.Build) ([]repopkg.IncludePath, error) {
	fromPolicy, err := repopkg.ParseIncludePaths(root, "policy include", o.RepoInclude)
	if err != nil {
		return nil, err
	}
	fromFlag, err := repopkg.ParseIncludePaths(root, "--include", o.Include)
	if err != nil {
		return nil, err
	}
	var out []repopkg.IncludePath
	for _, p := range append(fromPolicy, fromFlag...) {
		if !slices.ContainsFunc(out, func(q repopkg.IncludePath) bool { return q.String() == p.String() }) {
			out = append(out, p)
		}
	}
	return out, build.RefuseIncludes(out)
}

// preflight checks the backend for the workspace w, idle as idle says, and under --fresh discards the clone (and, when the
// workspace is another repository's, its HOME and those of the other routes).
func preflight(c *config.Config, ctx context.Context, d driver.Driver, o *driver.RunOptions, root repopkg.Path, w workspace.Info, idle workspace.Idle, lock *workspace.Lock) error {
	sctx, span := sys.StartSpan(ctx, spanDoctor)
	err := d.Doctor(sctx, root, o.MinFree)
	span.End(err)
	if err != nil {
		return err
	}
	sctx, span = sys.StartSpan(ctx, spanImageCheck)
	err = checkSessionImage(sctx, c, d.Kind(), root.String(), o.Image)
	span.End(err)
	if err != nil {
		return err
	}
	if o.Fresh {
		// Before anything is discarded: what the new clone would hold must be seedable.
		if o.Uncommitted {
			if err := checkUncommitted(ctx, c, root); err != nil {
				return err
			}
		}
		sctx, span = sys.StartSpan(ctx, spanFresh)
		err = freshDiscard(c, sctx, d, o, root, w, idle, lock)
		span.End(err)
		if err != nil {
			return err
		}
	}
	return nil
}

// checkUncommitted refuses when the repo at root has uncommitted changes that a seed refuses (SeedSource.WithUncommitted).
func checkUncommitted(ctx context.Context, c *config.Config, root repopkg.Path) error {
	src, err := repopkg.ResolveSeedSource(ctx, root.String(), nil)
	if err != nil {
		return err
	}
	dir, err := c.MkTemp(config.TempSeed, 0o700)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	_, _, err = src.WithUncommitted(ctx, root.String(), dir)
	return err
}

// freshTarget is a workspace --fresh discards: w on d, proven idle.
type freshTarget struct {
	d    driver.Driver
	w    workspace.Info
	idle workspace.Idle
}

// freshDiscard is --fresh's part of preflight: it checks the work of the workspaces to go, asks, and discards them.
// These are w, the one on the session's route d, and, when the record names another repository, those of the other
// routes: the record is one for all of them, and says nothing of that repository once --fresh replaced it.
func freshDiscard(c *config.Config, ctx context.Context, d driver.Driver, o *driver.RunOptions, root repopkg.Path, w workspace.Info, idle workspace.Idle,
	lock *workspace.Lock) error {
	other, err := workspace.OtherRepo(c, w.Slug, root)
	if err != nil {
		return err
	}
	targets := []freshTarget{{d, w, idle}}
	if other != "" {
		more, err := otherRouteTargets(ctx, c, d, w.Slug, lock)
		if err != nil {
			return err
		}
		targets = append(targets, more...)
	}
	ws := make([]workspace.Info, len(targets))
	for i, t := range targets {
		ws[i] = t.w
		if err := freshRemovable(t.w, workOf(ctx, c, t.w, &root), o.Force, other); err != nil {
			return err
		}
	}
	question, what := freshAsk(ws, other)
	if err := confirmDestroy(o.Force, question, what); err != nil {
		return err
	}
	return discardForFresh(c, ctx, targets, root, other)
}

// otherRouteTargets is slug's workspaces on the backends other than d. One that cannot be listed is an error: it may
// hold a HOME of the old repository.
func otherRouteTargets(ctx context.Context, c *config.Config, d driver.Driver, slug repopkg.Slug, lock *workspace.Lock) ([]freshTarget, error) {
	var out []freshTarget
	for _, r := range Drivers(c).All() {
		if r.Kind() == d.Kind() {
			continue
		}
		ws, _, err := r.Inventory(ctx, false)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(ws, func(w workspace.Info) bool { return w.Slug == slug }) {
			continue
		}
		live, err := r.Live(ctx, slug)
		if err != nil {
			return nil, err
		}
		idle, err := workspace.ProveIdle(lock, live)
		if err != nil {
			return nil, err
		}
		out = append(out, freshTarget{r, workspace.Info{Kind: r.Kind(), Slug: slug}, idle})
	}
	return out, nil
}

// freshRemovable is --fresh's work check. Work in a workspace made for another repository cannot be imported into
// this one, so its refusal names --force instead of emu import.
func freshRemovable(w workspace.Info, s workspace.WorkState, force bool, other string) error {
	if other == "" || force || !s.Importable() {
		return workspace.Removable(w, s, force, sys.Rerun("--force"))
	}
	return sys.Refuse(fmt.Sprintf("%s holds work (%s) from another repository\n  seeded from %s; emu import cannot bring it into this one\n  --force deletes it", w, s, other), sys.Rerun("--force"))
}

// freshAsk is --fresh's question and its refusal's subject for ws, the workspaces to go. other is the repository the
// record names when it is not the one being run (workspace.OtherRepo): each workspace's HOME goes too, and the question
// says so.
func freshAsk(ws []workspace.Info, other string) (question, what string) {
	if other == "" {
		return "--fresh discards the " + workspaceNames(ws) + " (if there is one) and re-clones the repo. Continue?",
			"emu run --fresh discards the repo's workspace"
	}
	return "--fresh discards " + workspaceNames(ws) + " with HOME (logins, tool settings, caches), made for another repository, " + other + ", then re-clones this one. Continue?",
		"emu run --fresh discards " + workspaceNames(ws) + " with HOME, made for another repository (" + other + "),"
}

// discardForFresh is --fresh's deletion of targets, at least one, all of one slug. The clone goes, and HOME stays,
// unless other names another repository (workspace.OtherRepo): each HOME goes with its clone and the host's record
// starts over (workspace.Replace). The record is replaced only after the drivers deleted what they held, so a failure
// leaves it naming the old repository and the next --fresh does the same again.
func discardForFresh(c *config.Config, ctx context.Context, targets []freshTarget, root repopkg.Path, other string) error {
	scope := driver.ScopeClone
	if other != "" {
		scope = driver.ScopeAll
	}
	for _, t := range targets {
		if err := t.d.Destroy(ctx, t.idle, scope); err != nil {
			return err
		}
	}
	if other == "" {
		return nil
	}
	return workspace.Replace(c, targets[0].idle.Slug, root)
}

// sessionEnded tells the user how to bring work back, and warns when the workspace holds work the host lacks. It
// returns what it measured.
func sessionEnded(ctx context.Context, c *config.Config, w workspace.Info, root repopkg.Path) workspace.WorkState {
	sys.Section(os.Stderr, "session ended. To bring its work back:\n%s",
		sys.TryLine("emu import"+repopkg.NameIn(root.String(), w.Slug).Flag()+" "+sys.ShellQuote(root.String())))
	st := workOf(ctx, c, w, &root)
	if n := unimportedNote(w, st); n != "" {
		sys.Warn("%s", n)
	}
	return st
}

// offerLand asks, at the end of a session run at a terminal, whether to run land now. The answer defaults to no, which
// names the command that does it later. A yes confirms no landing: emu's window does. Nothing is asked without work to
// import, without a terminal on stdin and stdout, or under --no-input. unlock frees the workspace's lock, which land's
// import takes itself. A failure of land is printed, and the exit status stays the tool's.
func offerLand(root repopkg.Path, name repopkg.WorkspaceName, unlock func(), st workspace.WorkState, con sys.Console, land LandFlow) {
	if !st.Importable() || !con.CanAsk() || !con.OutTTY {
		return
	}
	yes, err := con.Ask("Review and land now?")
	if err != nil || !yes {
		sys.Note("nothing imported; to review and land later\n%s", sys.TryLine("emu land --import"+name.Flag()+" "+sys.ShellQuote(root.String())))
		return
	}
	unlock()
	if err := land(root.String(), name); err != nil {
		sys.Say(sys.Stderr(), sys.ErrorLine, "%v", err)
	}
}

// unimportedNote is the session-end warning for s; "" when the workspace holds nothing the host lacks.
func unimportedNote(w workspace.Info, s workspace.WorkState) string {
	switch {
	case s.Clean():
		return ""
	case s.Unknown != "":
		return "cannot tell whether " + w.String() + " holds work emu import has not brought back (" + s.Unknown + ")"
	case !s.Importable():
		return w.String() + " holds " + s.String() + ", which emu import cannot bring back\n  --fresh and emu rm refuse it without --force"
	}
	return w.String() + " holds work emu import has not brought back (" + s.String() + ")\n  --fresh and emu rm refuse it until imported or --force"
}
