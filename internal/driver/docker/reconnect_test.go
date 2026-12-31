package docker

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/proxy"
)

// After the proxy and the Go module proxy are recreated, each live session network gets them back as createNet and
// createSessionNet gave them: the proxy everywhere (aliased on the key forwarder and MCP gateway networks), the Go
// module proxy on dev session networks and llm ones with llm_registry. Nothing is joined twice, and a network the sweep
// removes is left.
func TestReconnectPlan(t *testing.T) {
	pools, err := proxy.ParsePools("", "", "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1700000100, 0)
	live, old := Deadline{Unix: 1700000200}, Deadline{Unix: 1700000000}
	devNet := netip.MustParsePrefix("172.30.128.16/28")
	llmNet := netip.MustParsePrefix("172.30.64.16/28")
	ns := []sessionNetwork{
		{Name: "d-net", Deadline: live, Attached: []string{"d"}, Subnets: []netip.Prefix{devNet}},
		{Name: "d-keysnet", Deadline: live, Attached: []string{"d-keys"}},
		{Name: "d-mcpnet", Deadline: live, Attached: []string{"d-mcp"}},
		{Name: "l-net", Deadline: live, Attached: []string{"l"}, Subnets: []netip.Prefix{llmNet}},
		{Name: "lr-net", Deadline: live, Attached: []string{"lr"}, Subnets: []netip.Prefix{llmNet}, Registry: true},
		{Name: "joined-net", Deadline: live, Attached: []string{"j", proxy.ProxyContainer(), proxy.GoProxyContainer()}, Subnets: []netip.Prefix{devNet}},
		{Name: "halfjoined-net", Deadline: live, Attached: []string{"h", proxy.ProxyContainer()}, Subnets: []netip.Prefix{devNet}},
		{Name: "killed-net", Deadline: old, Attached: []string{proxy.ProxyContainer()}, Subnets: []netip.Prefix{devNet}},
		// A verify run's network gets the Go module proxy back, and the proxy only when the run has verify_allow hosts
		// (D-191).
		{Name: "emu-verify-v-vnet", Deadline: live, Attached: []string{"emu-verify-v"}, Subnets: []netip.Prefix{pools.Verify().Slot(0)}},
		{Name: "emu-verify-w-vnet", Deadline: live, Attached: []string{"emu-verify-w", proxy.GoProxyContainer()}, Subnets: []netip.Prefix{pools.Verify().Slot(1)}},
		{Name: "emu-verify-x-vhnet", Deadline: live, Attached: []string{"emu-verify-x"}, Subnets: []netip.Prefix{pools.Verify().Slot(2)}},
		{Name: "other", Deadline: live},
		// An MCP network whose session network is gone is orphaned, and the sweep removes it; one whose session network
		// is listed unreadably is not.
		{Name: "gone-mcpnet", Deadline: live},
		{Name: "odd-mcpnet", Deadline: live},
	}
	var got []string
	for _, a := range reconnectPlan(ns, []string{"odd-net"}, pools.Dev, now) {
		if len(a) < 2 || a[0] != "network" || a[1] != "connect" {
			t.Fatalf("not a network connect: %v", a)
		}
		got = append(got, strings.Join(a[2:], " "))
	}
	want := []string{
		"d-net emu-proxy",
		"d-net emu-goproxy",
		"--alias emu-proxy-keys d-keysnet emu-proxy",
		"--alias emu-proxy-mcp d-mcpnet emu-proxy",
		"l-net emu-proxy",
		"lr-net emu-proxy",
		"lr-net emu-goproxy",
		"halfjoined-net emu-goproxy",
		"emu-verify-v-vnet emu-goproxy",
		"emu-verify-x-vhnet emu-goproxy",
		"emu-verify-x-vhnet emu-proxy",
		"--alias emu-proxy-mcp odd-mcpnet emu-proxy",
	}
	if !slices.Equal(got, want) {
		t.Errorf("plan = %q\nwant   %q", got, want)
	}
}

// No live session network: nothing to join, so emu reload and emu up with no session run no docker connect.
func TestReconnectPlanWithoutSessions(t *testing.T) {
	pools, _ := proxy.ParsePools("", "", "")
	if got := reconnectPlan(nil, nil, pools.Dev, time.Now()); len(got) != 0 {
		t.Errorf("plan = %v, want none", got)
	}
}
