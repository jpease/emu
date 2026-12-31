package proxy

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/tool"
)

// The proxy VM runs the shipped compose.yaml's Squid by its pinned digest; anything else in that place is refused.
func TestSquidImage(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := SquidImage(string(b))
	if err != nil || !strings.HasPrefix(ref, "ubuntu/squid:") || !strings.Contains(ref, "@sha256:") {
		t.Fatalf("the shipped compose.yaml's Squid: %q, %v", ref, err)
	}
	for name, compose := range map[string]string{
		"unpinned":          "services:\n  proxy:\n    image: ubuntu/squid:6.6\n",
		"no proxy service":  "services:\n  goproxy:\n    image: x@sha256:aa\n",
		"another service's": "services:\n  proxy:\n    container_name: p\n  goproxy:\n    image: x@sha256:aa\n",
		"interpolated":      "services:\n  proxy:\n    image: ${SQUID}@sha256:aa\n",
	} {
		if ref, err := SquidImage(compose); err == nil {
			t.Errorf("%s: took %q", name, ref)
		}
	}
}

// The relay forwards every VM slot's listeners and verify listener, macOS and Linux alike (D-511), and the Go module
// proxy's two ports; never the keys or mcp listener.
func TestVMRelayPorts(t *testing.T) {
	ports := VMRelayPorts()
	want := VMSlots*(vmSlotListeners+1) + 3
	if len(ports) != want {
		t.Fatalf("%d ports, want %d", len(ports), want)
	}
	for s := range VMSlots {
		for _, p := range []int{VMListener(s, NetLLM, ClassOf(tool.ToolShell, false)).Port, VMListener(s, NetDev, ClassOf(tool.ToolClaude, true)).Port, VMVerifyListener(s).Port} {
			if !slices.Contains(ports, p) {
				t.Errorf("slot %d's port %d is not relayed", s, p)
			}
		}
	}
	for _, p := range []int{goproxy.Port, goproxy.GitHubPort, goproxy.ImagePort} {
		if !slices.Contains(ports, p) {
			t.Errorf("the Go module proxy's port %d is not relayed", p)
		}
	}
	if slices.Contains(ports, SquidPortKeys) || slices.Contains(ports, SquidPortMCP) {
		t.Error("the keys or mcp listener is relayed: only the proxy VM's own sidecars use them")
	}
}

// Session pools that hold the proxy VM's egress network are refused: Squid would take its tunnels for a pool's
// sessions and refuse them on the VM listeners.
func TestCheckVMEgress(t *testing.T) {
	def, err := ParsePools("", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckVMEgress(def); err != nil {
		t.Errorf("the default pools: %v", err)
	}
	clash, err := ParsePools("10.210.64.0/18", "10.210.0.0/18", "172.29.192.0/18")
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckVMEgress(clash); err == nil || !strings.Contains(err.Error(), VMEgressSubnet.String()) {
		t.Errorf("an MCP pool over the egress network: %v", err)
	}
}

// The guest's compose project is the default instance's stack, with every port at its container port and the files,
// image and cache of the guest.
func TestVMComposeEnv(t *testing.T) {
	ps, err := ParsePools("10.210.64.0/18", "10.210.0.0/18", "10.210.128.0/18")
	if err != nil {
		t.Fatal(err)
	}
	env := VMComposeEnv(ps, "/g/proxy", "d16", "emu-proxyvm/goproxy:loaded", "/g/gomod", "65532:65532")
	for _, line := range []string{
		"EMU_OBJECT_PREFIX=emu-", "COMPOSE_PROJECT_NAME=emu", "EMU_PROXY_DIR=/g/proxy", "EMU_PROXY_DIGEST=d16",
		"EMU_GOPROXY_IMAGE=emu-proxyvm/goproxy:loaded", "EMU_GOPROXY_SUBNET=" + ps.GoProxy().String(), "EMU_GOPROXY_CACHE=/g/gomod",
		"EMU_GOPROXY_USER=65532:65532", "EMU_PORT_GOPROXY=" + strconv.Itoa(goproxy.Port),
	} {
		if !slices.Contains(strings.Split(env, "\n"), line) {
			t.Errorf("env lacks %s:\n%s", line, env)
		}
	}
	o := VMComposeOverride("emu-proxyvm/squid:loaded")
	for _, want := range []string{"image: emu-proxyvm/squid:loaded", "pull_policy: never", "- " + VMEgressGateway.String(),
		"ipv4_address: " + VMSquidAddresses[0].String(), "subnet: " + VMEgressSubnet.String(),
		`"127.0.0.1:` + strconv.Itoa(goproxy.ImagePort) + ":" + strconv.Itoa(goproxy.ImagePort) + `"`,
		`"127.0.0.1:` + strconv.Itoa(goproxy.GitHubPort) + ":" + strconv.Itoa(goproxy.GitHubPort) + `"`,
		`command: ["--github-port", "` + strconv.Itoa(goproxy.GitHubPort) + `", "--image-port", "` + strconv.Itoa(goproxy.ImagePort) + `"]`,
		`test: ["CMD", "/emu-goproxy", "--check", "--image-port", "` + strconv.Itoa(goproxy.ImagePort) + `"]`} {
		if !strings.Contains(o, want) {
			t.Errorf("the override lacks %q:\n%s", want, o)
		}
	}
	// Docker gives every other container of the network an address of vmEgressOthers, so no Squid finds its own taken.
	for _, a := range append([]netip.Addr{VMEgressGateway}, VMSquidAddresses...) {
		if !VMEgressSubnet.Contains(a) || vmEgressOthers.Contains(a) {
			t.Errorf("%s is outside the egress network or among the addresses of other containers", a)
		}
	}
	if !VMEgressSubnet.Overlaps(vmEgressOthers) || !strings.Contains(o, "ip_range: "+vmEgressOthers.String()+"\n") {
		t.Errorf("the override does not keep other containers in %s:\n%s", vmEgressOthers, o)
	}
}

// In the proxy VM the first Squid has its own configuration, whose last listener its health check asks, and every
// listener that the relay or a forwarder reaches is published on the guest's loopback, and no other port.
func TestVMComposeFirstSquid(t *testing.T) {
	_, first, _ := strings.Cut(VMComposeOverride("emu-proxyvm/squid:loaded"), "\n  proxy:\n")
	first, _, ok := strings.Cut(first, "\n  proxy-2:\n")
	if !ok {
		t.Fatal("the override has no proxy service before proxy-2")
	}
	ls := firstSquidListeners()
	for _, want := range []string{fmt.Sprintf("EMU_PROBE_PORT: %q\n", strconv.Itoa(ls[len(ls)-1].Port)),
		"- ${EMU_PROXY_DIR}/" + VMSquidConfFiles[0] + ":/etc/squid/squid.conf:ro"} {
		if !strings.Contains(first+"\n", want) {
			t.Errorf("proxy lacks %q:\n%s", want, first)
		}
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	stack, _, _ := strings.Cut(string(b), "\n  goproxy:\n    image:")
	// compose adds the override's ports to the service's.
	got := append(publishedPorts(t, stack), publishedPorts(t, first)...)
	var want []int
	for _, l := range ls {
		if l != listenerLLM && l != listenerDev && l != listenerGoProxy {
			want = append(want, l.Port)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the guest publishes %v, want %v", got, want)
	}
}

// The proxy VM's second Squid is compose.yaml's proxy service with its own configuration, log, address and ports, all
// of its listeners published for the relay, and its last listener probed.
func TestVMComposeSecondSquid(t *testing.T) {
	_, second, ok := strings.Cut(VMComposeOverride("emu-proxyvm/squid:loaded"), "\n  proxy-2:\n")
	second, _, _ = strings.Cut(second, "\n  goproxy:\n")
	if !ok {
		t.Fatal("the override has no proxy-2 service")
	}
	ls := secondSquidListeners()
	first, last := ls[0].Port, ls[len(ls)-1].Port
	if len(ls) != last-first+1 {
		t.Errorf("%d listeners in the ports %d-%d", len(ls), first, last)
	}
	for _, want := range []string{"      file: compose.yaml\n      service: proxy\n", "image: emu-proxyvm/squid:loaded\n",
		"    networks: !override\n      egress:\n        ipv4_address: " + VMSquidAddresses[1].String() + "\n",
		fmt.Sprintf("    ports: !override\n      - \"127.0.0.1:%d-%d:%d-%d\"\n", first, last, first, last),
		fmt.Sprintf("EMU_PROBE_PORT: %q\n", strconv.Itoa(last)), "- proxy-2-log:" + AccessLogDir} {
		if !strings.Contains(second+"\n", want) {
			t.Errorf("proxy-2 lacks %q:\n%s", want, second)
		}
	}
	if name := "container_name: ${EMU_OBJECT_PREFIX:-emu-}" + strings.TrimPrefix(VMSquidContainers[1], "emu-") + "\n"; !strings.Contains(second, name) {
		t.Errorf("proxy-2 lacks %q", name)
	}
}

// Every Squid parses the per-session files before the first rereads them: one that is down or refuses them leaves the
// other on the rules it had.
func TestVMReconfigureParsesInEveryLast(t *testing.T) {
	var got []string
	for _, args := range VMReconfigureArgs([]string{"a", "b"}) {
		got = append(got, strings.Join(args, " "))
	}
	if want := []string{"exec a squid -k parse", "exec b squid -k parse", "exec a squid -k reconfigure", "exec b squid -k reconfigure"}; !slices.Equal(got, want) {
		t.Errorf("commands %q, want %q", got, want)
	}
}

// The proxy VM copies the sessions directory's rendered files, not its state or leases.
func TestSessionsFiles(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	var got map[string]string
	if err := SessionsFiles(c, func(f map[string]string) error { got = f; return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[sessionsConf] != renderSessions(nil)[sessionsConf] {
		t.Errorf("no sessions directory: %v", got)
	}
	dir := sessionsDirOf(ProxyDir(c))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{sessionsConf: "conf\n", "vm-slot-2.txt": "a.example\n", sessionsState: "{}\n",
		"vm-slot-2.lease": "{}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := SessionsFiles(c, func(f map[string]string) error { got = f; return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[sessionsConf] != "conf\n" || got["vm-slot-2.txt"] != "a.example\n" {
		t.Errorf("files: %v", got)
	}
}

// The key forwarders run in the proxy VM's network, so its keys listener is published on the guest's loopback, which
// compose.yaml does not do: a Linux host has no use for it there.
func TestVMKeysListenerPublished(t *testing.T) {
	if got := publishedPorts(t, VMComposeOverride("squid:vm")); !slices.Contains(got, SquidPortKeys) {
		t.Errorf("the proxy VM's override publishes %v, without the keys listener %d", got, SquidPortKeys)
	}
}
