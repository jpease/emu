package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

const mcpLogUsage = `usage: emu mcp log [REPO] [--json]

Print the MCP gateway's audit log of REPO, oldest first: one line per request a session's gateway handled, and per
queued call filed, declined or dropped. It never shows arguments, results or tokens.

  REPO    the git repository (default: the one containing the current directory)
  --json  print the entries as a JSON array

Docs: {docs}/reference/mcp-servers.md#remote-servers-through-the-mcp-gateway
`

type mcpLogCommand struct {
	repo string
	json bool
}

func parseMCPLog(args []string) (Command, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	pos, err := operands(rest, 1)
	if err != nil {
		return nil, err
	}
	o := mcpLogCommand{json: asJSON}
	if len(pos) == 1 {
		o.repo = pos[0]
	}
	return o, nil
}

// mcpSlug is the slug of the repo arg names, or of the current directory's.
func mcpSlug(arg string) (repo.Slug, error) {
	root, err := repo.ResolveRepo(context.Background(), arg)
	if err != nil {
		return repo.Slug{}, err
	}
	return repo.SlugOf(root)
}

func (o mcpLogCommand) Exec(c *config.Config) error {
	slug, err := mcpSlug(o.repo)
	if err != nil {
		return err
	}
	if err := mcpstate.PruneLogs(c.StateDir, slug, time.Now()); err != nil {
		return err
	}
	dir := mcpstate.AuditDir(c.StateDir, slug)
	evs, err := mcpstate.ReadAudit(dir)
	if err != nil {
		return err
	}
	if o.json {
		if evs == nil {
			evs = []mcpgw.Event{}
		}
		return sys.WriteJSON(os.Stdout, evs)
	}
	if len(evs) == 0 {
		sys.Info("no MCP audit entries for %s", slug)
		return nil
	}
	return writeMCPLog(os.Stdout, evs)
}

// writeMCPLog prints one line per entry: time, session, server, method, tool, class, outcome and the queue ID.
func writeMCPLog(w io.Writer, evs []mcpgw.Event) error {
	for _, ev := range evs {
		line := fmt.Sprintf("%s  %-24s %-12s %-16s %-24s %-6s %s", ev.Time, ev.Session, ev.Server, ev.Method, ev.Tool, ev.Class, ev.Outcome)
		if ev.QueueID != "" {
			line += " " + ev.QueueID
		}
		if ev.Count > 1 {
			line += fmt.Sprintf(" (x%d)", ev.Count)
		}
		if _, err := fmt.Fprintln(w, sys.SanitizeLine(line)); err != nil {
			return err
		}
	}
	return nil
}
