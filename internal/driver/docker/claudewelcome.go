package docker

import (
	"context"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// claudeWelcomeArgs is the `docker run` that marks Claude Code's welcome screens as done in slug's HOME volume
// (wsscript.ClaudeWelcomeScript): network-less, hardened, as the agent user.
func claudeWelcomeArgs(image string, slug repo.Slug) []string {
	return append(helperArgs(), "-v", homeVolume(slug)+":/home/agent", image,
		"bash", "-c", wsscript.ClaudeWelcomeScript, "emu", "/home/agent")
}

// skipClaudeWelcome runs it before recordWatched, so the file counts as emu's own. A failure is a warning: only an
// interactive first start needs the step.
func skipClaudeWelcome(ctx context.Context, c *config.Config, slug repo.Slug) {
	if err := runHelper(ctx, c, "marking claude's welcome screens as done", claudeWelcomeArgs(c.Image, slug)); err != nil {
		sys.Warn("%v\n  claude may stop at its welcome screen", err)
	}
}
