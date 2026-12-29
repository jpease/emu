package driver_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/tool"
)

// A session with its own login gets no key from the env file, and its key command does not run.
func TestProviderEnvOwnLogin(t *testing.T) {
	c := &config.Config{ConfigDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(c.ConfigDir, "env"), []byte("ANTHROPIC_API_KEY!=exit 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := &driver.RunOptions{Tool: tool.ToolClaude, OwnLogin: true}
	if env, err := driver.ProviderEnv(context.Background(), c, o); err != nil || len(env) != 0 {
		t.Errorf("own login: %q, %v", env, err)
	}
	o.OwnLogin = false
	if _, err := driver.ProviderEnv(context.Background(), c, o); err == nil {
		t.Error("the failing key command did not run")
	}
}
