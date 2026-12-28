package emu

import (
	"context"
	"errors"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/proxy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// startDriver is a backend whose Run either fails before the tool starts or reports the start and runs tool.
type startDriver struct {
	driver.Driver
	fail error
	tool func()
}

func (startDriver) Kind() workspace.Kind { return workspace.KindContainer }
func (startDriver) RegistryURL() string  { return "http://registry.invalid" }

func (d startDriver) Run(_ context.Context, _ workspace.Idle, s driver.Session) (int, error) {
	if d.fail != nil {
		return 125, d.fail
	}
	s.Notes.Started(driver.SessionStart{ID: "emu-x-1"})
	if d.tool != nil {
		d.tool()
	}
	return 0, nil
}

func unstagedIDs(t *testing.T, c *config.Config, slug repopkg.Slug) []string {
	t.Helper()
	filed, err := mcpstate.LoadFiled(mcpstate.FiledPath(c.StateDir, slug))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, f := range mcpstate.Unstaged(filed) {
		ids = append(ids, f.ID)
	}
	return ids
}

// Filed MCP results are marked staged only once the session's tool starts: a start that fails leaves them for the
// next session, and a start that succeeds delivers them once.
func TestMCPResultsStagedOnlyAfterStart(t *testing.T) {
	t.Parallel()
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir(), ConfigDir: t.TempDir()}
	root, slug := repopkg.Path{Root: t.TempDir()}, repopkg.SlugFor("/r/app")
	if err := mcpstate.SaveFiled(mcpstate.FiledPath(c.StateDir, slug), []mcpstate.FiledCall{{ID: "mcp-1", OK: true, Result: "done"}}); err != nil {
		t.Fatal(err)
	}
	run := func(d driver.Driver) error {
		o := &driver.RunOptions{Tool: tool.ToolClaude, Net: proxy.NetLLM}
		_, _, err := runTool(c, context.Background(), d, root, workspace.Idle{}, driver.Session{Opts: o, Slug: slug}, &buildSizeWarn{})
		return err
	}

	boom := errors.New("docker start failed")
	if err := run(startDriver{fail: boom}); !errors.Is(err, boom) {
		t.Fatalf("failed start returned %v", err)
	}
	if got := unstagedIDs(t, c, slug); len(got) != 1 {
		t.Fatalf("after a failed start unstaged = %q, want mcp-1 still unstaged", got)
	}
	if err := run(startDriver{}); err != nil {
		t.Fatal(err)
	}
	if got := unstagedIDs(t, c, slug); len(got) != 0 {
		t.Fatalf("after a successful start unstaged = %q, want none", got)
	}
}

// A call filed between staging and the start survives the marking and stays for the next session.
func TestMarkFiledStagedKeepsLaterCalls(t *testing.T) {
	t.Parallel()
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	slug := repopkg.SlugFor("/r/app")
	path := mcpstate.FiledPath(c.StateDir, slug)
	staged := []mcpstate.FiledCall{{ID: "mcp-1"}}
	if err := mcpstate.SaveFiled(path, append(staged[:1:1], mcpstate.FiledCall{ID: "mcp-2"})); err != nil {
		t.Fatal(err)
	}
	if err := markFiledStaged(c, slug, staged); err != nil {
		t.Fatal(err)
	}
	if got := unstagedIDs(t, c, slug); len(got) != 1 || got[0] != "mcp-2" {
		t.Fatalf("unstaged = %q, want [mcp-2]", got)
	}
}
