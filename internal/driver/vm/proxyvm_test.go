package vm

import (
	"archive/tar"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// The proxy VM's filter lets nothing out of the uplink, opens the relay's egress forward to the Squid containers alone,
// ahead of the loopback's and the containers' accepts, and sends Squid's DNS to the relay (D-462, D-466).
func TestProxyFilterLetsOnlySquidOut(t *testing.T) {
	f := proxyFilter()
	squid := "{ 172.29.254.2, 172.29.254.3 }"
	for _, l := range strings.Split(f, "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, `oifname "en*"`) && strings.HasSuffix(l, "accept") {
			t.Errorf("the uplink lets something out: %q", l)
		}
	}
	port := strconv.Itoa(proxy.VMEgressPort)
	onlySquid := "tcp dport " + port + " ip saddr != " + squid + " drop"
	for _, first := range []string{onlySquid, "tcp dport " + port + " meta nfproto ipv6 drop"} {
		if i := strings.Index(f, first); i < 0 || i > strings.Index(f, `iifname "lo" accept`) || i > strings.Index(f, `iifname != "en*" accept`) {
			t.Errorf("the filter lacks %q ahead of the input chain's accepts:\n%s", first, f)
		}
	}
	for _, want := range []string{
		"destroy table inet emu_guest", `iifname "en*" drop`, `oifname "en*" drop`, "type filter hook forward priority filter - 10; policy accept;",
		"type filter hook output priority filter - 10; policy drop;", "type filter hook input priority filter - 10; policy drop;",
		"ip saddr " + squid + " ip daddr " + proxy.VMEgressGateway.String() + " meta l4proto { tcp, udp } th dport 53 redirect to :5300",
	} {
		if !strings.Contains(f, want) {
			t.Errorf("the filter lacks %q:\n%s", want, f)
		}
	}
}

// One boot's tar holds the compose project, the rendered files and the per-session files under proxy/, the filter,
// the relay and the sshd drop-in, every file 0644; no key or token is in it.
func TestProxyConfigTar(t *testing.T) {
	ps, err := proxy.ParsePools("", "", "")
	if err != nil {
		t.Fatal(err)
	}
	cfg := proxyConfig{compose: "name: emu\n", files: map[string]string{"squid.conf": "http_port 3128\n", "allow-dev.txt": "github.com\n"},
		sessions: map[string]string{"sessions.conf": "# none\n", "vm-slot-2.txt": "a.example\n"}, pools: ps, digest: "abc"}
	b, err := cfg.tar()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	tr := tar.NewReader(b)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if h.Mode != 0o644 {
			t.Errorf("%s has mode %o", h.Name, h.Mode)
		}
		body, _ := io.ReadAll(tr)
		got[h.Name] = string(body)
	}
	want := []string{"compose.vm.yaml", "compose.yaml", "dnsrelay.py", "env", "proxy.nft", "proxy/allow-dev.txt", "proxy/sessions/sessions.conf",
		"proxy/sessions/vm-slot-2.txt", "proxy/squid.conf", "sshd.conf"}
	names := slices.Sorted(func(yield func(string) bool) {
		for n := range got {
			if !yield(n) {
				return
			}
		}
	})
	if !slices.Equal(names, want) {
		t.Fatalf("tar members %q, want %q", names, want)
	}
	if got["proxy/squid.conf"] != "http_port 3128\n" || got["proxy/sessions/vm-slot-2.txt"] != "a.example\n" || got["compose.yaml"] != "name: emu\n" {
		t.Errorf("tar contents: %q", got)
	}
	if !strings.Contains(got["env"], "EMU_PROXY_DIGEST=abc\n") || !strings.Contains(got["env"], "EMU_PROXY_DIR="+proxyGuestDir+"/proxy\n") {
		t.Errorf("env: %s", got["env"])
	}
	if !strings.Contains(got["dnsrelay.py"], `UPSTREAM = ("127.0.0.1", 3129)`) || !strings.Contains(got["dnsrelay.py"], `LISTEN = ("0.0.0.0", 5300)`) {
		t.Errorf("dnsrelay.py: %s", got["dnsrelay.py"])
	}
	if !strings.Contains(got["compose.vm.yaml"], "image: "+proxyGuestTag(roleSquid)) {
		t.Errorf("compose.vm.yaml: %s", got["compose.vm.yaml"])
	}
}

// dnsQuery is a DNS query for name of type qtype with ID 7 and RD set.
func dnsQuery(name string, qtype uint16) []byte {
	q := []byte{0, 7, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, l := range strings.Split(name, ".") {
		q = append(q, byte(len(l)))
		q = append(q, l...)
	}
	return binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(append(q, 0), qtype), dnsClassIN)
}

func rcodeOf(a []byte) int   { return int(binary.BigEndian.Uint16(a[2:4]) & 0xf) }
func answersOf(a []byte) int { return int(binary.BigEndian.Uint16(a[6:8])) }

// The proxy VM's DNS answers A and AAAA with the host's resolver, keeps a name with addresses of the other family a
// name (no data, not missing), refuses every other question and any name that is not a host name, fits every answer in
// one datagram, and does not answer a response.
func TestDNSAnswers(t *testing.T) {
	many := make([]netip.Addr, 60)
	for i := range many {
		many[i] = netip.AddrFrom4([4]byte{192, 0, 2, byte(i + 1)})
	}
	s := &dnsServer{lookup: func(_ context.Context, network, host string) ([]netip.Addr, error) {
		switch {
		case host == "github.com" && network == "ip4":
			return []netip.Addr{netip.MustParseAddr("140.82.121.4"), netip.MustParseAddr("140.82.121.3")}, nil
		case host == "many.example" && network == "ip4":
			return many, nil
		case host == "v6.example" && network == "ip6":
			return []netip.Addr{netip.MustParseAddr("2001:db8::1")}, nil
		case host == "broken.example":
			return nil, &net.DNSError{Err: "server misbehaving", Name: host, IsTemporary: true}
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}}
	tests := []struct {
		name    string
		qtype   uint16
		rcode   int
		answers int
	}{
		{"github.com", dnsTypeA, dnsNoError, 2},
		{"github.com", dnsTypeAAAA, dnsNoError, 0},
		{"v6.example", dnsTypeAAAA, dnsNoError, 1},
		{"v6.example", dnsTypeA, dnsNoError, 0},
		{"missing.example", dnsTypeA, dnsNXDomain, 0},
		{"broken.example", dnsTypeA, dnsServFail, 0},
		{"github.com", 16, dnsRefused, 0},        // TXT
		{"git hub.com", dnsTypeA, dnsRefused, 0}, // not a host name
		{"many.example", dnsTypeA, dnsNoError, (dnsMaxUDP - 12 - len(dnsQuery("many.example", dnsTypeA)) + 12) / 16},
	}
	for _, tc := range tests {
		a := s.answer(dnsQuery(tc.name, tc.qtype))
		if a == nil || rcodeOf(a) != tc.rcode || answersOf(a) != tc.answers || len(a) > dnsMaxUDP {
			t.Errorf("%s type %d: rcode %d, %d answers, %d bytes; want rcode %d, %d answers", tc.name, tc.qtype, rcodeOf(a), answersOf(a), len(a), tc.rcode, tc.answers)
			continue
		}
		if binary.BigEndian.Uint16(a[0:2]) != 7 || binary.BigEndian.Uint16(a[2:4])&dnsQR == 0 {
			t.Errorf("%s: the answer's ID or QR flag", tc.name)
		}
	}
	resp := dnsQuery("github.com", dnsTypeA)
	resp[2] |= 0x80
	if s.answer(resp) != nil || s.answer([]byte{1, 2, 3}) != nil {
		t.Error("a response or a short message got an answer")
	}

	// Over a connection, as the relay asks: one length-prefixed question, one length-prefixed answer.
	c1, c2 := net.Pipe()
	go s.serveConn(c2)
	q := dnsQuery("github.com", dnsTypeA)
	if _, err := c1.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...)); err != nil {
		t.Fatal(err)
	}
	var l [2]byte
	if _, err := io.ReadFull(c1, l[:]); err != nil {
		t.Fatal(err)
	}
	a := make([]byte, binary.BigEndian.Uint16(l[:]))
	if _, err := io.ReadFull(c1, a); err != nil || answersOf(a) != 2 {
		t.Errorf("over the connection: %v, %d answers", err, answersOf(a))
	}
	_ = c1.Close()
}

// A service image's copy is identified by its layers, whatever manifest the save and load wrote.
func TestLayersDigest(t *testing.T) {
	l := `["sha256:` + strings.Repeat("a", 64) + `","sha256:` + strings.Repeat("b", 64) + `"]`
	d, err := layersDigest(l)
	if err != nil || !strings.HasPrefix(d, "sha256:") {
		t.Fatalf("%q, %v", d, err)
	}
	if d2, _ := layersDigest(`["sha256:` + strings.Repeat("b", 64) + `","sha256:` + strings.Repeat("a", 64) + `"]`); d2 == d {
		t.Error("the layers' order does not count")
	}
	// A pulled image's record takes its layers from its config's diff_ids: the guest's copy, inspected after the load,
	// must give the same digest, or every boot would refuse the copy.
	pulled := pulledProxyImage(roleSquid, registry.Image{DiffIDs: []string{"sha256:" + strings.Repeat("a", 64), "sha256:" + strings.Repeat("b", 64)}})
	if pulled.Layers != d {
		t.Errorf("a pulled image's layers %s, the guest's inspect gives %s", pulled.Layers, d)
	}
	for _, bad := range []string{"", "null", "[]", `["sha256:xyz"]`, `{"a":1}`} {
		if _, err := layersDigest(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	a := proxyImages{{Role: roleSquid, Host: "sha256:1", Layers: d}, {Role: roleGoProxy, Host: "sha256:2", Layers: d}}
	b := slices.Clone(a)
	b[1].Guest = "sha256:9"
	if !a.sameHost(b) {
		t.Error("a guest ID changes the host images")
	}
	b[1].Host = "sha256:3"
	if a.sameHost(b) || a.sameHost(a[:1]) {
		t.Error("another host image, or one fewer, is the same")
	}
}

// emu denied does not show the supervisor's health probe, which Squid denies every 10 s, and shows every other line:
// a session's denials, look-alike hosts, and the probe's host in another field or on another listener.
func TestProxyVMLogDropsTheHealthProbes(t *testing.T) {
	probe, second := strconv.Itoa(proxy.VMHealthPorts()[0]), strconv.Itoa(proxy.VMHealthPorts()[1])
	line := func(method, url, user, port string) string {
		return "1700000000.000 0 172.29.254.1 TCP_DENIED/403 0 " + method + " " + url + " " + user + " HIER_NONE/- - " + port + "\n"
	}
	for _, tc := range []struct {
		name, line string
		dropped    bool
	}{
		{"the probe", line("CONNECT", healthProbeHost, "-", probe), true},
		{"the probe, no trailing newline", strings.TrimSuffix(line("CONNECT", healthProbeHost, "-", probe), "\n"), true},
		{"the second Squid's probe", line("CONNECT", healthProbeHost, "-", second), true},
		{"a session's denial", line("CONNECT", "example.com:443", "-", probe), false},
		{"a GET denial", line("GET", "http://example.com/", "-", "3141"), false},
		{"another port of the host", line("CONNECT", "emu-health.invalid:8443", "-", probe), false},
		{"another .invalid host", line("CONNECT", "emu-health2.invalid:443", "-", probe), false},
		{"a longer name ending in it", line("CONNECT", "x.emu-health.invalid:443", "-", probe), false},
		{"the host in the user field", line("CONNECT", "example.com:443", healthProbeHost, probe), false},
		{"the host in a GET's URL", line("GET", "http://example.com/?"+healthProbeHost, "-", probe), false},
		{"the probe's request on another listener", line("CONNECT", healthProbeHost, "-", "3141"), false},
		{"a line cut short", "1700000000.000 0 172.29.254.1 TCP_DENIED/403 0 CONNECT " + healthProbeHost + "\n", false},
	} {
		want := tc.line
		if tc.dropped {
			want = ""
		}
		kept := line("CONNECT", "kept.example:443", "-", "3141")
		in, out := kept+tc.line, kept+want
		if strings.HasSuffix(tc.line, "\n") { // a line without its newline can only be the log's last
			in, out = in+kept, out+kept
		}
		if got := string(withoutProbes(in)); got != out {
			t.Errorf("%s: withoutProbes = %q, want %q", tc.name, got, out)
		}
	}
}

// The proxy VM's log read succeeds with no output when grep matched nothing, and fails with docker's reason when the
// proxy container is missing or the daemon fails, both of which exit 1 too: only grep's no-match is an empty log.
func TestEmptyOnNoMatch(t *testing.T) {
	for _, tc := range []struct {
		name, cmd, out, stderr string
		status                 int
	}{
		{"matches", `printf 'a\nb\n'`, "a\nb\n", "", 0},
		{"no match", `sh -c 'exit 1'`, "", "", 0},
		{"no such container", `sh -c 'echo "Error response from daemon: No such container: emu-proxy" >&2; exit 1'`, "",
			"Error response from daemon: No such container: emu-proxy\n", 1},
		{"daemon down", `sh -c 'echo "Cannot connect to the Docker daemon" >&2; exit 1'`, "", "Cannot connect to the Docker daemon\n", 1},
		{"grep's own error", `sh -c 'echo "grep: access.log: Permission denied" >&2; exit 2'`, "", "grep: access.log: Permission denied\n", 2},
		{"docker exec failing", `sh -c 'exit 126'`, "", "", 126},
	} {
		cmd := exec.Command("/bin/sh", "-c", emptyOnNoMatch(tc.cmd))
		var out, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &stderr
		err := cmd.Run()
		status := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			status = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if status != tc.status || out.String() != tc.out || stderr.String() != tc.stderr {
			t.Errorf("%s: status %d, stdout %q, stderr %q; want %d, %q, %q", tc.name, status, out.String(), stderr.String(), tc.status, tc.out, tc.stderr)
		}
	}
}

// The proxy VM's log is both Squids'. A Squid without a match adds nothing, and either one's unreadable log fails the
// read.
func TestReadSquidLogs(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second string
		out           string
		ok            bool
	}{
		{"both", "echo a", "echo b", "a\nb\n", true},
		{"no match in the first", "sh -c 'exit 1'", "echo b", "b\n", true},
		{"no match in the second", "echo a", "sh -c 'exit 1'", "a\n", true},
		{"the first is missing", "sh -c 'echo gone >&2; exit 1'", "echo b", "", false},
		{"the second is missing", "echo a", "sh -c 'echo gone >&2; exit 1'", "a\n", false},
	} {
		read := readSquidLogs(func(c string) string {
			return map[string]string{"emu-proxy": tc.first, "emu-proxy-2": tc.second}[c]
		})
		out, err := exec.Command("/bin/sh", "-c", read).Output()
		if string(out) != tc.out || (err == nil) != tc.ok {
			t.Errorf("%s: %q, %v; want %q, ok %v", tc.name, out, err, tc.out, tc.ok)
		}
	}
}

// A Linux VM session's tunnel ends every forward to the proxy on the proxy VM relay's socket for the slot's listener of
// its profile and class (D-463), its key forwarder's and MCP gateway's on their own sockets, and a verify run's on the
// slot's verify listener; none on a host TCP port. The registry proxy's port with GitHub is a dev session's alone
// (D-711): an llm session with llm_registry and a verify run get the other.
func TestLinuxTunnelModeUsesRelaySockets(t *testing.T) {
	c := &config.Config{TmpDir: "/t/tmp", StateDir: "/t/state"}
	d := NewLinux(c)
	pv := d.proxyVM()
	s := &session{d: d, slot: slot{pool: &linuxSlots, n: 1}, keys: &keyProc{sock: "/t/keys/keyproxy.sock"}, mcp: &mcpProc{sock: "/t/mcp/mcpgw.sock"},
		p: sessionPlan{net: proxy.NetDev, class: proxy.ClassOf(tool.ToolClaude, true)}}
	m := s.tunnelMode()
	if want := guestPort + ":" + pv.sock(proxy.VMListener(3, proxy.NetDev, proxy.ClassOf(tool.ToolClaude, true)).Port); m.forward != want {
		t.Errorf("forward %q, want %q", m.forward, want)
	}
	if m.goproxy != guestGoProxy+":"+pv.sock(goproxy.GitHubPort) || m.keys != keyForward("/t/keys/keyproxy.sock") || m.mcp != mcpForward("/t/mcp/mcpgw.sock") {
		t.Errorf("forwards %+v", m)
	}
	for _, f := range []string{m.forward, m.goproxy} {
		if !strings.Contains(f, ":/t/tmp/proxyvm/l-") {
			t.Errorf("%q does not end on the relay's sockets", f)
		}
	}
	s.p.net, s.keys, s.mcp = proxy.NetLLM, nil, nil
	if m := s.tunnelMode(); m.goproxy != "" || m.keys != "" || m.mcp != "" {
		t.Errorf("an llm session without sidecars: %+v", m)
	}
	s.p.llmRegistry = true
	if m := s.tunnelMode(); m.goproxy != guestGoProxy+":"+pv.sock(goproxy.Port) || m.mirror != "" ||
		m.forward != guestPort+":"+pv.sock(proxy.VMListener(3, proxy.NetLLM, s.p.class).Port) {
		t.Errorf("an llm session with llm_registry: %+v; want the llm listener and the registry proxy's port without GitHub", m)
	}
	s.p.llmRegistry = false
	s.p.registryOnly, s.p.hosts = true, []proxy.Host{"a.example"}
	m = s.tunnelMode()
	if m.forward != guestPort+":"+pv.sock(proxy.VMVerifyListener(3).Port) || m.goproxy != guestGoProxy+":"+pv.sock(goproxy.Port) {
		t.Errorf("a verify run with hosts: %+v", m)
	}
	s.p.hosts = nil
	if m := s.tunnelMode(); m.forward != guestGoProxy+":"+pv.sock(goproxy.Port) || m.goproxy != "" {
		t.Errorf("a verify run: %+v; want the registry proxy's port without GitHub", m)
	}
}

// The relay's ssh forwards host sockets to the guest and the guest's DNS port to the host, and runs no command; a
// sidecar's forwards its socket and runs its container.
func TestSSHArgsLocalForwards(t *testing.T) {
	a := sshArgs(login{user: "admin", key: "/k"}, "/kh", "192.168.64.9", sshMode{local: []string{"/s/l-3172.sock:127.0.0.1:3172"},
		remote: []string{"127.0.0.1:3129:/s/dns.sock"}}, "")
	joined := strings.Join(a, " ")
	for _, want := range []string{"-o StreamLocalBindUnlink=yes", "-o StreamLocalBindMask=0177", "-N", "-L /s/l-3172.sock:127.0.0.1:3172",
		"-R 127.0.0.1:3129:/s/dns.sock", "-o ExitOnForwardFailure=yes"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the relay's ssh lacks %q: %s", want, joined)
		}
	}
	if a[len(a)-1] != "192.168.64.9" {
		t.Errorf("the relay runs a command: %q", a[len(a)-1])
	}
	a = sshArgs(login{user: "admin", key: "/k"}, "/kh", "192.168.64.9", sshMode{local: []string{"/s/k.sock:/run/emu-proxy/keys-1/keyproxy.sock"}}, "run it")
	if slices.Contains(a, "-N") || a[len(a)-1] != "run it" || !slices.Contains(a, "-L") {
		t.Errorf("a sidecar's ssh: %q", a)
	}
}

// A process holds the use lock shared for its sessions; the supervisor sees it used from its own descriptor, and an
// exclusive hold (an idle stop under way) makes a session wait.
func TestProxyVMUseLock(t *testing.T) {
	releaseUseForTest(t)
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	p := NewLinux(c).proxyVM()
	if busy, _, err := p.used(false); err != nil || busy {
		t.Fatalf("unused: %v, %v", busy, err)
	}
	if err := p.use(context.Background()); err != nil {
		t.Fatal(err)
	}
	if busy, _, err := p.used(true); err != nil || !busy {
		t.Fatalf("used by this process: %v, %v", busy, err)
	}
	releaseUseForTest(t)
	busy, hold, err := p.used(true)
	if err != nil || busy || hold == nil {
		t.Fatalf("after the release: %v, %v, %v", busy, hold, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := p.use(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a session while an idle stop holds the lock: %v", err)
	}
	_ = hold.Close()
	if err := p.use(context.Background()); err != nil {
		t.Errorf("once the supervisor is gone: %v", err)
	}
	releaseUseForTest(t)
}

func releaseUseForTest(t *testing.T) {
	t.Helper()
	releaseUse()
}

// standIn is a proxy VM whose supervisor is this process: it holds the run lock, publishes ready states and lets the
// lock go on the SIGTERM stop sends.
type standIn struct {
	p      proxyVM
	mu     sync.Mutex
	lock   *os.File
	boots  int
	stopCh chan os.Signal
	stops  atomic.Int32
}

// newStandIn runs a supervisor that published digest, on a policy of the shipped assets allowing old.example.com.
func newStandIn(t *testing.T, digest func(current string) string) *standIn {
	t.Helper()
	releaseUseForTest(t)
	t.Cleanup(func() { releaseUseForTest(t) })
	root := t.TempDir()
	if err := os.CopyFS(root, shipped.Assets); err != nil {
		t.Fatal(err)
	}
	c := &config.Config{Root: root, StateDir: t.TempDir(), TmpDir: t.TempDir(), ConfigDir: t.TempDir()}
	writeFile(t, filepath.Join(c.ConfigDir, "policy.toml"), "allow_dev = [\"old.example.com\"]\n")
	d := NewLinux(c)
	d.fx.clk = newAutoClock()
	s := &standIn{p: d.proxyVM(), stopCh: make(chan os.Signal, 1)}
	if err := os.MkdirAll(s.p.dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, s.p.sshSock(), "")
	signal.Notify(s.stopCh, syscall.SIGTERM)
	done := make(chan struct{})
	t.Cleanup(func() {
		signal.Stop(s.stopCh)
		close(done)
		s.release()
	})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-s.stopCh:
				s.stops.Add(1)
				s.release()
			}
		}
	}()
	current, err := s.p.policyDigest()
	if err != nil {
		t.Fatal(err)
	}
	s.boot(t, digest(current))
	old := spawnProxyVM
	t.Cleanup(func() { spawnProxyVM = old })
	spawnProxyVM = func(p proxyVM) error {
		now, err := p.policyDigest()
		if err != nil {
			return err
		}
		s.boot(t, now)
		return nil
	}
	return s
}

func (s *standIn) boot(t *testing.T, digest string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, free, err := slotfile.TryLock(s.p.runLock())
	if err != nil || !free {
		t.Error("the run lock is held: ", free, err)
		return
	}
	s.lock, s.boots = lock, s.boots+1
	if err := s.p.writeState(proxyState{Boot: s.boots, Ready: true, Digest: digest}); err != nil {
		t.Error(err)
	}
}

func (s *standIn) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock != nil {
		_ = s.lock.Close()
		s.lock = nil
	}
}

func asIs(current string) string { return current }

// A new start restarts an unused proxy VM whose allowlist differs from the policy's, one with no digest (an older
// emu's) included; a current one is joined.
func TestEnsureCurrentReplacesAStaleProxyVM(t *testing.T) {
	for _, tc := range []struct {
		name    string
		digest  func(string) string
		restart int32
	}{
		{"current", asIs, 0},
		{"older", func(string) string { return "0123456789abcdef" }, 1},
		{"no digest", func(string) string { return "" }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStandIn(t, tc.digest)
			want, err := s.p.policyDigest()
			if err != nil {
				t.Fatal(err)
			}
			st, err := s.p.ensureCurrent(context.Background())
			if err != nil || !st.Ready || st.Digest != want {
				t.Errorf("ensureCurrent: %+v, %v", st, err)
			}
			if got := s.stops.Load(); got != tc.restart {
				t.Errorf("%d restarts, want %d", got, tc.restart)
			}
		})
	}
}

// A policy change while another process uses the proxy VM refuses the new start and leaves the running sessions alone:
// their restarts still join it.
func TestEnsureCurrentRefusesAStaleProxyVMInUse(t *testing.T) {
	s := newStandIn(t, asIs)
	other, _, err := slotfile.TryLock(s.p.useLock())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	if err := syscall.Flock(int(other.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(s.p.d.c.ConfigDir, "policy.toml"), "")
	var ref sys.Refusal
	if _, err := s.p.ensureCurrent(context.Background()); !errors.As(err, &ref) || ref.Try != "emu reload" {
		t.Errorf("ensureCurrent: %v; want a refusal naming emu reload", err)
	}
	if st, err := s.p.ensure(context.Background()); err != nil || !st.Ready {
		t.Errorf("a running session's ensure: %+v, %v", st, err)
	}
	if got := s.stops.Load(); got != 0 {
		t.Errorf("%d signals sent to a proxy VM in use", got)
	}
}

// Starts take turns: one waits while another holds the start lock.
func TestEnsureCurrentWaitsForTheStartLock(t *testing.T) {
	s := newStandIn(t, asIs)
	held, free, err := slotfile.TryLock(s.p.startLock())
	if err != nil || !free {
		t.Fatal(free, err)
	}
	defer func() { _ = held.Close() }()
	s.p.d.fx.clk = realClock{}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.p.ensureCurrent(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ensureCurrent with the start lock held: %v", err)
	}
}

// bootingProxy is a proxy VM boot whose setup has just copied the per-session files, holding slot 0's host, into the
// guest: the state is not ready. Its guest's commands run through run, which is given the tar on stdin.
func bootingProxy(t *testing.T, run func(tar map[string]string) error) *proxyBoot {
	t.Helper()
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	p := NewLinux(c).proxyVM()
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	holdRunLock(t, p)
	if err := p.writeState(proxyState{Boot: 2}); err != nil {
		t.Fatal(err)
	}
	noop := func(context.Context, map[string]string) error { return nil }
	if err := proxy.StartSlotHosts(context.Background(), c, proxy.SlotLease{Slot: 0}, []proxy.Host{"only-a.example.com"}, noop); err != nil {
		t.Fatal(err)
	}
	r := runnerFunc(func(_ context.Context, _ string, _ []string, in cmdIO) error {
		got := map[string]string{}
		tr := tar.NewReader(in.stdin)
		for h, err := tr.Next(); err != io.EOF; h, err = tr.Next() {
			if err != nil {
				return err
			}
			b, err := io.ReadAll(tr)
			if err != nil {
				return err
			}
			got[h.Name] = string(b)
		}
		return run(got)
	})
	b := &proxyBoot{p: p, g: guest{r: r}, digest: "abc"}
	if err := proxy.SessionsFiles(c, func(files map[string]string) error { b.sessions = files; return nil }); err != nil {
		t.Fatal(err)
	}
	return b
}

// A session that ends, or starts, while the proxy VM boots changes the files after the guest's copy and sends nothing
// itself; announce sends them, under the sessions lock, before the state is ready. Unchanged files send nothing, and a
// boot that cannot send them is not ready.
func TestAnnounce(t *testing.T) {
	failed := errors.New("squid said no")
	for _, tc := range []struct {
		name   string
		change func(p proxyVM) error
		runErr error
		sends  int
		conf   []string // substrings of the sent sessions.conf
		gone   string
	}{
		{name: "unchanged"},
		{name: "a session ended", change: func(p proxyVM) error {
			return proxy.EndSlotHosts(context.Background(), p.d.c, 0, p.reconfigure)
		}, sends: 1, gone: "vm-slot-0"},
		{name: "a session started", change: func(p proxyVM) error {
			return proxy.StartSlotHosts(context.Background(), p.d.c, proxy.SlotLease{Slot: 1}, []proxy.Host{"b.example.com"}, p.reconfigure)
		}, sends: 1, conf: []string{"vm-slot-0", "vm-slot-1"}},
		{name: "the send fails", change: func(p proxyVM) error {
			return proxy.EndSlotHosts(context.Background(), p.d.c, 0, p.reconfigure)
		}, runErr: failed, sends: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent []map[string]string
			var b *proxyBoot
			b = bootingProxy(t, func(files map[string]string) error {
				sent = append(sent, files)
				if st, err := b.p.readState(); err != nil || st.Ready {
					t.Errorf("ready while the files are sent: %+v, %v", st, err)
				}
				if release, err := b.p.d.c.TryLockFile("proxy-sessions"); !errors.Is(err, config.ErrLockBusy) {
					t.Errorf("sent without the sessions lock: %v", err)
					if err == nil {
						release()
					}
				}
				return tc.runErr
			})
			if tc.change != nil {
				if err := tc.change(b.p); err != nil {
					t.Fatal(err)
				}
			}
			err := b.announce(context.Background(), 2)
			if (err != nil) != (tc.runErr != nil) {
				t.Errorf("announce: %v", err)
			}
			st, _ := b.p.readState()
			if ready := tc.runErr == nil; st.Ready != ready || ready && st.Digest != "abc" {
				t.Errorf("state %+v, want ready %v", st, ready)
			}
			if len(sent) != tc.sends {
				t.Fatalf("%d sends, want %d", len(sent), tc.sends)
			}
			if tc.sends == 0 {
				return
			}
			conf := sent[0]["sessions.conf"]
			for _, want := range tc.conf {
				if !strings.Contains(conf, want) {
					t.Errorf("sessions.conf lacks %q:\n%s", want, conf)
				}
			}
			if tc.gone != "" && strings.Contains(conf, tc.gone) {
				t.Errorf("sessions.conf still names %q:\n%s", tc.gone, conf)
			}
		})
	}
}

// A supervisor whose proxy VM cannot boot (no Linux golden) and that nobody uses gives up at once, says why in its state
// and leaves the run lock free; a session's ensure then reports that failure instead of waiting out its limit.
func TestProxyVMRefusesWithoutSetup(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // vm_dir's default is under it
	releaseUseForTest(t)
	t.Cleanup(func() { releaseUseForTest(t) })
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir(), ConfigDir: t.TempDir()}
	d := NewLinux(c)
	d.fx.clk = newAutoClock()
	p := d.proxyVM()
	if err := p.serve(context.Background(), time.Minute); err == nil || !strings.Contains(err.Error(), "no Linux golden image in ") {
		t.Fatalf("serve: %v", err)
	}
	st, up, err := p.status()
	if err != nil || up || st.Ready || !strings.Contains(st.Error, "no Linux golden image in ") {
		t.Errorf("after the refusal: %+v, running %v, %v", st, up, err)
	}
	old := spawnProxyVM
	t.Cleanup(func() { spawnProxyVM = old })
	spawns := 0
	spawnProxyVM = func(p proxyVM) error {
		spawns++
		return p.writeState(proxyState{Error: "the Linux VM route is not set up"})
	}
	if _, err := p.ensure(context.Background()); err == nil || !strings.Contains(err.Error(), "the Linux VM route is not set up") || spawns != 2 {
		t.Errorf("ensure: %v after %d spawns", err, spawns)
	}
}

// A supervisor that never runs (its start fails silently, or it dies before writing its state) leaves ensure a reason
// that says so and where it looked, not "no reason recorded" beside a log that does not exist.
func TestProxyVMEnsureNamesASupervisorThatNeverRan(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // vm_dir's default is under it
	releaseUseForTest(t)
	t.Cleanup(func() { releaseUseForTest(t) })
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir(), ConfigDir: t.TempDir()}
	d := NewLinux(c)
	d.fx.clk = newAutoClock()
	p := d.proxyVM()
	old := spawnProxyVM
	t.Cleanup(func() { spawnProxyVM = old })
	spawnProxyVM = func(proxyVM) error { return nil }
	_, err := p.ensure(context.Background())
	if err == nil || !strings.Contains(err.Error(), "never started: no "+p.stateFile()+" and no log "+p.logFile()) {
		t.Errorf("no supervisor, no log: %v", err)
	}
	writeFile(t, p.logFile(), "emu: cannot open the policy\n")
	if _, err := p.ensure(context.Background()); err == nil || !strings.Contains(err.Error(), "never wrote "+p.stateFile()) ||
		!strings.Contains(err.Error(), "its log: "+p.logFile()) {
		t.Errorf("no supervisor state, a log: %v", err)
	}
}

// A proxy VM counts against the memory cap, and holds neither the vm-pf rules up nor a session clone back
// from the reaper (D-464, D-565).
func TestProxySlotsAccounting(t *testing.T) {
	host := t.TempDir()
	s, why, err := proxySlots.tryMem(host, "proxy VM of instance t", memCap{limit: 8, mine: 2})
	if err != nil || why != "" {
		t.Fatal(why, err)
	}
	defer s.release()
	if _, why, _ := linuxSlots.tryMem(host, "app session", memCap{limit: 3, mine: 2}); !strings.Contains(why, "proxy VM of instance t, 2 GiB") {
		t.Errorf("a session over the cap with the proxy VM: %q", why)
	}
	if idle, err := othersIdle(host, ""); err != nil || !idle {
		t.Errorf("vm-pf held up by the proxy VM, which has no network device: idle %v, %v", idle, err)
	}
	if idle, err := sessionsIdle(host); err != nil || !idle {
		t.Errorf("the reaper's clone check with only the proxy VM: idle %v, %v", idle, err)
	}
}

// The proxy VM's state files live in the instance's state directory, its sockets in a short directory under EMU_TMP.
func TestProxyVMPaths(t *testing.T) {
	c := &config.Config{StateDir: "/s", TmpDir: "/t"}
	p := NewLinux(c).proxyVM()
	if p.dir() != "/s/vm/proxy" || filepath.Dir(p.sock(3172)) != "/t/proxyvm" || filepath.Base(p.sock(3172)) != "l-3172.sock" {
		t.Errorf("%s %s", p.dir(), p.sock(3172))
	}
	if b := p.bundle("/vm"); filepath.Dir(b) != "/vm/linux-proxy" || !strings.HasSuffix(b, "proxy.bundle") {
		t.Errorf("bundle %s", b)
	}
	if _, err := os.Stat(p.dir()); err == nil {
		t.Error("a path call made a directory")
	}
}

// A VM session counts its proxy VM's memory: one that cannot fit beside it is refused at once, naming the proxy
// VM, and while the proxy VM holds no slot its memory is reserved in every start (D-464).
func TestMemCapCountsTheProxyVM(t *testing.T) {
	c := memCap{limit: 6, mine: 5, proxy: proxyVMMemGB, reserve: proxyVMMemGB}
	if err := c.tooBig(); err == nil || !strings.Contains(err.Error(), "its proxy VM 2 GiB") {
		t.Errorf("5 GiB and the proxy VM under 6: %v", err)
	}
	c = memCap{limit: 8, mine: 4, proxy: proxyVMMemGB, reserve: proxyVMMemGB}
	if err := c.tooBig(); err != nil {
		t.Errorf("4 GiB and the proxy VM under 8: %v", err)
	}
	if _, over := c.over([]string{"other session, 3 GiB"}); !over {
		t.Error("4 + 3 + the reserved 2 GiB fit under 8")
	}
	if _, over := c.over(nil); over {
		t.Error("4 + the reserved 2 GiB do not fit under 8")
	}
	c.reserve = 0 // the proxy VM runs: its own slot's holder line counts it
	if _, over := c.over([]string{"proxy VM of instance t, 2 GiB"}); over {
		t.Error("a running proxy VM counted twice")
	}
	if why := c.full(6, []string{"x, 6 GiB"}); strings.Contains(why, "proxy VM") {
		t.Errorf("no reserve named: %q", why)
	}
}

// A running session's watch starts a supervisor again unless emu down stopped the proxy VM or one gave up recently.
func TestProxyRespawnable(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		st         proxyState
		down, want bool
	}{
		{proxyState{}, false, true},
		{proxyState{Ended: proxyCrashed, Since: now}, false, true},
		{proxyState{Since: now.Add(-time.Hour)}, true, false},
		{proxyState{Error: "boot failed", Since: now.Add(-time.Minute)}, false, false},
		{proxyState{Error: "boot failed", Since: now.Add(-proxyRespawnAfter)}, false, true},
	} {
		if got := tc.st.respawnable(tc.down, now); got != tc.want {
			t.Errorf("%+v, down %v: %v", tc.st, tc.down, got)
		}
	}
}

// emu down on an instance that never ran a proxy VM creates nothing; on one that did, it marks it down.
func TestProxyStopForDown(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	p := NewLinux(c).proxyVM()
	if ran, err := p.stop(context.Background(), time.Second, true); err != nil || ran {
		t.Fatalf("no proxy VM: %v, %v", ran, err)
	}
	if exists(p.dir()) {
		t.Error("emu down made the proxy VM's directory")
	}
	if up, err := p.running(); err != nil || up || exists(p.runLock()) {
		t.Errorf("running %v, %v, or a run lock made", up, err)
	}
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := p.writeState(proxyState{Boot: 2, Ready: true}); err != nil {
		t.Fatal(err)
	}
	if ran, err := p.stop(context.Background(), time.Second, true); err != nil || ran {
		t.Fatalf("a dead supervisor's state: %v, %v", ran, err)
	}
	if !p.isDown() {
		t.Error("emu down left no mark")
	}
}

// The supervisor's health check stops the proxy VM only after proxyHealthMisses unanswered probes in a row, probes at
// most every proxyHealthEvery, and an answer resets the count.
func TestProxyHealthDead(t *testing.T) {
	answers := []bool{false, false, true, false, false, false}
	probes := 0
	h := proxyHealth{probe: func() bool { probes++; return answers[probes-1] }}
	t0 := time.Unix(1000, 0)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	steps := []struct {
		s    int
		dead bool
	}{
		{0, false},  // miss 1
		{5, false},  // too soon: no probe
		{10, false}, // miss 2
		{20, false}, // answered
		{30, false}, // miss 1
		{40, false}, // miss 2
		{50, true},  // miss 3
	}
	for _, st := range steps {
		if got := h.dead(at(st.s)); got != st.dead {
			t.Fatalf("at %ds: dead %v, want %v", st.s, got, st.dead)
		}
	}
	if probes != len(answers) {
		t.Errorf("%d probes, want %d", probes, len(answers))
	}
}

// The proxy VM is healthy only while both Squids answer through the relay: either one's silence fails the probe.
func TestSquidsAnswerNeedsBoth(t *testing.T) {
	tmp, err := os.MkdirTemp("/tmp", "emu-sock-") // a socket's path has at most 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	p := NewLinux(&config.Config{StateDir: t.TempDir(), TmpDir: tmp}).proxyVM()
	if err := os.MkdirAll(p.sockDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	serve := func(port int) net.Listener {
		l, err := net.Listen("unix", p.sock(port))
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				_, _ = c.Read(make([]byte, 512))
				_, _ = io.WriteString(c, "HTTP/1.1 403 Forbidden\r\n\r\n")
				_ = c.Close()
			}
		}()
		return l
	}
	first, second := serve(3132), serve(3250)
	if !p.squidsAnswer() {
		t.Error("both Squids answer and the probe fails")
	}
	_ = second.Close()
	if p.squidsAnswer() {
		t.Error("the second Squid is down and the probe passes")
	}
	_ = first.Close()
	second = serve(3250)
	defer func() { _ = second.Close() }()
	if p.squidsAnswer() {
		t.Error("the first Squid is down and the probe passes")
	}
}

// The relay's ssh may open more files than its sockets need, where the supervisor started with macOS's soft limit of
// 256. The child test is a process of its own, as the limit is the process's.
func TestRaiseFileLimitReachesChildren(t *testing.T) {
	const child = "EMU_TEST_FILE_LIMIT_CHILD"
	if os.Getenv(child) != "" {
		if err := raiseFileLimit(); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("/bin/sh", "-c", "ulimit -n").Output()
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("limit=%s", out)
		return
	}
	cmd := exec.Command("/bin/sh", "-c", `ulimit -S -n 256 && exec "$0" -test.run='^TestRaiseFileLimitReachesChildren$' -test.v`, os.Args[0])
	cmd.Env = append(os.Environ(), child+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	_, rest, _ := strings.Cut(string(out), "limit=")
	line, _, _ := strings.Cut(rest, "\n")
	if n, err := strconv.Atoi(line); err != nil || n < 4*len(proxy.VMRelayPorts()) {
		t.Errorf("a child of the supervisor may open %q files; the relay alone listens on %d sockets", line, len(proxy.VMRelayPorts()))
	}
}

// The supervisor's log is rotated once it is over its bound.
func TestRotateLog(t *testing.T) {
	log := filepath.Join(t.TempDir(), "serve.log")
	writeFile(t, log, "0123456789")
	rotateLog(log, 10)
	if exists(log + ".1") {
		t.Error("a log at the bound was rotated")
	}
	writeFile(t, log, "0123456789a")
	rotateLog(log, 10)
	if !exists(log+".1") || exists(log) {
		t.Error("a log over the bound was not rotated")
	}
}

// supervisorProcess starts script, which stands for a supervisor, writes a ready state that names it to p, and returns
// once the script has printed its first line.
func supervisorProcess(t *testing.T, p proxyVM, script string) {
	t.Helper()
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", script)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-exited })
	b, err := json.Marshal(proxyState{PID: cmd.Process.Pid, Boot: 1, Ready: true})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, p.stateFile(), string(b))
}

// holdRunLock takes p's run lock, as a supervisor does.
func holdRunLock(t *testing.T, p proxyVM) {
	t.Helper()
	f, free, err := slotfile.TryLock(p.runLock())
	if err != nil || !free {
		t.Fatal(free, err)
	}
	t.Cleanup(func() { _ = f.Close() })
}

// countSpawns replaces the supervisor's start with a counter that fails with err.
func countSpawns(t *testing.T, err error) *int {
	t.Helper()
	old := spawnProxyVM
	t.Cleanup(func() { spawnProxyVM = old })
	spawns := new(int)
	spawnProxyVM = func(proxyVM) error { *spawns++; return err }
	return spawns
}

// stop waits for the supervisor it signalled, not for the run lock, which a session's watch may hand to the next one.
func TestProxyStopReturnsWhenAnotherSupervisorTookOver(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	p := NewLinux(c).proxyVM()
	supervisorProcess(t, p, "echo; exec sleep 60")
	holdRunLock(t, p) // the supervisor a session's watch started
	if ran, err := p.stop(context.Background(), 3*time.Second, false); err != nil || !ran {
		t.Errorf("stop: ran %v, %v", ran, err)
	}
}

// A supervisor that does not exit is reported after the limit.
func TestProxyStopReportsASupervisorThatStays(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	d := NewLinux(c)
	d.fx.clk = newAutoClock()
	p := d.proxyVM()
	supervisorProcess(t, p, `trap "" TERM; echo; exec sleep 5`)
	holdRunLock(t, p)
	if ran, err := p.stop(context.Background(), 3*time.Second, false); !ran || err == nil || !strings.Contains(err.Error(), "did not stop within 3s") {
		t.Errorf("stop: ran %v, %v", ran, err)
	}
}

// The state an earlier supervisor left may name a pid that another process has since taken: stop signals a process only
// when its start time is the recorded one. A state without a start time, an earlier emu's, stops as before.
func TestProxyStopSignalsOnlyTheRecordedSupervisor(t *testing.T) {
	for _, tc := range []struct {
		name    string
		start   func(sys.ProcStart) sys.ProcStart // the state's, from the process's own
		stopped bool
	}{
		{"its own start time", func(s sys.ProcStart) sys.ProcStart { return s }, true},
		{"another start time", func(s sys.ProcStart) sys.ProcStart { return s + 1 }, false},
		{"no start time", func(sys.ProcStart) sys.ProcStart { return 0 }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
			d := NewLinux(c)
			d.fx.clk = newAutoClock()
			p := d.proxyVM()
			supervisorProcess(t, p, "echo; exec sleep 60")
			holdRunLock(t, p)
			st, err := p.readState()
			if err != nil {
				t.Fatal(err)
			}
			started, ok, err := sys.StartOf(st.PID)
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			st.Start = tc.start(started)
			b, err := json.Marshal(st)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, p.stateFile(), string(b))
			// The clock is simulated and the process is real, so the limit is far above what a loaded host needs.
			ran, err := p.stop(context.Background(), time.Hour, false)
			if ran != tc.stopped || (err == nil) != tc.stopped {
				t.Errorf("stop: ran %v, %v", ran, err)
			}
			if now, alive, _ := sys.StartOf(st.PID); (alive && now == started) == tc.stopped {
				t.Errorf("process %d still runs: %v; want %v", st.PID, alive, !tc.stopped)
			}
		})
	}
}

// emu reap clears a dead supervisor's ready state without naming itself in it, so no stop signals the reaper.
func TestReapProxyVMKeepsTheDeadSupervisorsProcess(t *testing.T) {
	d := NewLinux(&config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()})
	p := d.proxyVM()
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, p.stateFile(), `{"pid":12345,"start":7,"boot":2,"ready":true}`)
	if err := d.reapProxyVM(); err != nil {
		t.Fatal(err)
	}
	if st, err := p.readState(); err != nil || st.Ready || st.PID != 12345 || st.Start != 7 || st.Boot != 2 {
		t.Errorf("state %+v, %v; want the dead supervisor's, not ready", st, err)
	}
}

// The supervisor's state records its start time beside its pid.
func TestProxyStateRecordsTheStartTime(t *testing.T) {
	p := NewLinux(&config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}).proxyVM()
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := p.writeState(proxyState{Boot: 1}); err != nil {
		t.Fatal(err)
	}
	want, _, err := sys.StartOf(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if st, err := p.readState(); err != nil || st.PID != os.Getpid() || st.Start != want {
		t.Errorf("state %+v, %v; want pid %d started at %d", st, err, os.Getpid(), want)
	}
}

// After emu down, a running session's watch starts no supervisor.
func TestProxyTickAfterDown(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	d := NewLinux(c)
	s := &session{d: d}
	if err := os.MkdirAll(d.proxyVM().dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	spawns := countSpawns(t, nil)
	if err := d.proxyVM().setDown(); err != nil {
		t.Fatal(err)
	}
	if why := s.proxyTick(""); *spawns != 0 || why != "emu down stopped it" {
		t.Errorf("after emu down: %d spawns, %q", *spawns, why)
	}
	if err := d.proxyVM().clearDown(); err != nil {
		t.Fatal(err)
	}
	s.proxyTick("")
	if *spawns != 1 {
		t.Errorf("without the mark: %d spawns, want 1", *spawns)
	}
}

// A supervisor spawned just before emu down exits before it publishes anything.
func TestProxyServeAfterDown(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // vm_dir's default is under it
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir(), ConfigDir: t.TempDir()}
	p := NewLinux(c).proxyVM()
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := p.setDown(); err != nil {
		t.Fatal(err)
	}
	if err := p.serve(context.Background(), time.Minute); err != nil {
		t.Errorf("serve: %v", err)
	}
	if exists(p.stateFile()) {
		t.Error("serve wrote a state after emu down")
	}
}

// A running session's restarts (ensure) do not undo emu down; a new start does.
func TestProxyStartClearsDown(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // vm_dir's default is under it
	releaseUseForTest(t)
	t.Cleanup(func() { releaseUseForTest(t) })
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir(), ConfigDir: t.TempDir()}
	d := NewLinux(c)
	d.fx.clk = newAutoClock()
	p := d.proxyVM()
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := p.setDown(); err != nil {
		t.Fatal(err)
	}
	spawned := errors.New("spawned")
	spawns := countSpawns(t, spawned)
	var ref sys.Refusal
	if _, err := p.ensure(context.Background()); !errors.As(err, &ref) || ref.Try != "emu up" || *spawns != 0 {
		t.Errorf("ensure after emu down: %v, %d spawns", err, *spawns)
	}
	if err := p.start(context.Background()); !errors.Is(err, spawned) || *spawns != 1 || p.isDown() {
		t.Errorf("start: %v, %d spawns, down %v", err, *spawns, p.isDown())
	}
}
