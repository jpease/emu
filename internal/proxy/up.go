package proxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// portBaseEnv moves the proxy's published host ports (HostPorts): each listener to the base plus its container port's
// distance from SquidPortLLM.
const portBaseEnv = "EMU_PORT_BASE"

// The port bases portBaseEnv accepts: no privileged port, and room above the base for the highest published port
// (portSpan).
const minPortBase = 1024

var maxPortBase = 65535 - portSpan

// parsePortBase accepts a decimal port base in [minPortBase, maxPortBase] without leading zeros.
func parsePortBase(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < minPortBase || n > maxPortBase || strconv.Itoa(n) != s {
		return 0, fmt.Errorf("bad number %q: %d to %d", s, minPortBase, maxPortBase)
	}
	return n, nil
}

// hostPortsFor are the ports the proxy publishes for portBaseEnv's value v: those at its base, else the default's.
func hostPortsFor(v string) (HostPorts, error) {
	if v == "" {
		return PortsAt(DefaultPortBase), nil
	}
	base, err := parsePortBase(v)
	if err != nil {
		return HostPorts{}, sys.Errorf("%s: %v", portBaseEnv, err)
	}
	return PortsAt(base), nil
}

// HostPortsFromEnv are the ports the proxy publishes for the EMU_PORT_BASE that getenv reads.
func HostPortsFromEnv(getenv func(string) string) (HostPorts, error) {
	return hostPortsFor(getenv(portBaseEnv))
}

// portEnv are the compose.yaml variables for the published ports h.
func portEnv(h HostPorts) map[string]int {
	env := map[string]int{
		ProxyPortKeysEnv:    h.Of(ListenerKeys),
		ProxyPortMCPEnv:     h.Of(ListenerMCP),
		ProxyPortGoProxyEnv: h.GoProxy(),
	}
	for s := range MacVMSlots {
		first, last := vmPortEnvs(s)
		env[first], env[last] = h.Of(Listener{Port: vmSlotFirst(s)}), h.Of(Listener{Port: vmSlotLast(s)})
	}
	env[proxyPortVMVerifyFirstEnv], env[proxyPortVMVerifyLastEnv] = h.Of(VMVerifyListener(0)), h.Of(VMVerifyListener(MacVMSlots-1))
	env[proxyPortVMLinuxFirstEnv], env[proxyPortVMLinuxLastEnv] = h.Of(Listener{Port: vmLinuxFirst}), h.Of(Listener{Port: vmLinuxLast()})
	return env
}

// setComposeEnv sets the variables compose.yaml reads before `docker compose up` runs: the instance's
// (setInstanceEnv), the published ports and the Go module proxy's (setGoProxyEnv).
func setComposeEnv(c *config.Config) error {
	if err := setInstanceEnv(); err != nil {
		return err
	}
	h, err := HostPortsFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	for k, v := range portEnv(h) {
		if err := os.Setenv(k, strconv.Itoa(v)); err != nil {
			return err
		}
	}
	return setGoProxyEnv(c)
}

// LabelDigest is the label the proxy container carries: the digest of the files it was started from (FilesDigest). The
// compose file sets it from ProxyDigestEnv.
const LabelDigest = "emu.proxy.digest"

// ProxyDigestEnv holds the digest of the rendered proxy files for compose.yaml's label.
const ProxyDigestEnv = "EMU_PROXY_DIGEST"

// DeadlineLabel marks a container session's network and containers with their reap deadline; a session's network
// exists while the session is live.
const DeadlineLabel = "emu.deadline"

// FilesDigest names the rendered proxy files by content: each name and its bytes, in name order.
func FilesDigest(files map[string]string) string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		h.Write([]byte(n))
		h.Write([]byte{0})
		h.Write([]byte(files[n]))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// upPlan is what Up does about a proxy container running on the files with digest have when the rendered ones have
// digest want, and live container sessions' networks exist.
type upPlan int

const (
	upKeep     upPlan = iota // the running proxy serves the current files, or none is running
	upRecreate               // the running proxy serves older files and no session depends on it
)

// planUp decides on a proxy container that is running (running false: none to compare). Squid reads its lists when it
// starts, so a proxy started from older files keeps the older egress: it is recreated when no session network exists
// and the new session is refused while any does (restarting would drop their network).
func planUp(running bool, have, want string, live int) (upPlan, error) {
	if !running || have == want {
		return upKeep, nil
	}
	if live > 0 {
		return upKeep, sys.Refuse(fmt.Sprintf("the proxy has an older allowlist, so no session can start (live sessions: %d)\n"+
			"  restarting it cuts the open connections of running sessions", live), "emu reload")
	}
	return upRecreate, nil
}

// RunningDigest is the digest label of the proxy container when it is running. ctx is the trace parent of its docker
// inspect.
func RunningDigest(ctx context.Context) (digest string, running bool) {
	out, err := sys.OutputCmd(ctx, docker.Docker("inspect", "--format", `{{.State.Running}} {{index .Config.Labels "`+LabelDigest+`"}}`, ProxyContainer()))
	if err != nil {
		return "", false
	}
	state, label, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	return label, state == "true"
}

// Recreate renders the proxy's files (render) and replaces the proxy and Go module proxy containers so that the proxy
// starts from them and carries their digest, and the Go module proxy runs the current image, holding the proxy lock
// (LockUp) throughout. The new containers are on no session network, so live sessions lose the proxy until the caller
// joins them again (driver/docker ReconnectProxy, which proxy cannot call).
func Recreate(c *config.Config, render func() error) error {
	lock, err := LockUp(c)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := render(); err != nil {
		return err
	}
	if err := setComposeEnv(c); err != nil {
		return err
	}
	cmd := composeCmd(lock, "compose", "-f", ComposeFile(c), "up", "-d", "--wait", "--force-recreate", "proxy", goProxyService)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	RotateAccessLog(context.Background())
	return nil
}

// upLock is the lock every emu process of the instance holds while it renders the proxy's files and brings the proxy
// project up, recreates or stops it ($EMU_TMP/locks/proxy-up, D-230). Two `docker compose` runs on the same project at
// once fight over its containers ("the container name is already in use"), and a render rewrites the files a starting
// proxy reads.
const upLock = "proxy-up"

// LockUp takes upLock, waiting for it. A wait is said on stderr: it lasts as long as another process's compose run and
// health wait.
func LockUp(c *config.Config) (config.Lock, error) {
	lock, err := c.TryTakeLock(upLock)
	if !errors.Is(err, config.ErrLockBusy) {
		return lock, err
	}
	sys.Info("another emu is starting or replacing the proxy; waiting for it")
	return c.TakeLock(upLock)
}

// composeCmd is the docker command args, a `docker compose` run on the proxy project. It holds lock (upLock) too: a run
// that outlives a killed emu keeps every other emu off the project until it ends.
func composeCmd(lock config.Lock, args ...string) *exec.Cmd {
	cmd := docker.Docker(args...)
	cmd.ExtraFiles = []*os.File{lock.File()}
	return cmd
}

// upSteps are Up's docker calls, which the tests replace: the running proxy's digest (RunningDigest), whether to keep an
// outdated Go module proxy (keepGoProxy), the quick and the full compose run of composeUp, which hold the proxy lock too
// (composeCmd), and the log rotation.
type upSteps struct {
	digest func(context.Context) (digest string, running bool)
	keepGo func(context.Context, func(context.Context) (int, error)) (bool, error)
	quick  func(context.Context, config.Lock, []string) bool
	run    func(context.Context, config.Lock, []string) error
	rotate func(context.Context)
}

var dockerSteps = upSteps{
	digest: RunningDigest,
	keepGo: keepGoProxy,
	quick:  quickUp,
	run: func(ctx context.Context, lock config.Lock, up []string) error {
		return sys.RunCmd(ctx, composeCmd(lock, up...))
	},
	rotate: RotateAccessLog,
}

// Up renders the proxy's files (render), then starts the proxy service from them and the Go module proxy (a no-op
// when both are already healthy on the current files and image) and sets the published host-port variables, which the
// VM route's tunnels read. A proxy running older files is recreated, or the start is refused while sessions are live
// (planUp); a Go module proxy running an older image is recreated, or kept while sessions are live (keepGoProxy). live
// counts the sessions a recreate would cut off, container and VM; it is asked only when one of them is out of date,
// and its failure is the start's. A failed start is run again with compose's output shown, so the reason reaches the
// user. ctx is the trace parent of its docker runs.
//
// Up holds the proxy lock (LockUp) from the render through the health wait, so concurrent starts take turns (D-230):
// one that waited looks at the proxy afresh once it holds the lock, finds it up and current, and pays only the quick
// check, instead of recreating it again under the first.
//
// started reports that compose started or replaced a container, or found one not yet healthy: the case where the
// containers may be new and on no session network, which compose itself does when compose.yaml changed (the caller
// joins them to the live sessions again, as after Recreate). It is false when both were already up and unchanged,
// which costs no docker call beyond the health checks.
func Up(ctx context.Context, c *config.Config, render func() error, live func(context.Context) (int, error)) (started bool, err error) {
	return up(ctx, c, render, live, dockerSteps)
}

func up(ctx context.Context, c *config.Config, render func() error, live func(context.Context) (int, error), s upSteps) (started bool, err error) {
	lock, err := LockUp(c)
	if err != nil {
		return false, err
	}
	defer lock.Release()
	if err := render(); err != nil {
		return false, err
	}
	if err := setComposeEnv(c); err != nil {
		return false, err
	}
	live = countOnce(live)
	recreate, err := proxyOutdated(ctx, live, s.digest)
	if err != nil {
		return false, err
	}
	keep, err := s.keepGo(ctx, live)
	if err != nil {
		return false, err
	}
	return composeUp(ctx, lock, upRuns(ComposeFile(c), recreate, !keep), s.quick, s.run, func() { s.rotate(ctx) })
}

// proxyOutdated reports whether the running proxy (digest) serves older files than the rendered ones and no session
// is live (planUp's recreate); with sessions live it is the refusal.
func proxyOutdated(ctx context.Context, live func(context.Context) (int, error), digest func(context.Context) (string, bool)) (bool, error) {
	want := os.Getenv(ProxyDigestEnv)
	if want == "" {
		return false, nil
	}
	have, running := digest(ctx)
	liveSessions := 0
	if running && have != want {
		n, err := live(ctx)
		if err != nil {
			return false, err
		}
		liveSessions = n
	}
	plan, err := planUp(running, have, want, liveSessions)
	return plan == upRecreate, err
}

// upRuns are the `docker compose up` runs that start the stack of compose file f: the proxy, recreated when recreate,
// and the Go module proxy when withGo. --force-recreate applies to every service a run names, so a recreated proxy
// gets a run of its own.
func upRuns(f string, recreate, withGo bool) [][]string {
	up := []string{"compose", "-f", f, "up", "-d", "--wait"}
	var runs [][]string
	services := []string{"proxy"}
	if recreate {
		runs = append(runs, append(slices.Clone(up), "--force-recreate", "proxy"))
		services = nil
	}
	if withGo {
		services = append(services, goProxyService)
	}
	if len(services) > 0 {
		runs = append(runs, append(slices.Clone(up), services...))
	}
	return runs
}

// composeUp runs each of runs: quick first, which reports whether the services were already up and healthy, else run;
// the first that fails is run again with its output shown. A run that recreates nothing is tried without --wait
// (quickUp), which is what a proxy that is already up needs. rotate runs once, after the runs succeed, only when one
// of them did real work (the proxy was started, replaced or not yet healthy): a session start that finds the proxy up
// pays no docker call for it. worked reports the same condition to the caller, also when a run failed.
func composeUp(ctx context.Context, lock config.Lock, runs [][]string, quick func(context.Context, config.Lock, []string) bool, run func(context.Context, config.Lock, []string) error, rotate func()) (worked bool, err error) {
	for _, up := range runs {
		if quick(ctx, lock, up) {
			continue
		}
		worked = true
		if run(ctx, lock, up) == nil {
			continue
		}
		if err := docker.NeedCompose(ctx, runtime.GOOS); err != nil {
			return true, err // without the plugin docker prints only its usage text
		}
		cmd := composeCmd(lock, up...)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		_ = cmd.Run()
		return true, sys.Errorf("proxy failed to start")
	}
	if worked {
		rotate()
	}
	return worked, nil
}

// quickUp runs up without --wait and reports whether every service it names is healthy afterwards. `--wait` polls a
// service's health on a 0.5 s tick, which a service that was already up and unchanged pays in full (0.57 s of a 2.9 s
// start). Without it compose still replaces a container whose definition changed, but that one is then not yet
// healthy, so the check fails and the caller runs up as it was, with --wait. A run that force-recreates always waits.
func quickUp(ctx context.Context, lock config.Lock, up []string) bool {
	fast, services, ok := noWait(up)
	if !ok || sys.RunCmd(ctx, composeCmd(lock, fast...)) != nil {
		return false
	}
	names := make([]string, len(services))
	for i, s := range services {
		names[i] = containerOf(s)
	}
	out, err := sys.OutputCmd(ctx, docker.Docker(append([]string{"inspect", "--format", "{{.State.Health.Status}}"}, names...)...))
	if err != nil {
		return false
	}
	states := strings.Fields(string(out))
	return len(states) == len(names) && !slices.ContainsFunc(states, func(s string) bool { return s != "healthy" })
}

// noWait is up without --wait, and the services it names; ok is false for a run that force-recreates or names none.
func noWait(up []string) (fast, services []string, ok bool) {
	i := slices.Index(up, "--wait")
	if i < 0 || i == len(up)-1 || slices.Contains(up, "--force-recreate") {
		return nil, nil, false
	}
	return slices.Concat(up[:i], up[i+1:]), up[i+1:], true
}

// containerOf is the container name of a compose service of emu's stack.
func containerOf(service string) string {
	if service == goProxyService {
		return GoProxyContainer()
	}
	return ProxyContainer()
}

// countOnce asks live at most once.
func countOnce(live func(context.Context) (int, error)) func(context.Context) (int, error) {
	var n int
	var err error
	asked := false
	return func(ctx context.Context) (int, error) {
		if !asked {
			n, err = live(ctx)
			asked = true
		}
		return n, err
	}
}
