package vm

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homewatch"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// exitCode is a program's non-zero exit as the fakes report it.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e exitCode) ExitCode() int { return int(e) }

// autoClock lets time pass at once for every wait up to auto, and never ends a longer one: polls, grace periods and
// short timeouts run without real waiting, a session's 8 h deadline never comes.
type autoClock struct {
	mu    sync.Mutex
	t     time.Time
	made  time.Time     // where clocks start
	slept time.Duration // how long the host slept, for clocks
	late  time.Duration // how long commands took beyond the real time, for clocks
	auto  time.Duration
	still bool // clocks leave out the real time, for a test whose result would depend on it
	// onAdvance, when set before the session, runs after each wait has let time pass and before the waiter sees it.
	onAdvance func()
}

func newAutoClock() *autoClock {
	return &autoClock{t: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC), auto: 5 * time.Minute, made: time.Now()}
}

func (c *autoClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// wallAt is t moved on by the time the host slept, which now does not count.
func (c *autoClock) wallAt(t time.Time) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return t.Add(c.slept)
}

// clocks run in real time unless still, whatever the waits let pass, and jump by slept and late.
func (c *autoClock) clocks() (time.Time, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	awake := c.late
	if !c.still {
		awake += time.Since(c.made)
	}
	return c.made.Round(0).Add(awake + c.slept), awake
}

func (c *autoClock) after(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	if d > c.auto {
		return ch
	}
	time.Sleep(time.Millisecond) // lets the goroutines the wait is for run
	c.mu.Lock()
	c.t = c.t.Add(max(d, 0))
	ch <- c.t
	c.mu.Unlock()
	if c.onAdvance != nil {
		c.onAdvance()
	}
	return ch
}

// fakeProc is a started process the test drives.
type fakeProc struct {
	name     string
	r        *rig
	ch       chan struct{}
	once     sync.Once
	rc       int
	terms    int
	onSignal func(p *fakeProc, s os.Signal)
}

func (p *fakeProc) exit(rc int) {
	p.once.Do(func() {
		p.rc = rc
		close(p.ch)
	})
}

func (p *fakeProc) signal(s os.Signal) error {
	p.r.event("signal %s %s", p.name, sigName(s))
	if p.onSignal != nil {
		p.onSignal(p, s)
	}
	return nil
}

func (p *fakeProc) done() <-chan struct{} { return p.ch }
func (p *fakeProc) status() int           { return p.rc }

func sigName(s os.Signal) string {
	switch s {
	case syscall.SIGTERM:
		return "TERM"
	case syscall.SIGKILL:
		return "KILL"
	case syscall.SIGINT:
		return "INT"
	}
	return s.String()
}

// rig is a VM driver whose every effect is a fake: a state, config and vm_dir in temp directories, a golden image
// directory, a real git repo to seed from, and an event log of what the driver did in order.
type rig struct {
	t       *testing.T
	d       *Driver
	c       *config.Config
	vmDir   string
	root    string
	slug    repo.Slug
	clk     *autoClock
	helper  string
	starts  []procSpec
	sigs    chan<- os.Signal
	labels  map[string]string
	toolArg []string

	mu              sync.Mutex
	events          []string
	guestSeeded     bool
	vmFree          sys.Size
	vmFreeErr       error // the free-space probe of vm_dir fails with it
	pressure        memPressure
	pressureErr     error // the memory pressure reading fails with it
	pfRC            map[string]int
	toolRC          int
	toolHangs       bool
	tunnelProc      *fakeProc // the last tunnel the fake started
	onTool          func(*fakeProc)
	onClone         func()
	proxyConfs      []string          // the proxy's sessions.conf as each fake reconfigure found it (D-188)
	onPF            func(verb string) // runs while the fake `sudo vm-pf VERB` runs
	remotes         []string          // every guest command line, in order
	stdins          map[string]string // what each labelled guest command read on stdin, the last one per label
	users           map[string]string // the guest account of each labelled guest command, the last one per label
	sockets         map[string]string // the control socket each labelled guest command rode ("" none), the last one per label
	muxExits        []string          // "USER SOCKET" of each shared connection the session asked to exit
	buildKiB        string            // what the guest's size script prints; "FAIL" makes it exit 1
	homeTar         string            // what the guest's home.tar command writes; a tar with no entry when empty
	bridgeAfter     int               // polls of vmnet's bridge that find it absent; above 0 its arrival is an event
	bridgePolls     int
	keyLine         chan string       // the first line the fake key forwarder read on its stdin
	keyEOF          chan struct{}     // closed when the fake key forwarder's stdin reached end of input
	keyFails        bool              // the fake key forwarder exits 1 before it listens
	idReply         string            // what the guest's session identity reads as: "" the boot's own, "absent" none (cat exits 1), "nokey" the boot's own without the new host key
	hostKey         string            // the host key the guest at the address presents ("ssh-ed25519 B64"); "" checks none
	impostor        bool              // after the identity check another guest, with the golden's key, answers at the address
	rotated         string            // the host key the guest made at its last identity check
	knowns          map[string]string // the UserKnownHostsFile each labelled guest connection named, the last one per label
	muxKnowns       []string          // the UserKnownHostsFile of each request to a shared connection to exit
	mcpIn           chan string       // everything the fake MCP gateway read on its stdin, sent at its end of input
	mcpFails        bool              // the fake MCP gateway exits 1 before it listens
	tunnelPortsDown bool              // the guest's tunnel ports accept no connection
	tunnelDies      bool              // the fake tunnel's ssh exits 255 as it starts
	manager         string            // what launchctl managername prints; "" is a desktop session.s Aqua
	vmProc          *fakeProc         // the last emu-vm the fake started
	replies         map[string]string // what each labelled guest command prints, for a label a test gives a reply
	fails           map[string]int    // the exit status of a labelled guest command a test makes fail
	pfStates        []string          // what the guest's filter probe prints, one per probe, the last repeating; none: loaded
	pfProbes        int               // the filter probes the guest has answered
	verifyStatus    string            // what the guest's verify script writes on its status channel; "" driver.VerifyStarted, "none" nothing
	verifyOut       string            // what the guest's verify script writes as its output
	verifyRC        int               // the guest's verify script's exit status
	verifyHangs     bool              // the guest's verify script runs until the agent's processes are ended
	verifyKill      chan struct{}     // closed when the agent's processes are ended
	killOnce        sync.Once
	guestAdmin      string        // the only admin account the guest has; "" takes any user
	guestOff        time.Duration // the guest's clock minus the host's
	clockSets       []string      // "USER LABEL" of each guest command that set the guest's clock
	onClockSet      func()        // runs after such a command has set it, before the guest prints its time
	relays          []bool        // each terminal relay started: whether it filters nothing
	warnings        []string      // what the terminal relay was given to draw
}

// fakeTerminal is a terminal relay that relays nothing.
type fakeTerminal struct{ r *rig }

func (f fakeTerminal) Stdio() (stdin, stdout, stderr *os.File) { return os.Stdin, os.Stdout, os.Stderr }
func (f fakeTerminal) Started()                                {}
func (f fakeTerminal) Close()                                  { f.r.event("terminal restored") }
func (f fakeTerminal) Warn(text string) {
	f.r.mu.Lock()
	defer f.r.mu.Unlock()
	f.r.warnings = append(f.r.warnings, text)
}

func (r *rig) event(format string, a ...any) {
	r.mu.Lock()
	r.events = append(r.events, fmt.Sprintf(format, a...))
	r.mu.Unlock()
}

func (r *rig) log() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

const testGolden = "golden-20261126-000000-0123456789ab.bundle"

// testLinuxGolden is the Linux golden in the rig's vm_dir: the proxy VM's, which a macOS session needs too (D-511).
const testLinuxGolden = linuxGoldenPrefix + "abcdef012345.bundle"

func newRig(t *testing.T) *rig {
	t.Helper()
	base := t.TempDir()
	dir := func(name string) string {
		p := filepath.Join(base, name)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	c := &config.Config{Root: dir("assets"), ExeDir: dir("bin"), ConfigDir: dir("config"), TmpDir: dir("tmp"), StateDir: dir("state"), HostStateDir: dir("hoststate")}
	r := &rig{t: t, c: c, vmDir: dir("vm"), clk: newAutoClock(), helper: filepath.Join(dir("libexec"), "vm-pf"),
		vmFree: 500 * sys.GiB, pfRC: map[string]int{}, keyLine: make(chan string, 1), keyEOF: make(chan struct{}), mcpIn: make(chan string, 1),
		verifyKill: make(chan struct{})}
	dir("vm/" + testGolden)
	writeFile(t, filepath.Join(r.vmDir, testGolden+sessionIDMarker), "session-id-read\n")
	writeFile(t, goldenKnownHosts(dir("vm/"+testLinuxGolden)), "PIN")
	writeFile(t, filepath.Join(r.vmDir, testLinuxGolden, vsockFile), "")
	// vm_mem: its default reads the host's memory, which only a macOS host can.
	writeFile(t, filepath.Join(c.ConfigDir, "policy.toml"), fmt.Sprintf("vm_dir = %q\nmem = \"16g\"\ncpus = 4\nvm_mem = \"32g\"\n", r.vmDir))
	writeFile(t, r.helper, "#!/bin/sh\n")
	writeFile(t, filepath.Join(c.Root, shippedDir, helperName), "#!/bin/sh\n") // the shipped copy the installed one matches
	r.root = gitRepo(t, filepath.Join(base, "app"))
	slug, err := repo.SlugOf(repo.Path{Root: r.root})
	if err != nil {
		t.Fatal(err)
	}
	r.slug = slug
	r.d = &Driver{plat: &macOS, c: c, pfHelper: r.helper, pfPoll: time.Hour, clockPoll: time.Hour, pid: 4242,
		ensureProxy: func(context.Context, *config.Config) error { return nil },
		reconfigure: func(context.Context, map[string]string) error {
			conf, _ := os.ReadFile(filepath.Join(proxy.ProxyDir(c), "sessions", "sessions.conf"))
			r.mu.Lock()
			r.proxyConfs = append(r.proxyConfs, string(conf))
			r.mu.Unlock()
			r.event("proxy reconfigure")
			return nil
		},
		vmTool: func(context.Context, string) []string { return nil },
		fx: effects{r: r, start: r, clk: r.clk, tty: func() bool { return false },
			relay: func(_ io.Writer, unfiltered bool) (toolTerminal, error) {
				r.relays = append(r.relays, unfiltered)
				return fakeTerminal{r}, nil
			},
			leases: func() ([]byte, error) {
				return []byte("{\n\tip_address=192.168.64.7\n\thw_address=1,2:65:6d:75:0:1\n\tlease=0x6a000000\n}\n" +
					"{\n\tip_address=192.168.64.8\n\thw_address=1,02:65:6d:75:00:02\n\tlease=0x6a000000\n}\n"), nil
			},
			neighbour: func(_ context.Context, ip string) (string, error) {
				return map[string]string{"192.168.64.7": macSlots.mac(0), "192.168.64.8": macSlots.mac(1)}[ip], nil
			},
			bridge: func() bool {
				r.mu.Lock()
				r.bridgePolls++
				up, arrived := r.bridgePolls > r.bridgeAfter, r.bridgeAfter > 0 && r.bridgePolls == r.bridgeAfter+1
				r.mu.Unlock()
				if arrived {
					r.event("bridge up")
				}
				return up
			},
			free: func(p string) (sys.Size, error) {
				r.mu.Lock()
				defer r.mu.Unlock()
				if p == r.vmDir {
					return r.vmFree, r.vmFreeErr
				}
				return 500 * sys.GiB, nil
			},
			removeAll: func(p string) error {
				r.event("remove %s", filepath.Base(p))
				return os.RemoveAll(p)
			},
			pressure: func() (memPressure, error) {
				r.mu.Lock()
				defer r.mu.Unlock()
				return r.pressure, r.pressureErr
			},
			hostMem: func() (uint64, error) { return 64 * uint64(sys.GiB), nil },
			signals: func(ch chan<- os.Signal) func() { r.sigs = ch; return func() {} },
		}}
	writeFile(t, r.d.keys().adminUser(), "admin\n") // emu vm golden create writes it; every session needs the admin's login
	r.proxyVMReady()
	r.labels = map[string]string{
		"true":                    "ssh ready",
		macLayout.filterProbe():   "ssh ready", // the probe that proves ssh and reads the filter's state
		readSessionID:             "session id",
		setClockAlone:             "set clock",
		macLayout.seededCommand(): "seeded?",
		receiveCommand(macLayout.in + "/seed.bundle"):                "receive seed",
		receiveCommand(macLayout.in + "/sync.bundle"):                "receive sync",
		extractCommand(macLayout.work):                               "extract repo.tar",
		extractCommand(macLayout.home):                               "extract home.tar",
		macLayout.refreshExtract(macLayout.repo):                     "extract include",
		macLayout.envAndCleanCommand():                               "receive env",
		macLayout.refreshReceive(macLayout.in + "/ctx.tar"):          "receive context",
		macLayout.ghContextCommand():                                 "install github context",
		endAgentProcesses:                                            "kill agent",
		flushGuest:                                                   "flush guest",
		macLayout.catCommand():                                       "cat bundle",
		macLayout.repoTarCommand():                                   "tar repo",
		builtinHomeTar:                                               "tar home",
		macLayout.mcpFileCommand(macLayout.geminiMCP):                "install gemini mcp",
		macLayout.mcpFileCommand(macLayout.ompMCP):                   "install omp mcp",
		macLayout.watchedCommand(homewatch.Home):                     "list home",
		macLayout.watchedCommand(homewatch.Clone):                    "list clone",
		macLayout.verifySelfCheck(nil):                               "self-check verify",
		macLayout.verifySelfCheck(verifyTestHosts):                   "self-check verify hosts",
		macLayout.verifyWorkCommand():                                "make work",
		extractCommand(macLayout.verifySeed):                         "extract verify seed",
		receiveCommand(macLayout.in + "/" + driver.VerifyIncludeTar): "receive verify include",
	}
	// Every class's self-check reads as its profile's, so the event lists name the profile alone.
	for _, n := range []proxy.NetProfile{proxy.NetDev, proxy.NetLLM} {
		for _, s := range tool.ToolTable() {
			for _, held := range []bool{false, true} {
				r.labels[macLayout.selfCheckCommand(n, n == proxy.NetDev, proxy.ClassOf(s.Tool, held), nil)] = "self-check " + string(n)
			}
		}
	}
	return r
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// gitRepo makes an Apple-platform repo with one commit.
func gitRepo(t *testing.T, dir string) string {
	t.Helper()
	writeFile(t, filepath.Join(dir, "Package.swift"), "// swift-tools-version:5.9\n")
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=t", "-c", "user.email=t@x", "add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@x", "commit", "-q", "-m", "one"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// label names a guest command line for the event log.
func (r *rig) label(remote string) string {
	if l, ok := r.labels[remote]; ok {
		return l
	}
	switch {
	case strings.Contains(remote, "emu-verify-started"): // before sync: the verify script fetches its bundle
		return "verify"
	case strings.Contains(remote, "# tunnel-check"):
		return "tunnel check"
	case strings.Contains(remote, "du -sk"): // before clean: the size script removes its temp dir with rm -rf
		return "size"
	case strings.Contains(remote, "git clone -q"): // the seed script fetches too
		return "seed"
	case strings.Contains(remote, "emu context: begin"):
		return "context"
	case strings.Contains(remote, "fetch -q --no-tags"):
		return "sync"
	case strings.Contains(remote, "EMU_REPO="):
		return "status"
	case strings.Contains(remote, "git pack-objects"):
		return "export"
	case strings.Contains(remote, "ls-files -o -i") && strings.Contains(remote, "rm -rf"):
		return "clean"
	}
	return "ssh ? " + remote
}

// run is the fake runner: emu-vm clone makes a bundle directory, sudo vm-pf answers from pfRC, and each guest
// command answers as a guest with nothing wrong would.
func (r *rig) run(ctx context.Context, name string, args []string, c cmdIO) error {
	if name == sshPath {
		if cmd, to, ok := splitClock(args[len(args)-1]); ok {
			return r.runWithClock(ctx, append(slices.Clone(args[:len(args)-1]), cmd), to, c)
		}
	}
	var in []byte
	if c.stdin != nil {
		in, _ = io.ReadAll(c.stdin)
	}
	out := func(s string) error {
		if c.stdout != nil {
			_, err := io.WriteString(c.stdout, s)
			return err
		}
		return nil
	}
	switch {
	case name == "/bin/launchctl":
		return out(cmp.Or(r.manager, "Aqua") + "\n")
	case name == r.d.exe() && args[0] == "clone":
		r.event("%s", strings.TrimSpace("emu-vm clone "+strings.Join(args[3:], " ")))
		if r.onClone != nil {
			r.onClone()
		}
		// emu-vm clones with the umask's modes; the driver must tighten them.
		if err := os.MkdirAll(args[2], 0o755); err != nil {
			r.t.Error(err)
		}
		_ = os.Chmod(args[2], 0o755)
		if len(args) == 5 { // a macOS clone's --mac MAC
			mac := filepath.Join(args[2], "MACAddress.txt")
			if err := os.WriteFile(mac, []byte(args[4]+"\n"), 0o644); err != nil {
				r.t.Error(err)
			}
			_ = os.Chmod(mac, 0o644)
		}
		if c.stderr != nil { // 1 ns each, so the stages fit however fast the fake runs
			_, _ = io.WriteString(c.stderr, "emu-vm: clone stages copy_ns=1 identity_ns=1 restrict_ns=1\n")
		}
		return nil
	case name == "/usr/bin/sudo" && slices.Equal(args, []string{"-n", "-l"}): // pfSetUp: the sudoers rule as installed
		_, _ = io.WriteString(c.stdout, "User u may run the following commands on h:\n    (root) NOPASSWD: "+strings.Join(grantedCommands(), ", ")+"\n")
		return nil
	case name == "/usr/bin/sudo":
		r.event("vm-pf %s", args[2])
		r.mu.Lock()
		rc, onPF := r.pfRC[args[2]], r.onPF
		r.mu.Unlock()
		if onPF != nil {
			onPF(args[2])
		}
		if rc != 0 {
			return exitCode(rc)
		}
		return nil
	case name == "/usr/bin/env" && slices.Contains(args, "/usr/bin/tar"):
		dst := args[slices.Index(args, "-cf")+1]
		r.event("tar %s", strings.TrimSuffix(filepath.Base(dst), ".tar.tmp"))
		writeFile(r.t, dst, "TAR "+strings.Join(args[slices.Index(args, "--")+1:], " "))
		return nil
	case name != sshPath:
		r.event("run %s %q", name, args)
		return nil
	}
	known := knownFile(args)
	if slices.Contains(args, "-O") { // asks a shared connection to exit: no command, no event
		r.mu.Lock()
		r.muxExits = append(r.muxExits, args[slices.Index(args, "-l")+1]+" "+muxSocket(args))
		r.muxKnowns = append(r.muxKnowns, known)
		r.mu.Unlock()
		return nil
	}
	if !slices.Contains(args, "ProxyUseFdpass=yes") && args[len(args)-2] != "192.168.64.7" && args[len(args)-2] != "192.168.64.8" {
		r.t.Errorf("ssh to %q", args[len(args)-2])
	}
	l := r.label(args[len(args)-1])
	r.noteKnown(l, known)
	if !r.hostKeyPinned(known) {
		r.event("ssh %s: host key rejected", l)
		return exitCode(255)
	}
	if u := args[len(args)-4]; r.guestAdmin != "" && u != agentUser && u != r.guestAdmin {
		r.event("ssh %s: user rejected", l)
		if c.stderr != nil {
			_, _ = fmt.Fprintf(c.stderr, "%s@%s: Permission denied (publickey).\n", u, args[len(args)-2])
		}
		return exitCode(255)
	}
	r.event("ssh %s", l)
	r.mu.Lock()
	r.remotes = append(r.remotes, args[len(args)-1])
	if r.stdins == nil {
		r.stdins = map[string]string{}
	}
	r.stdins[l] = string(in)
	if r.users == nil {
		r.users = map[string]string{}
	}
	r.users[l] = args[len(args)-4]
	if r.sockets == nil {
		r.sockets = map[string]string{}
	}
	r.sockets[l] = muxSocket(args)
	reply, canned := r.replies[l]
	failRC := r.fails[l]
	var state string
	probe := args[len(args)-1] == r.d.plat.lay.filterProbe()
	if probe {
		state = filterLoaded
		if n := len(r.pfStates); n > 0 {
			state = r.pfStates[min(r.pfProbes, n-1)]
		}
		r.pfProbes++
	}
	r.mu.Unlock()
	if probe {
		return out(state + "\n")
	}
	if failRC != 0 {
		return exitCode(failRC)
	}
	if canned {
		return out(reply)
	}
	switch l {
	case "seeded?":
		r.mu.Lock()
		defer r.mu.Unlock()
		if !r.guestSeeded {
			return exitCode(1)
		}
	case "seed", "extract repo.tar":
		r.mu.Lock()
		r.guestSeeded = true
		r.mu.Unlock()
	case "size":
		if r.buildKiB == "FAIL" {
			return exitCode(1)
		}
		return out(r.buildKiB)
	case "status":
		return out("-\n")
	case "cat bundle":
		return out("BUNDLE")
	case "tar repo":
		return out("REPOTAR")
	case "tar home":
		if r.homeTar != "" {
			return out(r.homeTar)
		}
		return out(strings.Repeat("\x00", 1024)) // tar's end mark
	case "session id":
		r.mu.Lock()
		reply := r.idReply
		r.mu.Unlock()
		switch reply {
		case "", "nokey":
			b, err := os.ReadFile(filepath.Join(r.idShare(), sessionIDName))
			if err != nil {
				return exitCode(1)
			}
			if reply == "nokey" {
				return out(string(b))
			}
			// As provision.sh does: a fresh host key, presented from the next connection on, its public key after the
			// token. Its base64 is the token's start, so each boot's differs.
			key := "ssh-ed25519 " + strings.TrimSpace(string(b))[:24]
			r.mu.Lock()
			r.rotated = key
			if r.hostKey != "" && !r.impostor {
				r.hostKey = key
			}
			r.mu.Unlock()
			return out(string(b) + key + " emu-session\n")
		case "absent":
			return exitCode(1)
		}
		return out(reply + "\n")
	case "kill agent":
		r.killOnce.Do(func() { close(r.verifyKill) })
		return exitCode(255)
	case "verify":
		r.mu.Lock()
		status, output, rc, hangs := r.verifyStatus, r.verifyOut, r.verifyRC, r.verifyHangs
		r.mu.Unlock()
		switch status {
		case "":
			status = driver.VerifyStarted
		case "none":
			status = ""
		}
		_, _ = io.WriteString(c.stdout, status)
		_, _ = io.WriteString(c.stderr, output)
		if hangs {
			<-r.verifyKill
			return exitCode(255) // ssh's status when the remote command is killed
		}
		if rc != 0 {
			return exitCode(rc)
		}
	case "tunnel check":
		r.mu.Lock()
		down := r.tunnelPortsDown
		r.mu.Unlock()
		if down {
			if c.stderr != nil {
				_, _ = io.WriteString(c.stderr, "the guest's 127.0.0.1:3131 accepts no connection\n")
			}
			return exitCode(1)
		}
	}
	return nil
}

// setClockAlone stands for a guest command that only sets the clock.
const setClockAlone = "set clock"

var clockSet = regexp.MustCompile(`^/usr/bin/sudo -n (?:/bin/date -u -f %s|/usr/bin/date -u -s) @?([0-9.]+) </dev/null >/dev/null && (?:(.*) && )?/bin/date \+%s$`)

// splitClock takes apart a guest command that sets the guest's clock to a time, runs cmd and prints the guest's time.
func splitClock(remote string) (cmd string, to time.Time, ok bool) {
	m := clockSet.FindStringSubmatch(remote)
	if m == nil {
		return remote, time.Time{}, false
	}
	sec, err := strconv.ParseFloat(m[1], 64)
	return cmp.Or(m[2], setClockAlone), time.UnixMilli(int64(sec * 1000)), err == nil
}

// runWithClock is a guest whose clock the command args sets to to before its own work, and which then prints its time.
func (r *rig) runWithClock(ctx context.Context, args []string, to time.Time, c cmdIO) error {
	now, _ := r.clk.clocks()
	off := to.Sub(now)
	if err := r.run(ctx, sshPath, args, c); err != nil {
		return err
	}
	r.mu.Lock()
	r.guestOff = off
	r.clockSets = append(r.clockSets, args[len(args)-4]+" "+r.label(args[len(args)-1]))
	hook := r.onClockSet
	r.mu.Unlock()
	if hook != nil {
		hook()
	}
	_, err := fmt.Fprintln(c.stdout, r.guestTime().Unix())
	return err
}

// guestTime is what the guest's clock says.
func (r *rig) guestTime() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	now, _ := r.clk.clocks()
	return now.Add(r.guestOff)
}

// guestOffset is how far the guest's clock is ahead of the host's.
func (r *rig) guestOffset() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.guestOff
}

// start is the fake starter: emu-vm prints its start line and exits 5 at the second SIGTERM; the key forwarder
// listens at once, reads its stdin as the real one does and exits at its end; the tunnel runs until signalled; the
// tool exits with toolRC unless toolHangs, and ends at SIGTERM.
func (r *rig) start(s procSpec) (proc, error) {
	r.mu.Lock()
	r.starts = append(r.starts, s)
	r.mu.Unlock()
	p := &fakeProc{r: r, ch: make(chan struct{})}
	switch {
	case s.name == r.d.exe():
		p.name = "emu-vm"
		r.vmProc = p
		r.event("start emu-vm run")
		p.onSignal = func(p *fakeProc, sig os.Signal) {
			if sig == syscall.SIGKILL {
				p.exit(137)
				return
			}
			if p.terms++; p.terms == 2 {
				p.exit(vmForced)
			}
		}
		_, _ = io.WriteString(s.io.stdout, `{"bundle":"`+s.args[1]+`","mac":"02:65:6d:75:00:01","pid":1,"platform":"macos","proto":"`+startLineProtocol+`","stages":{"call_ns":1,"callback_ns":1,"config_ns":1}}`+"\n")
	case isSidecar(s, roleKeyProxy):
		p.name = "keyproxy"
		r.event("start keyproxy")
		if r.keyFails {
			_, _ = io.WriteString(s.io.stderr, "emu-keyproxy: listen unix: bind: address already in use\n")
			p.exit(1)
			return p, nil
		}
		// The caller closes its copy of the pipe's read end once start returns, as it would after a fork.
		fd, err := syscall.Dup(int(s.io.stdin.(*os.File).Fd()))
		if err != nil {
			return nil, err
		}
		f := os.NewFile(uintptr(fd), "keyproxy stdin")
		in := bufio.NewReader(f)
		go func() {
			line, _ := in.ReadString('\n')
			r.keyLine <- line
			_, _ = io.Copy(io.Discard, in)
			_ = f.Close()
			close(r.keyEOF)
			p.exit(0)
		}()
		p.onSignal = func(p *fakeProc, sig os.Signal) {
			if sig == syscall.SIGKILL {
				p.exit(137)
			}
		}
		_, _ = io.WriteString(s.io.stdout, `{"listening":"`+sidecarSocket(s)+`"}`+"\n")
	case isSidecar(s, roleMCPGW):
		return r.startGateway(s, p)
	case s.name == sshPath && !r.startPinned(s.args): // ssh exits 255 when host-key verification fails
		p.name = "ssh"
		p.exit(255)
	case slices.Contains(s.args, "-N"):
		p.name = "tunnel"
		r.tunnelProc = p
		r.event("start ssh tunnel")
		if r.tunnelDies {
			p.exit(255)
		}
		p.onSignal = func(p *fakeProc, _ os.Signal) { p.exit(143) }
	default:
		p.name = "tool"
		r.toolArg = s.args
		r.event("start ssh tool")
		p.onSignal = func(p *fakeProc, sig os.Signal) {
			if sig == syscall.SIGTERM || sig == syscall.SIGKILL {
				p.exit(143)
			}
		}
		if r.onTool != nil {
			r.onTool(p)
		}
		if !r.toolHangs {
			p.exit(r.toolRC)
		}
	}
	return p, nil
}

// opts is an emu run of the rig's repo with the tool claude.
func (r *rig) opts() *driver.RunOptions {
	return &driver.RunOptions{Tool: tool.ToolClaude, Net: proxy.NetDev, CPUs: "3", Timeout: sys.Timeout(8 * time.Hour),
		MinFree: 10 * sys.GiB, Given: map[string]bool{}}
}

// seed is the workflow's Seed before a session.
func (r *rig) seed() {
	r.t.Helper()
	if _, err := r.d.Seed(context.Background(), r.idle(), driver.SeedSpec{Root: repo.Path{Root: r.root}, Slug: r.slug}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) clonePath(pid int) string { return macOS.clones(r.vmDir).path(r.slug, pid) }

// leftoverClone makes the clone of a session killed after its workspace went in: stopped, unexported, and recorded
// as started in the store.
func (r *rig) leftoverClone(pid int) string {
	r.t.Helper()
	c := r.clonePath(pid)
	writeFile(r.t, filepath.Join(c, "MACAddress.txt"), macSlots.mac(1)+"\n")
	if err := r.d.ws(r.slug).setStarted(filepath.Base(c)); err != nil {
		r.t.Fatal(err)
	}
	return c
}

// unstartedClone makes the clone of a session killed before its workspace was in: stopped, unexported, and not
// recorded as started.
func (r *rig) unstartedClone(pid int) string {
	r.t.Helper()
	c := r.clonePath(pid)
	writeFile(r.t, filepath.Join(c, "MACAddress.txt"), macSlots.mac(1)+"\n")
	return c
}

// idShare is the host directory the last emu-vm run got as its emu-id share, "" when none did.
func (r *rig) idShare() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.starts) - 1; i >= 0; i-- {
		s := r.starts[i]
		if s.name != r.d.exe() {
			continue
		}
		if j := slices.Index(s.args, "--share"); j >= 0 && j+1 < len(s.args) {
			return strings.TrimSuffix(strings.TrimPrefix(s.args[j+1], sessionIDTag+"="), ":ro")
		}
		return ""
	}
	return ""
}

// knownFile is the UserKnownHostsFile an ssh argument list names.
func knownFile(args []string) string {
	for _, a := range args {
		if p, ok := strings.CutPrefix(a, "UserKnownHostsFile="); ok {
			return strings.Trim(p, `"`)
		}
	}
	return ""
}

func (r *rig) noteKnown(label, known string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.knowns == nil {
		r.knowns = map[string]string{}
	}
	r.knowns[label] = known
}

// hostKeyPinned is ssh's host-key verification as the fake guest's connections see it: known must pin, under
// hostKeyAlias, the key the guest at the address presents. Without hostKey set every connection passes.
func (r *rig) hostKeyPinned(known string) bool {
	r.mu.Lock()
	key := r.hostKey
	r.mu.Unlock()
	if key == "" {
		return true
	}
	b, err := os.ReadFile(known)
	return err == nil && slices.Contains(strings.Split(string(b), "\n"), hostKeyAlias+" "+key)
}

// proxyVMReady makes the instance's proxy VM ready as its supervisor would publish it, held by a supervisor of this
// test (its run lock), so the sessions' sidecars start at once on the fake proxy VM.
func (r *rig) proxyVMReady() {
	pv := r.d.proxyVM()
	if err := os.MkdirAll(pv.dir(), 0o700); err != nil {
		r.t.Fatal(err)
	}
	f, err := os.OpenFile(pv.runLock(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = f.Close() })
	if err := pv.writeState(proxyState{Boot: 1, Ready: true}); err != nil {
		r.t.Fatal(err)
	}
	writeFile(r.t, pv.sshSock(), "") // the socket emu-vm would listen on
}

// useTmp moves the rig's EMU_TMP, with the proxy VM's ssh socket, to dir.
func (r *rig) useTmp(dir string) {
	r.c.TmpDir = dir
	writeFile(r.t, r.d.proxyVM().sshSock(), "")
}

// isSidecar reports whether s is the proxy VM admin's ssh that runs a sidecar of role (sidecarCommand).
func isSidecar(s procSpec, role string) bool {
	return s.name == sshPath && len(s.args) > 0 && strings.Contains(s.args[len(s.args)-1], "emu.proxyvm.sidecar") &&
		strings.Contains(s.args[len(s.args)-1], proxyGuestTag(role))
}

// sidecarSocket is the host socket a sidecar's ssh forwards to the sidecar's (its -L), which the session's tunnel
// forwards the guest's port to.
func sidecarSocket(s procSpec) string {
	spec := s.args[slices.Index(s.args, "-L")+1]
	return spec[:strings.Index(spec, ":")]
}

// startPinned records the known_hosts file of a started ssh, the tunnel or the tool, and reports whether its
// host-key verification passes; a rejected one is an event.
func (r *rig) startPinned(args []string) bool {
	l := "tool"
	if slices.Contains(args, "-N") {
		l = "tunnel"
	}
	known := knownFile(args)
	r.noteKnown(l, known)
	if r.hostKeyPinned(known) {
		return true
	}
	r.event("start ssh %s: host key rejected", l)
	return false
}

// goldenHostKey is the host key every clone of the rig's golden presents until its identity check replaces it.
const goldenHostKey = "ssh-ed25519 R09MREVOR09MREVO"

// pinGolden pins goldenHostKey in the driver's known_hosts, as emu vm golden create does, and has the fake guest
// verify every connection's host key from then on.
func (r *rig) pinGolden() {
	writeFile(r.t, r.d.keys().known(), hostKeyAlias+" "+goldenHostKey+"\n")
	r.hostKey = goldenHostKey
}

// builtinHomeTar is the home.tar command of a session whose policy lists no home_exclude.
var builtinHomeTar = macLayout.homeTarCommand(nil)
