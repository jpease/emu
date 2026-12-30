//go:build integration

package proxy

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/tool"
)

// vmStack is the proxy VM's compose project with its two Squids, run in this host's Docker.
type vmStack struct {
	t          *testing.T
	dir        string // the rendered files and the compose files
	containers []string
}

// startVMStack starts compose.yaml with the proxy VM's override and the files a boot gives the guest, and waits until
// both Squids are healthy. It differs from the guest's in three ways: the objects have names of the test's own, the
// Squids go out directly by Docker's resolver, as no supervisor answers their DNS or serves their parent, and the Go
// module proxy is left out. compose.yaml's ports have a base of their own, clear of the emu instances that run beside
// the test. The VM listeners keep their container ports, which no other instance publishes.
func startVMStack(t *testing.T) *vmStack {
	t.Helper()
	needDocker(t)
	const prefix, portBase = "emu-proxytest-vm-", 6128
	s := &vmStack{t: t, dir: t.TempDir()}
	for _, c := range VMSquidContainers {
		s.containers = append(s.containers, prefix+strings.TrimPrefix(c, "emu-"))
	}
	if err := os.Chmod(s.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "..")
	in, err := ShippedInputs(root)
	if err != nil {
		t.Fatal(err)
	}
	if in.Pools, err = ParsePools("10.213.64.0/18", "10.213.128.0/18", "10.213.192.0/18"); err != nil {
		t.Fatal(err)
	}
	files, err := RenderProxy(in)
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	image, err := SquidImage(string(compose))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("docker", "pull", "-q", image).CombinedOutput(); err != nil {
		t.Fatalf("pulling %s: %v\n%s", image, err, out)
	}
	env := VMComposeEnv(in.Pools, s.dir, FilesDigest(files), "emu-goproxy:unused", s.dir, "65532:65532") +
		objectPrefixEnv + "=" + prefix + "\n" + composeProjectEnv + "=" + strings.TrimSuffix(prefix, "-") + "\n"
	ports := portEnv(PortsAt(portBase))
	for _, k := range slices.Sorted(maps.Keys(ports)) {
		env += k + "=" + strconv.Itoa(ports[k]) + "\n"
	}
	maps.Copy(files, map[string]string{
		"compose.yaml":    string(compose),
		"compose.vm.yaml": VMComposeOverride(image),
		"compose.it.yaml": "services:\n  proxy:\n    dns: !reset []\n  proxy-2:\n    dns: !reset []\n",
		"env":             env,
	})
	if err := EnsureSessionsConf(s.dir); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(s.dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	project := func(args ...string) ([]byte, error) {
		cmd := exec.Command("docker", append([]string{"compose", "--project-directory", s.dir, "--env-file", filepath.Join(s.dir, "env"),
			"-f", filepath.Join(s.dir, "compose.yaml"), "-f", filepath.Join(s.dir, "compose.vm.yaml"),
			"-f", filepath.Join(s.dir, "compose.it.yaml")}, args...)...)
		// The environment wins over the env file: none of the tests' own instance may reach compose.
		cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
			return strings.HasPrefix(kv, "EMU_") || strings.HasPrefix(kv, "COMPOSE_")
		})
		return cmd.CombinedOutput()
	}
	down := func() { _, _ = project("down", "-v", "--remove-orphans", "--timeout", "5") }
	down()
	t.Cleanup(down)
	if out, err := project("up", "-d", "--wait", "--wait-timeout", "120", "proxy", "proxy-2"); err != nil {
		logs, _ := project("logs", "--tail", "40")
		t.Fatalf("starting the proxy VM's stack: %v\n%s\n%s", err, out, logs)
	}
	return s
}

// docker runs docker with args and returns its output.
func (s *vmStack) docker(args ...string) string {
	s.t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		s.t.Fatalf("docker %q: %v\n%s", args, err, out)
	}
	return string(out)
}

// connect is the status Squid gives a CONNECT to port 443 of host on port, which a VM listener has in its container
// and on the host.
func (s *vmStack) connect(port int, host Host) string {
	out, _ := exec.Command("curl", "-sk", "-m", "20", "-o", "/dev/null", "-w", "%{http_connect}", "-x",
		"http://127.0.0.1:"+strconv.Itoa(port), "https://"+string(host)+"/").Output()
	return strings.TrimSpace(string(out))
}

// The proxy VM's stack on the pinned image: both Squids are healthy, each opens every listener of its configuration and
// skips none, the last slot's listeners serve their own profile and class, a change of the per-session hosts reaches
// both Squids, and the second one's log holds its requests.
func TestVMStackServesTheLastSlot(t *testing.T) {
	s := startVMStack(t)
	for i, c := range s.containers {
		// Inside the container, as Docker accepts a connection to a published port that Squid does not listen on.
		s.docker("exec", c, "bash", "-c", `n=0
for p in $(sed -n 's/^http_port \([0-9]*\) .*/\1/p' /etc/squid/squid.conf); do
	(exec 3<>"/dev/tcp/127.0.0.1/$p") || { echo "nothing listens on $p"; exit 1; }
	n=$((n+1))
done
[ "$n" -eq "$1" ] || { echo "$n listeners, want $1"; exit 1; }`, "bash",
			strconv.Itoa(len([][]Listener{firstSquidListeners(), secondSquidListeners()}[i])))
		log := s.docker("exec", c, "cat", AccessLogDir+"/cache.log")
		if !strings.Contains(log, "Accepting HTTP Socket connections") || strings.Contains(log, "You have too many") {
			t.Errorf("%s: its log must show its listeners and no warning about their number:\n%s", c, log)
		}
	}
	t.Logf("memory with no session:\n%s", s.docker(append([]string{"stats", "--no-stream", "--format", "{{.Name}} {{.MemUsage}}"},
		s.containers...)...))

	last := VMSlots - 1
	claude, shell := ClassOf(tool.ToolClaude, false), ClassOf(tool.ToolShell, false)
	for _, tc := range []struct {
		l    Listener
		host Host
		want string
	}{
		{VMListener(last, NetLLM, claude), "api.anthropic.com", "200"},
		{VMListener(last, NetLLM, claude), "github.com", "403"},
		{VMListener(last, NetLLM, ClassOf(tool.ToolClaude, true)), "api.anthropic.com", "403"},
		{VMListener(last, NetDev, shell), devProbe, "200"},
		{VMListener(last, NetDev, shell), "api.anthropic.com", "403"},
		{VMListener(last, NetDev, shell), "example.com", "403"},
		{VMVerifyListener(last), devProbe, "403"},
	} {
		if got := s.connect(tc.l.Port, tc.host); got != tc.want {
			t.Errorf("%s: CONNECT %s got %q, want %s", tc.l, tc.host, got, tc.want)
		}
	}

	// The first Squid's slot 2 and the second's last one, each with a host of its own.
	st := setSlot(setSlot(nil, 2, []Host{"example.org"}, false), last, []Host{"example.com"}, false)
	if err := writeSessionFiles(sessionsDirOf(s.dir), renderSessions(st)); err != nil {
		t.Fatal(err)
	}
	for _, args := range VMReconfigureArgs(s.containers) {
		s.docker(args...)
	}
	first := VMListener(2, NetDev, shell)
	for _, tc := range []struct {
		l    Listener
		host Host
		want string
	}{
		{first, "example.org", "200"},
		{VMListener(last, NetDev, shell), "example.com", "200"},
		{first, "example.com", "403"},
		{VMListener(last, NetDev, shell), "example.org", "403"},
	} {
		got := s.connect(tc.l.Port, tc.host)
		for deadline := time.Now().Add(20 * time.Second); got != tc.want && time.Now().Before(deadline); got = s.connect(tc.l.Port, tc.host) {
			time.Sleep(500 * time.Millisecond)
		}
		if got != tc.want {
			t.Errorf("%s with a repo's hosts: CONNECT %s got %q, want %s", tc.l, tc.host, got, tc.want)
		}
	}

	denied := ParseLog(s.docker(ReadLogArgs(s.containers[1], AccessLogDir, "TCP_DENIED")...), 1000)
	if !slices.ContainsFunc(denied, func(e LogEntry) bool {
		return e.URL == "example.org:443" && e.Port == VMListener(last, NetDev, shell).Port
	}) {
		t.Errorf("the second Squid's log lacks its refusal of example.org: %+v", denied)
	}
}
