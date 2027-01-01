package policy

import (
	"slices"
	"strings"
	"testing"
)

// accept_risky_paths is per repo, cleaned for the importer, listed by policy show, and refused when it is not a
// literal path inside the repo.
func TestPolicyAcceptRiskyPaths(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\naccept_risky_paths = [\"AGENTS.md\", \".raven/\", \".raven/git-hooks/pre-commit\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"AGENTS.md", ".raven", ".raven/git-hooks/pre-commit"}
	if got := p.Repo("/r").AcceptRiskyPaths; !slices.Equal(got, want) {
		t.Errorf("Repo(/r).AcceptRiskyPaths = %q, want %q", got, want)
	}
	if got := p.AcceptRiskySetting("/r"); !slices.Equal(got, []Effective{{"accept_risky_paths", "AGENTS.md .raven .raven/git-hooks/pre-commit", FromRepo}}) {
		t.Errorf("policy show = %+v", got)
	}
	if p.Repo("/elsewhere").AcceptRiskyPaths != nil || p.AcceptRiskySetting("/elsewhere") != nil {
		t.Error("accept_risky_paths leaked to another repo")
	}
	for _, tc := range []struct{ name, entry, want string }{
		{"glob", "*.md", "glob characters"},
		{"absolute", "/AGENTS.md", "relative to the repo root"},
		{"escaping", "../x", "no empty, . or .. components"},
		{"inner dotdot", ".raven/../.husky", "no empty, . or .. components"},
		{"dot", ".", "no empty, . or .. components"},
		{"empty", "", "no empty, . or .. components"},
		{"double slash", ".raven//x", "no empty, . or .. components"},
		{"git dir", ".git/hooks", ".git is not part of an import"},
	} {
		text := "[repo.\"/r\"]\naccept_risky_paths = [\"" + tc.entry + "\"]\n"
		if _, err := ParsePolicy("p.toml", text); err == nil || !strings.Contains(err.Error(), "accept_risky_paths: ") ||
			!strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	if _, err := ParsePolicy("p.toml", `accept_risky_paths = ["AGENTS.md"]`); err == nil ||
		!strings.Contains(err.Error(), "accept_risky_paths: only allowed inside") {
		t.Errorf("global accept_risky_paths: %v", err)
	}
}

// acknowledged_secrets is per repo, kept byte for byte, listed by policy show as entries that paste back, and refused
// when malformed or global.
func TestPolicyAcknowledgedSecrets(t *testing.T) {
	commit := strings.Repeat("a", 40)
	want := []string{commit + ":testdata/x.pem:private-key:1", commit + ":a:b \"q\" \u202e\U000e0041.txt:jwt:2"}
	p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nacknowledged_secrets = [\""+want[0]+"\", \""+commit+`:a:b \"q\" \u202E\U000E0041.txt:jwt:2"]`+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Repo("/r").AcknowledgedSecrets; !slices.Equal(got, want) {
		t.Errorf("AcknowledgedSecrets = %q, want %q", got, want)
	}
	es := p.AcknowledgedSecretsSetting("/r")
	if len(es) != 1 || es[0].Source != FromRepo || strings.ContainsAny(es[0].Value, "\u202e\U000e0041") {
		t.Fatalf("policy show = %+v", es)
	}
	if got, ok := es[0].Paths(); !ok || !slices.Equal(got, want) {
		t.Errorf("policy show entries = %q, %v", got, ok)
	}
	if p.Repo("/x").AcknowledgedSecrets != nil || p.AcknowledgedSecretsSetting("/x") != nil {
		t.Error("acknowledged_secrets leaked to another repo")
	}
	if _, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nacknowledged_secrets = [\"testdata/x.pem:private-key:1\"]\n"); err == nil ||
		!strings.Contains(err.Error(), "acknowledged_secrets: ") || !strings.Contains(err.Error(), "COMMIT:PATH:RULE:LINE") {
		t.Errorf("malformed entry: %v", err)
	}
	if _, err := ParsePolicy("p.toml", "acknowledged_secrets = [\""+want[0]+"\"]"); err == nil ||
		!strings.Contains(err.Error(), "acknowledged_secrets: only allowed inside") {
		t.Errorf("global acknowledged_secrets: %v", err)
	}
}

// block_paths is per repo, cleaned like accept_risky_paths, listed by policy show, and refused when not a literal path.
func TestPolicyBlockPaths(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nblock_paths = [\"tools/agent-rules/\", \".mytool\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Repo("/r").BlockPaths; !slices.Equal(got, []string{"tools/agent-rules", ".mytool"}) {
		t.Errorf("BlockPaths = %q", got)
	}
	if got := p.BlockPathsSetting("/r"); !slices.Equal(got, []Effective{{"block_paths", "tools/agent-rules .mytool", FromRepo}}) {
		t.Errorf("policy show = %+v", got)
	}
	if p.Repo("/x").BlockPaths != nil || p.BlockPathsSetting("/x") != nil {
		t.Error("block_paths leaked to another repo")
	}
	for _, tc := range []struct{ entry, want string }{
		{"*.md", "glob characters"}, {"/abs", "relative to the repo root"}, {"../x", "no empty, . or .. components"},
		{".git/hooks", ".git is not part of an import"},
	} {
		if _, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nblock_paths = [\""+tc.entry+"\"]\n"); err == nil ||
			!strings.Contains(err.Error(), "block_paths: ") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.entry, err, tc.want)
		}
	}
	if _, err := ParsePolicy("p.toml", `block_paths = ["x"]`); err == nil || !strings.Contains(err.Error(), "block_paths: only allowed inside") {
		t.Errorf("global block_paths: %v", err)
	}
}
