package emu

import (
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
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
// root: that of the tool its session record names last. "" when that tool has none, or the record cannot be read.
func resumeCommand(c *config.Config, root repopkg.Path, slug repopkg.Slug, text string) string {
	es, err := workspace.ReadSessions(c, slug)
	if err != nil {
		return ""
	}
	for _, e := range slices.Backward(es) {
		if e.Event != workspace.EventStart || e.Tool == string(tool.ToolShell) {
			continue
		}
		args, ok := latestConversation[tool.Tool(e.Tool)]
		if !ok {
			return ""
		}
		return "emu run " + e.Tool + " " + sys.ShellQuote(root.String()) + " -- " + strings.Join(args, " ") + " " + sys.ShellQuote(text)
	}
	return ""
}
