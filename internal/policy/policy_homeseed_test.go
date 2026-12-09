package policy

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
)

// home_seed is global only: parsed into entries, shown by policy show with its source, applied to every repo, and
// refused inside a [repo] table, with a bad entry or an unknown entry key named.
func TestPolicyHomeSeed(t *testing.T) {
	p, err := ParsePolicy("p.toml", `home_seed = [
  { from = "~/.claude/CLAUDE.md" },
  { from = "/opt/team/AGENTS.md", to = ".omp/agent/AGENTS.md" },
]

[repo."/r/app"]
tool = "shell"
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.HomeSeed) != 2 || p.HomeSeed[1].To != ".omp/agent/AGENTS.md" {
		t.Fatalf("home_seed %+v", p.HomeSeed)
	}
	for _, repo := range []string{"/r/app", "/r/other"} {
		o := &driver.RunOptions{Given: map[string]bool{}}
		got := FormatEffective(p.Apply(o, repo, driver.Defaults{}))
		if want := "home_seed  ~/.claude/CLAUDE.md, /opt/team/AGENTS.md -> .omp/agent/AGENTS.md # policy\n"; !strings.Contains(got, want) {
			t.Errorf("%s: policy show:\n%s\nlacks %q", repo, got, want)
		}
		if len(o.HomeSeed) != 2 {
			t.Errorf("%s: o.HomeSeed %+v", repo, o.HomeSeed)
		}
	}
	empty, err := ParsePolicy("p.toml", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := FormatEffective(empty.Apply(&driver.RunOptions{Given: map[string]bool{}}, "/r/app", driver.Defaults{})); strings.Contains(got, "home_seed") {
		t.Errorf("an unset home_seed is listed:\n%s", got)
	}

	for _, tc := range []struct{ name, text, want string }{
		{"in a repo table", "[repo.\"/r/app\"]\nhome_seed = [{ from = \"~/.claude/CLAUDE.md\" }]\n", "home_seed only outside [repo] tables"},
		{"credential store", `home_seed = [{ from = "~/.codex/auth.json" }]`, `home_seed: policy home_seed from "~/.codex/auth.json": "auth.json" matches`},
		{"emu's env file", `home_seed = [{ from = "~/.config/emu/env" }]`, "~/.config/emu is a credential or session store"},
		{"relative from", `home_seed = [{ from = ".claude" }]`, "give ~/PATH or an absolute path"},
		{"missing from", `home_seed = [{ to = "x" }]`, "give ~/PATH or an absolute path"},
		{"reserved to", `home_seed = [{ from = "/opt/x", to = "emu-outbox/x" }]`, "~/emu-outbox is emu's own"},
		{"unknown entry key", `home_seed = [{ src = "~/x" }]`, "unknown key(s) home_seed.src"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}
