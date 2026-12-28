package emu

import (
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// latestConversation is each tool's arguments that resume the latest conversation in its HOME, before the text
// (docs/design/host-tasks.md section 13.1). gemini's were never run.
var latestConversation = map[tool.Tool][]string{
	tool.ToolClaude: {"--continue"},
	tool.ToolCodex:  {"resume", "--last"},
	tool.ToolOmp:    {"-c"},
}

// resumeCommand is the emu run that resumes, on text, the latest conversation in the workspace slug of the repo at
// root on src's route: that of the tool the session record names last there. "" when that tool has none, the record
// cannot be read, or no emu run takes that route.
func resumeCommand(c *config.Config, root repopkg.Path, slug repopkg.Slug, src importer.Source, text string) string {
	flag := ""
	if src.Other {
		if src.Route == workspace.KindMacOS { // --force-linux is the only way off the repo's own route
			return ""
		}
		flag = "--force-linux "
	}
	es, err := workspace.ReadSessions(c, slug)
	if err != nil {
		return ""
	}
	for _, e := range slices.Backward(es) {
		if e.Event != workspace.EventStart || e.Tool == string(tool.ToolShell) || e.Route != string(src.Route) {
			continue
		}
		args, ok := latestConversation[tool.Tool(e.Tool)]
		if !ok {
			return ""
		}
		return "emu run " + flag + e.Tool + " " + sys.ShellQuote(root.String()) + " -- " + strings.Join(args, " ") + " " + sys.ShellQuote(text)
	}
	return ""
}
