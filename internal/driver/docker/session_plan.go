package docker

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// containerHost is what a container session's plan reads from the host.
type containerHost struct {
	env []string // provider credentials as NAME=value
	// creds are the host credentials the forwarder holds for a dev session, values read (driver.HoldCredentials).
	creds []driver.Credential
	// keyImage is the key forwarder image (KeyForwarderImage); a held key with none is an error.
	keyImage string
	runtime  string    // the Docker runtime (containerRuntime); "" is Docker's default
	term     string    // TERM inside the container
	tty      bool      // stdin and stdout are both terminals
	pid      int       // emu run's pid, which names the session
	now      time.Time // when planning ended, after any image build: --timeout counts from here
	cpus     cpuPlan   // the session's CPU quota and cores (cpusetFor)

	siblings  []string // `docker run` options mounting the staged sibling copies (siblingArgs)
	ghContext string   // host directory staged by --issue, --pr and --issues; "" for none
	login     string   // host directory emu run staged the shared login's session files into; "" for none
	hooks     string   // host directory holding the session's commit hooks (stageHooks); "" for none
	precheck  string   // host directory holding the session's import pre-check (stagePrecheck); "" for none
	// loginKey is the shared login's access token, which the forwarder holds; nil for none.
	loginKey *tool.HeldKey

	mcp      *mcprun.Plan // the session's MCP gateway as emu run decided it; nil for none
	mcpImage string       // the gateway's image (gatewayImage); a gateway with none is an error
	mcpDir   string       // host directory for a gemini or omp session's MCP configuration file
}

// containerPlan is one container session: its name, deadline, egress class, `docker run` arguments and start banner.
type containerPlan struct {
	id       SessionID
	deadline Deadline
	class    proxy.Class // the tool's egress, held or not: which pool slice the session's network comes from
	args     []string    // options, deadline and floor labels, image and command
	env      []string    // the values of the provider variables args names, for the docker client's environment
	keys     *keyPlan    // the key forwarder; nil when it holds no key for the session
	mcp      *mcpPlan    // the MCP gateway; nil when the session gets none
	banner   string
	tty      bool // the session has a terminal (docker run -t), so it gets no idle watchdog
}

// planContainer decides a container session from its options and what it reads from the host.
func planContainer(o *driver.RunOptions, slug repo.Slug, image string, h containerHost) (containerPlan, error) {
	if h.cpus.quota != "" && h.cpus.quota != o.CPUs {
		lowered := *o // the arguments, the session's environment and the banner all report what it gets
		lowered.CPUs = h.cpus.quota
		o = &lowered
	}
	id := newSessionID(o.Tool, slug, h.pid)
	deadline := deadlineAfter(h.now, o.Timeout)
	held, env := tool.HoldKeys(o.Tool, h.env, h.loginKey)
	held = held.WithTools(o.ProviderTools).WithBetas(o.AllowBetas)
	var keys *keyPlan
	if len(held) > 0 || len(h.creds) > 0 {
		if h.keyImage == "" {
			return containerPlan{}, sys.Errorf("no key forwarder image")
		}
		var err error
		if keys, err = planKeys(id, deadline, h.keyImage, held, h.creds); err != nil {
			return containerPlan{}, err
		}
	}
	var mcp *mcpPlan
	if h.mcp != nil {
		if h.mcpImage == "" {
			return containerPlan{}, sys.Errorf("no MCP gateway image")
		}
		mcp = planMCP(id, deadline, h.mcpImage, h.mcp, o.Tool, h.mcpDir, len(held) > 0)
	}
	a, err := containerArgs(o, env, h.term, id, slug, h.tty, keys, mcp)
	if err != nil {
		return containerPlan{}, err
	}
	a = append(a, hostArgs(o, h)...)
	// emu run's timer and disk poll die with it; `emu reap` enforces the same deadline and floor from these labels.
	a = append(a, "--label", deadlineLabel+"="+deadline.String())
	if o.MinFree > 0 {
		a = append(a, "--label", minFreeLabel+"="+strconv.FormatInt(int64(o.MinFree), 10))
	}
	a = append(a, image)
	// A container_runtime of the policy's, such as gVisor, has user namespaces of its own to give codex's sandbox.
	a = append(a, loginCommand(o.Tool, containerCommand(o, keys, mcp, h.runtime == ""))...)
	return containerPlan{id: id, deadline: deadline, class: proxy.ClassFor(o.Tool, held.Providers()), args: inRuntime(h.runtime, a), env: env,
		keys: keys, mcp: mcp, banner: sessionBanner(o, id, image, h, held, keys, mcp), tty: h.tty}, nil
}

// sessionBanner is what emu run prints as the session starts: where it runs, its limits, and what is held outside it.
func sessionBanner(o *driver.RunOptions, id SessionID, image string, h containerHost, held tool.HeldKeys, keys *keyPlan, mcp *mcpPlan) string {
	banner := fmt.Sprintf("%s in %s (net=%s mem=%s cpus=%s timeout=%s min-free=%s)",
		o.Tool, id, o.Net, o.MemOr(containerMem), o.CPUs, o.Timeout, o.MinFree)
	if h.runtime != "" {
		banner += " runtime=" + h.runtime
	}
	if o.Image != "" {
		banner += " image=" + image
	}
	if len(held) > 0 {
		banner += "\n  " + held.Names() + " held by " + keys.name + ", " + keyproxy.DescribeProviderTools(o.ProviderTools)
	}
	if len(h.creds) > 0 {
		banner += "\n  credentials " + driver.CredentialNames(h.creds) + " held by " + keys.name + ", read-only"
	}
	if mcp != nil {
		banner += "\n  MCP servers " + strings.Join(mcp.plan.Names(), ", ") + " through " + mcp.name
	}
	return banner + driver.RegistryBanner(o.Net, o.LLMRegistry) + driver.IdleBanner(o.IdleTimeout, h.tty)
}

// hostArgs are the session's `docker run` options from what emu run read or staged on the host: its CPU set, the
// GitHub context, the shared login, the siblings, the commit hooks and the import pre-check.
func hostArgs(o *driver.RunOptions, h containerHost) []string {
	return slices.Concat(cpusetArgs(h.cpus.set), ghContextArgs(h.ghContext), loginArgs(o.Tool, h.login), h.siblings,
		hooksArgs(h.hooks), precheckArgs(h.precheck))
}

// containerCommand is what the container runs: the tool with toolArgs or, for shell, bash unless tool args replace
// it. A forwarded tool that takes its base URL from a config key gets it ahead of its own arguments (keys not nil),
// and a session with an MCP gateway (mcp not nil) the gateway's servers. noCodexSandbox is driver.ToolArgs'.
func containerCommand(o *driver.RunOptions, keys *keyPlan, mcp *mcpPlan, noCodexSandbox bool) []string {
	switch {
	case o.Tool != tool.ToolShell:
		a := []string{string(o.Tool)}
		if keys != nil {
			a = append(a, keys.keys.SessionArgs(keys.url)...)
		}
		a = append(a, mcpToolArgs(o.Tool, mcp)...)
		return append(a, driver.ToolArgs(o, noCodexSandbox)...)
	case len(o.Extra) == 0:
		return []string{"bash"}
	}
	return o.Extra
}

// detachKeys replaces Docker's default detach sequence, Ctrl-P Ctrl-Q: emu has no reattach, and it removes the
// container when the client leaves. Docker holds back each byte that may start the sequence, and every byte below
// 0x80 is some tool's key, so the sequence is made of 0xFF, which UTF-8 never uses. It takes three because a mouse
// report in the X10 encoding can carry two in a row.
const detachKeys = "\xff,\xff,\xff"

// containerArgs builds the `docker run` argument list (without the image and command) for a session. With a key
// forwarder (keys not nil), the session reaches the provider through it and sees only its URL and placeholders; with
// an MCP gateway (mcp not nil), it reaches the gateway directly and gemini or omp gets its MCP configuration file.
func containerArgs(o *driver.RunOptions, env []string, term string, id SessionID, slug repo.Slug, tty bool, keys *keyPlan, mcp *mcpPlan) ([]string, error) {
	cpus, err := strconv.ParseFloat(o.CPUs, 64)
	if err != nil || cpus <= 0 {
		return nil, sys.Errorf("bad --cpus: %s", o.CPUs)
	}
	jobs := max(int(cpus), 1)
	mem := o.MemOr(containerMem).Docker()
	memBytes := int64(o.MemOr(containerMem))
	no := noProxy(o.HasRegistry(), keys, mcp)
	var keyEnv []string
	var creds []driver.Credential
	credsURL := ""
	if keys != nil {
		keyEnv = append(keys.keys.SessionEnv(keys.url), driver.CredentialEnv(keys.creds, keys.url, proxy.GoProxyURL)...)
		creds, credsURL = keys.creds, keys.url
	}
	// gemini's MCP settings file carries the held-key auth selection too, so its variable replaces the forwarder's.
	if mcpEnv := mcpSessionEnv(mcp); len(mcpEnv) > 0 {
		keyEnv = slices.DeleteFunc(keyEnv, func(kv string) bool { return setsName(mcpEnv, kv) })
		keyEnv = append(keyEnv, mcpEnv...)
	}
	// No --rm: superviseContainer reads State.OOMKilled before it removes the container.
	a := []string{"run", "--init", "--name", id.String(), "--hostname", "emu",
		"--network", id.Network(),
		"--memory", mem, "--memory-swap", mem, "--cpus", o.CPUs, "--pids-limit", "2048",
		"--ulimit", "nofile=8192:8192"}
	a = append(a, shmArgs(o.ShmOr(containerShm))...)
	a = append(a, HardenArgs()...)
	a = append(a, "--label", "emu=1", "--label", "emu.tool="+string(o.Tool), "--label", slugLabel(slug), "--label", id.label())
	a = append(a, instanceLabelArgs()...)
	a = append(a, "-v", workspaceVolume(slug)+":/work", "-v", homeVolume(slug)+":/home/agent", "-w", "/work/repo",
		"-e", "TERM="+term, "-e", "LANG=C.UTF-8")
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		a = append(a, "-e", k+"="+ProxyURL(o.Net))
	}
	a = append(a, "-e", "NO_PROXY="+no, "-e", "no_proxy="+no, "-e", "NODE_USE_ENV_PROXY=1",
		"-e", "CARGO_BUILD_JOBS="+strconv.Itoa(jobs))
	// Policy env first, in a fixed order, then emu's own variables, which policy cannot name, then the session's
	// registry and git settings unless policy sets them. The forwarder's variables replace any policy value: docker
	// would pass both.
	for _, kv := range slices.Concat(driver.SessionEnv(o, driver.RouteContainer, o.CPUs, memBytes),
		driver.RegistryEnv(o, proxy.GoProxyURL), driver.GitConfigEnv(o, proxy.GoProxyURL, containerHooks, creds, credsURL)) {
		if !setsName(keyEnv, kv) {
			a = append(a, "-e", kv)
		}
	}
	for _, kv := range keyEnv {
		a = append(a, "-e", kv)
	}
	a = append(a, mcpSessionArgs(mcp)...)
	// Names only: the values travel in docker's own environment, not its argument list.
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		a = append(a, "-e", name)
	}
	if tty {
		return append(a, "-it", "--detach-keys", detachKeys), nil
	}
	return append(a, "-i"), nil
}

// shmArgs is the /dev/shm size option of a session and of a verify run alike.
func shmArgs(shm sys.Mem) []string { return []string{"--shm-size", shm.Docker()} }

// noProxy is a session's NO_PROXY: loopback, the proxy (which it reaches directly), with registry the Go module proxy,
// and the session's own key forwarder and MCP gateway, each when it has one.
func noProxy(registry bool, keys *keyPlan, mcp *mcpPlan) string {
	no := "localhost,127.0.0.1,::1," + proxy.ProxyHost
	if registry {
		no += "," + proxy.GoProxyHost
	}
	if keys != nil {
		no += "," + keys.name
	}
	if mcp != nil {
		no += "," + mcp.name
	}
	return no
}

// setsName reports whether env (NAME=value entries) sets the variable kv names.
func setsName(env []string, kv string) bool {
	name, _, _ := strings.Cut(kv, "=")
	return slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, name+"=") })
}
