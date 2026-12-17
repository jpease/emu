package emu

import (
	"path/filepath"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// noteNoCredential prints one note when a session of a tool that takes a provider key has neither one in the env file
// nor a shared login (st, from stageLogin): the tool then opens at its own login prompt. A login in the repo's HOME is
// invisible from the host, so the note says "unless".
func noteNoCredential(c *config.Config, o *driver.RunOptions, st stagedLogin) {
	if _, forwarded := tool.ForwardedProvider(o.Tool); !forwarded || st.dir != "" || st.key != nil {
		return
	}
	if held, err := tool.WouldHoldKey(c, o.Tool); err != nil || held {
		return
	}
	sys.Info("note: no %s key in %s and no shared login is stored; unless this repo's HOME already holds a login, %s opens at its login prompt (docs/guides/credentials.md)",
		o.Tool, filepath.Join(c.ConfigDir, "env"), o.Tool)
}
