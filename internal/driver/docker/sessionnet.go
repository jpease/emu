package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// Network is the name of the session's own internal network.
func (id SessionID) Network() string { return id.s + "-net" }

// KeysNetwork is the name of the session's second internal network, which only its key forwarder and the proxy join:
// the forwarder's egress to the keys listener. The session container is never on it.
func (id SessionID) KeysNetwork() string { return id.s + "-keysnet" }

// networkCreateArgs creates a session's internal network. The deadline label lets sweepSessionNetworks tell a
// network left behind by a killed emu run from one still being set up. gateway_mode_ipv4=isolated gives the
// bridge no address in the VM's root namespace, so a session cannot reach services listening there. IPv6 is not
// enabled on these networks; add the matching gateway_mode_ipv6 option if that ever changes. labels are further
// labels of the network, NAME=value.
func networkCreateArgs(name string, subnet netip.Prefix, s repo.Slug, d Deadline, labels ...string) []string {
	a := []string{"network", "create", "--internal", "--subnet", subnet.String(),
		"-o", "com.docker.network.bridge.gateway_mode_ipv4=isolated",
		"--label", "emu=1", "--label", slugLabel(s)}
	a = append(a, d.labelArgs()...)
	for _, l := range labels {
		a = append(a, "--label", l)
	}
	return append(append(a, instanceLabelArgs()...), name)
}

// registryLabel marks the network of an llm session that reaches the Go module proxy (policy llm_registry), so
// reconnectPlan joins it again. A dev session's network needs none: its pool says so.
const registryLabel = "emu.registry"

// subnetAttempts bounds how many times createNet retries when Docker refuses a subnet.
const subnetAttempts = 8

// createSessionNet creates the session's network in the slice of profile p's pool that class c owns, joins the proxy
// to it and, with registry, the Go module proxy, and returns its subnet. Squid tells the class by that source address.
// ctx is the trace parent of its docker runs.
func createSessionNet(ctx context.Context, p proxy.NetProfile, registry bool, c proxy.Class, id SessionID, s repo.Slug, d Deadline, start int) (netip.Prefix, error) {
	pools, err := proxy.PoolsFromEnv()
	if err != nil {
		return netip.Prefix{}, err
	}
	what := fmt.Sprintf("%s sessions of the %s profile", c, p)
	var labels []string
	if registry && p != proxy.NetDev {
		labels = []string{registryLabel + "=1"}
	}
	subnet, err := createNet(ctx, id.Network(), pools.Session(p, c), what, poolEnv(p), s, d, start, "", labels...)
	if err != nil || !registry {
		return subnet, err
	}
	if err := joinGoProxy(ctx, id.Network()); err != nil {
		_ = removeSessionNet(ctx, id.Network())
		return netip.Prefix{}, err
	}
	return subnet, nil
}

// createKeysNet creates the session's key forwarder network in profile p's keys slice and joins the proxy to it under
// the alias keysProxyAlias, so that the forwarder, which is on both of the session's networks, reaches the proxy on
// this one and Squid sees the keys slice's source address.
func createKeysNet(ctx context.Context, p proxy.NetProfile, id SessionID, s repo.Slug, d Deadline, start int) error {
	pools, err := proxy.PoolsFromEnv()
	if err != nil {
		return err
	}
	what := fmt.Sprintf("the key forwarders of the %s profile", p)
	_, err = createNet(ctx, id.KeysNetwork(), pools.Keys(p), what, poolEnv(p), s, d, start, keysProxyAlias)
	return err
}

// createMCPNet creates the session's MCP gateway network in the MCP pool and joins the proxy to it under the alias
// mcpProxyAlias, so that the gateway, which is on both of the session's networks, reaches the proxy on this one and
// Squid sees the MCP pool's source address, which only the mcp listener serves.
func createMCPNet(ctx context.Context, id SessionID, s repo.Slug, d Deadline, start int) error {
	pools, err := proxy.PoolsFromEnv()
	if err != nil {
		return err
	}
	_, err = createNet(ctx, id.MCPNetwork(), pools.MCP, "the MCP gateways", proxy.PoolMCPEnv, s, d, start, mcpProxyAlias)
	return err
}

// createNet creates network name on the first slot of pool at or after start that overlaps no existing Docker network
// (allocNet, with labels), joins the proxy to it (under alias, unless "") and returns its subnet.
func createNet(ctx context.Context, name string, pool proxy.Pool, what, env string, s repo.Slug, d Deadline, start int, alias string, labels ...string) (netip.Prefix, error) {
	subnet, err := allocNet(ctx, name, pool, what, env, s, d, start, labels...)
	if err != nil {
		return netip.Prefix{}, err
	}
	if err := joinNet(ctx, name, proxy.ProxyContainer(), alias); err != nil {
		_ = removeSessionNet(ctx, name)
		return netip.Prefix{}, err
	}
	return subnet, nil
}

// joinNet joins container to network under alias ("" for none). One that is on it already is joined: ReconnectProxy and
// a starting session may both do it, with the same aliases.
func joinNet(ctx context.Context, network, container, alias string) error {
	out, err := sys.CombinedOutputCmd(ctx, dockercli.Docker(proxy.ConnectArgs(network, container, alias)...))
	if err == nil || alreadyJoined(out) {
		return nil
	}
	return sys.Errorf("joining %s to %s: %s", container, network, strings.TrimSpace(string(out)))
}

// alreadyJoined reports whether a failed `docker network connect` said out because the container is on the network.
func alreadyJoined(out []byte) bool { return bytes.Contains(out, []byte("already exists")) }

// allocNet creates internal network name on the first slot of pool at or after start that overlaps no existing Docker
// network and returns its subnet; what and env name the pool's users and variable in the error for a full pool. A
// concurrent session can still take the slot between the check and the create, so a failed create looks again from
// the next slot.
func allocNet(ctx context.Context, name string, pool proxy.Pool, what, env string, s repo.Slug, d Deadline, start int, labels ...string) (netip.Prefix, error) {
	if err := markReapable(); err != nil {
		return netip.Prefix{}, err
	}
	var lastErr error
	var subnet netip.Prefix
	for range subnetAttempts {
		used, err := proxy.UsedSubnets(ctx)
		if err != nil {
			return netip.Prefix{}, err
		}
		slot, ok := pool.Allocate(start, used)
		if !ok {
			return netip.Prefix{}, sys.Errorf("no free /%d left in %s for %s; remove unused Docker networks or widen %s", proxy.SessionSubnetBits, pool, what, env)
		}
		subnet = pool.Slot(slot)
		out, err := sys.CombinedOutputCmd(ctx, dockercli.Docker(networkCreateArgs(name, subnet, s, d, labels...)...))
		if err == nil {
			lastErr = nil
			break
		}
		lastErr = sys.Errorf("%s", strings.TrimSpace(string(out)))
		start = slot + 1
	}
	if lastErr != nil {
		return netip.Prefix{}, sys.Errorf("creating network %s: %v", name, lastErr)
	}
	return subnet, nil
}

func poolEnv(p proxy.NetProfile) string {
	if p == proxy.NetDev {
		return proxy.PoolDevEnv
	}
	return proxy.PoolLLMEnv
}

// removeSessionNet detaches the proxy and the Go module proxy and deletes the network: a session's, or a verify run's
// (createVerifyNet). Docker refuses to delete a network that still has an endpoint, and both outlive the session. ctx
// is the trace parent of its docker runs.
func removeSessionNet(ctx context.Context, name string) error {
	_ = dockercli.DockerQuiet(ctx, "network", "disconnect", "-f", name, proxy.ProxyContainer())
	_ = dockercli.DockerQuiet(ctx, "network", "disconnect", "-f", name, proxy.GoProxyContainer())
	if err := dockercli.DockerQuiet(ctx, "network", "rm", name); err != nil {
		return sys.Errorf("cannot remove network %s", name)
	}
	return nil
}

// sessionNetwork is a session network with its deadline and the containers attached to it.
type sessionNetwork struct {
	Name     string
	Deadline Deadline
	Attached []string
	Instance string         // emu.instance; "" when made by an emu older than the label
	Subnets  []netip.Prefix // the network's address ranges: createNet gives it one /28
	Registry bool           // it carries registryLabel
}

// netInspectFormat makes `docker network inspect` print
// "<name>\t<deadline>\t<attached container names>\t<instance>\t<subnets>\t<registryLabel>\t<awake deadline>" per network,
// the names and the subnets space-separated.
const netInspectFormat = `{{.Name}}	{{index .Labels "` + deadlineLabel + `"}}	{{range .Containers}}{{.Name}} {{end}}	{{index .Labels "` + instanceLabel + `"}}	{{range .IPAM.Config}}{{.Subnet}} {{end}}	{{index .Labels "` + registryLabel + `"}}	{{index .Labels "` + awakeDeadlineLabel + `"}}`

func parseSessionNetwork(line string) (sessionNetwork, error) {
	f := strings.Split(line, "\t")
	if len(f) != 7 {
		return sessionNetwork{}, sys.Errorf("unexpected network line %q", line)
	}
	d, err := parseDeadline(f[1])
	if err == nil {
		d, err = d.withAwake(f[6])
	}
	if err != nil {
		return sessionNetwork{}, sys.Errorf("network %s: %v", f[0], err)
	}
	var subnets []netip.Prefix
	for _, s := range strings.Fields(f[4]) {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return sessionNetwork{}, sys.Errorf("network %s: subnet %q: %v", f[0], s, err)
		}
		subnets = append(subnets, p)
	}
	return sessionNetwork{Name: f[0], Deadline: d, Attached: strings.Fields(f[2]), Instance: f[3], Subnets: subnets, Registry: f[5] != ""}, nil
}

// netGrace is how long past its deadline a network may sit empty before it counts as abandoned.
const netGrace = time.Minute

// abandoned is the subset of ns that no session can still be using: past the deadline by netGrace and holding
// nothing but the proxy, the Go module proxy and the session's sidecars.
func abandoned(ns []sessionNetwork, now time.Time) []sessionNetwork {
	var out []sessionNetwork
	for _, n := range ns {
		if !n.Deadline.add(netGrace).passed(now) {
			continue
		}
		left := slices.ContainsFunc(n.Attached, func(c string) bool { return !sharedContainer(c) && !n.sidecar(c) })
		if !left {
			out = append(out, n)
		}
	}
	return out
}

// orphaned is the subset of ns that are a session's key forwarder or MCP gateway network (SessionID.KeysNetwork,
// SessionID.MCPNetwork) whose session network (SessionID.Network) is in neither ns nor unreadable, with nothing but
// the proxy and the Go module proxy attached. emu run and its watcher create both after the session network and remove
// them before it, so once it is gone the session is, whatever the deadline says: the network is one whose removal
// failed, and it would hold its /28 until its deadline (DECISIONS D-495). ns must be the whole listing, so that a
// session network is not missed for its instance label.
func orphaned(ns []sessionNetwork, unreadable []string) []sessionNetwork {
	present := map[string]bool{}
	for _, name := range slices.Concat(unreadable, networkNames(ns)) {
		present[name] = true
	}
	var out []sessionNetwork
	for _, n := range ns {
		id, ok := n.sidecarNetSession()
		if ok && !present[id.Network()] && !slices.ContainsFunc(n.Attached, func(c string) bool { return !sharedContainer(c) }) {
			out = append(out, n)
		}
	}
	return out
}

// swept is the subset of ns the sweep removes, in the order of ns: the abandoned networks and the orphaned ones.
func swept(ns []sessionNetwork, unreadable []string, now time.Time) []sessionNetwork {
	gone := map[string]bool{}
	for _, n := range slices.Concat(abandoned(ns, now), orphaned(ns, unreadable)) {
		gone[n.Name] = true
	}
	return slices.DeleteFunc(slices.Clone(ns), func(n sessionNetwork) bool { return !gone[n.Name] })
}

// sidecarNetSession is the session whose key forwarder or MCP gateway network n is, and whether it is one.
func (n sessionNetwork) sidecarNetSession() (SessionID, bool) {
	for _, suffix := range []string{"-keysnet", "-mcpnet"} {
		if id, ok := strings.CutSuffix(n.Name, suffix); ok {
			return SessionID{s: id}, true
		}
	}
	return SessionID{}, false
}

// sidecar reports whether container c is a sidecar of the session whose network n is (SessionID.Network,
// SessionID.KeysNetwork or SessionID.MCPNetwork).
func (n sessionNetwork) sidecar(c string) bool {
	id, ok := "", false
	for _, suffix := range []string{"-keysnet", "-mcpnet", "-net"} {
		if id, ok = strings.CutSuffix(n.Name, suffix); ok {
			break
		}
	}
	sid := SessionID{s: id}
	return ok && (c == sid.Keys() || c == sid.MCP())
}

// networkListArgs lists the networks of this emu instance that carry emu's deadline label.
func networkListArgs() []string {
	return listArgs("{{.Name}}", "network", "ls", "--filter", "label="+deadlineLabel)
}

// listSessionNetworks reads every network carrying a deadline label. A network whose line cannot be parsed has no
// deadline to judge it by: its name is in unreadable, its parse error in errs. ctx is the trace parent of its docker
// runs.
func listSessionNetworks(ctx context.Context) (ns []sessionNetwork, unreadable []string, errs []error, err error) {
	out, err := proxy.InspectNetworks(ctx, netInspectFormat, networkListArgs()...)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if l == "" {
			continue
		}
		n, err := parseSessionNetwork(l)
		if err != nil {
			unreadable = append(unreadable, strings.SplitN(l, "\t", 2)[0])
			errs = append(errs, err)
			continue
		}
		ns = append(ns, n)
	}
	return ns, unreadable, errs, nil
}

// sweepSessionNetworks removes the networks of instance (or of none) that their emu run did not: a killed run's once
// abandoned, and a key forwarder or MCP gateway network once orphaned. It returns how many networks of instance it
// listed, removed or not.
func sweepSessionNetworks(ctx context.Context, instance string, now time.Time) (int, error) {
	ns, unreadable, errs, err := listSessionNetworks(ctx)
	if err != nil {
		return 0, err
	}
	owned := func(n sessionNetwork) string { return n.Instance }
	for _, n := range keepOwned(swept(ns, unreadable, now), instance, owned) {
		sys.Info("removing abandoned network %s", n.Name)
		// Docker refuses to remove a network a container is still attached to.
		for _, c := range n.Attached {
			if n.sidecar(c) && dockercli.DockerQuiet(ctx, "rm", "-f", c) != nil {
				errs = append(errs, sys.Errorf("cannot remove container %s", c))
			}
		}
		errs = append(errs, removeSessionNet(ctx, n.Name))
	}
	return len(keepOwned(ns, instance, owned)), errors.Join(errs...)
}

// liveSessionNetworks counts the container sessions' networks (<session>-net; a session's key forwarder and MCP
// networks are not counted again) that the sweep would not remove: a network left by a killed emu run is no live
// session once it is abandoned. A network whose deadline cannot be read counts, since nothing proves its session gone.
func liveSessionNetworks(ctx context.Context, now time.Time) (int, error) {
	ns, unreadable, _, err := listSessionNetworks(ctx)
	if err != nil {
		return 0, err
	}
	return countLive(ns, unreadable, now), nil
}

// countLive is the number of session networks (<session>-net) among ns and unreadable that are not abandoned.
func countLive(ns []sessionNetwork, unreadable []string, now time.Time) int {
	return len(liveNetworks(ns, unreadable, now))
}

// liveNetworks are the names of the networks countLive counts.
func liveNetworks(ns []sessionNetwork, unreadable []string, now time.Time) []string {
	gone := map[string]bool{}
	for _, n := range abandoned(ns, now) {
		gone[n.Name] = true
	}
	var live []string
	for _, name := range slices.Concat(unreadable, networkNames(ns)) {
		if strings.HasSuffix(name, "-net") && !gone[name] {
			live = append(live, name)
		}
	}
	return live
}

func networkNames(ns []sessionNetwork) []string {
	names := make([]string, len(ns))
	for i, n := range ns {
		names[i] = n.Name
	}
	return names
}

// CountLive is the number of live sessions that restarting the proxy would cut off: the container sessions' networks
// that are not abandoned. The proxy refuses to restart on changed files while it is above zero.
func CountLive(ctx context.Context) (int, error) {
	return liveSessionNetworks(ctx, time.Now())
}
