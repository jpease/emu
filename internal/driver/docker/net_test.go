package docker

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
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
	a := networkCreateArgs(id.Network(), netip.MustParsePrefix("172.30.64.16/28"), repo.SlugFor("/r/slug"), Deadline{Unix: 1700000000})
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
		{"n-net\t1700000000\t\t\t\t\t", sessionNetwork{Name: "n-net", Deadline: Deadline{Unix: 1700000000}}, true},
		{"n-net\t1700000000\t\t\t\t1\t", sessionNetwork{Name: "n-net", Deadline: Deadline{Unix: 1700000000}, Registry: true}, true},
		{"n-net\t1700000000\t\tabc\t\t\t", sessionNetwork{Name: "n-net", Deadline: Deadline{Unix: 1700000000}, Instance: "abc"}, true},
		{"n-net\t1700000000\temu-proxy n \t\t\t\t", sessionNetwork{Name: "n-net", Deadline: Deadline{Unix: 1700000000}, Attached: []string{"emu-proxy", "n"}}, true},
		{"n-net\t1700000000\t\t\t172.30.128.16/28 \t\t", sessionNetwork{Name: "n-net", Deadline: Deadline{Unix: 1700000000}, Subnets: []netip.Prefix{netip.MustParsePrefix("172.30.128.16/28")}}, true},
		{"n-net\t\t\t\t\t", sessionNetwork{}, false},
		{"n-net\tsoon\t\t\t\t", sessionNetwork{}, false},
		{"n-net\t1700000000\t\t", sessionNetwork{}, false},
		{"n-net\t1700000000\t\t\tnot-a-subnet\t", sessionNetwork{}, false},
	}
	for _, tc := range tests {
		got, err := parseSessionNetwork(tc.line)
		if (err == nil) != tc.ok || tc.ok && (got.Name != tc.want.Name || got.Deadline != tc.want.Deadline || got.Instance != tc.want.Instance || got.Registry != tc.want.Registry || len(got.Attached) != len(tc.want.Attached) || !slices.Equal(got.Subnets, tc.want.Subnets)) {
			t.Errorf("parseSessionNetwork(%q) = %+v, %v", tc.line, got, err)
		}
	}
}

func TestAbandoned(t *testing.T) {
	now := time.Unix(1700000100, 0)
	old, fresh := Deadline{Unix: 1700000000}, Deadline{Unix: 1700000090}
	ns := []sessionNetwork{
		{Name: "empty-old", Deadline: old},
		{Name: "proxy-old", Deadline: old, Attached: []string{proxy.ProxyContainer()}},
		{Name: "session-old", Deadline: old, Attached: []string{proxy.ProxyContainer(), "emu-claude-r-1"}},
		{Name: "proxy-fresh", Deadline: fresh, Attached: []string{proxy.ProxyContainer()}},
		{Name: "proxy-in-grace", Deadline: Deadline{Unix: now.Unix() - 30}, Attached: []string{proxy.ProxyContainer()}},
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
	live := Deadline{Unix: 1700000200}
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
	old, live := Deadline{Unix: 1700000000}, Deadline{Unix: 1700000200}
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
	old, fresh := Deadline{Unix: 1700000000}, Deadline{Unix: 1700000090}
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

// createSessionNetInFakeDocker creates a session network of profile p in the fake docker's child process, with the
// registry proxy on dev or when registry is set.
func createSessionNetInFakeDocker(p proxy.NetProfile, registry bool) error {
	id := SessionID{s: "emu-shell-r-1a2b3c-7"}
	_, err := createSessionNet(context.Background(), p, registry || p == proxy.NetDev, proxy.Class{Tool: tool.ToolShell}, id, repo.SlugFor("/r"), Deadline{Unix: 1}, 7)
	return err
}

// Of the llm sessions' networks only one with llm_registry is joined by the Go module proxy, and it carries the label
// that has a recreated proxy joined to it again.
func TestLLMSessionNetRegistry(t *testing.T) {
	for _, registry := range []bool{false, true} {
		t.Run(strconv.FormatBool(registry), func(t *testing.T) {
			dir, child := inFakeDocker(t, "[ \"$1\" != network ] || echo \"$*\" >> \"$dir/calls\"\nexit 0\n")
			if !child {
				return
			}
			if err := createSessionNetInFakeDocker(proxy.NetLLM, registry); err != nil {
				t.Fatal(err)
			}
			calls := fakeCalls(t, dir)
			joined := strings.Contains(calls, "network connect") && strings.Contains(calls, " "+proxy.GoProxyContainer()+"\n")
			if joined != registry || strings.Contains(calls, "--label "+registryLabel+"=1") != registry {
				t.Errorf("registry %v:\n%s", registry, calls)
			}
		})
	}
}

func fakeCalls(t *testing.T, dir string) string {
	t.Helper()
	calls, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	return string(calls)
}

func TestSessionNetSurvivesAVanishingNetwork(t *testing.T) {
	_, child := inFakeDocker(t, `case "$1 $2" in
"network ls") echo aaa; [ -e "$dir/gone" ] || echo bbb ;;
"network inspect") echo 172.17.0.0/16; [ -e "$dir/gone" ] || { : > "$dir/gone"; echo "network bbb not found" >&2; exit 1; } ;;
esac
`)
	if !child {
		return
	}
	if err := createSessionNetInFakeDocker(proxy.NetLLM, false); err != nil {
		t.Error(err)
	}
}

func TestSessionNetAlreadyJoined(t *testing.T) {
	dir, child := inFakeDocker(t, `case "$1 $2" in
"network connect") echo "Error response from daemon: endpoint with name emu-proxy already exists in network n" >&2; exit 1 ;;
esac
`)
	if !child {
		return
	}
	if err := createSessionNetInFakeDocker(proxy.NetDev, false); err != nil {
		t.Error(err)
	}
	if calls := fakeCalls(t, dir); strings.Contains(calls, "network rm") {
		t.Errorf("the joined network was removed:\n%s", calls)
	}
}

// An inspect that keeps failing ends the start; what it did print is not used.
func TestSessionNetInspectKeepsFailing(t *testing.T) {
	dir, child := inFakeDocker(t, `case "$1 $2" in
"network ls") echo aaa ;;
"network inspect") echo 172.17.0.0/16; exit 1 ;;
esac
`)
	if !child {
		return
	}
	if err := createSessionNetInFakeDocker(proxy.NetLLM, false); err == nil || !strings.Contains(err.Error(), "docker network inspect") {
		t.Errorf("err = %v, want the failed inspect", err)
	}
	calls := fakeCalls(t, dir)
	if n := strings.Count(calls, "network inspect"); n != 5 || strings.Contains(calls, "network create") {
		t.Errorf("%d inspects, want 5 and no create:\n%s", n, calls)
	}
}

func TestSessionNetFailedJoinRemovesTheNetwork(t *testing.T) {
	dir, child := inFakeDocker(t, `case "$1 $2" in
"network connect") echo "Error response from daemon: No such container: emu-proxy" >&2; exit 1 ;;
esac
`)
	if !child {
		return
	}
	if err := createSessionNetInFakeDocker(proxy.NetLLM, false); err == nil || !strings.Contains(err.Error(), "No such container") {
		t.Errorf("err = %v, want the failed join", err)
	}
	if calls := fakeCalls(t, dir); !strings.Contains(calls, "network rm") {
		t.Errorf("the network was kept:\n%s", calls)
	}
}
