package vm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/service"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/term"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

const (
	// exportGrace is how long past the deadline (--timeout after the boot took its slot) emu-vm lets the VM run, so
	// the export emu run starts at the deadline can finish; then emu-vm stops the VM itself. Both count only the time
	// the host is awake (vmEnd). Export time is not measured (design section 8).
	exportGrace = 10 * time.Minute
	// bootTimeout bounds the wait for the guest's lease and ssh (spike: 13.6 s from a cold boot).
	bootTimeout = 5 * time.Minute
	// bridgeTimeout bounds the wait for vmnet's bridge after the VM has started (it can be absent at the start
	// line, and vm-pf up then refuses).
	bridgeTimeout = time.Minute
	// exitDiskFloor is a session's status when the disk floor was breached but the tool still exited 0, as on the
	// container route.
	exitDiskFloor = 137
	// exitEgressLost is a session's status when the vm-pf rules or the tunnel went away while it ran.
	exitEgressLost = 125
	// slotHostsEndWait bounds dropping the session's hosts from its slot, which a proxy VM that does not answer would
	// otherwise hold up.
	slotHostsEndWait = 15 * time.Second
)

// emu-vm's exit statuses that end a session (vm/Sources/EmuVMCore/Arguments.swift).
const (
	vmDeadline = 3 // stopped at --deadline
	vmFloor    = 4 // stopped below --min-free
	vmForced   = 5 // stop forced after the grace period or by a second signal: what the session's stop expects
)

// Errors that mark a span failed where its step reports the failure another way (a trace records no error text).
var (
	errEgressLost   = errors.New("the session's egress confinement was lost")
	errTunnelExited = errors.New("the tunnel's ssh exited")
)

// sessionPlan is one boot of a clone, decided before a slot is taken.
type sessionPlan struct {
	slug    repo.Slug
	repo    string
	vmDir   string
	golden  string
	vmName  string // the guest OS, "macOS" or "Linux", in messages
	size    vmSize
	tool    tool.Tool // "" for a recovery boot, which runs no tool
	command []string
	// docker gives the session's container the guest's Docker engine (policy docker, or verify_docker for a verify
	// run; D-470), and mirror forwards the image route to the engine's registry mirror (dev sessions and verify runs,
	// which have the registry proxy; D-471). dockerGB is the engine's share of the VM's memory (docker_mem, D-474).
	docker   bool
	mirror   bool
	services []service.Service // what the engine runs before the tool or the verify command (D-747)
	dockerGB uint64
	// image is the guest's image ID a Linux VM session's tool runs in (D-411): the session image's, or the policy
	// extension's (imageName); "" on the macOS VM route and for a recovery boot. shm is its container's /dev/shm.
	image     string
	imageName imageext.Name
	shm       sys.Mem
	env       []string            // the session's environment, NAME=value: policy env, the EMU_ variables, provider keys not held
	keys      tool.HeldKeys       // the keys the host's key forwarder holds for the session (keyproxy.go); nil for none
	creds     []driver.Credential // the host credentials the forwarder holds for a dev session, values read; nil for none
	net       proxy.NetProfile
	// llmRegistry is the repo's policy llm_registry: an llm session's tunnel forwards guestGoProxy too.
	llmRegistry bool
	class       proxy.Class  // the tool's egress, held or not: which of its slot's VM listeners the tunnel reaches
	hosts       []proxy.Host // the repo's own hosts (D-182), on the slot's listeners (D-188); a verify run's verify_allow (D-191); nil for none
	// allowed are every host the owner's policy allows the session beyond the shipped lists, hosts included.
	allowed []proxy.Host
	// registryOnly makes the tunnel forward guestGoProxy, and the slot's verify listener only for hosts: a verify run's (verify.go).
	registryOnly bool
	mcp          *mcprun.Plan // the session's MCP gateway as emu run decided it (mcpgw.go); nil for none
	// mcpFile is the tool's MCP configuration file, installed at mcpFilePath: gemini's settings (the layout's
	// geminiMCP) or omp's .mcp.json (its ompMCP); nil for every other session.
	mcpFile     []byte
	mcpFilePath string
	timeout     sys.Timeout
	idle        sys.Timeout // --idle-timeout; 0 is off
	stdout      io.Writer   // where the tool's standard output goes; nil is emu's own
	deadline    time.Time   // zero until the boot takes its slot (takeSlot); a verify run's and a build VM's is set before
	floor       sys.Size
	patterns    []string   // build output and context copies, left out of the export
	build       repo.Build // the repo's build output, measured in the guest at the export for maxBuild
	maxBuild    sys.Size   // --max-build; 0 measures nothing
	maxHome     sys.Size   // --max-home; 0 warns of nothing
	homeExclude []string   // the policy home_exclude: HOME directories the export leaves out of home.tar besides the built-in ones
	tty         bool
	rawTerminal bool             // the policy raw_terminal: what goes to a terminal is not filtered
	wait        bool             // --wait: queue for a slot while both are taken instead of refusing
	waitFlag    bool             // the command takes --wait, so a refusal for a busy slot names it
	held        *slotfile.Held   // the slot taken for the session before it (Room); nil: the boot takes one
	returnsSlot bool             // a recovery before the session: teardown gives a slot from held back to it
	publish     driver.Published // forwarded from the host by the tunnel (-L) for the session's length

	ghContext string            // the host directory emu run staged GitHub context into, "" for none
	loginDir  string            // the host directory emu run staged the shared login's session files into, "" for none
	hooks     []driver.HookFile // the session's commit hooks, installed at the layout's hooks (commithook.go); nil for none
	precheck  *driver.Precheck  // the session's import pre-check, installed at the layout's precheck (precheck.go); nil for none
	admin     login             // the guest admin: the self-check, the refresh steps, ghContext's install as root, the guest's clock
	notes     *driver.SessionNotes

	// loginExpires is when the shared login's access token ends, zero for none.
	loginExpires time.Time
	// window holds the emu-vm flags of a VM a person drives in a window (emu vm open), nil otherwise. Such a guest may
	// be shut down from inside, which ends its tunnel before its VM.
	window []string
}

// basePlan is what every boot of slug's clones needs: the repo it was seeded from, vm_dir and the golden (the trial
// golden of that name when trial is set).
func (d *Driver) basePlan(slug repo.Slug, repoRoot, trial string) (sessionPlan, error) {
	vmDir, err := d.vmDir()
	if err != nil {
		return sessionPlan{}, err
	}
	g, err := d.golden(vmDir, trial)
	if err != nil {
		return sessionPlan{}, err
	}
	return sessionPlan{slug: slug, repo: repoRoot, vmDir: vmDir, golden: g, vmName: d.plat.name}, nil
}

// runBase is basePlan for an emu run session, whose fresh macOS clone needs a golden with the identity daemon (#187)
// and whose Linux clone a golden holding this emu's session image (D-412).
func (d *Driver) runBase(slug repo.Slug, repoRoot, trial string) (sessionPlan, error) {
	p, err := d.basePlan(slug, repoRoot, trial)
	switch {
	case err != nil:
		return p, err
	case d.plat.linux:
		return p, checkGoldenImages(d.c, p.golden)
	}
	return p, checkSessionIDGolden(p.golden)
}

// planEgress sets the plan's egress class from its tool and held keys: which of its slot's VM listeners its tunnel
// reaches (#186). A held key's forwarder leaves through the proxy VM's keys listener.
func (d *Driver) planEgress(p *sessionPlan, t tool.Tool) {
	p.class = proxy.ClassFor(t, p.keys.Providers())
}

// sessionPlan resolves an emu run session. Seed recorded the repo; the size comes from the flags or policy.
func (d *Driver) sessionPlan(ctx context.Context, s driver.Session) (sessionPlan, error) {
	o := s.Opts
	m, err := d.ws(s.Slug).readMeta()
	if err != nil {
		return sessionPlan{}, err
	}
	if m.Repo == "" {
		return sessionPlan{}, sys.Errorf("the store has no workspace for %s; emu run seeds it first", s.Slug)
	}
	p, err := d.runBase(s.Slug, m.Repo, o.Golden)
	if err != nil {
		return sessionPlan{}, err
	}
	if p.size, err = d.sizeFor(*o, m.Repo); err != nil {
		return sessionPlan{}, err
	}
	if err := d.planImage(&p, o); err != nil {
		return sessionPlan{}, err
	}
	prov, err := driver.ProviderEnv(ctx, d.c, o)
	if err != nil {
		return sessionPlan{}, err
	}
	if prov, err = d.holdKeys(ctx, &p, s, prov); err != nil {
		return sessionPlan{}, err
	}
	d.planEgress(&p, o.Tool)
	p.env = slices.Concat(driver.SessionEnv(o, driver.RouteVM, strconv.Itoa(p.size.cpus), int64(p.size.memGB)*int64(sys.GiB)),
		driver.RegistryEnv(o, goproxyURL), driver.GitConfigEnv(o, goproxyURL, d.plat.lay.hooks, p.creds, keyURL), prov)
	if len(p.keys) > 0 || len(p.creds) > 0 {
		p.env = withKeyEnv(p.env, p.keys, p.creds)
	}
	if o.Docker { // after the env: EMU_MEM_BYTES is the session's own memory, not the VM's (D-474)
		p.planDocker(o.DockerMem, o.Net == proxy.NetDev)
	}
	p.services = o.Services
	if p.admin, err = d.goldenAdmin(p.golden); err != nil {
		return sessionPlan{}, err
	}
	d.planInstalled(&p, s)
	p.tool, p.net, p.command, p.notes, p.loginDir, p.hooks = o.Tool, o.Net, guestCommand(o, p.keys, d.plat.linux), s.Notes, s.Login, driver.CommitHooks(o)
	p.llmRegistry = o.LLMRegistry
	p.hosts, p.allowed, p.loginExpires = o.RepoHosts(), o.AllowedHosts(), s.LoginExpires
	d.planMCP(&p, s.MCP)
	d.planLimits(ctx, &p, o, m.Repo)
	if err := checkTunnelPorts(s.Publish.Ports); err != nil {
		return sessionPlan{}, err
	}
	p.publish = s.Publish
	return p, nil
}

// planImage sets a Linux VM session's container image (D-411, D-412): the golden's copy of the session image, or of the
// policy's image extension, with the container's /dev/shm size. The macOS VM route runs no image and has no /dev/shm
// to size.
func (d *Driver) planImage(p *sessionPlan, o *driver.RunOptions) error {
	if !d.plat.linux {
		if o.Given["--shm"] {
			sys.Note("--shm does not apply to a macOS VM (no /dev/shm to size); ignored")
		}
		return nil
	}
	id, note, err := resolveSessionImage(d.c, p.golden, o.Image)
	if err != nil {
		return err
	}
	if note != "" {
		sys.Note("%s", note)
	}
	p.image, p.imageName, p.shm = id, o.Image, o.ShmOr(d.Defaults().Shm)
	return nil
}

// SessionMemGB is the memory in GiB of a session's VM: mem rounded up to whole GiB and, with docker, the engine's
// share added to it (engine), which is dockerMem (policy docker_mem) rounded up, else as much again as mem (D-474).
func SessionMemGB(mem sys.Mem, docker bool, dockerMem *sys.Mem) (total, engine uint64) {
	total = wholeGiB(mem)
	if !docker {
		return total, 0
	}
	engine = total
	if dockerMem != nil {
		engine = wholeGiB(*dockerMem)
	}
	return total + engine, engine
}

// wholeGiB is mem in GiB, rounded up, as emu-vm takes a VM's memory.
func wholeGiB(mem sys.Mem) uint64 { return (uint64(mem) + uint64(sys.GiB) - 1) / uint64(sys.GiB) }

// planDocker gives the plan the guest's Docker engine (D-470) with the image route as its mirror when mirror is set,
// and grows the VM by the engine's memory (SessionMemGB; mem is policy docker_mem).
func (p *sessionPlan) planDocker(mem *sys.Mem, mirror bool) {
	p.docker, p.mirror = true, mirror
	p.size.memGB, p.dockerGB = SessionMemGB(sys.Mem(p.size.memGB)*sys.Mem(sys.GiB), true, mem)
}

// planLimits sets the session's limits and run settings from o: timeout (the deadline counts from the slot, takeSlot),
// disk floor, idle timeout, its output, the build and HOME caps, the patterns export leaves out (build output of the
// repo at root, and context), the terminal, --wait and the slot taken before the session.
func (d *Driver) planLimits(ctx context.Context, p *sessionPlan, o *driver.RunOptions, root string) {
	p.timeout, p.floor = o.Timeout, o.MinFree
	p.idle = o.IdleTimeout
	p.stdout = o.Stdout
	p.build, p.maxBuild, p.maxHome = repo.BuildOf(ctx, root, o.BuildOutput), o.MaxBuild, o.MaxHome
	p.homeExclude = o.HomeExclude
	p.patterns = append(p.build.Patterns(), repo.ContextPatterns(o.Context)...)
	p.tty, p.rawTerminal = d.fx.tty(), o.RawTerminal
	p.wait, p.waitFlag, p.held = o.Wait, true, o.Held
}

// planInstalled sets what s installs root-owned outside the clone at session start beyond its hooks and login, each
// with the variable naming it: the GitHub context and the import pre-check (#281).
func (d *Driver) planInstalled(p *sessionPlan, s driver.Session) {
	l := &d.plat.lay
	if s.GitHubContext != "" {
		p.ghContext = s.GitHubContext
		p.env = append(p.env, "EMU_CONTEXT="+l.context)
	}
	if p.precheck = driver.PrecheckFor(d.c, s.Precheck, l.platform); p.precheck != nil {
		p.env = append(p.env, driver.PrecheckEnv(l.precheck))
	}
}

// checkTunnelPorts refuses a published port that is one of emu's own tunnel ports on the guest. A -L forward carries
// the session's address to the guest's loopback port of the same number, which for these is the guest end of emu's
// own -R forwards: the proxy, the key forwarder that holds the key, the MCP gateway, the Go module proxy and its image
// route. Publishing one would reach it from the host.
func checkTunnelPorts(ports []int) error {
	for _, p := range ports {
		switch p {
		case guestProxyPort:
			return sys.Errorf("cannot publish port %d: it would expose emu's proxy (%s) to the host\n  publish another port", p, guestPort)
		case guestKeysPort:
			return sys.Errorf("cannot publish port %d: host processes could spend the held key\n  127.0.0.1:%d is emu's key forwarder; publish another port", p, guestKeysPort)
		case guestMCPPort:
			return sys.Errorf("cannot publish port %d: host processes could use the MCP tokens\n  %s is emu's MCP gateway; publish another port", p, guestMCP)
		case guestGoProxyPort:
			return sys.Errorf("cannot publish port %d: emu's Go module proxy uses it (%s)\n  publish another port", p, guestGoProxy)
		case guestImageMirrorPort:
			return sys.Errorf("cannot publish port %d: emu's image route uses it (%s)\n  publish another port", p, guestImageMirror)
		}
	}
	return nil
}

// holdKeys sets what the host's key forwarder holds for s: p.keys, the keys of prov (the provider variables of s's
// tool) and the shared login's, with the provider-side tools the repo's policy lets through (nil when none is held),
// and p.creds, the dev session's host credentials with their values. It returns the rest of prov. The files that
// point the tool at the forwarder go into the session's staged login directory.
func (d *Driver) holdKeys(ctx context.Context, p *sessionPlan, s driver.Session, prov []string) ([]string, error) {
	o := s.Opts
	held, rest := tool.HoldKeys(o.Tool, prov, s.LoginKey)
	for _, k := range held {
		if err := keyproxy.CheckKey(k.Value); err != nil {
			return nil, sys.Errorf("%s: %v", k.Name, err) // CheckKey's errors never contain the key
		}
	}
	if err := driver.StageKeyFiles(s.Login, held, keyURL); err != nil {
		return nil, err
	}
	p.keys = held.WithTools(o.ProviderTools).WithBetas(o.AllowBetas)
	var err error
	p.creds, err = driver.HoldCredentials(ctx, d.c, driver.SessionCredentials(o))
	return rest, err
}

func (p sessionPlan) banner() string {
	b := fmt.Sprintf("%s in a %s VM for %s (net=%s mem=%dG cpus=%d timeout=%s min-free=%s)",
		p.tool, p.vmName, p.slug, p.net, p.size.memGB, p.size.cpus, p.timeout, p.floor)
	if len(p.keys) > 0 {
		b += "\n  " + p.keys.Names() + " held by the host's key forwarder, " + keyproxy.DescribeProviderTools(p.keys[0].Tools)
	}
	if len(p.creds) > 0 {
		b += "\n  credentials " + driver.CredentialNames(p.creds) + " held by the host's key forwarder, read-only"
	}
	if p.mcp != nil {
		b += "\n  MCP servers " + strings.Join(p.mcp.Names(), ", ") + " through the host's MCP gateway"
	}
	if p.imageName != "" {
		b += "; image=" + p.imageName.Tag()
	}
	if p.docker {
		b += fmt.Sprintf("\n  the VM's own Docker engine (%dG of the VM's memory)", p.dockerGB)
		if !p.mirror {
			b += ", no image source but what the proxy's lists allow"
		}
	}
	return b + driver.RegistryBanner(p.net, p.llmRegistry) + driver.IdleBanner(p.idle, p.tty)
}

// hasRegistry reports whether the session's tunnel forwards the guest's guestGoProxy to the registry proxy.
func (p sessionPlan) hasRegistry() bool { return p.net == proxy.NetDev || p.llmRegistry }

// phase decides what a signal to emu does.
type phase int

const (
	phaseStart phase = iota // booting and preparing: any signal abandons the start
	phaseTool               // the tool runs: SIGTERM and SIGHUP end it, and ^C does when the tool has no terminal
	phaseEnd                // export and stop: a second ^C, SIGTERM or SIGHUP abandons the export, keeping the clone
)

// session is one boot of a clone: an emu run session, or emu import's recovery of a leftover clone.
type session struct {
	d      *Driver
	p      sessionPlan
	w      wsDir
	ctx    context.Context
	cancel context.CancelFunc

	slot    slot
	hasSlot bool
	adopted bool // slot came from the plan's held
	leased  bool // the session wrote its slot's repo-hosts lease (slotHosts, proxy.SlotLease): teardown drops it
	clone   string
	vm      *vmProc
	sock    string // a Linux VM's ssh socket (newSSHSocket); teardown removes its directory
	pfUp    bool   // a macOS VM's session uses the vm-pf rules
	g       guest
	// push is g as workspaceIn's steps reach it: the same guest with the calls of each login on one shared ssh
	// connection (sshMux). Only workspaceIn sets it, and only its steps use it, so the concurrent xcrun warm-up keeps g.
	push guest
	// refreshed is the refreshRecords of the clone: what this start's context and home_seed refreshes put into it.
	refreshed map[string][]string
	configs   []watchedTree // the guest's watched files as the tool finds them (listWatched)
	tunnel    proc
	// tunnelStderr is a window's tunnel ssh stderr (openTunnel): it holds back the closing line a guest shut down
	// from inside leaves, and watchEgress releases that line when the tunnel is lost while the VM runs.
	tunnelStderr *closingLine
	// tunnelUp is the tunnel's span, from its ssh's spawn until the self-check, the first traffic through its
	// forward, returns: nothing waits for the forward itself, so the self-check records that it waits on this.
	tunnelUp *sys.Span
	keys     *keyProc // the key forwarder, nil when the session holds no key
	mcp      *mcpProc // the MCP gateway, nil when the session has none
	// stopProxy ends watchProxyVM, which closes proxyDone: a Linux VM session's watch on its proxy VM.
	stopProxy chan struct{}
	proxyDone chan struct{}

	low       chan struct{} // closed when vm_dir's volume falls below the floor
	breached  atomic.Bool
	stopWatch chan struct{}
	watched   chan struct{}

	lost       chan struct{} // closed when the pf rules or the tunnel are gone (watchEgress)
	egressLost atomic.Bool
	unconfined atomic.Bool // the vm-pf rules went away
	stopEgress chan struct{}
	egressDone chan struct{}
	stopClock  func() // ends followClock and waits for it; nil while none runs

	mu      sync.Mutex
	phase   phase
	tool    proc
	sigs    chan os.Signal
	sigDone chan struct{}
	unsig   func()
	warm    sync.WaitGroup // the xcrun warm-up (warmXcrun)
}

func (d *Driver) newSession(ctx context.Context, p sessionPlan) *session {
	s := &session{d: d, p: p, w: d.ws(p.slug), low: make(chan struct{}), lost: make(chan struct{}), sigs: make(chan os.Signal, 4), sigDone: make(chan struct{})}
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.unsig = d.fx.signals(s.sigs)
	go s.handleSignals()
	return s
}

func (s *session) close() {
	s.unsig()
	close(s.sigDone)
	s.cancel()
	s.warm.Wait()
}

// warmXcrun makes the guest's first use of xcrun now, in the background, once ssh answers. The first call after a boot
// builds xcrun's cache for the user: 11 s in a fresh clone, paid by the first of the Xcode tools that goes through it
// (git, in the build-size check, then the tool's own). Started here it overlaps the self-check and the workspace push,
// which wait on the network and on tar. What it prints or whether it fails is not the session's concern.
func (s *session) warmXcrun(ctx context.Context) {
	// The span hangs off the run, not the session start: the warm-up may outlive the start (a session that never
	// needs xcrun does not wait for it), and a child may not end after its parent. It starts here, not in the
	// goroutine, so its place in the trace does not depend on scheduling.
	spanCtx, span := sys.StartSpan(context.Background(), "xcrun.warm")
	runCtx, cancel := context.WithCancel(spanCtx)
	stop := context.AfterFunc(ctx, cancel)
	s.warm.Add(1)
	go func() {
		defer s.warm.Done()
		defer cancel()
		defer stop()
		_, err := s.g.output(runCtx, s.d.agent(), "/usr/bin/xcrun -f git")
		span.End(err)
	}()
}

// endPhase makes a signal one of the export and stop: there is no tool to end.
func (s *session) endPhase() {
	s.mu.Lock()
	s.phase, s.tool = phaseEnd, nil
	s.mu.Unlock()
}

// enterTool starts the tool's process and makes it what a signal ends, unless the session is already cancelled.
// It holds s.mu, as handleSignals does while it cancels a start, so a signal meets either the start or the tool.
func (s *session) enterTool(start func() (proc, error)) (proc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	t, err := start()
	if err == nil {
		s.phase, s.tool = phaseTool, t
	}
	return t, err
}

func (s *session) handleSignals() {
	interrupts := 0
	for {
		var sig os.Signal
		select {
		case <-s.sigDone:
			return
		case sig = <-s.sigs:
		}
		s.mu.Lock()
		ph, t := s.phase, s.tool
		if ph == phaseStart {
			s.cancel() // under the lock: enterTool starts no tool after it
		}
		s.mu.Unlock()
		switch {
		case ph == phaseStart:
		case ph == phaseTool:
			if sig != syscall.SIGINT || !s.p.tty { // at a terminal ^C is a key of the tool's
				s.p.notes.End(driver.EndSignal)
				s.endTool(t)
			}
		case sig == syscall.SIGINT && interrupts == 0:
			interrupts++
			sys.Info("exporting the workspace; ^C again stops now and keeps the clone")
		default:
			s.cancel()
		}
	}
}

// runSession is one emu run session (design 4.3 step 4), in this order: export a clone an earlier session left
// unexported (recoverClone, as emu import does) or refuse; take a slot (or refuse, or queue with --wait); clone the
// golden; start emu-vm run (own process group, the slot's descriptor, --deadline at the timeout plus exportGrace,
// --min-free); wait for ssh as agent; give or check the session identity (#187); the repo's hosts on the slot's
// listeners (D-188); open the tunnel; the self-check; push the workspace in; run the tool. Then close the tunnel, end
// the agent's processes, export into the store, drop the slot's hosts, stop the VM (SIGTERM twice, expecting status 5),
// delete the clone and release the slot.
// A macOS clone has the slot's MAC and its emu-vm the session identity's share; vm-pf up runs once the VM runs and
// before the wait for its lease and ssh, and vm-pf down (or check while another macOS VM runs) after the stop. A Linux
// VM has no network device, and ssh reaches it over its emu-vm's socket (D-565). A clone whose export did not finish is
// kept for recovery, unless it never got its workspace (see start). The tool never starts in a guest an earlier session
// ran in (#202): that session's agent left its files and processes there.
func (d *Driver) runSession(ctx context.Context, p sessionPlan) (int, error) {
	if err := d.settle(p.slug); err != nil {
		return 0, err
	}
	if err := sys.InSpan(ctx, "recover.leftovers", func(ctx context.Context) error { return d.recoverLeftovers(ctx, p) }); err != nil {
		return 0, err
	}
	_ = sys.InSpan(ctx, "changes", func(context.Context) error { d.noteChanges(d.ws(p.slug), p.slug); return nil })
	// Every clone of the slug is recovered, deleted or refused by now: the records of the earlier clones say nothing
	// about the one this session makes, which may take the same name.
	if err := d.ws(p.slug).begin(); err != nil {
		return 0, err
	}
	s := d.newSession(ctx, p)
	defer s.close()
	if err := s.start(s.ctx); err != nil {
		return s.abandon(err)
	}
	if b := p.publish.Banner(); b != "" {
		sys.Info("%s", b)
	}
	slotN := s.slot.proxySlot()
	start := driver.SessionStart{ID: filepath.Base(s.clone), Image: filepath.Base(p.golden), VMSlot: &slotN,
		Deadline: s.vmEnd()}
	if !d.plat.linux {
		start.Addr = s.g.host
	}
	// A signal, a floor breach or lost egress since the start's last step: no session record is opened.
	if err := s.ctx.Err(); err != nil {
		return s.abandon(err)
	}
	p.notes.Started(start)
	rc, err := s.runTool(s.ctx)
	if err != nil {
		return s.abandon(err)
	}
	// session.end's span, with the session's cancellation.
	end := sys.WithSpanOf(s.ctx, driver.ToolExited(s.ctx))
	exported := s.finish(end)
	// The teardown runs to its end even when the session was cancelled: its steps have bounds of their own.
	s.teardown(context.WithoutCancel(end), !exported)
	if s.egressLost.Load() {
		return exitEgressLost, nil
	}
	return floorStatus(rc, s.breached.Load(), os.Stderr), nil
}

// abandon ends a session whose tool never started, deleting its fresh clone, and returns what Driver.Run does: err is
// why the start ended.
func (s *session) abandon(err error) (int, error) {
	s.teardown(context.WithoutCancel(s.ctx), false)
	switch {
	case s.egressLost.Load():
		return exitEgressLost, nil
	case s.belowFloor():
		return 0, sys.Errorf("nothing ran: vm_dir's volume went below --min-free %s\n  free space or lower --min-free\n%s", s.p.floor, sys.TryLine("emu disk"))
	}
	return 0, sys.InterruptOr(s.ctx, err)
}

// belowFloor reports whether the disk floor ended the boot: emu's own watch saw it, or emu-vm did first.
func (s *session) belowFloor() bool {
	return s.breached.Load() || (s.vm != nil && s.vm.exited() && s.vm.rc() == vmFloor)
}

// start brings the session up to the point its tool may run. Once the workspace is in the guest, the store records
// the clone as started, with the queue it applied (#371): from then on a kill leaves a clone that holds the session's
// work, which recovery exports. A clone killed before holds nothing the store lacks, and recovery deletes it instead of
// booting it: its guest may have no repo yet, a half-extracted one, or a host key nobody pinned (the clone's
// known_hosts is written after the guest swaps its key).
func (s *session) start(ctx context.Context) error {
	if err := sys.InSpan(ctx, "keys.start", s.startKeys); err != nil {
		return err
	}
	if err := sys.InSpan(ctx, "mcp.start", s.startMCP); err != nil {
		return err
	}
	s.watchProxyVM()
	if err := s.boot(ctx, "", "session", s.p.wait); err != nil {
		return err
	}
	if !s.d.plat.linux {
		s.warmXcrun(ctx)
	}
	if err := sys.InSpan(ctx, "proxy.slot-hosts", s.slotHosts); err != nil {
		return err
	}
	if s.p.docker {
		if err := sys.InSpan(ctx, "docker.golden", s.dockerGolden); err != nil {
			return err
		}
	}
	if err := s.openTunnel(ctx); err != nil {
		return err
	}
	s.watchEgress()
	if err := sys.InSpan(ctx, "self-check", s.selfCheck, sys.WaitsOn(s.tunnelUp.ID())); err != nil {
		return err
	}
	if err := sys.InSpan(ctx, "workspace.in", s.workspaceIn); err != nil {
		return err
	}
	if err := s.w.started(filepath.Base(s.clone), s.refreshed); err != nil {
		return fmt.Errorf("record the started clone: %w", err)
	}
	s.recordWatched()
	if err := writeReach(s.clone, reach{Host: s.g.host, Socket: s.sock}); err != nil {
		sys.Warn("emu diff cannot read this session: %v", err)
	}
	return nil
}

// boot takes a slot (takeSlot; unless the caller took one: a verify run), makes a fresh clone of the golden, or with
// leftover set boots that clone for its recovery, starts emu-vm, for a macOS VM loads the pf rules (confine), and waits
// for ssh and then for the guest's own filter (waitBooted). A fresh macOS clone gets this boot's session identity as
// its emu-id share, and boot returns only once the guest has reported it (#187) and the fresh host key every later ssh
// of the session pins (#344), so nothing reaches another VM; the host's copy of the identity is deleted when boot
// returns. A fresh Linux clone is given its identity over the admin's ssh and answers with its fresh host key
// (giveSessionID, D-393). The command that does either sets the guest's clock first (D-770). A recovery boot sends the
// guest no workspace, environment or key, and its clone may predate the identity daemon, so it gets the time alone; it
// pins the host key its clone's session pinned, when that session got as far.
func (s *session) boot(ctx context.Context, leftover, purpose string, wait bool) (err error) {
	ctx, span := sys.StartSpan(ctx, "boot")
	defer func() { span.End(err) }()
	d := s.d
	if !s.hasSlot {
		if err := s.takeSlot(ctx, purpose, wait); err != nil {
			return err
		}
	}
	sl := s.slot
	var id sessionID
	if leftover != "" {
		s.clone = leftover
		dropReach(leftover) // a killed session's
	} else {
		if id, err = s.freshClone(ctx); err != nil {
			return err
		}
		defer id.remove()
	}
	at, err := s.endpoint(leftover != "")
	if err != nil {
		return err
	}
	vm, err := startVM(ctx, d.fx, d.exe(), s.clone, s.p.size, sl, s.vmArgs(id)...)
	if err != nil {
		return err
	}
	s.vm = vm
	s.watchFloor()
	if err := vm.waitStarted(ctx); err != nil {
		return err
	}
	if !d.plat.linux {
		if err := s.confine(ctx); err != nil {
			return err
		}
	}
	// A recovery boot pins what its clone's session pinned: a Linux guest keeps the host key its identity made across
	// the reboot, so the golden's pin would fail it.
	known := d.goldenKnown(s.p.golden)
	if leftover != "" && exists(cloneKnown(leftover)) {
		known = cloneKnown(leftover)
	}
	// A recovery boot of a clone of a golden before the filter goes on without it: it only exports from the clone.
	g, err := waitBooted(ctx, d.fx, vm, s.lay(), at, known, d.agent(), leftover == "")
	if err != nil {
		return err
	}
	return s.identify(ctx, g, id)
}

// takeSlot gives the session the slot taken for it before (plan.held), else one of the platform's pool under the memory
// cap (memCap) while the host's memory pressure allows it (admit), queuing with wait. It then starts the --timeout
// clock, so that neither a leftover's recovery nor the queue counts against it.
func (s *session) takeSlot(ctx context.Context, purpose string, wait bool) error {
	d := s.d
	if over := memOverHost(d.c.ConfigDir, d.fx.hostMem); over != "" {
		sys.Warn("%s", over)
	}
	holder := s.p.slug.String() + " " + purpose
	sl, adopted, err := d.plat.slots.adopt(d.c.HostStateDir, holder, s.p.held, s.p.size)
	if err != nil {
		return err
	}
	if !adopted {
		mem, err := d.memCap(s.p.size, true)
		if err != nil {
			return err
		}
		hint := ""
		if s.p.waitFlag {
			hint = ", or add --wait to queue"
		}
		if sl, err = d.plat.slots.sessionSlot(ctx, d.fx.clk, d.c.HostStateDir, holder, wait, hint, mem, d.fx.admit); err != nil {
			return blocked(err)
		}
	}
	noteSlot(d.c, sl, purpose)
	s.slot, s.hasSlot, s.adopted = sl, true, adopted
	s.startDeadline()
	return nil
}

// Room is driver.Driver's: a slot of the platform's pool under the memory cap, while the host's memory pressure allows
// a VM (admit). A VM bigger than the whole cap is an error at once.
func (d *Driver) Room(o driver.RunOptions, root, purpose string) (driver.Room, error) {
	size, err := d.sizeFor(o, root)
	if err != nil {
		return nil, err
	}
	if o.Docker {
		size.memGB, _ = SessionMemGB(sys.Mem(size.memGB)*sys.Mem(sys.GiB), true, o.DockerMem)
	}
	mem, err := d.memCap(size, true)
	if err != nil {
		return nil, err
	}
	return func() (*slotfile.Held, string, error) {
		sl, why, _, err := d.plat.slots.tryAdmitted(d.c.HostStateDir, purpose, mem, d.fx.admit)
		if err != nil || why != "" {
			return nil, why, err
		}
		return slotfile.Hold(sl.file), "", nil
	}, nil
}

// noteSlot records that purpose took sl, a slot of a session pool: emu denied ends there the record of a session
// that was killed on that slot. purpose names no repo.
func noteSlot(c *config.Config, sl slot, purpose string) {
	n := sl.proxySlot()
	workspace.NoteSession(c, workspace.SessionEvent{Event: workspace.EventSlot, VMSlot: &n, Purpose: purpose})
}

// startDeadline sets the deadline --timeout from now (a recovery's timeout is 0), unless a build VM set its own, and
// says so when the shared login ends before it.
func (s *session) startDeadline() {
	if !s.p.deadline.IsZero() {
		return
	}
	s.p.deadline = s.d.fx.clk.now().Add(s.p.timeout.Duration())
	if e := s.p.loginExpires; !e.IsZero() && e.Before(s.p.deadline) {
		sys.Warn("the shared login ends at %s, before --timeout %s is up",
			e.Local().Format("2006-01-02 15:04 MST"), s.p.timeout)
	}
}

// endpoint is where the clone's guest will be reached: a macOS guest by its slot's MAC, which a leftover clone, made on
// another slot perhaps, is given here; a Linux guest over a socket that emu-vm run makes in a directory of this boot's.
func (s *session) endpoint(leftover bool) (endpoint, error) {
	if s.d.plat.linux {
		var err error
		if s.sock, err = newSSHSocket(s.d.c); err != nil {
			return endpoint{}, err
		}
		return linuxEndpoint(s.d.exe(), s.sock, s.clone), nil
	}
	mac := s.slot.pool.mac(s.slot.n)
	if leftover {
		if err := setBundleMAC(s.clone, mac); err != nil {
			return endpoint{}, err
		}
	}
	return endpoint{mac: mac}, nil
}

// confine loads the vm-pf rules for a macOS VM that runs, once vmnet's bridge is up.
func (s *session) confine(ctx context.Context) error {
	if err := waitBridge(ctx, s.d.fx, s.vm, bridgeTimeout); err != nil {
		return err
	}
	s.pfUp = true // from here on the session ends with down or check, also when up fails half way
	return blocked(s.d.pfc().up(ctx))
}

// identify gives or checks a fresh clone's identity over the admin's login, never the agent's (#202), though no file
// of the agent's is in a fresh clone yet, and makes g, pinned to the host key the guest made for it, the session's guest.
// Its clock is right from here on (followClock). A recovery boot (no token) keeps g and has only its clock set.
func (s *session) identify(ctx context.Context, g guest, id sessionID) (err error) {
	d := s.d
	w := watchClock(d.fx.clk, g, s.p.admin, s.lay())
	switch {
	case id.token == "":
		s.g = g
		// What the export commits gets the guest's time; a wrong one is no reason to keep the work in the clone.
		if err := bootClock(ctx, d.fx.clk, g, s.p.admin, s.lay()); err != nil && ctx.Err() == nil {
			sys.Warn("%v", err)
		}
		return ctx.Err()
	case d.plat.linux:
		s.g, err = giveSessionID(ctx, d.fx, g, s.p.admin, s.vm, id.token, cloneKnown(s.clone), d.idWait())
	default:
		if s.g, err = verifySessionID(ctx, d.fx, g, s.p.admin, s.vm, id.token, cloneKnown(s.clone), d.idWait()); err == nil {
			err = config.WriteAtomic(cloneAdminFile(s.clone), []byte(s.p.admin.user+"\n"), 0o600)
		}
	}
	if err != nil {
		return err
	}
	w.g = s.g
	s.followClock(w)
	return nil
}

// vmEnd is the time of day at which emu-vm stops the VM if emu has not: the export grace past the deadline, as it
// falls now. The deadline is on the clock that stands still while the host sleeps, and emu-vm counts from its start
// on the same one, so a sleep before that start must not bring its end nearer (D-800).
func (s *session) vmEnd() time.Time { return s.d.fx.clk.wallAt(s.p.deadline).Add(exportGrace) }

// vmArgs are the extra arguments emu-vm starts with: the deadline, the free-space floor when there is one, the share
// that carries id into a fresh macOS clone, and a Linux VM's ssh socket and its console, written into its bundle
// (D-382), which goes with the clone.
func (s *session) vmArgs(id sessionID) []string {
	extra := []string{"--deadline", strconv.FormatInt(s.vmEnd().Unix(), 10)}
	if s.p.floor > 0 {
		extra = append(extra, "--min-free", strconv.FormatInt(int64(s.p.floor), 10))
	}
	if id.dir != "" {
		extra = append(extra, id.share()...)
	}
	if s.d.plat.linux {
		extra = append(append(extra, sshSocketArgs(s.sock)...), "--console", filepath.Join(s.clone, linuxConsole))
	}
	return append(extra, s.p.window...)
}

// linuxConsole is a Linux clone's console file in its bundle.
const linuxConsole = "console.log"

// freshClone makes the session's fresh clone of the golden, and this boot's session identity: for a macOS guest with
// the host directory of its share, which the caller removes; for a Linux guest the token alone.
func (s *session) freshClone(ctx context.Context) (sessionID, error) {
	if err := s.cloneGolden(ctx); err != nil {
		return sessionID{}, err
	}
	_, span := sys.StartSpan(ctx, "session.id")
	var id sessionID
	var err error
	if s.d.plat.linux {
		id.token, err = newSessionToken()
	} else {
		id, err = newSessionID(s.d.c)
	}
	span.End(err)
	return id, err
}

// cloneGolden makes the session's fresh clone of the golden, owner-only, a macOS one with the slot's MAC: the
// workspace's clone under vm_dir/sessions, or the path the caller set in s.clone (a scratch bundle: a verify run's or
// emu vm open's).
func (s *session) cloneGolden(ctx context.Context) error {
	d := s.d
	if s.clone == "" {
		cl := d.clones(s.p.vmDir)
		if err := os.MkdirAll(cl.dir, 0o700); err != nil {
			return err
		}
		s.clone = cl.path(s.p.slug, d.pid)
	}
	if err := sys.InSpan(ctx, "bundle.restrict", func(context.Context) error { return restrictBundle(s.p.golden) }); err != nil {
		return err
	}
	args := []string{"clone", s.p.golden, s.clone}
	if !d.plat.linux {
		args = append(args, "--mac", s.slot.pool.mac(s.slot.n))
	}
	if err := sys.InSpan(ctx, "vm.clone", func(ctx context.Context) error {
		return runClone(ctx, d.fx.r, d.exe(), args)
	}); err != nil {
		return fmt.Errorf("emu-vm clone: %w", err)
	}
	return sys.InSpan(ctx, "bundle.restrict", func(context.Context) error { return restrictBundle(s.clone) })
}

// watchFloor polls vm_dir's volume every second while the VM runs (design 4.6). A breach closes low and cancels the
// session: the export is skipped and the clone kept, because writing it out would use the space that is missing.
func (s *session) watchFloor() {
	if s.p.floor <= 0 {
		return
	}
	s.stopWatch, s.watched = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(s.watched)
		w := sys.FloorWatch{
			Probe: sys.DiskProbe{Where: "vm_dir's volume (" + s.p.vmDir + ")", Free: func() (sys.Size, error) { return s.d.fx.free(s.p.vmDir) }},
			Floor: s.p.floor, Now: s.d.fx.clk.now,
		}
		for {
			select {
			case <-s.stopWatch:
				return
			case <-s.d.fx.clk.after(time.Second):
			}
			if n, low := w.Low(); low {
				s.breached.Store(true)
				sys.Interject(sys.ErrorLine, "%s; stopping the VM without an export", w.Reason(n))
				close(s.low)
				s.cancel()
				return
			}
		}
	}()
}

func (s *session) stopFloorWatch() {
	if s.stopWatch != nil {
		close(s.stopWatch)
		<-s.watched
		s.stopWatch = nil
	}
}

// watchEgress keeps checking, from the tunnel's start until the tool ends, that what confines the guest still holds: the
// tunnel's ssh process and, for a macOS VM, the vm-pf rules (sudo -n vm-pf check, every pfPollEvery; a Linux VM has no
// network device, so nothing has to be checked again). The pf rules are loaded once, after the VM boots, and survive
// another tool's release but not pfctl -d, a flush of the anchor or a main ruleset without the com.apple anchor point;
// the tunnel's ssh may die or lose its forward. Either ends
// the session as a floor breach does (the tool is ended, no export, the clone kept) and the exit status is
// exitEgressLost. The rules are not reloaded: a guest may hold open connections. A check that does not answer 0
// counts, a transient sudo failure included: an unverified confinement is not a confinement. The poll lives here,
// in emu run: emu-vm outlives emu run and stops the VM when emu run dies, so a dead emu run needs no poll. Its span,
// egress.watch, lasts as long as the poll, past session.start, so it hangs under the run's root. A VM in a window may
// be shut down from inside: its tunnel counts as lost only when the VM still runs guestShutdownWait later, and the
// closing line its ssh printed is shown then (closingLine).
func (s *session) watchEgress() {
	s.stopEgress, s.egressDone = make(chan struct{}), make(chan struct{})
	tunnel, every := s.tunnel, s.d.pollEvery()
	bg, span := sys.StartSpan(context.Background(), "egress.watch", sys.WithKind(sys.KindPoll))
	ctx := sys.WithSpanOf(s.ctx, bg)
	go func() {
		defer close(s.egressDone)
		checks := 0
		var lost error
		defer func() {
			span.Set(sys.Polls(checks))
			span.End(lost)
		}()
		tunnelDone := tunnel.done()
		var shutDown <-chan struct{} // closed when the VM of a guest that lost its tunnel has stopped
		var stayed <-chan time.Time
		for {
			var why string
			var recheck <-chan time.Time
			if s.pfUp {
				recheck = s.d.fx.clk.after(every)
			}
			select {
			case <-s.stopEgress:
				return
			case <-tunnelDone:
				if s.p.window != nil {
					tunnelDone, shutDown, stayed = nil, s.vm.p.done(), s.d.fx.clk.after(guestShutdownWait)
					continue
				}
				why = fmt.Sprintf("the ssh tunnel to the proxy exited (status %d)", tunnel.status())
			case <-shutDown:
				return
			case <-stayed:
				s.tunnelStderr.release()
				why = fmt.Sprintf("the ssh tunnel to the proxy exited (status %d)", tunnel.status())
			case <-recheck:
				checks++
				rc, out := s.d.pfc().run(ctx, "check")
				if rc == 0 {
					continue
				}
				if s.ctx.Err() != nil {
					return
				}
				why = fmt.Sprintf("the vm-pf rules are no longer in force (sudo -n vm-pf check exited %d: %s)", rc, strings.TrimSpace(out))
				s.unconfined.Store(true)
			}
			s.egressLost.Store(true)
			lost = errEgressLost
			sys.Interject(sys.ErrorLine, "%s; the session was stopped", why)
			close(s.lost)
			s.cancel()
			return
		}
	}()
}

func (s *session) stopEgressWatch() {
	if s.stopEgress != nil {
		close(s.stopEgress)
		<-s.egressDone
		s.stopEgress = nil
	}
}

// slotHosts gives the session its repo's own hosts on its slot's listeners, and drops what an earlier holder of the
// slot left there, before the tunnel opens (D-188): a session whose emu run was killed keeps its hosts on the slot
// until then. A verify run's (registryOnly) hosts are its verify_allow, on the slot's verify listener alone (D-191). A
// failure refuses the session.
func (s *session) slotHosts(ctx context.Context) error {
	lease := proxy.SlotLease{Slot: s.slot.proxySlot(), Session: filepath.Base(s.clone), Slug: s.p.slug.String(), PID: s.d.pid, Verify: s.p.registryOnly}
	s.leased = len(s.p.hosts) > 0
	return proxy.StartSlotHosts(ctx, s.d.c, lease, s.p.hosts, s.d.reconfigure)
}

// endSlotHosts drops the session's hosts from its slot and then its lease, once its tunnel is closed and before it
// releases the slot. A failure is reported: the slot's next session or emu reap drops them.
func (s *session) endSlotHosts(ctx context.Context) {
	if !s.leased {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, slotHostsEndWait)
	defer cancel()
	if err := proxy.EndSlotHosts(ctx, s.d.c, s.slot.proxySlot(), s.d.reconfigure); err != nil {
		sys.Warn("the repo's hosts are still allowed on VM slot %d\n  emu reap or the slot's next session drops them: %v",
			s.slot.proxySlot(), err)
	}
}

// openTunnel forwards the guest's 127.0.0.1:3128 to the proxy VM's listener for the session's slot, profile and class,
// through the relay's socket for it on the host, and nothing else out (design 5.2, #186, D-188, D-463, D-511): the
// guest cannot change the slot, profile or class, and egress ends with this ssh. With a held key it also forwards the
// guest's guestKeys to the key forwarder's socket, and with hasRegistry the guest's guestGoProxy to the Go module
// proxy; a dev session with Docker also gets its guestImageMirror forwarded to the proxy's image route (D-471).
// Only a dev session's guestGoProxy ends on the Go module proxy's port with GitHub (goproxy.PortFor, D-711). The
// same ssh forwards the session's published ports in, from its host address only (#108), so they close with it at the
// session's end. A verify run's tunnel (registryOnly) forwards the guest's guestGoProxy
// (with verify_docker its guestImageMirror too) and, when the run has verify_allow hosts (D-191), its guestPort to the
// slot's verify listener; without them its guestPort leads nowhere.
func (s *session) openTunnel(ctx context.Context) error {
	m := s.tunnelMode()
	ctx, s.tunnelUp = sys.StartSpan(ctx, "tunnel", sys.WithKind(sys.KindChild))
	var stderr io.Writer // nil: ssh writes to emu's stderr
	if s.p.window != nil {
		s.tunnelStderr = &closingLine{w: sys.Stderr()}
		stderr = s.tunnelStderr
	}
	t, err := s.d.fx.start.start(procSpec{ctx: ctx, name: sshPath, args: s.g.args(s.d.agent(), m, ""),
		io: cmdIO{stdout: io.Discard, stderr: stderr}, setpgid: true})
	if err != nil {
		s.tunnelUp.End(err)
		return fmt.Errorf("ssh tunnel: %w", err)
	}
	s.tunnel = t
	return nil
}

// tunnelMode is what openTunnel's ssh forwards: each forward to the proxy ends on the proxy VM relay's socket for the
// listener's port (D-463, D-511), on either VM route. A Docker engine whose registry mirror is the image route (the
// Linux VM route's) also gets the guest's guestImageMirror forwarded to the relay's socket for that route's port, so
// its pulls leave through the proxy VM like everything else (D-471).
func (s *session) tunnelMode() sshMode {
	pv := s.d.proxyVM()
	to := func(guest string, port int) string { return guest + ":" + pv.sock(port) }
	m := s.proxyForwards(to)
	if s.p.mirror {
		m.mirror = to(guestImageMirror, goproxy.ImagePort)
	}
	return m
}

// proxyForwards is tunnelMode without the image route; to names the relay's socket for a listener's port.
func (s *session) proxyForwards(to func(guest string, port int) string) sshMode {
	slot := s.slot.proxySlot()
	if s.p.registryOnly {
		m := sshMode{forward: to(guestGoProxy, goproxy.Port)}
		if len(s.p.hosts) > 0 {
			m = sshMode{forward: to(guestPort, proxy.VMVerifyListener(slot).Port), goproxy: m.forward}
		}
		return m
	}
	m := sshMode{forward: to(guestPort, proxy.VMListener(slot, s.p.net, s.p.class).Port), publish: publishForwards(s.p.publish)}
	if s.keys != nil {
		m.keys = keyForward(s.keys.sock)
	}
	if s.mcp != nil {
		m.mcp = mcpForward(s.mcp.sock)
	}
	if s.p.hasRegistry() {
		m.goproxy = to(guestGoProxy, goproxy.PortFor(s.p.net == proxy.NetDev))
	}
	return m
}

func (s *session) closeTunnel() {
	s.stopEgressWatch()
	if s.tunnel == nil {
		return
	}
	_ = s.tunnel.signal(syscall.SIGTERM)
	select {
	case <-s.tunnel.done():
	case <-s.d.fx.clk.after(5 * time.Second):
		if !exited(s.tunnel) {
			_ = s.tunnel.signal(syscall.SIGKILL)
			<-s.tunnel.done()
		}
	}
	s.tunnel = nil
}

// selfCheck runs the egress check over the guest admin's login (#202), never the agent's. Its return ends the
// tunnel's span: the check's traffic went through the forward, or the tunnel's ssh has exited. A check that failed
// only because the proxy could not reach an allowed host (selfCheckUpstreamExit) is told apart from a confinement
// failure: the session is refused either way, as the allowed path was not shown to work.
func (s *session) selfCheck(ctx context.Context) error {
	sys.Info("checking the guest's egress (%s profile, %s)", s.p.net, s.p.class)
	err := s.g.ssh(ctx, s.p.admin, s.lay().selfCheckCommand(s.p.net, s.p.hasRegistry(), s.p.class, s.p.allowed), cmdIO{})
	if exited(s.tunnel) {
		s.tunnelUp.End(errTunnelExited)
	}
	s.tunnelUp.End(nil)
	if err != nil {
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		if statusOf(err) == selfCheckUpstreamExit {
			return sys.Errorf("self-check failed, nothing ran: the proxy could not reach an allowed site\n  see above (%s profile, %s sessions); check the host's network, then start again", s.p.net, s.p.class)
		}
		return sys.Errorf("self-check failed, nothing ran: the guest is not confined (see above)\n  as the %s profile requires for %s sessions", s.p.net, s.p.class)
	}
	return nil
}

// workspaceIn pushes the workspace into the fresh clone (design 4.3 step 6), one file per ssh stdin: the stored
// repo.tar and home.tar, the queued seed when the guest has no clone yet, the queued syncs in order, the include tar,
// the context refresh, the home_seed refresh, the sibling copies, the session's GitHub context, its tool's shared
// login (installed, then linked into HOME), claude's welcome screens marked as done, its commit hooks and its
// environment. Once home.tar is in, the agent's shell startup files run at each of its ssh logins, so the include,
// context, home_seed, login link and welcome steps run over the admin's login as refreshScripts (#202): their result is
// not the agent's to fake.
//
// Two things keep the round trips from adding up (#307). The calls of one login share one ssh connection (sshMux),
// closed before this returns, so before the tool or any of the agent's processes. And the root installs, which touch
// neither HOME nor the clone, run in a lane of their own over the admin's login while the clone and HOME are being
// filled over the agent's. Each step keeps its span, its ssh call, its login and its failure message; the first
// failure ends the other lane and is the one returned. Once both lanes are done, the watched files are listed
// (listWatched).
func (s *session) workspaceIn(ctx context.Context) error {
	mux, err := newSSHMux(s.d.c)
	if err != nil {
		return err
	}
	s.push = s.g
	s.push.mux = mux
	defer mux.close(ctx, s.push)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var first firstError
	installed := make(chan struct{})
	go func() {
		defer close(installed)
		first.set(s.runSteps(ctx, s.rootInstalls()), cancel)
	}()
	first.set(s.fillGuest(ctx), cancel)
	<-installed
	if first.err != nil {
		return first.err
	}
	return sys.InSpan(ctx, "watched", s.listWatched)
}

// pushStep is one named step of workspaceIn.
type pushStep struct {
	span sys.SpanName
	run  func(context.Context) error
}

// rootInstalls are the steps that install a root-owned file or directory under the layout's varDir through the admin's
// sudo (the GitHub context, the commit hooks, the import pre-check, a tool's MCP file): each reads only its own stdin
// and writes only its own path, outside HOME and the clone, so none waits for the agent's files or leaves anything for
// them, and the agent's home.tar cannot reach what they write. A Linux guest starts its Docker first, for the
// session's container (dockerIn), and last starts the repo's services (servicesIn), which may take a while to pull.
func (s *session) rootInstalls() []pushStep {
	steps := []pushStep{{"github.context.in", s.githubContextIn}, {"hooks", s.hooksIn}, {"precheck", s.precheckIn}, {"mcp.file", s.mcpFileIn}}
	if s.p.image != "" {
		steps = append([]pushStep{{"docker.start", s.dockerIn}}, steps...)
	}
	if len(s.p.services) > 0 {
		steps = append(steps, pushStep{"services.start", s.servicesIn})
	}
	return steps
}

// dockerIn starts the guest's Docker and checks that it holds the session's image (D-411). For a session with Docker
// it then starts the agent's rootless engine with emu's configuration and checks what a nested container reaches
// (dockerEngineCommand, D-470 to D-472): a failure refuses the session, as the self-check's does.
func (s *session) dockerIn(ctx context.Context) error {
	if s.p.docker {
		reach := !s.p.registryOnly || len(s.p.hosts) > 0
		if err := s.push.ssh(ctx, s.p.admin, dockerEngineCommand(s.p.image, s.p.mirror, reach), cmdIO{}); err != nil {
			return sys.Errorf("the guest's Docker engine failed its checks (see above): %[2]v\n  not started, image %[1]s missing, or containers not confined to the proxy", s.p.image, err)
		}
		return nil
	}
	if err := s.push.ssh(ctx, s.p.admin, dockerReadyCommand(s.p.image), cmdIO{}); err != nil {
		return sys.Errorf("the guest's Docker did not start or lacks the session image %s: %v\n%s", s.p.image, err, sys.TryLine("emu vm golden linux"))
	}
	return nil
}

// container is how the guest runs the session's container (D-411).
func (p *sessionPlan) container() containerRun {
	return containerRun{image: p.image, tty: p.tty, shm: p.shm, cpus: p.size.cpus, context: p.ghContext != "", docker: p.docker}
}

// runSteps runs steps in order and stops at the first failure.
func (s *session) runSteps(ctx context.Context, steps []pushStep) error {
	for _, st := range steps {
		if err := sys.InSpan(ctx, st.span, st.run); err != nil {
			return err
		}
	}
	return nil
}

// fillGuest is workspaceIn's other lane: the agent's HOME and clone, then what is written into them.
func (s *session) fillGuest(ctx context.Context) error {
	w := s.w
	for _, f := range []struct {
		span      sys.SpanName
		file, dir string
	}{{"tar.repo", w.path(repoTar), s.lay().work}, {"tar.home", w.path(homeTar), s.lay().home}} {
		if w.has(f.file) {
			if err := sys.InSpan(ctx, f.span, func(ctx context.Context) error { return s.sendFile(ctx, f.file, extractCommand(f.dir)) }); err != nil {
				return fmt.Errorf("copy %s into the guest: %w", filepath.Base(f.file), err)
			}
		}
	}
	if err := sys.InSpan(ctx, "clone.ensure", s.ensureClone); err != nil {
		return err
	}
	if inc := w.pending(includeTar); w.has(inc) {
		if err := sys.InSpan(ctx, "include", func(ctx context.Context) error {
			return s.sendFileAs(ctx, s.p.admin, inc, s.lay().refreshExtract(s.lay().repo))
		}); err != nil {
			return fmt.Errorf("copy the --include paths into the guest: %w", err)
		}
	}
	if err := s.runSteps(ctx, []pushStep{{"context", s.refreshContext}, {"home-seed", s.refreshHomeSeed}, {"siblings", s.refreshSiblings}, {"login", s.loginIn}, {"claude-welcome", s.skipClaudeWelcome}}); err != nil {
		return err
	}
	// One ssh call, the agent's: the environment file is written, then the in-directory its staged files came through
	// is deleted. Two calls cost an extra round trip, 0.2-0.4 s, with no change in who does either.
	if err := sys.InSpan(ctx, "env", func(ctx context.Context) error {
		return s.push.ssh(ctx, s.d.agent(), s.lay().envAndCleanCommand(), cmdIO{stdin: strings.NewReader(envFile(s.p.env))})
	}); err != nil {
		return fmt.Errorf("copy the session's environment into the guest: %w", err)
	}
	return nil
}

// firstError keeps the first error of the lanes of a push: the later ones are mostly its cancellation.
type firstError struct {
	mu  sync.Mutex
	err error
}

// set records err when it is the first and then calls cancel, which ends the other lane.
func (f *firstError) set(err error, cancel context.CancelFunc) {
	if err == nil {
		return
	}
	f.mu.Lock()
	if f.err == nil {
		f.err = err
	}
	f.mu.Unlock()
	cancel()
}

// refreshContext applies the queued context refresh (#94, wsscript.ContextScript): the host's copies replace the
// clone's, copies of paths dropped since the last refresh are deleted, and the clone's exclude block names exactly
// the current ones. They are the host's record of what the clone holds once the guest has applied it.
func (s *session) refreshContext(ctx context.Context) error {
	w := s.w
	if !w.has(w.pending(contextList)) {
		return nil
	}
	paths, err := driver.ReadPathRecord(w.pending(contextList))
	if err != nil {
		return err
	}
	prev, err := driver.ReadPathRecord(w.path(contextDone))
	if err != nil {
		return err
	}
	if tar := w.pending(contextTar); w.has(tar) {
		if err := s.sendFileAs(ctx, s.p.admin, tar, s.lay().refreshReceive(s.lay().in+"/ctx.tar")); err != nil {
			return fmt.Errorf("copy the context paths into the guest: %w", err)
		}
	}
	if err := s.push.ssh(ctx, s.p.admin, s.lay().contextCommand(paths, prev), cmdIO{}); err != nil {
		return sys.Errorf("the context refresh failed in the guest: %v", err)
	}
	s.noteRefreshed(contextDone, paths)
	return nil
}

// noteRefreshed keeps paths as the clone's refresh record name, for the store once the clone is started: a start that
// fails deletes the clone, and the store's records still describe what the next one starts from.
func (s *session) noteRefreshed(name string, paths []string) {
	if s.refreshed == nil {
		s.refreshed = map[string][]string{}
	}
	s.refreshed[name] = paths
}

// ensureClone leaves a finished clone in the guest, with the queued syncs fetched into it: a guest without one is
// seeded from the queued seed first.
func (s *session) ensureClone(ctx context.Context) error {
	var seeded bool
	if err := sys.InSpan(ctx, "seeded", func(ctx context.Context) (err error) {
		seeded, err = s.seeded(ctx)
		return err
	}); err != nil {
		return err
	}
	if !seeded {
		if err := sys.InSpan(ctx, "seed", s.seed); err != nil {
			return err
		}
	}
	return sys.InSpan(ctx, "syncs", s.applySyncs)
}

// applySyncs fetches the queued syncs into refs/host/, oldest first.
func (s *session) applySyncs(ctx context.Context) error {
	syncs, err := s.w.syncs()
	if err != nil {
		return err
	}
	for _, ps := range syncs {
		if err := s.sendFile(ctx, ps.bundle, receiveCommand(s.lay().in+"/sync.bundle")); err != nil {
			return fmt.Errorf("copy %s into the guest: %w", filepath.Base(ps.bundle), err)
		}
		if err := s.sendLFS(ctx, ps.lfs); err != nil {
			return err
		}
		if err := s.push.ssh(ctx, s.d.agent(), s.lay().syncCommand(ps), cmdIO{}); err != nil {
			// A plain sync only adds refs the agent may merge, so the session starts without it. A reset that is skipped
			// would resume the work on the wrong commit, and a broken connection or a cancel ends the start anyway.
			if ps.reset != "" || statusOf(err) == 255 || ctx.Err() != nil {
				return sys.Errorf("the queued sync %s failed in the guest: %v", filepath.Base(ps.bundle), err)
			}
			sys.Warn("the queued sync %s failed in the guest and was not applied: %v", ps.refspec, err)
			continue
		}
		sys.Info("applied the queued sync %s", ps.refspec)
	}
	return nil
}

// seeded reports whether the guest holds a finished clone.
func (s *session) seeded(ctx context.Context) (bool, error) {
	err := s.push.ssh(ctx, s.d.agent(), s.lay().seededCommand(), cmdIO{stdout: io.Discard})
	switch rc := statusOf(err); rc {
	case 0:
		return true, nil
	case 1:
		return false, nil
	default:
		return false, fmt.Errorf("cannot inspect the guest's workspace (exit status %d)", rc)
	}
}

func (s *session) seed(ctx context.Context) error {
	w := s.w
	if !w.has(w.pending(seedBundle)) {
		return sys.Refuse(fmt.Sprintf("the store holds no clone of %s and no seed", s.p.slug), workspace.DropCloneCommand(s.d.c, s.p.slug))
	}
	info, err := w.readSeed()
	if err != nil {
		return err
	}
	if err := s.sendFile(ctx, w.pending(seedBundle), receiveCommand(s.lay().in+"/seed.bundle")); err != nil {
		return fmt.Errorf("copy the seed into the guest: %w", err)
	}
	lfs := ""
	if w.has(w.pending(lfsTar)) {
		lfs = w.pending(lfsTar)
	}
	if err := s.sendLFS(ctx, lfs); err != nil {
		return err
	}
	if err := s.push.ssh(ctx, s.d.agent(), s.lay().seedCommand(info, lfs != ""), cmdIO{}); err != nil {
		return sys.Errorf("seeding failed in the guest: %v", err)
	}
	return nil
}

// sendLFS copies file, a queued tar of Git LFS objects (repo.StageLFS), to the layout's lfs; "" sends nothing.
func (s *session) sendLFS(ctx context.Context, file string) error {
	if file == "" {
		return nil
	}
	if err := s.sendFile(ctx, file, receiveCommand(s.lay().lfs)); err != nil {
		return fmt.Errorf("copy the Git LFS objects into the guest: %w", err)
	}
	return nil
}

func (s *session) sendFile(ctx context.Context, file, remote string) error {
	return s.sendFileAs(ctx, s.d.agent(), file, remote)
}

// sendFileAs streams file to remote's stdin over l's login.
func (s *session) sendFileAs(ctx context.Context, l login, file, remote string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return s.push.ssh(ctx, l, remote, cmdIO{stdin: f})
}

// runTool runs the tool as the agent over ssh, with a terminal when emu has one (ssh forwards resizes, and ^C
// reaches the tool through it), and returns its exit status. On a Linux guest the agent's tool runs in the session
// image's container, which only root may start, so its ssh is the admin's (D-411). The timeout, the idle timeout (no
// output on ssh's stdout or stderr; never with a terminal), a disk-floor breach or the VM's exit end it early. A
// session at a terminal is warned before the timeout. The
// tool's spawn ends session.start (driver.ToolSpawned). The error is for a session cancelled before the tool's process
// existed: no tool ran.
func (s *session) runTool(ctx context.Context) (int, error) {
	fx := s.d.fx
	idle := driver.NewIdleWatch(s.p.idle, s.p.tty, fx.clk.now)
	tio, err := s.toolStdio(idle)
	if err != nil {
		return 0, err
	}
	defer tio.close()
	t, err := s.enterTool(func() (proc, error) { return s.spawnTool(ctx, tio) })
	if err != nil {
		if s.ctx.Err() != nil {
			return 0, s.ctx.Err()
		}
		tio.close()
		sys.Say(sys.Stderr(), sys.ErrorLine, "cannot start ssh for the tool: %v", err)
		s.endPhase()
		return 127, nil
	}
	tio.started()
	driver.ToolSpawned(ctx)
	quit := make(chan struct{})
	defer close(quit)
	deadline, silent := fx.clk.after(s.p.deadline.Sub(fx.clk.now())), idle.Expired(fx.clk.after, quit)
	warnAt, warning := tio.warning(s.p, fx.clk)
	low, lost, vmDone := s.low, s.lost, s.vm.p.done()
	for {
		select {
		case <-t.done():
			s.endPhase()
			return t.status(), nil
		case <-warnAt:
			warnAt = nil
			tio.relay.Warn(warning())
		case <-deadline:
			deadline = nil
			s.p.notes.End(driver.EndDeadline)
			sys.Interject(sys.StepLine, "timeout reached (--timeout %s); ending the session", s.p.timeout)
			s.endTool(t)
		case <-silent:
			silent = nil
			s.p.notes.End(driver.EndIdle)
			sys.Interject(sys.StepLine, "the tool %s; ending the session", idle.Message())
			s.endTool(t)
		case <-low:
			low = nil
			s.p.notes.End(driver.EndDiskFloor)
			s.endTool(t)
		case <-lost:
			lost = nil
			s.p.notes.End(driver.EndEgressLost)
			s.endTool(t)
		case <-vmDone:
			vmDone = nil
			s.noteVMExit()
			s.endTool(t)
		}
	}
}

// toolIO is what the tool's ssh reads and writes.
type toolIO struct {
	io    cmdIO
	relay toolTerminal // nil without a terminal
	pipe  *os.File     // what carries a terminal's input to a tool without one, else nil
	stop  func()       // ends pipe's reading of the terminal
}

// toolStdio connects the tool to the owner's terminal through a relay (D-700). Without one the tool gets emu's
// own files, and what goes to one that is a terminal is filtered (term.Output). A terminal that is stdin alone goes
// through a pipe, as the tool's ssh is not in its foreground group.
func (s *session) toolStdio(idle *driver.IdleWatch) (toolIO, error) {
	stdout := s.p.stdoutOr(os.Stdout)
	if s.p.tty {
		r, err := s.d.fx.relay(stdout, s.p.rawTerminal)
		if err != nil {
			return toolIO{}, err
		}
		in, out, stderr := r.Stdio()
		return toolIO{io: cmdIO{stdin: in, stdout: out, stderr: stderr}, relay: r}, nil
	}
	out, stderr := term.Output(stdout, os.Stderr, s.p.rawTerminal)
	t := toolIO{io: cmdIO{stdin: os.Stdin, stdout: idle.Writer(out), stderr: idle.Writer(stderr)}}
	if sys.IsTTY(os.Stdin) {
		var err error
		if t.pipe, t.stop, err = term.Feed(os.Stdin); err != nil {
			return toolIO{}, err
		}
		t.io.stdin = t.pipe
	}
	return t, nil
}

// started closes emu's copies of what the tool's ssh has now.
func (t *toolIO) started() {
	if t.relay != nil {
		t.relay.Started()
	}
	if t.pipe != nil {
		_ = t.pipe.Close()
	}
}

// close gives the terminal back. A second call does nothing.
func (t *toolIO) close() {
	if t.relay != nil {
		t.relay.Close()
	}
	if t.pipe != nil {
		_ = t.pipe.Close()
		t.stop()
		t.pipe = nil
	}
}

// warning is when p's session is warned of its deadline, and what makes the text then; never without a terminal.
func (t *toolIO) warning(p sessionPlan, clk clock) (at <-chan time.Time, text func() string) {
	if t.relay == nil {
		return nil, nil
	}
	lead, say := driver.DeadlineWarning(p.timeout)
	return clk.after(p.deadline.Sub(clk.now()) - lead), func() string { return say(clk.wallAt(p.deadline)) }
}

// spawnTool starts the tool's ssh. At a terminal it leads a session of its own on the relay's. Without one it leads a
// process group, so a ^C to emu's group reaches emu alone, which ends the tool (handleSignals).
func (s *session) spawnTool(ctx context.Context, tio toolIO) (proc, error) {
	l, remote := s.d.agent(), s.lay().toolCommand(s.p.command)
	if s.p.image != "" {
		l, remote = s.p.admin, s.lay().containerToolCommand(s.p.container(), s.p.command)
	}
	return s.d.fx.start.start(procSpec{ctx: ctx, name: sshPath, args: s.g.args(l, sshMode{tty: s.p.tty}, remote),
		io: tio.io, setpgid: !s.p.tty, leader: s.p.tty})
}

// noteVMExit records why emu-vm ended during the tool, and says so.
func (s *session) noteVMExit() {
	switch s.vm.rc() {
	case vmFloor:
		s.breached.Store(true)
		s.p.notes.End(driver.EndDiskFloor)
	case vmDeadline:
		s.p.notes.End(driver.EndDeadline)
	default:
		s.p.notes.End(driver.EndVMExited)
	}
	sys.Interject(sys.ErrorLine, "emu-vm exited (status %d) during the session; ending it", s.vm.rc())
}

// endTool ends the tool's ssh, which hangs up the guest's terminal; SIGKILL follows when it lingers.
func (s *session) endTool(t proc) {
	if t == nil {
		return
	}
	_ = t.signal(syscall.SIGTERM)
	go func() {
		select {
		case <-t.done():
		case <-s.d.fx.clk.after(10 * time.Second):
			if !exited(t) {
				_ = t.signal(syscall.SIGKILL)
			}
		}
	}()
}

// finish closes the tunnel, stops the key forwarder and exports, unless the floor was breached or the VM is gone; it
// reports whether the export is in the store.
func (s *session) finish(ctx context.Context) bool {
	dropReach(s.clone)
	s.closeTunnel()
	s.stopProxyWatch()
	s.stopKeys()
	s.stopMCP()
	if s.breached.Load() || s.egressLost.Load() || s.vm.exited() {
		return false
	}
	_ = sys.InSpan(ctx, "agent.end", func(ctx context.Context) error {
		return s.g.ssh(ctx, s.d.agent(), endAgentProcesses, cmdIO{stdout: io.Discard, stderr: io.Discard})
	})
	if s.p.docker {
		s.ownership(ctx)
	}
	if err := sys.InSpan(ctx, "export", s.export); err != nil {
		sys.Say(sys.Stderr(), sys.ErrorLine, "the export into %s failed: %v", s.w, err)
		return false
	}
	return true
}

// ownership stops the agent's Docker engine and gives the agent back what its nested containers wrote under other ids
// into its home (ownershipScript, D-475), so the export, which runs as the agent, can read and clean it. A failure is
// the export's to report.
func (s *session) ownership(ctx context.Context) {
	_ = sys.InSpan(ctx, "docker.end", func(ctx context.Context) error {
		return s.g.ssh(ctx, s.p.admin, s.lay().ownershipCommand(), cmdIO{stdout: io.Discard})
	})
}

// teardown stops the key forwarder and the VM, ends the pf rules' use, deletes the clone unless keep, and releases
// the slot.
func (s *session) teardown(ctx context.Context, keep bool) {
	ctx, span := sys.StartSpan(ctx, "teardown")
	defer span.End(nil) // failures are reported, not returned
	s.closeTunnel()
	s.endSlotHosts(ctx)
	s.stopProxyWatch()
	s.stopKeys()
	s.stopMCP()
	s.stopFloorWatch()
	s.stopClockWatch()
	if keep {
		s.flushGuest(ctx)
	}
	if s.vm != nil {
		switch rc := s.vm.forceStop(); rc {
		case 0, vmForced:
		case vmDeadline:
			sys.Warn("emu-vm stopped the VM at the deadline plus the export grace")
		case vmFloor:
			sys.Warn("emu-vm stopped the VM below --min-free")
		default:
			sys.Warn("emu-vm exited with status %d", rc)
		}
	}
	if s.sock != "" {
		_ = os.RemoveAll(filepath.Dir(s.sock))
	}
	if s.pfUp {
		s.d.pfc().end(ctx, s.slot.path(s.d.c.HostStateDir))
	}
	s.noteGuestOOM()
	switch {
	case s.clone == "":
	case keep:
		sys.Info("kept %s: %s or the workspace's next session exports it", s.clone, s.d.importCommand(s.p.slug))
	default:
		if err := s.d.fx.removeAll(s.clone); err != nil {
			sys.Warn("cannot delete %s: %v", s.clone, err)
		}
	}
	switch {
	case s.adopted && s.p.returnsSlot:
		s.p.held.Put(s.slot.file)
	case s.hasSlot:
		s.slot.release()
	}
}

// flushGuestWait bounds flushGuest: the guest may be wedged, and the stop must not wait on it.
const flushGuestWait = 10 * time.Second

// flushGuest asks a running, reachable guest to write its cached data to disk before the stop of a kept clone, which
// holds the session's work. It does nothing before the guest answered ssh or after emu-vm exited, and a failure is
// ignored: the stop that follows is what the kept clone had without it. It asks nothing after a disk-floor breach, as
// the writes would use the space that is missing, or after the vm-pf rules went away, as that VM is stopped at once.
func (s *session) flushGuest(ctx context.Context) {
	if s.breached.Load() || s.unconfined.Load() || s.g.host == "" || s.vm == nil || s.vm.exited() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, flushGuestWait)
	defer cancel()
	_ = sys.InSpan(ctx, "guest.flush", func(ctx context.Context) error {
		return s.g.ssh(ctx, s.d.agent(), flushGuest, cmdIO{stdout: io.Discard, stderr: io.Discard})
	})
}

// floorStatus is the session's exit status given the tool's: a session that breached the floor and still exited 0
// (it finished before the stop landed) exits exitDiskFloor, after saying so.
func floorStatus(rc int, breached bool, w io.Writer) int {
	if !breached || rc != 0 {
		return rc
	}
	sys.Say(w, sys.WarnLine, "vm_dir's volume went below --min-free as the session ended; exiting %d", exitDiskFloor)
	return exitDiskFloor
}

// export writes the session's workspace into the store (design 4.3 step 8), as the agent, capped together at half
// the state volume's free space above the import floor: the status probe and the export bundle, both with the host's
// haves, then, with the build output removed, repo.tar and home.tar. commitExport moves them into place. The calls ride
// one shared ssh connection (sshMux, #405), made after agent.end (its kill -KILL -1 would take the connection with it)
// and closed before this returns.
func (s *session) export(ctx context.Context) error {
	d := s.d
	sys.Section(sys.Stderr(), "exporting the workspace into %s", s.w)
	staging, err := s.w.staging()
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	free, err := d.fx.free(d.c.StateDir)
	if err != nil {
		return err
	}
	limit := sys.ImportBudget(free, free, sys.DefaultMinFree)
	if limit <= 0 {
		return sys.Errorf("no room to export: %s has %s free and must keep %s", d.c.StateDir, free, sys.DefaultMinFree)
	}
	mux, err := newSSHMux(d.c)
	if err != nil {
		return err
	}
	g := s.g
	g.mux = mux
	defer mux.close(ctx, g) // on every exit: a connection left behind lives until its persist time ends
	s.warnBuildSize(ctx, g) // while the build output exists: the export removes it
	e := &exporter{s: s, g: g, dir: staging, limit: limit, left: limit}
	haves := strings.Join(hostHaves(ctx, d.c, s.p.repo, s.p.slug, d.plat.kind), "\n") + "\n"
	if err := e.status(ctx, haves); err != nil {
		return err
	}
	for _, step := range []struct{ what, file, remote, stdin string }{
		{"export", "", s.lay().exportCommand(s.p.patterns), haves},
		{"export bundle", exportBundle, s.lay().catCommand(), ""},
		{"build output removal", "", s.lay().cleanCommand(s.p.patterns), ""},
		{"repo.tar", repoTar, s.lay().repoTarCommand(), ""},
		{"home.tar", homeTar, s.lay().homeTarCommand(s.p.homeExclude), ""},
	} {
		var err error
		if step.file == "" {
			c := cmdIO{}
			if step.stdin != "" {
				c.stdin = strings.NewReader(step.stdin)
			}
			err = g.ssh(ctx, d.agent(), step.remote, c)
		} else {
			err = e.toFile(ctx, step.file, step.remote)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", step.what, err)
		}
	}
	_ = sys.InSpan(ctx, spanTranscripts, func(context.Context) error { return s.archiveTranscripts(filepath.Join(staging, homeTar)) })
	if err := s.w.commitExport(staging, filepath.Base(s.clone)); err != nil {
		return err
	}
	s.warnHomeSize()
	return nil
}

// warnHomeSize prints the --max-home warning when the home.tar the export just stored is larger than the limit. It
// reads the stored file's size on the host, asks the guest nothing, and only informs: a failed stat prints nothing.
func (s *session) warnHomeSize() {
	if s.p.maxHome <= 0 {
		return
	}
	fi, err := os.Stat(s.w.path(homeTar))
	if err != nil {
		return
	}
	if w := driver.HomeSizeWarning(s.p.slug, sys.Size(fi.Size()), s.p.maxHome); w != "" {
		sys.Warn("%s", w)
	}
}

// warnBuildSize measures the clone's build output in the live guest, before the export removes it, and prints the
// --max-build warning like the container route's. At session start the clone holds none (the store never keeps it),
// so this is the one moment it can be seen. It only informs: a failed or over-cap measurement prints a short note and
// the export goes on.
func (s *session) warnBuildSize(ctx context.Context, g guest) {
	if s.p.maxBuild <= 0 || len(s.p.build.Patterns()) == 0 {
		return
	}
	ctx, span := sys.StartSpan(ctx, "buildsize.warn")
	defer span.End(nil) // a failed measurement only warns
	out, err := g.output(ctx, s.d.agent(), s.lay().sizeCommand(s.p.build.Patterns()))
	if err == nil {
		var size sys.Size
		if size, err = driver.ParseKiB(out); err == nil {
			if w := driver.BuildSizeWarning(s.p.slug, size, s.p.maxBuild); w != "" {
				sys.Warn("%s", w)
			}
			return
		}
	}
	sys.Warn("cannot measure build output of %s: %v", s.p.slug, err)
}

// exporter writes the export's files into staging, all of them within one budget.
type exporter struct {
	s           *session
	g           guest // s.g with the export's calls on one shared ssh connection (sshMux)
	dir         string
	limit, left sys.Size
}

// importTry is the line naming the command that recovers the session's clone.
func (e *exporter) importTry() string {
	return sys.TryLine(e.s.d.importCommand(e.s.p.slug))
}

func (e *exporter) over() error {
	return sys.Errorf("the export exceeds %s; free space, then recover the clone\n  limit: half the state volume's free space above %s\n"+e.importTry(),
		e.limit, sys.DefaultMinFree)
}

// status runs the status probe with the host's haves on stdin and stores its output and exit status.
func (e *exporter) status(ctx context.Context, haves string) error {
	s := e.s
	out, err := e.g.capture(ctx, s.d.agent(), s.lay().statusCommand(s.p.patterns), strings.NewReader(haves), statusOutputLimit)
	if errors.Is(err, errGuestOutputCap) {
		return sys.Errorf("status probe: the guest printed over %s; the clone can be recovered\n"+e.importTry(),
			sys.Size(statusOutputLimit))
	}
	if sys.Size(len(out)) > e.left {
		return e.over()
	}
	e.left -= sys.Size(len(out))
	rc := statusOf(err)
	if rc == 255 || ctx.Err() != nil {
		return fmt.Errorf("status probe: %w", err)
	}
	b, err := json.Marshal(probeRun{Out: out, RC: rc})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(e.dir, statusFile), b, 0o600)
}

func (e *exporter) toFile(ctx context.Context, name, remote string) error {
	f, err := os.OpenFile(filepath.Join(e.dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	cw := &sys.CappedWriter{W: f, Left: e.left}
	err = e.g.ssh(ctx, e.s.d.agent(), remote, cmdIO{stdout: cw})
	e.left = cw.Left
	cerr := f.Close()
	if cw.Over {
		return e.over()
	}
	if err != nil {
		return err
	}
	return cerr
}

// stdoutOr is the writer for the tool's standard output: the one the run options gave, or def.
func (p *sessionPlan) stdoutOr(def io.Writer) io.Writer {
	if p.stdout == nil {
		return def
	}
	return p.stdout
}
