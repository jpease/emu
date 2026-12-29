//go:build integration

package docker

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A claude session needs a held key unless the repo's policy sets claude_login (D-772): the refusals, the opt-in and
// who it covers, and the remedy the refusal prints, with real sessions and a real HOME volume. The key is made up, and claude only prints
// its version.
func TestContainerClaudeLoginGate(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	const key = "ANTHROPIC_API_KEY=sk-ant-made-up\n"
	use := func(env string, optIn bool) {
		t.Helper()
		cfg, policy := t.TempDir(), ""
		if optIn {
			policy = "[repo." + strconv.Quote(repo) + "]\nclaude_login = true\n"
		}
		for name, body := range map[string]string{"env": env, "policy.toml": policy} {
			if err := os.WriteFile(filepath.Join(cfg, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("EMU_CONFIG", cfg)
	}
	claude := func() result { return run(t, repo, "run", "--timeout", "5m", "claude", "--", "--version") }
	starts := func(step string) result {
		t.Helper()
		r := claude()
		if r.rc != 0 || !strings.Contains(r.out, "(Claude Code)") {
			t.Fatalf("%s: claude did not run: rc=%d\n%s", step, r.rc, r.out)
		}
		return r
	}
	refused := func(step, why string) result {
		t.Helper()
		r := claude()
		if r.rc == 0 || !strings.Contains(r.out, why) || strings.Contains(r.out, "(Claude Code)") {
			t.Fatalf("%s: want a refusal saying %q: rc=%d\n%s", step, why, r.rc, r.out)
		}
		return r
	}

	use("", false)
	refused("no key", "no claude key")
	use(key, false)
	starts("held key")

	// A shell session of the repo leaves what a /login would.
	if r := run(t, repo, "run", "--timeout", "5m", "shell", "--", "bash", "-c",
		"mkdir -p ~/.claude && echo made-up >~/.claude/.credentials.json"); r.rc != 0 {
		t.Fatalf("planting the login: rc=%d\n%s", r.rc, r.out)
	}
	r := refused("stored login", "holds a claude login")
	remedy := line(r.out, "  try: emu clean --home ")
	if remedy == "" {
		t.Fatalf("the refusal prints no remedy:\n%s", r.out)
	}

	for step, env := range map[string]string{"opted in with a key": key, "opted in without one": ""} {
		use(env, true)
		r := starts(step)
		if !strings.Contains(r.out, "holds a claude login") || !strings.Contains(r.out, "holds no claude key") ||
			strings.Contains(r.out, "ANTHROPIC_API_KEY held by") {
			t.Errorf("%s: want its own login and no held key:\n%s", step, r.out)
		}
	}
	// A schedule's tick is unattended: it holds the key although the repo opted in.
	use(key, true)
	t.Run("scheduled", func(t *testing.T) {
		t.Setenv("EMU_SCHEDULE_TICK", "1")
		if r := claude(); r.rc != 0 || !strings.Contains(r.out, "ANTHROPIC_API_KEY held by") {
			t.Errorf("rc=%d, want the key held:\n%s", r.rc, r.out)
		}
	})

	use(key, false)
	// --force stands in for the yes at a terminal.
	if r := run(t, repo, "clean", "--force", "--home", remedy); r.rc != 0 {
		t.Fatalf("emu clean --home: rc=%d\n%s", r.rc, r.out)
	}
	starts("after the remedy")
}
