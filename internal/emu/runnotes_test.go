package emu

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/tool"
)

func TestNoteNoCredential(t *testing.T) {
	c := &config.Config{ConfigDir: t.TempDir()}
	cases := []struct {
		name string
		env  string
		tool tool.Tool
		st   stagedLogin
		note bool
	}{
		{"no env file", "", tool.ToolClaude, stagedLogin{}, true},
		{"env file without the tool's key", "OPENAI_API_KEY=sk-x\n", tool.ToolClaude, stagedLogin{}, true},
		{"key held", "ANTHROPIC_API_KEY=sk-x\n", tool.ToolClaude, stagedLogin{}, false},
		{"shared login staged", "", tool.ToolCodex, stagedLogin{dir: "/x"}, false},
		{"shell takes no key", "", tool.ToolShell, stagedLogin{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			envPath := filepath.Join(c.ConfigDir, "env")
			_ = os.Remove(envPath)
			if tc.env != "" {
				if err := os.WriteFile(envPath, []byte(tc.env), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := captureStderr(t, func() { noteNoCredential(c, &driver.RunOptions{Tool: tc.tool}, tc.st) })
			if has := strings.Count(got, "note: no "+string(tc.tool)+" key") == 1; has != tc.note {
				t.Errorf("output %q, want note = %v", got, tc.note)
			}
		})
	}
}
