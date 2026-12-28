package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// Every command that acts on one workspace takes --workspace, and none takes it with --task.
func TestCommandsTakeAWorkspace(t *testing.T) {
	for _, line := range []string{"run", "import", "review", "diff", "land --import", "land --branch x", "sync", "verify --branch x", "outbox", "rm", "clean",
		"mcp log", "mcp queue", "mcp show 1", "mcp file", "mcp drop 1"} {
		args := append(strings.Fields(line), "--workspace", "two")
		if _, err := ParseCommand(args); err != nil {
			t.Errorf("emu %q: %v", args, err)
		}
		if _, err := ParseCommand(append(args, "--task", "fix")); err == nil {
			t.Errorf("emu %q --task fix is accepted", args)
		}
	}
	if _, err := ParseCommand([]string{"diff", "--task", "fix", "."}); err != nil {
		t.Errorf("emu diff --task: %v", err)
	}
	var ue sys.UsageError
	if _, err := ParseCommand([]string{"verify", "--workspace", "two"}); !errors.As(err, &ue) || !strings.Contains(ue.Msg, "--branch") {
		t.Errorf("emu verify --workspace without --branch: %v", err)
	}
}
