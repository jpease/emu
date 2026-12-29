package vm

import (
	"context"

	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// claudeWelcomeCommand marks Claude Code's welcome screens as done in the agent's HOME (wsscript.ClaudeWelcomeScript).
func (l layout) claudeWelcomeCommand() string {
	return l.refreshScript(wsscript.ClaudeWelcomeScript, l.home)
}

// skipClaudeWelcome runs it for a claude session whose key is held, once home.tar is in and before HOME is listed, so
// the file counts as emu's own. A failure is a warning: only an interactive first start needs the step.
func (s *session) skipClaudeWelcome(ctx context.Context) error {
	if !s.p.keys.SkipsClaudeWelcome(s.p.tool) {
		return nil
	}
	if err := s.push.ssh(ctx, s.p.admin, s.lay().claudeWelcomeCommand(), cmdIO{}); err != nil && ctx.Err() == nil {
		sys.Warn("cannot mark claude's welcome screens as done: %v\n  claude may stop at its welcome screen", err)
	}
	return nil
}
