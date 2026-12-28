package proxy

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/goproxy"
)

// The proxy VM (driver/vm, DECISIONS D-460, D-462, D-511) runs this package's compose project, compose.yaml unchanged,
// in a Linux VM of its own for both VM routes' sessions: the same squid.conf, allowlists and per-session files, the
// same Go module proxy, with an override file (VMComposeOverride) and variables (VMComposeEnv) for the guest. Inside
// the guest every listener is published on the guest's loopback at its container port (the default port base), and
// the host reaches every VM slot's listeners and the Go module proxy's three ports through the proxy VM's relay.

// SquidImage is the image the proxy service of compose names, which carries its pinned digest: the line `image: REF`
// of the service `proxy` under `services:`.
func SquidImage(compose string) (string, error) {
	sc := bufio.NewScanner(strings.NewReader(compose))
	in := ""
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " ")
		switch {
		case line == "services:":
			in = "services"
		case in == "services" && line == "  proxy:":
			in = "proxy"
		case in == "proxy" && strings.HasPrefix(line, "    image: "):
			ref := strings.TrimSpace(strings.TrimPrefix(line, "    image: "))
			if !strings.Contains(ref, "@sha256:") || strings.ContainsAny(ref, " \"'$") {
				return "", fmt.Errorf("compose.yaml's proxy image %q is not pinned by digest", ref)
			}
			return ref, nil
		case in == "proxy" && line != "" && !strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "#"):
			in = ""
		}
	}
	return "", errors.New("compose.yaml names no image for the proxy service")
}

// VMRelayPorts are the guest loopback ports the proxy VM's relay forwards to the host (container ports, published at
// the default base inside the guest): every VM slot's VM listeners and its verify listener, the macOS slots' and the
// Linux slots' (D-511), the Go module proxy's ports without and with GitHub (D-711), and its image route's. The keys
// and mcp listeners are not among them: only the forwarders in the proxy VM leave through those.
func VMRelayPorts() []int {
	var ports []int
	for s := range VMSlots {
		for _, p := range vmProfiles {
			for _, c := range classes {
				ports = append(ports, VMListener(s, p, c).Port)
			}
		}
		ports = append(ports, VMVerifyListener(s).Port)
	}
	return append(ports, goproxy.Port, goproxy.GitHubPort, goproxy.ImagePort)
}

// VMEgressSubnet is the proxy VM's egress network (compose's egress) inside the guest, and VMSquidAddress the proxy
// container's fixed address on it: the guest's filter lets only that address reach the way out, the forward on
// VMEgressGateway:VMEgressPort (D-466). Squid sees the tunnels' connections come from the network's gateway, so the
// subnet must lie outside the session pools (CheckVMEgress).
var (
	VMEgressSubnet  = netip.MustParsePrefix("172.29.254.0/29")
	VMEgressGateway = netip.MustParseAddr("172.29.254.1") // the guest's own address on it
	VMSquidAddress  = netip.MustParseAddr("172.29.254.2")
)

// VMEgressPort is the port of VMEgressGateway on which the proxy VM's Squid finds its one parent: the relay's remote
// forward to emu's forward on the host (D-466). Below every listener's port, so nothing else in the guest binds it.
const VMEgressPort = 3127

// VMSquidConf is the proxy VM's squid.conf: conf, then every request Squid's rules allow sent through its one parent,
// VMEgressGateway:VMEgressPort, and never directly (D-466). The guest has no route out; the rules above decide what is
// allowed, as in the Docker stack.
func VMSquidConf(conf string) string {
	return conf + "\n# Added by emu for its proxy VM (DECISIONS D-466): the guest has no way out but emu's forward on the host,\n" +
		"# which the relay's ssh carries. What the rules above allow goes there, nothing goes direct.\n" +
		"cache_peer " + VMEgressGateway.String() + " parent " + strconv.Itoa(VMEgressPort) + " 0 no-query no-digest no-netdb-exchange default name=emu_host\n" +
		"never_direct allow all\n"
}

// CheckVMEgress refuses pools that overlap VMEgressSubnet: Squid's VM listeners deny the pools' sources, which would
// then include the proxy VM's own tunnels.
func CheckVMEgress(ps Pools) error {
	for _, p := range []Pool{ps.LLM, ps.Dev, ps.MCP} {
		if p.prefix.Overlaps(VMEgressSubnet) {
			return fmt.Errorf("the network pool %s overlaps the proxy VM's egress network %s; move the pool", p, VMEgressSubnet)
		}
	}
	return nil
}

// VMComposeOverride is the proxy VM's override of compose.yaml: the proxy runs the guest's copy of its image (squid, a
// local tag: the guest's Docker holds no registry digest for it) and is never pulled, resolves names through the
// egress network's gateway (the guest's filter sends that DNS to emu's relay, D-462) and has the fixed VMSquidAddress
// on the egress network, whose subnet is VMEgressSubnet; the Go module proxy also listens on
// goproxy.GitHubPort, and that port and its image route's are published on the guest's loopback for the relay.
func VMComposeOverride(squid string) string {
	return "# Written by emu for its proxy VM (DECISIONS D-462); compose.yaml is emu's own, unchanged.\n" +
		"services:\n" +
		"  proxy:\n" +
		"    image: " + squid + "\n" +
		"    pull_policy: never\n" +
		"    dns:\n" +
		"      - " + VMEgressGateway.String() + "\n" +
		"    networks:\n" +
		"      egress:\n" +
		"        ipv4_address: " + VMSquidAddress.String() + "\n" +
		"  goproxy:\n" +
		"    command: [\"--github-port\", \"" + strconv.Itoa(goproxy.GitHubPort) + "\"]\n" +
		"    ports:\n" +
		"      - \"127.0.0.1:" + strconv.Itoa(goproxy.GitHubPort) + ":" + strconv.Itoa(goproxy.GitHubPort) + "\"\n" +
		"      - \"127.0.0.1:" + strconv.Itoa(goproxy.ImagePort) + ":" + strconv.Itoa(goproxy.ImagePort) + "\"\n" +
		"networks:\n" +
		"  egress:\n" +
		"    ipam:\n" +
		"      config:\n" +
		"        - subnet: " + VMEgressSubnet.String() + "\n"
}

// VMComposeEnv is the proxy VM's compose variables (an --env-file): the default instance's object names (the guest
// holds one stack), the rendered files in dir with their digest, every port at the default base, and the Go module
// proxy's image (its guest tag), subnet (the pools', which squid.conf names), cache, user and refused pool.
func VMComposeEnv(ps Pools, dir, digest, goproxyImage, cache, user string) string {
	env := map[string]string{
		objectPrefixEnv:   "emu-",
		composeProjectEnv: "emu",
		ProxyDirEnv:       dir,
		ProxyDigestEnv:    digest,
		GoProxyImageEnv:   goproxyImage,
		goProxySubnetEnv:  ps.GoProxy().String(),
		goProxyCacheEnv:   cache,
		goProxyUserEnv:    user,
		goProxyRefuseEnv:  ps.LLM.String(),
	}
	for k, v := range portEnv(PortsAt(DefaultPortBase)) {
		env[k] = strconv.Itoa(v)
	}
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(env)) {
		b.WriteString(k + "=" + env[k] + "\n")
	}
	return b.String()
}

// SessionsFiles runs f with the per-session files of c's sessions directory (sessions.conf and the host lists, by
// name) while it holds the sessions lock, so no session start or end changes them meanwhile: the proxy VM copies them
// in at its start (D-465). A directory without sessions.conf gives the empty one.
func SessionsFiles(c *config.Config, f func(files map[string]string) error) error {
	release, err := c.LockFile(sessionsLock)
	if err != nil {
		return err
	}
	defer release()
	dir := sessionsDirOf(ProxyDir(c))
	files := map[string]string{}
	ents, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range ents {
		n := e.Name()
		if !e.Type().IsRegular() || (n != sessionsConf && !strings.HasSuffix(n, ".txt")) || !sessionNetName.MatchString(strings.TrimSuffix(n, ".txt")) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return err
		}
		files[n] = string(b)
	}
	if _, ok := files[sessionsConf]; !ok {
		files[sessionsConf] = renderSessions(nil)[sessionsConf]
	}
	return f(files)
}

// ReconfigureCommand is the shell command the proxy VM's admin runs in the guest (as root) once the per-session files
// are in place there: Squid parses its configuration and rereads it, as Reconfigure does in the Docker stack. The
// files are written in the guest itself, which Squid's mount shows at once, so there is nothing to wait for (D-465).
func ReconfigureCommand(container string) []string {
	return []string{"/usr/bin/docker", "exec", container, "sh", "-c", "squid -k parse 2>&1 && squid -k reconfigure 2>&1"}
}

// SessionsMountDir is the per-session files' directory under the rendered files' directory, as compose mounts it.
const SessionsMountDir = sessionsDir
