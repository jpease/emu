package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

const (
	mcpUsage = `usage: emu mcp login [--new-issuer] NAME
       emu mcp logout NAME
       emu mcp status
       emu mcp tools NAME [--approve [TOOL...]]
       emu mcp log [REPO] [--task NAME] [--json]
       emu mcp queue [REPO] [--task NAME] [--json]
       emu mcp show ID [REPO] [--task NAME]
       emu mcp file [REPO] [ID...] [--task NAME] [--yes]
       emu mcp drop ID [REPO] [--task NAME]

Remote MCP servers that sessions reach through emu's MCP gateway. Servers are [mcp_server.NAME] tables in
policy.toml, enabled per repo by its mcp key; the OAuth login, its tokens and every queued write stay on the host.
'emu mcp COMMAND --help' describes each.
`
	mcpLoginUsage = `usage: emu mcp login [--new-issuer] NAME

Log in to the MCP server NAME of policy.toml with OAuth in the host's browser, after Enter at a terminal. The tokens
stay on the host, in $EMU_STATE/mcp/tokens.env; emu prints the granted scopes and the expiry, never a token.

  NAME          the [mcp_server.NAME] table of policy.toml
  --new-issuer  accept an authorization server other than the one of the stored login

Docs: {docs}/reference/mcp-servers.md#remote-servers-through-the-mcp-gateway
`
	mcpLogoutUsage = `usage: emu mcp logout NAME

Revoke the stored refresh token of NAME where its authorization server offers revocation, and delete the login.

  NAME  the [mcp_server.NAME] table of policy.toml

Docs: {docs}/reference/mcp-servers.md#remote-servers-through-the-mcp-gateway
`
	mcpStatusUsage = `usage: emu mcp status

List every [mcp_server] of policy.toml with its login: logged in, not logged in, or void. It never prints a token.

Docs: {docs}/reference/mcp-servers.md#remote-servers-through-the-mcp-gateway
`
)

// mcpServer finds name among the [mcp_server] tables of the policy, which it returns too.
func mcpServer(c *config.Config, name string) (*policy.Policy, policy.MCPServer, error) {
	p, err := policy.Load(c)
	if err != nil {
		return nil, policy.MCPServer{}, err
	}
	s, ok := p.MCPServers[name]
	if !ok {
		return nil, policy.MCPServer{}, sys.Refuse(fmt.Sprintf("%s has no [mcp_server.%s] table",
			filepath.Join(c.ConfigDir, policy.PolicyFile), name), "emu policy show")
	}
	return p, s, nil
}

type mcpLoginCommand struct {
	name      string
	newIssuer bool
}

func parseMCPLogin(args []string) (Command, error) {
	rest, newIssuer := sys.TakeFlag(args, "--new-issuer")
	pos, err := operands(rest, 1)
	if err != nil {
		return nil, err
	}
	if len(pos) != 1 {
		return nil, sys.UsageError{Msg: "emu mcp login needs a server NAME"}
	}
	return mcpLoginCommand{name: pos[0], newIssuer: newIssuer}, nil
}

func (o mcpLoginCommand) Exec(c *config.Config) error {
	_, s, err := mcpServer(c, o.name)
	if err != nil {
		return err
	}
	st, err := mcprun.OpenStore(c)
	if err != nil {
		return err
	}
	con := sys.StdConsole()
	l := &mcpauth.Login{
		HTTP:      mcpauth.NewHTTPClient(),
		Confirm:   func(host string, scopes []string) error { return confirmLogin(con, o.name, host, scopes) },
		Open:      sys.OpenURL,
		Now:       time.Now,
		StateDir:  c.StateDir,
		NewIssuer: o.newIssuer,
	}
	r, err := l.Run(context.Background(), st, s.Auth())
	if err != nil {
		return sys.Errorf("emu mcp login %s: %v", o.name, err)
	}
	mcpstate.AuthEvent(c.StateDir, o.name, "login", time.Now())
	sys.Info("%s: logged in (issuer %s; scopes %s; %s)", o.name, r.Issuer, scopesText(r.Scopes), expiryText(r.Expiry))
	return nil
}

// confirmLogin prints the authorization host and scopes before the browser opens, and waits for Enter when a person
// is at a terminal.
func confirmLogin(con sys.Console, name, host string, scopes []string) error {
	sys.Say(con.Out, sys.StepLine, "%s: the browser opens %s, asking for scopes: %s", name, sys.SanitizeLine(host), sys.SanitizeLine(scopesText(scopes)))
	if !con.CanAsk() {
		return nil
	}
	_, _ = fmt.Fprint(con.Out, "Press Enter to continue, Ctrl-C to stop. ")
	_, err := bufio.NewReader(con.In).ReadString('\n')
	if err == io.EOF {
		return sys.Errorf("emu mcp login: stopped")
	}
	return err
}

func scopesText(s []string) string {
	if len(s) == 0 {
		return "(none named)"
	}
	return strings.Join(s, " ")
}

func expiryText(t time.Time) string {
	if t.IsZero() {
		return "no expiry given"
	}
	return "expires " + t.Local().Format("2006-01-02 15:04")
}

type mcpLogoutCommand struct{ name string }

func parseMCPLogout(args []string) (Command, error) {
	pos, err := operands(args, 1)
	if err != nil {
		return nil, err
	}
	if len(pos) != 1 {
		return nil, sys.UsageError{Msg: "emu mcp logout needs a server NAME"}
	}
	return mcpLogoutCommand{pos[0]}, nil
}

func (o mcpLogoutCommand) Exec(c *config.Config) error {
	st, err := mcprun.OpenStore(c)
	if err != nil {
		return err
	}
	had, err := mcpauth.Logout(context.Background(), mcpauth.NewHTTPClient(), st, c.StateDir, o.name)
	switch {
	case !had && err == nil:
		sys.Note("%s: not logged in", o.name)
	case had:
		sys.Info("%s: logged out", o.name)
	}
	if err != nil {
		return sys.Errorf("emu mcp logout %s: %v", o.name, err)
	}
	return nil
}

type mcpStatusCommand struct{}

func (mcpStatusCommand) Exec(c *config.Config) error {
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	if len(p.MCPServers) == 0 {
		sys.Note("policy.toml defines no [mcp_server] table")
		return nil
	}
	st, err := mcprun.OpenStore(c)
	if err != nil {
		return err
	}
	return writeMCPStatus(os.Stdout, p, st, time.Now())
}

// writeMCPStatus prints one line per policy server: its name, url and login state.
func writeMCPStatus(w io.Writer, p *policy.Policy, st mcpauth.SecretStore, now time.Time) error {
	names := make([]string, 0, len(p.MCPServers))
	for n := range p.MCPServers {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		s := p.MCPServers[n]
		r, ok, err := mcpauth.Load(st, n)
		if err != nil {
			return err
		}
		state, login := "not logged in", ""
		switch {
		case !ok:
		case mcpauth.Void(r, s.Auth()) != "":
			state, login = "void: "+mcpauth.Void(r, s.Auth()), "emu mcp login "+n
		default:
			state = fmt.Sprintf("logged in; scopes %s; %s", scopesText(r.Scopes), expiryText(r.Expiry))
			if !r.Expiry.IsZero() && r.Expiry.Before(now) {
				state += " (refreshed at the next use)"
			}
		}
		if _, err := fmt.Fprintf(w, "%-20s %s  %s\n", n, s.Gateway.URL, sys.SanitizeLine(state)); err != nil {
			return err
		}
		if login != "" {
			if _, err := fmt.Fprintln(w, sys.TryLine(login)); err != nil {
				return err
			}
		}
	}
	return nil
}
