package emu

import (
	"os"
	"path/filepath"

	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// claudeSettings is the --settings JSON that carries the host's commit-attribution rule into a claude session of the
// repo at root (tool.ClaudeAttribution, #214): read from the user settings in CLAUDE_CONFIG_DIR, or ~/.claude when it
// is unset, as Claude Code reads them, and from the repo's settings in the host working tree. A settings file that is
// not valid is named on stderr and contributes nothing.
func claudeSettings(root string) (string, error) {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".claude")
	}
	s, skipped, err := tool.ClaudeAttribution(tool.ClaudeSettingsFiles(dir, root))
	for _, f := range skipped {
		sys.Warn("%s is not valid claude settings; the session gets no commit-attribution keys from it", f)
	}
	return s, err
}
