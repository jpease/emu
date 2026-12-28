package proxy

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"strings"

	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// Environment variables naming the per-profile pools of session subnets, and the MCP gateways' pool.
const (
	PoolLLMEnv = "EMU_NET_POOL_LLM"
	PoolDevEnv = "EMU_NET_POOL_DEV"
	PoolMCPEnv = "EMU_NET_POOL_MCP"
)

// Pool bounds: a pool is split into poolSlices equal slices of /28 session networks, so it is at most a /24 itself
// (maxPoolBits), and at least a /16 keeps the slot count (and what squid.conf serves as source ACLs) bounded. The nine
// classes (omp's two among them, #180) take the first slices and the key forwarders the last; the dev pool's slice
// before the last holds the Go module proxy's network (GoProxy) and the one before that the verify runs' networks
// (Verify); the slices between are unused.
const (
	SessionSubnetBits = 28
	minPoolBits       = 16
	sliceBits         = 4 // log2 of poolSlices
	poolSlices        = 1 << sliceBits
	maxPoolBits       = SessionSubnetBits - sliceBits
	keysSlice         = poolSlices - 1   // the key forwarders' networks; the classes take the slices before it
	goproxySlice      = keysSlice - 1    // of the dev pool: the Go module proxy's network
	verifySlice       = goproxySlice - 1 // of the dev pool: the verify runs' networks
)

// Pool is an aligned private IPv4 range that session networks are carved from. It is only constructed by
// parsePool, so holding one means the range was checked.
type Pool struct{ prefix netip.Prefix }

// parsePool accepts an aligned RFC 1918 IPv4 CIDR no smaller than a /24 and no larger than a /16. A smaller pool
// cannot be split into one slice per session class and one for the key forwarders.
func parsePool(s string) (Pool, error) {
	p, err := netip.ParsePrefix(s)
	switch {
	case err != nil:
		return Pool{}, sys.Errorf("%q is not a CIDR: %v", s, err)
	case !p.Addr().Is4():
		return Pool{}, sys.Errorf("%s: only IPv4 pools are supported", s)
	case p != p.Masked():
		return Pool{}, sys.Errorf("%s has host bits set (did you mean %s?)", s, p.Masked())
	case !p.Addr().IsPrivate():
		return Pool{}, sys.Errorf("%s is not in a private range (10/8, 172.16/12, 192.168/16)", s)
	case p.Bits() > maxPoolBits:
		return Pool{}, sys.Errorf("%s is too small to split into the %d slices emu needs\n  fix: use a /%d or larger",
			s, poolSlices, maxPoolBits)
	case p.Bits() < minPoolBits:
		return Pool{}, sys.Errorf("%s: prefix length must be between /%d and /%d", s, minPoolBits, maxPoolBits)
	}
	return Pool{prefix: p}, nil
}

func (pl Pool) String() string { return pl.prefix.String() }

// Contains reports whether the subnet p lies inside the pool.
func (pl Pool) Contains(p netip.Prefix) bool {
	return p.Bits() >= pl.prefix.Bits() && pl.prefix.Contains(p.Addr())
}

func (pl Pool) slots() int { return 1 << (SessionSubnetBits - pl.prefix.Bits()) }

// slice is the i-th of the pool's poolSlices equal parts, itself a pool of /28 session networks.
func (pl Pool) slice(i int) Pool {
	bits := pl.prefix.Bits() + sliceBits
	base := pl.prefix.Addr().As4()
	n := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	n += uint32(i%poolSlices) << (32 - bits)
	return Pool{prefix: netip.PrefixFrom(netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}), bits)}
}

// Slot is the /28 at index i, modulo the pool size.
func (pl Pool) Slot(i int) netip.Prefix {
	base := pl.prefix.Addr().As4()
	n := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	n += uint32(uint(i)%uint(pl.slots())) << (32 - SessionSubnetBits)
	return netip.PrefixFrom(netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}), SessionSubnetBits)
}

// Allocate is the first slot at or after start (wrapping) whose /28 overlaps none of used, and false when every
// slot is taken.
func (pl Pool) Allocate(start int, used []netip.Prefix) (int, bool) {
	n := pl.slots()
	first := int(uint(start) % uint(n))
	for i := 0; i < n; i++ {
		idx := (first + i) % n
		if !overlapsAny(pl.Slot(idx), used) {
			return idx, true
		}
	}
	return 0, false
}

func overlapsAny(p netip.Prefix, used []netip.Prefix) bool {
	for _, u := range used {
		if p.Overlaps(u) {
			return true
		}
	}
	return false
}

// Pools holds each profile's pool, and the MCP gateways' pool. Every session gets its own network, a /28 out of the
// slice of its profile's pool that its class owns (Session), and a session whose key the forwarder holds gets a second
// network for the forwarder out of the pool's last slice (Keys). A session with MCP servers gets a network for its
// gateway's egress out of the MCP pool, whole (MCP). The rendered squid.conf serves each slice as a source ACL, so a
// session can use only its own profile's listener and its own class's hosts, only a gateway can use the mcp listener,
// and two sessions never share a network.
type Pools struct{ LLM, Dev, MCP Pool }

// Default pools.
const (
	defaultPoolLLM = "172.30.64.0/18"
	defaultPoolDev = "172.30.128.0/18"
	defaultPoolMCP = "172.30.192.0/18"
)

// ParsePools parses the three pools, an empty string meaning the default, and refuses overlapping pools.
func ParsePools(llm, dev, mcp string) (Pools, error) {
	var ps Pools
	for _, p := range []struct {
		dst      *Pool
		val, def string
		env      string
	}{{&ps.LLM, llm, defaultPoolLLM, PoolLLMEnv}, {&ps.Dev, dev, defaultPoolDev, PoolDevEnv}, {&ps.MCP, mcp, defaultPoolMCP, PoolMCPEnv}} {
		if p.val == "" {
			p.val = p.def
		}
		pl, err := parsePool(p.val)
		if err != nil {
			return Pools{}, sys.Errorf("%s: %v", p.env, err)
		}
		*p.dst = pl
	}
	for _, pair := range [][2]struct {
		pl  Pool
		env string
	}{
		{{ps.LLM, PoolLLMEnv}, {ps.Dev, PoolDevEnv}},
		{{ps.LLM, PoolLLMEnv}, {ps.MCP, PoolMCPEnv}},
		{{ps.Dev, PoolDevEnv}, {ps.MCP, PoolMCPEnv}},
	} {
		if pair[0].pl.prefix.Overlaps(pair[1].pl.prefix) {
			return Pools{}, sys.Errorf("%s (%s) and %s (%s) overlap", pair[0].env, pair[0].pl, pair[1].env, pair[1].pl)
		}
	}
	return ps, nil
}

// PoolsFromEnv reads EMU_NET_POOL_LLM, EMU_NET_POOL_DEV and EMU_NET_POOL_MCP.
func PoolsFromEnv() (Pools, error) {
	return ParsePools(os.Getenv(PoolLLMEnv), os.Getenv(PoolDevEnv), os.Getenv(PoolMCPEnv))
}

// Of is a profile's whole pool; anything but dev gets the llm pool, as with ProxyURL.
func (ps Pools) Of(p NetProfile) Pool {
	if p == NetDev {
		return ps.Dev
	}
	return ps.LLM
}

// Session is the slice of profile p's pool that the networks of class c's sessions come from.
func (ps Pools) Session(p NetProfile, c Class) Pool { return ps.Of(p).slice(c.index()) }

// Keys is the slice of profile p's pool that its sessions' key forwarder networks come from.
func (ps Pools) Keys(p NetProfile) Pool { return ps.Of(p).slice(keysSlice) }

// GoProxy is the subnet of the Go module proxy's own network (compose.yaml's goproxy network), which it and the proxy
// share: the first /28 of a dev pool slice no session network comes from. Squid serves the goproxy listener to it
// alone.
func (ps Pools) GoProxy() netip.Prefix { return ps.Dev.slice(goproxySlice).Slot(0) }

// Verify is the slice of the dev pool that the verify runs' networks come from (D-181): no class's sessions take it,
// so no session's source address is in it. A verify network's only other member is the Go module proxy; the proxy
// (Squid) never joins one.
func (ps Pools) Verify() Pool { return ps.Dev.slice(verifySlice) }

// GitHubClients are the slices of the dev pool that sessions' networks come from, separated by commas: the clients the
// registry proxy serves GitHub to (D-711). The verify runs' slice and the llm pool are not among them.
func (ps Pools) GitHubClients() string {
	out := make([]string, len(classes))
	for i, c := range classes {
		out[i] = ps.Session(NetDev, c).String()
	}
	return strings.Join(out, ",")
}

// parseSubnets reads whitespace-separated CIDRs, as printed by subnetsFormat.
func parseSubnets(out string) ([]netip.Prefix, error) {
	var ps []netip.Prefix
	for _, f := range strings.Fields(out) {
		p, err := netip.ParsePrefix(f)
		if err != nil {
			return nil, fmt.Errorf("unexpected subnet %q: %w", f, err)
		}
		ps = append(ps, p)
	}
	return ps, nil
}

// subnetsFormat makes `docker network inspect` print each network's subnets, space-separated.
const subnetsFormat = `{{range .IPAM.Config}}{{.Subnet}} {{end}}`

// networkReads bounds how often InspectNetworks lists again after a failed inspect.
const networkReads = 5

// InspectNetworks prints format for each network that the docker listing list names, "" when it names none. A network
// removed between the two calls fails the inspect, so it lists again; it never returns part of an inspect. ctx is the
// trace parent of its docker runs.
func InspectNetworks(ctx context.Context, format string, list ...string) (string, error) {
	var err error
	for range networkReads {
		var out []byte
		if out, err = sys.OutputCmd(ctx, docker.Docker(list...)); err != nil {
			return "", sys.Errorf("docker network ls: %v", err)
		}
		names := strings.Fields(string(out))
		if len(names) == 0 {
			return "", nil
		}
		inspect := append([]string{"network", "inspect", "--format", format}, names...)
		if out, err = sys.OutputCmd(ctx, docker.Docker(inspect...)); err == nil {
			return string(out), nil
		}
	}
	return "", sys.Errorf("docker network inspect: %v", err)
}

// UsedSubnets is every subnet of every existing Docker network, ours and others'. ctx is the trace parent of its
// docker runs.
func UsedSubnets(ctx context.Context) ([]netip.Prefix, error) {
	out, err := InspectNetworks(ctx, subnetsFormat, "network", "ls", "-q")
	if err != nil {
		return nil, err
	}
	return parseSubnets(out)
}
