package emu

import (
	"testing"

	"github.com/jpease/emu/internal/config"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// The resume command takes the tool of the workspace's latest agent session, and quotes the text as one argument.
func TestResumeCommand(t *testing.T) {
	t.Parallel()
	root, slug := repopkg.Path{Root: "/r/my app"}, repopkg.Slug{S: "app-1"}
	for _, tc := range []struct {
		tools []string
		want  string
	}{
		{nil, ""},
		{[]string{"shell"}, ""},
		{[]string{"claude", "gemini"}, ""},
		{[]string{"codex", "claude", "shell"}, `emu run claude '/r/my app' -- --continue 'it'\''s $X'`},
		{[]string{"claude", "codex"}, `emu run codex '/r/my app' -- resume --last 'it'\''s $X'`},
		{[]string{"omp"}, `emu run omp '/r/my app' -- -c 'it'\''s $X'`},
	} {
		c := &config.Config{StateDir: t.TempDir()}
		for _, tl := range tc.tools {
			workspace.NoteSession(c, workspace.SessionEvent{Event: workspace.EventStart, Session: "s", Tool: tl, Slug: slug.String()})
			workspace.NoteSession(c, workspace.SessionEvent{Event: workspace.EventEnd, Session: "s", Slug: slug.String()})
		}
		workspace.NoteSession(c, workspace.SessionEvent{Event: workspace.EventStart, Session: "o", Tool: "omp", Slug: "other-1"})
		if got := resumeCommand(c, root, slug, "it's $X"); got != tc.want {
			t.Errorf("%q: %s, want %s", tc.tools, got, tc.want)
		}
	}
}
