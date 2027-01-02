package vm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/tool"
)

// fakeMCPToken stands in for an MCP access token; the tests look for it everywhere it must not be.
const fakeMCPToken = "mcp-FAKEfakeFAKE0123456789"

// startGateway is the fake MCP gateway: it creates its socket at once, reads its stdin as the real one does, and at
// its end of input sends what it read on mcpIn, closes its stdout and exits.
func (r *rig) startGateway(s procSpec, p *fakeProc) (proc, error) {
	p.name = "mcpgw"
	r.event("start mcpgw")
	if r.mcpFails {
		_, _ = io.WriteString(s.io.stderr, "emu-mcpgw: listen unix: bind: address already in use\n")
		p.exit(1)
		return p, nil
	}
	// The sidecar's ssh makes the host socket; the gateway behind it answers once it listens (awaitAnswer).
	ln, err := net.Listen("unix", sidecarSocket(s))
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(c, "HTTP/1.0 404 Not Found\r\n\r\n")
			_ = c.Close()
		}
	}()
	// The caller closes its copies of the pipes' ends once start returns, as it would after a fork.
	inFD, err := syscall.Dup(int(s.io.stdin.(*os.File).Fd()))
	if err != nil {
		return nil, err
	}
	outFD, err := syscall.Dup(int(s.io.stdout.(*os.File).Fd()))
	if err != nil {
		return nil, err
	}
	in, out := os.NewFile(uintptr(inFD), "mcpgw stdin"), os.NewFile(uintptr(outFD), "mcpgw stdout")
	go func() {
		b, _ := io.ReadAll(in)
		_ = in.Close()
		_ = out.Close()
		_ = ln.Close()
		r.mcpIn <- string(b)
		p.exit(0)
	}()
	p.onSignal = func(p *fakeProc, sig os.Signal) {
		if sig == syscall.SIGKILL {
			p.exit(137)
		}
	}
	return p, nil
}

// mcpPlan is the plan emu run makes for a server "tracker" with a valid login holding fakeMCPToken. The token store
// is outside the rig's directories, which the tests search for the token.
func mcpPlan(t *testing.T, r *rig) *mcprun.Plan {
	t.Helper()
	url := "https://mcp.example.com/mcp"
	st := mcpauth.PlainStore{Path: filepath.Join(t.TempDir(), "tokens.env")}
	if err := mcpauth.Save(st, "tracker", mcpauth.Record{URL: url, AccessToken: fakeMCPToken, Issued: time.Now()}); err != nil {
		t.Fatal(err)
	}
	rf := &mcpauth.Refresher{Store: st, StateDir: t.TempDir(), Now: time.Now}
	s := mcprun.Server{Gateway: mcpgw.Server{Name: "tracker", URL: url, Read: []string{"get"}}, Auth: mcpauth.Server{Name: "tracker", URL: url}}
	p, err := mcprun.Prepare(context.Background(), r.c.StateDir, r.slug, []mcprun.Server{s}, false, false, rf, func(string) {})
	if err != nil || p == nil {
		t.Fatalf("plan %v, err %v", p, err)
	}
	return p
}

// A session with MCP servers starts the gateway in the proxy VM before its own VM (D-511), gives it its configuration
// and the token on stdin only, forwards the guest's MCP port to its socket, points claude at it, and ends it (stdin
// closed, socket directory gone) before the export. Nothing the session leaves on the host holds the token.
func TestSessionMCPGateway(t *testing.T) {
	r := keyRig(t, "UNRELATED=1")
	var dirMode fs.FileMode
	var sock string
	r.onTool = func(*fakeProc) {
		sock = sidecarSocket(r.starts[slices.IndexFunc(r.starts, func(s procSpec) bool { return isSidecar(s, roleMCPGW) })])
		if fi, err := os.Stat(filepath.Dir(sock)); err == nil {
			dirMode = fi.Mode().Perm()
		}
	}
	rc, err := r.d.Run(context.Background(), r.idle(), driver.Session{Opts: r.opts(), Slug: r.slug, MCP: mcpPlan(t, r)})
	if err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if !inOrder(r.log(), []string{"start mcpgw", "emu-vm clone --mac 02:65:6d:75:00:01", "start ssh tunnel", "start ssh tool",
		"signal tunnel TERM", "ssh kill agent"}) {
		t.Errorf("events %q", r.log())
	}
	// The gateway runs as the MCP gateway image's container in the proxy VM, leaving through Squid's mcp listener there.
	gw := r.starts[slices.IndexFunc(r.starts, func(s procSpec) bool { return isSidecar(s, roleMCPGW) })]
	if remote := gw.args[len(gw.args)-1]; !gw.setpgid || !strings.Contains(remote, " "+strconv.Itoa(proxy.SquidPortMCP)+" --socket ") ||
		!strings.Contains(gw.args[slices.Index(gw.args, "-l")+1], linuxAdmin) {
		t.Errorf("gateway %+v", gw)
	}
	if !strings.Contains(gw.args[len(gw.args)-1], dockerdriver.SidecarLogOpts) {
		t.Errorf("the gateway's log in the proxy VM is not bounded: %q", gw.args)
	}
	if filepath.Dir(filepath.Dir(sock)) != r.c.TmpDir || dirMode != 0o700 || !strings.HasPrefix(filepath.Base(filepath.Dir(sock)), "mcp-") {
		t.Errorf("socket %s: its directory, mode %v during the session, is not a 0700 mcp- one in EMU_TMP %s", sock, dirMode, r.c.TmpDir)
	}
	var in string
	select {
	case in = <-r.mcpIn:
	case <-time.After(5 * time.Second):
		t.Fatal("the gateway's stdin was never closed")
	}
	lines := strings.Split(strings.TrimSuffix(in, "\n"), "\n")
	var cfg mcpgw.Config
	if len(lines) != 2 || json.Unmarshal([]byte(lines[0]), &cfg) != nil || lines[1] != "tracker "+fakeMCPToken {
		t.Fatalf("the gateway read %q", lines)
	}
	if cfg.Route != "vm" || cfg.Session != r.slug.String()+"-4242.bundle" || len(cfg.Servers) != 1 {
		t.Errorf("configuration %+v", cfg)
	}
	if exists(filepath.Dir(sock)) {
		t.Errorf("the socket's directory %s outlived the session", filepath.Dir(sock))
	}
	tun := r.starts[slices.IndexFunc(r.starts, func(s procSpec) bool { return slices.Contains(s.args, "-N") })].args
	if !slices.Contains(tun, mcpForward(sock)) || tun[slices.Index(tun, mcpForward(sock))-1] != "-R" {
		t.Errorf("tunnel %q lacks -R %s", tun, mcpForward(sock))
	}
	cmd := r.toolArg[len(r.toolArg)-1]
	if !strings.Contains(cmd, "--mcp-config") || !strings.Contains(cmd, "http://127.0.0.1:3130/tracker/mcp") {
		t.Errorf("the tool's command %q does not load the gateway's servers", cmd)
	}
	for _, s := range r.starts {
		if strings.Contains(strings.Join(append(s.args, s.env...), " "), fakeMCPToken) {
			t.Errorf("%s's command line or environment holds the token", s.name)
		}
	}
	if strings.Contains(r.stdins["receive env"], fakeMCPToken) {
		t.Error("the guest's environment holds the token")
	}
	for _, dir := range []string{r.c.StateDir, r.c.TmpDir} {
		_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(fakeMCPToken)) {
				t.Errorf("%s holds the token", p)
			}
			return nil
		})
	}
}

// A gemini session gets the gateway's servers through its settings file, which the admin installs root-owned and
// whose variable replaces the held key's: the file carries the key's auth selection too.
func TestSessionMCPGemini(t *testing.T) {
	r := keyRig(t, "GEMINI_API_KEY="+fakeKey)
	o := r.opts()
	o.Tool = tool.ToolGemini
	if rc, err := r.d.Run(context.Background(), r.idle(), driver.Session{Opts: o, Slug: r.slug, MCP: mcpPlan(t, r)}); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	<-r.mcpIn
	if got, want := r.stdins["install gemini mcp"], string(mcprun.GeminiSettings(mcpURL, []string{"tracker"}, true)); got != want {
		t.Errorf("installed settings %q, want %q", got, want)
	}
	if r.users["install gemini mcp"] != "admin" {
		t.Errorf("the settings were installed as %q, not the guest admin", r.users["install gemini mcp"])
	}
	env := r.stdins["receive env"]
	if n := strings.Count(env, mcprun.GeminiSettingsEnv+"="); n != 1 || !strings.Contains(env, mcprun.GeminiSettingsEnv+"="+macLayout.geminiMCP) {
		t.Errorf("the guest's environment names the settings %d times:\n%s", n, env)
	}
}

// A gateway that exits before it listens ends the session before a VM boots, with its reason, and leaves nothing.
func TestSessionMCPGatewayFails(t *testing.T) {
	r := keyRig(t, "UNRELATED=1")
	r.mcpFails = true
	_, err := r.d.Run(context.Background(), r.idle(), driver.Session{Opts: r.opts(), Slug: r.slug, MCP: mcpPlan(t, r)})
	if err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Fatalf("err %v", err)
	}
	if got := r.log(); !slices.Equal(got, []string{"start mcpgw"}) {
		t.Errorf("events %q", got)
	}
	if left, _ := os.ReadDir(r.c.TmpDir); slices.ContainsFunc(left, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), "mcp-") }) {
		t.Errorf("the socket's directory outlived the failure: %v", left)
	}
}

// Each agent CLI gets the gateway's servers its own way on the VM route (design 5.3): claude a --mcp-config string,
// codex one -c mcp_servers.emu-NAME.url per server, gemini a settings file (TestSessionMCPGemini), omp --plugin-dir
// naming a directory whose .mcp.json the admin installs root-owned. None carries the others' configuration, and every
// one gets the gateway and its tunnel.
func TestSessionMCPPerCLI(t *testing.T) {
	const url = mcpURL + "/tracker/mcp"
	for _, tc := range []struct {
		tool tool.Tool
		want []string
		not  []string
		omp  string // the .mcp.json installed for omp; "" for none
	}{
		{tool.ToolClaude, []string{"--mcp-config", `"emu-tracker"`, `"type":"http"`, url}, []string{"mcp_servers", mcprun.GeminiSettingsEnv, "--plugin-dir"}, ""},
		{tool.ToolCodex, []string{"-c", "mcp_servers.emu-tracker.url=", url}, []string{"--mcp-config", mcprun.GeminiSettingsEnv, "--plugin-dir"}, ""},
		{tool.ToolOmp, []string{"--plugin-dir", macLayout.ompMCPDir}, []string{"--mcp-config", "mcp_servers", url, mcprun.GeminiSettingsEnv},
			string(mcprun.OmpMCP(mcpURL, []string{"tracker"}))},
	} {
		t.Run(string(tc.tool), func(t *testing.T) {
			r := keyRig(t, "UNRELATED=1")
			o := r.opts()
			o.Tool = tc.tool
			if rc, err := r.d.Run(context.Background(), r.idle(), driver.Session{Opts: o, Slug: r.slug, MCP: mcpPlan(t, r)}); err != nil || rc != 0 {
				t.Fatalf("rc %d, err %v", rc, err)
			}
			<-r.mcpIn
			cmd := r.toolArg[len(r.toolArg)-1]
			for _, w := range tc.want {
				if !strings.Contains(cmd, w) {
					t.Errorf("the tool's command %q lacks %q", cmd, w)
				}
			}
			for _, n := range tc.not {
				if strings.Contains(cmd, n) || strings.Contains(r.stdins["receive env"], n) {
					t.Errorf("the tool's command %q or the guest's environment holds %q", cmd, n)
				}
			}
			if _, ok := r.stdins["install gemini mcp"]; ok {
				t.Errorf("a %s session got gemini's settings file", tc.tool)
			}
			if got := r.stdins["install omp mcp"]; got != tc.omp {
				t.Errorf("installed omp .mcp.json %q, want %q", got, tc.omp)
			}
			if tc.omp != "" && r.users["install omp mcp"] != "admin" {
				t.Errorf("omp's .mcp.json was installed as %q, not the guest admin", r.users["install omp mcp"])
			}
			if !slices.ContainsFunc(r.starts, func(s procSpec) bool {
				return slices.ContainsFunc(s.args, func(a string) bool { return strings.HasPrefix(a, mcpURL[len("http://"):]) })
			}) {
				t.Error("no tunnel forwards the guest's MCP port")
			}
		})
	}
}
