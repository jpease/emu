package emu

import (
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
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

// deadlineNote is what emu run says once --timeout ended o's session on the repo at root: how to go on, in the tool's
// latest conversation where it has one.
func deadlineNote(o *driver.RunOptions, root repopkg.Path) string {
	cmd := "emu run "
	if o.ForceLinux {
		cmd += "--force-linux "
	}
	if o.Given["--net"] {
		cmd += "--net " + string(o.Net) + " "
	}
	if o.Workspace != (repopkg.WorkspaceName{}) {
		cmd += strings.TrimPrefix(o.Workspace.Flag(), " ") + " "
	}
	cmd += string(o.Tool) + " " + sys.ShellQuote(root.String())
	if args, ok := latestConversation[o.Tool]; ok {
		cmd += " -- " + strings.Join(args, " ")
	}
	return "the session reached its time limit (--timeout " + o.Timeout.String() + ")\n  its work is kept; to go on with it:\n" + sys.TryLine(cmd)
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
		return "emu run" + repopkg.NameIn(root.String(), slug).Flag() + " " + flag + e.Tool + " " + sys.ShellQuote(root.String()) + " -- " + strings.Join(args, " ") + " " + sys.ShellQuote(text)
	}
	return ""
}
