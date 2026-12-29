package emu

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/driver/vm"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// noteNoCredential prints one note when a session of a tool that takes a provider key has neither one in the env file
// nor a shared login (st, from stageLogin): the tool then opens at its own login prompt. It runs before the seed, which
// may still recover the repo's HOME, so the note says "unless" (noteHomeLogin looks there afterwards).
func noteNoCredential(c *config.Config, o *driver.RunOptions, st stagedLogin) {
	if _, forwarded := tool.ForwardedProvider(o.Tool); !forwarded || st.dir != "" || st.key != nil {
		return
	}
	if held, err := tool.WouldHoldKey(c, o.Tool); err != nil || held {
		return
	}
	sys.Note("no %s key in %s and no shared login is stored\n  %s asks you to log in, unless this repo's HOME holds a login (docs/guides/credentials.md)",
		o.Tool, filepath.Join(c.ConfigDir, "env"), o.Tool)
}

// requireClaudeKey refuses a claude session without a key the forwarder can hold, unless the repo's policy sets
// claude_login: a login made inside a session can start work on the vendor's machines, where emu's network rules do
// not apply.
func requireClaudeKey(c *config.Config, o *driver.RunOptions) error {
	if o.Tool != tool.ToolClaude || o.ClaudeLogin {
		return nil
	}
	held, err := tool.WouldHoldKey(c, o.Tool)
	if err != nil || held {
		return err
	}
	return sys.Refuse(fmt.Sprintf("no claude key in %s\n  a /login inside the session can start cloud work outside the sandbox, so it needs claude_login = true in the repo's policy table\n  or a token: run claude setup-token on the host",
		filepath.Join(c.ConfigDir, "env")), "emu secrets set CLAUDE_CODE_OAUTH_TOKEN")
}

// checkHomeLogin looks for a login of the session's tool in the repo's HOME, in the backend d (homeLogin). It runs
// after the seed, which brings a killed session's HOME into the store.
func checkHomeLogin(ctx context.Context, c *config.Config, d driver.Driver, o *driver.RunOptions, slug repopkg.Slug, st stagedLogin) error {
	return homeLogin(c, o, slug, st, func(rel string) (bool, error) {
		if d.Kind().VM() {
			return vm.HomeHolds(c, d.Kind(), slug, rel)
		}
		return dockerdriver.HomeHolds(ctx, c, slug, rel)
	})
}

// homeLogin refuses a claude session whose HOME holds a login unless the repo's policy sets claude_login, also when
// it cannot look: the stored login works over the API host alone. Otherwise it warns (warnHomeLogin).
func homeLogin(c *config.Config, o *driver.RunOptions, slug repopkg.Slug, st stagedLogin, holds func(rel string) (bool, error)) error {
	if o.Tool != tool.ToolClaude || o.ClaudeLogin {
		warnHomeLogin(c, o.Tool, slug, st, holds)
		return nil
	}
	rel := tool.HomeLogin(o.Tool)
	found, err := holds(rel)
	if err != nil {
		return sys.Errorf("cannot check this repo's HOME for a claude login: %v", err)
	}
	if !found {
		return nil
	}
	return sys.Refuse(fmt.Sprintf("this repo's HOME holds a claude login: ~/%s\n  every session of this repo can read it and send it out; claude_login = true in the repo's policy table keeps it\n  deleting it does not revoke it: sign it out at claude.ai/settings/claude-code", rel),
		"emu clean --home "+slug.String())
}

// warnHomeLogin warns when holds finds t's login file in slug's HOME: every session of the repo can read it. The
// warning names the file and what keeps the login on the host. The file is never read. A codex session whose key or
// shared login the forwarder holds (st has a directory) gets none, as the link step replaces the file. It only informs:
// a failed look is a warning too.
func warnHomeLogin(c *config.Config, t tool.Tool, slug repopkg.Slug, st stagedLogin, holds func(rel string) (bool, error)) {
	rel := tool.HomeLogin(t)
	if rel == "" || st.dir != "" {
		return
	}
	found, err := holds(rel)
	if err != nil {
		sys.Warn("cannot check this repo's HOME for a %s login: %v", t, err)
		return
	}
	if !found {
		return
	}
	next := "to keep the login on the host, " + tool.LoginRemedy(t, filepath.Join(c.ConfigDir, "env")) + "; then delete this HOME with its login"
	if held, err := tool.WouldHoldKey(c, t); err == nil && held {
		next = "this session does not use it: the env file holds a key; delete this HOME with its login"
	}
	sys.Warn("this repo's HOME holds a %s login: ~/%s\n  every session of this repo can read it and send it out\n  %s\n%s",
		t, rel, next, sys.TryLine("emu clean --home "+slug.String()))
}
