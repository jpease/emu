package docker

import (
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
)

func TestProxyURL(t *testing.T) {
	for p, want := range map[proxy.NetProfile]string{proxy.NetLLM: "http://emu-proxy:3128", proxy.NetDev: "http://emu-proxy:3129"} {
		if got := ProxyURL(p); got != want {
			t.Errorf("%s proxy URL = %s, want %s", p, got, want)
		}
	}
}

func TestNetworkCreateArgs(t *testing.T) {
	id := SessionID{s: "emu-claude-r-42"}
	a := networkCreateArgs(id.Network(), netip.MustParsePrefix("172.30.64.16/28"), repo.SlugFor("/r/slug"), Deadline(1700000000))
	want := []string{"network", "create", "--internal", "--subnet", "172.30.64.16/28",
		"-o", "com.docker.network.bridge.gateway_mode_ipv4=isolated", "--label", "emu=1",
		"--label", slugLabel(repo.SlugFor("/r/slug")), "--label", "emu.deadline=1700000000", "--label", instanceLabel + "=" + currentInstance(), "emu-claude-r-42-net"}
	if len(a) != len(want) {
		t.Fatalf("args = %v, want %v", a, want)
	}
	for i := range want {
		if a[i] != want[i] {
			t.Fatalf("args = %v, want %v", a, want)
		}
	}
}

func TestParseSessionNetwork(t *testing.T) {
	tests := []struct {
		line string
		want sessionNetwork
		ok   bool
	}{
		{"n-net\t1700000000\t\t\t", sessionNetwork{Name: "n-net", Deadline: 1700000000}, true},
		{"n-net\t1700000000\t\tabc\t", sessionNetwork{Name: "n-net", Deadline: 1700000000, Instance: "abc"}, true},
		{"n-net\t1700000000\temu-proxy n \t\t", sessionNetwork{Name: "n-net", Deadline: 1700000000, Attached: []string{"emu-proxy", "n"}}, true},
		{"n-net\t1700000000\t\t\t172.30.128.16/28 ", sessionNetwork{Name: "n-net", Deadline: 1700000000, Subnets: []netip.Prefix{netip.MustParsePrefix("172.30.128.16/28")}}, true},
		{"n-net\t\t\t\t", sessionNetwork{}, false},
		{"n-net\tsoon\t\t\t", sessionNetwork{}, false},
		{"n-net\t1700000000\t\t", sessionNetwork{}, false},
		{"n-net\t1700000000\t\t\tnot-a-subnet", sessionNetwork{}, false},
	}
	for _, tc := range tests {
		got, err := parseSessionNetwork(tc.line)
		if (err == nil) != tc.ok || tc.ok && (got.Name != tc.want.Name || got.Deadline != tc.want.Deadline || got.Instance != tc.want.Instance || len(got.Attached) != len(tc.want.Attached) || !slices.Equal(got.Subnets, tc.want.Subnets)) {
			t.Errorf("parseSessionNetwork(%q) = %+v, %v", tc.line, got, err)
		}
	}
}

func TestAbandoned(t *testing.T) {
	now := time.Unix(1700000100, 0)
	old, fresh := Deadline(1700000000), Deadline(1700000090)
	ns := []sessionNetwork{
		{Name: "empty-old", Deadline: old},
		{Name: "proxy-old", Deadline: old, Attached: []string{proxy.ProxyContainer()}},
		{Name: "session-old", Deadline: old, Attached: []string{proxy.ProxyContainer(), "emu-claude-r-1"}},
		{Name: "proxy-fresh", Deadline: fresh, Attached: []string{proxy.ProxyContainer()}},
		{Name: "proxy-in-grace", Deadline: Deadline(now.Unix()) - 30, Attached: []string{proxy.ProxyContainer()}},
		{Name: "s-net", Deadline: old, Attached: []string{"s-keys", proxy.ProxyContainer()}},
		{Name: "t-net", Deadline: old, Attached: []string{"s-keys"}}, // another session's sidecar
		{Name: "u-net", Deadline: old, Attached: []string{proxy.ProxyContainer(), "u", "u-keys"}},
		{Name: "v-net", Deadline: fresh, Attached: []string{"v-keys"}},
		{Name: "s-keysnet", Deadline: old, Attached: []string{proxy.ProxyContainer(), "s-keys"}}, // the forwarder's own network
		{Name: "w-keysnet", Deadline: old, Attached: []string{"s-keys"}},                         // another session's sidecar
	}
	var got []string
	for _, n := range abandoned(ns, now) {
		got = append(got, n.Name)
	}
	if want := []string{"empty-old", "proxy-old", "s-net", "s-keysnet"}; !slices.Equal(got, want) {
		t.Errorf("abandoned = %v, want %v", got, want)
	}
}

// A key forwarder or MCP gateway network whose session network is gone and which holds no container but the shared
// ones is orphaned before its deadline: emu run removes it before the session network, so the session is over (#128).
// One whose session network is listed, even unreadably, or that still holds any other container is not.
func TestOrphaned(t *testing.T) {
	live := Deadline(1700000200)
	ns := []sessionNetwork{
		{Name: "a-mcpnet", Deadline: live},
		{Name: "b-mcpnet", Deadline: live, Attached: []string{proxy.ProxyContainer(), proxy.GoProxyContainer()}},
		{Name: "c-keysnet", Deadline: live, Attached: []string{proxy.ProxyContainer()}},
		{Name: "d-net", Deadline: live, Attached: []string{proxy.ProxyContainer()}},
		{Name: "d-mcpnet", Deadline: live, Attached: []string{proxy.ProxyContainer()}}, // its session is live
		{Name: "d-keysnet", Deadline: live},
		{Name: "e-mcpnet", Deadline: live}, // e-net is listed, unreadably
		{Name: "f-mcpnet", Deadline: live, Attached: []string{proxy.ProxyContainer(), "emu-mcptest-server"}},
		{Name: "g-mcpnet", Deadline: live, Attached: []string{"g-mcp"}}, // reapSidecars removes the gateway first
		{Name: "h-net", Deadline: live},                                 // a session network is never orphaned
		{Name: "emu-verify-v-vnet", Deadline: live},
	}
	var got []string
	for _, n := range orphaned(ns, []string{"e-net"}) {
		got = append(got, n.Name)
	}
	if want := []string{"a-mcpnet", "b-mcpnet", "c-keysnet"}; !slices.Equal(got, want) {
		t.Errorf("orphaned = %v, want %v", got, want)
	}
}

// The sweep removes the abandoned networks and the orphaned ones, each once, in the order of the listing.
func TestSwept(t *testing.T) {
	now := time.Unix(1700000100, 0)
	old, live := Deadline(1700000000), Deadline(1700000200)
	ns := []sessionNetwork{
		{Name: "k-net", Deadline: old},
		{Name: "k-mcpnet", Deadline: old},                                              // abandoned
		{Name: "x-keysnet", Deadline: old},                                             // abandoned and orphaned
		{Name: "o-mcpnet", Deadline: live, Attached: []string{proxy.ProxyContainer()}}, // orphaned
		{Name: "r-net", Deadline: live, Attached: []string{"r"}},
		{Name: "r-mcpnet", Deadline: live, Attached: []string{proxy.ProxyContainer(), "r-mcp"}},
	}
	var got []string
	for _, n := range swept(ns, nil, now) {
		got = append(got, n.Name)
	}
	if want := []string{"k-net", "k-mcpnet", "x-keysnet", "o-mcpnet"}; !slices.Equal(got, want) {
		t.Errorf("swept = %v, want %v", got, want)
	}
}

// A network left by a killed emu run is no live session once it is abandoned: the sweep would remove it, so it must
// not block the proxy's recreate either. A key forwarder network is never counted on top of its session's.
func TestCountLiveIgnoresAbandonedNetworks(t *testing.T) {
	now := time.Unix(1700000100, 0)
	old, fresh := Deadline(1700000000), Deadline(1700000090)
	ns := []sessionNetwork{
		{Name: "killed-net", Deadline: old, Attached: []string{proxy.ProxyContainer()}},               // abandoned
		{Name: "killed-keysnet", Deadline: old, Attached: []string{proxy.ProxyContainer()}},           // abandoned, not a session
		{Name: "running-net", Deadline: old, Attached: []string{proxy.ProxyContainer(), "emu-run-1"}}, // a container still on it
		{Name: "setup-net", Deadline: fresh, Attached: []string{proxy.ProxyContainer()}},              // before its deadline
		{Name: "setup-keysnet", Deadline: fresh, Attached: []string{proxy.ProxyContainer()}},
	}
	if got := countLive(ns, nil, now); got != 2 {
		t.Errorf("countLive = %d, want 2 (running-net and setup-net)", got)
	}
	if got := countLive(ns, []string{"odd-net", "odd-keysnet"}, now); got != 3 {
		t.Errorf("countLive with an unreadable network = %d, want 3: nothing proves its session gone", got)
	}
}
