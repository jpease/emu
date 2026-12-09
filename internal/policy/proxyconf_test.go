package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/proxy"
)

func TestRenderProxyConfigFiles(t *testing.T) {
	root, cfgDir, state := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "proxy"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"squid.conf.in": "@LISTENERS@\n@SOURCES@\n@BIND@\n@EGRESS@\n",
		"allow-llm-claude.txt": "a.com\n", "allow-llm-codex.txt": "o.com\n", "allow-llm-gemini.txt": "g.com\n",
		"allow-dev.txt": "b.com\n", "allow-swift.txt": "c.com\n"} {
		if err := os.WriteFile(filepath.Join(root, "proxy", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := &config.Config{Root: root, ConfigDir: cfgDir, StateDir: state}
	t.Setenv(proxy.PoolLLMEnv, "")
	t.Setenv(proxy.PoolDevEnv, "")
	t.Setenv(proxy.ProxyDirEnv, "")
	if err := RenderProxyConfig(c); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv(proxy.ProxyDirEnv); got != proxy.ProxyDir(c) {
		t.Errorf("%s = %q, want %q", proxy.ProxyDirEnv, got, proxy.ProxyDir(c))
	}
	b, _ := os.ReadFile(filepath.Join(proxy.ProxyDir(c), "allow-dev.txt"))
	if string(b) != "b.com\n" {
		t.Errorf("without extras allow-dev.txt = %q", b)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, PolicyFile), []byte("allow_dev = [\"extra.io\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RenderProxyConfig(c); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(proxy.ProxyDir(c), "allow-dev.txt"))
	if !strings.HasSuffix(string(b), "extra.io\n") {
		t.Errorf("allow-dev.txt = %q", b)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, PolicyFile), []byte("allow_llm = [\"https://bad.io\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := RenderProxyConfig(c)
	if err == nil || !strings.Contains(err.Error(), "allow_llm:1:") {
		t.Errorf("invalid extras error = %v", err)
	}
}

// The warning compares the running proxy's digest label with what the current policy renders, writes nothing, and is
// silent when the proxy is not running (#239).
func TestStaleProxyWarning(t *testing.T) {
	root, cfgDir, state := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "proxy"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"squid.conf.in": "@LISTENERS@\n@SOURCES@\n@BIND@\n@EGRESS@\n",
		"allow-llm-claude.txt": "a.com\n", "allow-llm-codex.txt": "o.com\n", "allow-llm-gemini.txt": "g.com\n",
		"allow-dev.txt": "b.com\n", "allow-swift.txt": "c.com\n"} {
		if err := os.WriteFile(filepath.Join(root, "proxy", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := &config.Config{Root: root, ConfigDir: cfgDir, StateDir: state}
	t.Setenv(proxy.PoolLLMEnv, "")
	t.Setenv(proxy.PoolDevEnv, "")
	files, err := renderFiles(c)
	if err != nil {
		t.Fatal(err)
	}
	current := proxy.FilesDigest(files)
	reader := func(digest string, up bool) func() (string, bool) { return func() (string, bool) { return digest, up } }

	for _, tc := range []struct {
		name   string
		digest string
		up     bool
		warn   bool
	}{
		{"current", current, true, false},
		{"older", "0123456789abcdef", true, true},
		{"no label", "", true, true},
		{"not running", "0123456789abcdef", false, false},
	} {
		got, err := StaleProxyWarning(c, reader(tc.digest, tc.up))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if tc.warn != (got != "") || tc.warn && !strings.Contains(got, "emu reload") {
			t.Errorf("%s: warning = %q, want warning %v naming emu reload", tc.name, got, tc.warn)
		}
	}
	// An allowlist edit changes the rendered digest, so the proxy started from the old files is stale.
	if err := os.WriteFile(filepath.Join(cfgDir, PolicyFile), []byte("allow_dev = [\"extra.io\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := StaleProxyWarning(c, reader(current, true)); err != nil || !strings.Contains(got, "emu reload") {
		t.Errorf("after an edit: %q, %v; want the warning", got, err)
	}
	if _, err := os.Stat(proxy.ProxyDir(c)); err == nil {
		t.Errorf("%s exists: the check must not write the rendered files", proxy.ProxyDir(c))
	}
}
