package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/tool"
)

// A store that does not read refuses every build and session, naming emu pins reset; reset with no tool named removes
// it, and reset naming a tool still refuses (it cannot tell which overrides the file held).
func TestPinsResetRemovesACorruptStore(t *testing.T) {
	c := &config.Config{HostStateDir: t.TempDir()}
	store := clipin.Open(c.HostStateDir)
	if err := os.MkdirAll(filepath.Dir(store.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := clipin.Load(c.HostStateDir); err == nil {
		t.Fatal("a corrupt store loads")
	}
	if err := (pinsResetCommand{tools: []tool.Tool{tool.ToolClaude}}).Exec(c); err == nil {
		t.Error("reset claude got past a corrupt store")
	}
	if err := (pinsResetCommand{}).Exec(c); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the corrupt store is still there: %v", err)
	}
	if _, _, err := clipin.Load(c.HostStateDir); err != nil {
		t.Errorf("after reset: %v", err)
	}
}
