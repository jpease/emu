package vm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// A VM session whose repo's policy enables MCP servers runs the MCP gateway (cmd/emu-mcpgw) in the proxy VM, as it
// runs the key forwarder (keyproxy.go, proxyvm_sidecar.go, docs/design/mcp-gateway.md 5.2, D-463, D-511): it holds the
// MCP access tokens, an owner-only Unix socket under EMU_TMP is forwarded to it, and the session's tunnel forwards the
// guest's guestMCP to that socket (-R). The gateway leaves through the proxy VM's mcp listener, which no session's
// tunnel reaches.

// guestMCP is the guest's end of the forward to the gateway; the tool's MCP configuration points at it.
const guestMCP = "127.0.0.1:3130"

// guestMCPPort is guestMCP's port, which --publish refuses.
const guestMCPPort = 3130

// mcpURL is the gateway as the guest's tool reaches it.
const mcpURL = "http://" + guestMCP

// mcpSocketName is the gateway's socket in its own directory.
const mcpSocketName = "mcpgw.sock"

// The layout's geminiMCP is where a gemini session with MCP servers finds its system settings
// (mcprun.GeminiSettings): root-owned and read-only, beside the layout's context, installed through the guest admin's
// sudo. Its ompMCPDir is the plugin directory an omp session with MCP servers loads them from (mcprun.OmpArgs); its
// only file, ompMCP (omp's .mcp.json, mcprun.OmpMCP), is root-owned and read-only like geminiMCP.

// mcpFileScript runs as root, through the guest admin's sudo: it installs the file on stdin at $1, root-owned and
// readable by all, in a directory it creates root-owned when missing.
func (l layout) mcpFileScript() string {
	return `set -euo pipefail
f=$1
umask 022
/bin/mkdir -p "${f%/*}"
/bin/rm -f "$f.new"
/bin/cat > "$f.new"
` + l.chown + ` root:` + l.rootGroup + ` "$f.new"
/bin/chmod 644 "$f.new"
/bin/mv "$f.new" "$f"`
}

// mcpFileCommand installs a tool's MCP configuration file at path.
func (l layout) mcpFileCommand(path string) string {
	return remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c", l.mcpFileScript(), "emu", path)
}

// mcpForward is the tunnel's -R to the gateway: the guest's guestMCP to the socket sock on the host.
func mcpForward(sock string) string { return guestMCP + ":" + sock }

// mcpArgs is the gateway's command line, which never holds a token.
func mcpArgs(sock string) []string { return []string{"--socket", sock} }

// planMCP adds the session's gateway to p: the tool's arguments ahead of its own, for gemini the settings file, whose
// variable replaces the held key's (the file carries its auth selection too), and for omp the .mcp.json of the plugin
// directory its --plugin-dir names.
func (d *Driver) planMCP(p *sessionPlan, m *mcprun.Plan) {
	if m == nil {
		return
	}
	m.Config.Session, m.Config.Route = filepath.Base(d.clones(p.vmDir).path(p.slug, d.pid)), "vm"
	p.mcp = m
	names := m.Names()
	args := mcprun.ToolArgs(p.tool, mcpURL, names)
	l := &d.plat.lay
	switch p.tool {
	case tool.ToolGemini:
		p.mcpFile, p.mcpFilePath = mcprun.GeminiSettings(mcpURL, names, len(p.keys) > 0), l.geminiMCP
		kv := mcprun.GeminiSettingsEnv + "=" + l.geminiMCP
		p.env = append(slices.DeleteFunc(p.env, func(e string) bool { return strings.HasPrefix(e, mcprun.GeminiSettingsEnv+"=") }), kv)
	case tool.ToolOmp:
		p.mcpFile, p.mcpFilePath = mcprun.OmpMCP(mcpURL, names), l.ompMCP
		args = mcprun.OmpArgs(l.ompMCPDir)
	}
	if len(p.command) > 0 && p.tool != tool.ToolShell {
		p.command = slices.Concat(p.command[:1], args, p.command[1:])
	}
}

// mcpProc is a running gateway: the directory of its socket, the write end of its stdin, which emu holds open for the
// session, and emu run's side of its stdin and stdout.
type mcpProc struct {
	dir   string
	sock  string
	p     proc
	stdin *os.File
	live  *mcprun.Live
	boot  string // the proxy VM boot it runs in (proxyState.bootKey)
}

// startMCP starts the session's gateway in the proxy VM (runMCPVM), its socket forwarded to one in a fresh 0700
// directory under EMU_TMP named for this process (newMCPProc).
func (s *session) startMCP(ctx context.Context) error {
	if s.p.mcp == nil {
		return nil
	}
	mp, err := s.newMCPProc()
	if err != nil {
		return err
	}
	return s.runMCPVM(ctx, mp)
}

// newMCPProc is the session's gateway before it starts: a fresh 0700 directory under EMU_TMP ("mcp" is one of
// config's temp kinds, which SweepTemp removes once this process is gone) and its socket's path there. From here on
// teardown removes the directory.
func (s *session) newMCPProc() (*mcpProc, error) {
	dir, err := s.d.c.MkTemp(config.TempMCP, 0o700)
	if err != nil {
		return nil, err
	}
	mp := &mcpProc{dir: dir}
	s.mcp = mp
	if mp.sock, err = helperSocket(dir, mcpSocketName, "MCP gateway"); err != nil {
		return nil, err
	}
	return mp, nil
}

// gatewayExited is the error of a gateway that exited before it listened, with what it said on stderr.
func gatewayExited(p proc, stderr *tailWriter) error {
	return sys.Errorf("the MCP gateway exited (status %d) before it listened: %s", p.status(),
		sys.Sanitize(strings.TrimSpace(stderr.String())))
}

// stopMCP ends the gateway: closing its stdin makes it exit; SIGKILL follows when it lingers. It then reports the
// token refreshes that failed, and its directory goes with it.
func (s *session) stopMCP() {
	mp := s.mcp
	if mp == nil {
		return
	}
	s.mcp = nil
	if mp.stdin != nil {
		_ = mp.stdin.Close()
	}
	if mp.p != nil {
		select {
		case <-mp.p.done():
		case <-s.d.fx.clk.after(5 * time.Second):
			if !exited(mp.p) {
				_ = mp.p.signal(syscall.SIGKILL)
				<-mp.p.done()
			}
		}
	}
	if mp.live != nil {
		for _, msg := range mp.live.Stop() {
			fmt.Fprintf(os.Stderr, "emu: MCP: %s\n", sys.SanitizeLine(msg))
		}
	}
	if err := os.RemoveAll(mp.dir); err != nil {
		fmt.Fprintf(os.Stderr, "emu: cannot delete %s: %v\n", mp.dir, err)
	}
}

// mcpFileIn installs the tool's MCP configuration file in the guest, over the admin's login (#202): the agent cannot
// write it.
func (s *session) mcpFileIn(ctx context.Context) error {
	if s.p.mcpFile == nil {
		return nil
	}
	if err := s.push.ssh(ctx, s.p.admin, s.lay().mcpFileCommand(s.p.mcpFilePath), cmdIO{stdin: strings.NewReader(string(s.p.mcpFile))}); err != nil {
		return fmt.Errorf("install %s's MCP configuration in the guest: %w", s.p.tool, err)
	}
	return nil
}
