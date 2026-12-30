package policy

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
)

// loadWarnings is what Load prints on standard error for a policy file of text, loaded twice.
func loadWarnings(t *testing.T, text string) string {
	t.Helper()
	c := &config.Config{ConfigDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(c.ConfigDir, PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	_, err = Load(c)
	_, again := Load(c)
	os.Stderr = stderr
	_ = w.Close()
	out, _ := io.ReadAll(r)
	if err != nil || again != nil {
		t.Fatalf("Load: %v, %v", err, again)
	}
	return string(out)
}

// A registry host in a global list is the owner's choice, so the policy loads; the command says once what it opens.
func TestLoadWarnsOfAGlobalRegistryHost(t *testing.T) {
	out := loadWarnings(t, "allow_dev = [\"mine.example\", \"upload.pypi.org\"]\nallow_llm = [\"registry-1.docker.io\"]\n")
	for _, want := range []string{"allow_dev: upload.pypi.org is a registry host", "allow_llm: registry-1.docker.io is an image registry host"} {
		if strings.Count(out, want) != 1 {
			t.Errorf("want %q once: %q", want, out)
		}
	}
	if strings.Contains(out, "mine.example") {
		t.Errorf("a host that is no registry's is named: %q", out)
	}
}
