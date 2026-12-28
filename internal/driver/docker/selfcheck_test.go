package docker

import (
	"bufio"
	"errors"
	"io"
	"net"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/tool"
)

func TestSelfCheckArgs(t *testing.T) {
	codex := proxy.ClassOf(tool.ToolCodex, false)
	a := selfCheckArgs("emu-helper-1", "emu-x-net", "emu:latest", proxy.NetLLM, false, codex, nil, "10.0.0.1")
	for _, want := range []string{"--rm", "--read-only", "--user", "emu-x-net", "--entrypoint", "emu:latest", "10.0.0.1",
		"api.openai.com", "http://emu-proxy:3128", "http://emu-proxy:3129", "http://emu-proxy:3130",
		"api.openai.com=200", "github.com=403", "api.anthropic.com=403", "generativelanguage.googleapis.com=403",
		"http://emu-goproxy:3150/sumdb/sum.golang.org/supported=000"} {
		if !slices.Contains(a, want) {
			t.Errorf("args lack %q: %v", want, a)
		}
	}
	if slices.Contains(a, "-v") || slices.Contains(a, "none") {
		t.Errorf("the check must have no volumes and sit on the session network: %v", a)
	}
	if i := slices.Index(a, "--network"); a[i+1] != "emu-x-net" {
		t.Errorf("network = %q", a[i+1])
	}
	// After the script: gateway, own, other, keys listener, the probe host, the Go module proxy's probe, then the
	// per-host checks.
	d := selfCheckArgs("n", "net", "img", proxy.NetDev, true, proxy.ClassOf(tool.ToolClaude, true), nil, "10.0.0.1")
	i := slices.Index(d, "emu")
	want := []string{"10.0.0.1", "http://emu-proxy:3129", "http://emu-proxy:3128", "http://emu-proxy:3130", "api.anthropic.com",
		"http://emu-goproxy:3150/sumdb/sum.golang.org/supported=200",
		"static.rust-lang.org=200", "api.anthropic.com=403", "example.invalid=403", "console.anthropic.com=403", "platform.claude.com=403", "claude.ai=403",
		"api.openai.com=403",
		"generativelanguage.googleapis.com=403"}
	if got := d[i+1:]; !slices.Equal(got, want) {
		t.Errorf("held claude dev check args = %q, want %q", got, want)
	}
	// shell probes the foreign listeners with Anthropic's API host and passes no vendor host.
	s := selfCheckArgs("n", "net", "img", proxy.NetLLM, false, proxy.ClassOf(tool.ToolShell, false), nil, "10.0.0.1")
	if !slices.Contains(s, "api.anthropic.com") || slices.ContainsFunc(s, func(a string) bool { return strings.HasSuffix(a, "=200") }) {
		t.Errorf("shell llm check args = %q", s)
	}
	// With llm_registry the registry proxy must answer, and GitHub is refused as without it.
	r := selfCheckArgs("n", "net", "img", proxy.NetLLM, true, proxy.ClassOf(tool.ToolShell, false), nil, "10.0.0.1")
	if !slices.Contains(r, "http://emu-goproxy:3150/sumdb/sum.golang.org/supported=200") || !slices.Contains(r, "github.com=403") {
		t.Errorf("shell llm check args with the registry proxy = %q", r)
	}
}

func TestSelfCheckScriptCountsMatch(t *testing.T) {
	// Every fixed ok line in the script is one confinementVerdict expects; the loop prints one per check.
	if n := strings.Count(selfCheckScript, "ok \""); n != selfCheckFixed+1 {
		t.Errorf("script has %d ok lines, want %d fixed and one in the loop", n, selfCheckFixed)
	}
	checks := proxy.SelfChecks(proxy.NetLLM, proxy.ClassOf(tool.ToolClaude, false), nil)
	if selfCheckLines(checks) != selfCheckFixed+len(checks) {
		t.Error("selfCheckLines must count every check")
	}
}

func okLines(n int) string { return strings.Repeat("self-check ok: x\n", n) }

func TestConfinementVerdict(t *testing.T) {
	exit1 := errors.New("exit status 1")
	claude := proxy.ClassOf(tool.ToolClaude, false)
	for _, c := range []struct {
		name    string
		out     string
		err     error
		want    int
		wantErr string // "" = accepted
	}{
		{"all ok", okLines(9), nil, 9, ""},
		{"a failure", okLines(5) + "self-check FAIL: external DNS answered\n", exit1, 9, "external DNS answered"},
		{"fail beats exit zero", okLines(9) + "self-check FAIL: x\n", nil, 9, "self-check failed"},
		{"docker could not run it", "docker: Error response\n", exit1, 9, "did not complete"},
		{"truncated output", okLines(3), nil, 9, "3 of 9"},
		{"exit error with all lines", okLines(9), exit1, 9, "did not complete"},
	} {
		err := confinementVerdict(c.out, c.err, proxy.NetLLM, claude, c.want)
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%s: err = %v, want %q", c.name, err, c.wantErr)
		case err != nil && (!strings.Contains(err.Error(), "emu doctor") || !strings.Contains(err.Error(), "nothing ran") ||
			!strings.Contains(err.Error(), "for claude sessions")):
			t.Errorf("%s: refusal does not name emu doctor and the class: %v", c.name, err)
		}
	}
}

func TestRunSelfCheckRefusesOnFakeDocker(t *testing.T) {
	var got []string
	claude := proxy.ClassOf(tool.ToolClaude, false)
	bad := func(args []string) (string, error) {
		got = args
		return okLines(4) + "self-check FAIL: direct 1.1.1.1:443 connected\n", errors.New("exit status 1")
	}
	err := runSelfCheck(bad, "emu-x-net", "emu:latest", proxy.NetDev, true, claude, nil, "10.1.2.1")
	if err == nil || !strings.Contains(err.Error(), "direct 1.1.1.1:443 connected") {
		t.Fatalf("err = %v", err)
	}
	if !slices.Contains(got, "emu-x-net") {
		t.Errorf("fake docker got %v", got)
	}
	n := selfCheckLines(proxy.SelfChecks(proxy.NetDev, claude, nil))
	good := func([]string) (string, error) { return okLines(n), nil }
	if err := runSelfCheck(good, "emu-x-net", "emu:latest", proxy.NetDev, true, claude, nil, "10.1.2.1"); err != nil {
		t.Errorf("passing check refused: %v", err)
	}
	short := func([]string) (string, error) { return okLines(n - 1), nil }
	if err := runSelfCheck(short, "emu-x-net", "emu:latest", proxy.NetDev, true, claude, nil, "10.1.2.1"); err == nil {
		t.Error("a check missing one host passed")
	}
}

func TestGatewayOf(t *testing.T) {
	if g, err := gatewayOf("172.30.4.16/28\n"); err != nil || g != "172.30.4.17" {
		t.Errorf("gatewayOf = %q, %v", g, err)
	}
	if _, err := gatewayOf("bogus"); err == nil {
		t.Error("bad subnet accepted")
	}
}

// connect prints the status the listener gives a CONNECT, and nothing when it closes the connection, never answers
// or is not there: the checks compare it with the status each profile must get.
func TestSelfCheckConnectReportsTheListenersStatus(t *testing.T) {
	if _, err := exec.LookPath("timeout"); err != nil {
		t.Skip("no timeout(1) on this host; the script runs in the session image, which has it")
	}
	serve := func(reply string, hold bool) string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go func() {
					defer func() { _ = c.Close() }()
					// The client may send the request in several writes: read through the blank line.
					br := bufio.NewReader(c)
					var req strings.Builder
					for !strings.HasSuffix(req.String(), "\r\n\r\n") {
						line, err := br.ReadString('\n')
						req.WriteString(line)
						if err != nil {
							break
						}
					}
					if !strings.HasPrefix(req.String(), "CONNECT api.example:443 HTTP/1.1\r\n") {
						return
					}
					if reply != "" {
						_, _ = c.Write([]byte(reply))
					}
					if hold {
						_, _ = io.Copy(io.Discard, c) // a tunnel stays open until the client leaves
					}
				}()
			}
		}()
		return "http://" + l.Addr().String()
	}
	gone, _ := net.Listen("tcp", "127.0.0.1:0")
	deadURL := "http://" + gone.Addr().String()
	_ = gone.Close()
	for _, tc := range []struct{ name, url, want string }{
		{"allowed, tunnel open", serve("HTTP/1.1 200 Connection established\r\n\r\n", true), "200"},
		{"refused", serve("HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n", false), "403"},
		{"closed without an answer", serve("", false), ""},
		{"no listener", deadURL, ""},
	} {
		out, err := exec.Command("/bin/bash", "-c", selfCheckConnect+`; connect "$1" api.example`, "x", tc.url).Output()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := strings.TrimSpace(string(out)); got != tc.want {
			t.Errorf("%s: connect = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The script is assembled from constants; a missing newline between two of them once made every session's
// self-check a syntax error.
func TestSelfCheckScriptParses(t *testing.T) {
	cmd := exec.Command("bash", "-n", "-c", selfCheckScript)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bash -n: %v\n%s", err, out)
	}
}
