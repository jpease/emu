package emu

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// sessionMCP is the session's MCP side: its gateway plan (prepareMCP) and the context directory with the results of
// filed calls added (stageMCPResults), whose cleanup the caller defers and whose markStaged it calls once the tool
// has started.
func sessionMCP(c *config.Config, ctx context.Context, o *driver.RunOptions, root repopkg.Path, slug repopkg.Slug, ghDir string) (plan *mcprun.Plan, dir string, markStaged, cleanup func(), err error) {
	plan, err = prepareMCP(c, ctx, o, root, slug)
	if err != nil {
		return nil, "", nil, nil, err
	}
	dir, markStaged, cleanup, err = stageMCPResults(c, slug, ghDir)
	if err != nil {
		return nil, "", nil, nil, err
	}
	return plan, dir, markStaged, cleanup, nil
}

// prepareMCP decides the session's MCP gateway (docs/design-mcp-gateway.md, section 5): the servers root's policy
// enables that have a valid login, with fresh access tokens. A server left out is noted on stderr before the session
// starts. nil when the session gets no gateway.
func prepareMCP(c *config.Config, ctx context.Context, o *driver.RunOptions, root repopkg.Path, slug repopkg.Slug) (*mcprun.Plan, error) {
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		return nil, err
	}
	r := p.MCP(root.String())
	if len(r.Servers) == 0 {
		return nil, nil
	}
	servers := make([]mcprun.Server, 0, len(r.Servers))
	for _, s := range r.Servers {
		servers = append(servers, mcprun.Server{Gateway: s.Gateway, Auth: s.Auth()})
	}
	st, err := mcprun.OpenStore(c)
	if err != nil {
		return nil, err
	}
	note := func(msg string) { fmt.Fprintf(os.Stderr, "emu: %s\n", msg) }
	return mcprun.Prepare(ctx, c.StateDir, slug, servers, o.Net == proxy.NetDev, r.Dev, mcprun.NewRefresher(c, st), note)
}

// stageMCPResults adds the results of calls filed since the last session (emu mcp file) to the session's
// $EMU_CONTEXT as mcp-results.md, in ghDir, or in a directory of its own when the run stages no GitHub context. It
// returns the context directory, "" when there is none, a markStaged that records the staged calls as delivered, and
// the cleanup of a directory it made. Staging alone marks nothing: the caller runs markStaged once the tool has
// started, so a start that fails leaves the results for the next session and each reaches exactly one.
func stageMCPResults(c *config.Config, slug repopkg.Slug, ghDir string) (string, func(), func(), error) {
	path := mcpstate.FiledPath(c.StateDir, slug)
	filed, err := mcpstate.LoadFiled(path)
	if err != nil {
		return "", nil, nil, err
	}
	fresh := mcpstate.Unstaged(filed)
	if len(fresh) == 0 {
		return ghDir, func() {}, func() {}, nil
	}
	dir, cleanup := ghDir, func() {}
	if dir == "" {
		if dir, err = c.MkTemp(config.TempGhctx, 0o755); err != nil {
			return "", nil, nil, err
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
	}
	text := mcpstate.Results(fresh, ghctx.NewNonce(), time.Now())
	if err := os.WriteFile(filepath.Join(dir, mcpstate.ResultsFile), []byte(text), 0o644); err != nil {
		cleanup()
		return "", nil, nil, err
	}
	sys.Info("staged the results of %d filed MCP call(s) at $EMU_CONTEXT/%s (untrusted input)", len(fresh), mcpstate.ResultsFile)
	var once sync.Once
	markStaged := func() {
		once.Do(func() {
			if err := markFiledStaged(c, slug, fresh); err != nil {
				sys.Info("could not mark the staged MCP results as delivered; the next session stages them again: %v", err)
			}
		})
	}
	return dir, markStaged, cleanup, nil
}

// markFiledStaged marks staged as delivered in the filed record. It re-reads the record under a lock, so a call
// that emu mcp file appended since staging is kept.
func markFiledStaged(c *config.Config, slug repopkg.Slug, staged []mcpstate.FiledCall) error {
	unlock, err := c.LockFile(mcpstate.FiledLock(slug))
	if err != nil {
		return err
	}
	defer unlock()
	path := mcpstate.FiledPath(c.StateDir, slug)
	filed, err := mcpstate.LoadFiled(path)
	if err != nil {
		return err
	}
	return mcpstate.SaveFiled(path, mcpstate.MarkStaged(filed, staged))
}
