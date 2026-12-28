package emu

import (
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// A session that --timeout ended names the command that goes on with it, on the same route and network.
func TestDeadlineNote(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		o    driver.RunOptions
		want string
	}{
		{driver.RunOptions{Tool: tool.ToolClaude}, "emu run claude '/r/my app' -- --continue"},
		{driver.RunOptions{Tool: tool.ToolCodex, ForceLinux: true, Net: "llm", Given: map[string]bool{"--net": true}},
			"emu run --force-linux --net llm codex '/r/my app' -- resume --last"},
		{driver.RunOptions{Tool: tool.ToolShell, Net: "dev"}, "emu run shell '/r/my app'"},
	} {
		tc.o.Timeout = driver.DefaultTimeout
		want := "the session reached its time limit (--timeout 8h)\n  its work is kept; to go on with it:\n" + sys.TryLine(tc.want)
		if got := deadlineNote(&tc.o, repopkg.Path{Root: "/r/my app"}); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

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
			workspace.NoteSession(c, workspace.SessionEvent{Event: workspace.EventStart, Session: "s", Tool: tl, Slug: slug.String(), Route: "macos"})
			workspace.NoteSession(c, workspace.SessionEvent{Event: workspace.EventEnd, Session: "s", Slug: slug.String()})
		}
		workspace.NoteSession(c, workspace.SessionEvent{Event: workspace.EventStart, Session: "o", Tool: "omp", Slug: "other-1", Route: "macos"})
		if got := resumeCommand(c, root, slug, importer.Source{Route: workspace.KindMacOS}, "it's $X"); got != tc.want {
			t.Errorf("%q: %s, want %s", tc.tools, got, tc.want)
		}
	}
}

// Each route's HOME has its own conversations: the command resumes the last one on the route the flagged branch came
// from, and names none for a route no flag of emu run takes.
func TestResumeCommandOnAnotherRoute(t *testing.T) {
	t.Parallel()
	root, slug := repopkg.Path{Root: "/r/app"}, repopkg.Slug{S: "app-1"}
	c := &config.Config{StateDir: t.TempDir()}
	for _, s := range [][2]string{{"codex", "linux-vm"}, {"claude", "macos"}} {
		workspace.NoteSession(c, workspace.SessionEvent{Event: workspace.EventStart, Session: s[1], Tool: s[0], Slug: slug.String(), Route: s[1]})
	}
	for _, tc := range []struct {
		src  importer.Source
		want string
	}{
		{importer.Source{Route: workspace.KindMacOS}, "emu run claude /r/app -- --continue fix"},
		{importer.Source{Route: workspace.KindLinuxVM, Other: true}, "emu run --force-linux codex /r/app -- resume --last fix"},
		{importer.Source{Route: workspace.KindMacOS, Other: true}, ""},
		{importer.Source{Route: workspace.KindContainer}, ""},
	} {
		if got := resumeCommand(c, root, slug, tc.src, "fix"); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.src, got, tc.want)
		}
	}
}
