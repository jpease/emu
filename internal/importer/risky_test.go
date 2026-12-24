package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
)

// The most specific path wins: a named directory accepts what is below it except the hook and agent settings paths
// deeper in it, which stay blocked until named themselves. A context entry accepts nothing.
func TestAcceptsMostSpecificPathWins(t *testing.T) {
	for _, tc := range []struct {
		name          string
		paths, ctx    []string
		path          string
		wantAccepted  bool
		wantWhySuffix string
	}{
		{"file below a named dir", []string{".raven"}, nil, ".raven/config.toml", true, "accept_risky_paths .raven"},
		{"hook below a named dir", []string{".raven"}, nil, ".raven/git-hooks/pre-commit", false, ""},
		{"hook dir replaced by a symlink", []string{".raven"}, nil, ".raven/git-hooks", false, ""},
		{"hook below a named dir, other case", []string{".raven"}, nil, ".Raven/Git-Hooks/pre-commit", false, ""},
		{"hook dir named too", []string{".raven", ".raven/git-hooks"}, nil, ".raven/git-hooks/pre-commit", true, "accept_risky_paths .raven/git-hooks"},
		{"one hook named", []string{".raven/git-hooks/pre-commit"}, nil, ".raven/git-hooks/pre-commit", true, "accept_risky_paths .raven/git-hooks/pre-commit"},
		{"sibling of the one hook named", []string{".raven/git-hooks/pre-commit"}, nil, ".raven/git-hooks/commit-msg", false, ""},
		{"claude hooks below .claude", []string{".claude"}, nil, ".claude/hooks/guard.sh", false, ""},
		{"claude settings below .claude", []string{".claude"}, nil, ".claude/settings.json", false, ""},
		{"claude commands below .claude", []string{".claude"}, nil, ".claude/commands/ship.md", true, "accept_risky_paths .claude"},
		{"husky named exactly", []string{".husky"}, nil, ".husky/pre-commit", true, "accept_risky_paths .husky"},
		{"hooks nested in a named dir", []string{".agents"}, nil, ".agents/.husky/pre-commit", false, ""},
		{"entries are anchored at the root", []string{"AGENTS.md"}, nil, "docs/AGENTS.md", false, ""},
		{"a name prefix is not a parent", []string{".rav"}, nil, ".raven/config.toml", false, ""},
		{"nothing named", nil, nil, "AGENTS.md", false, ""},
		{"context does not accept", nil, []string{".claude"}, ".claude/hooks/guard.sh", false, ""},
	} {
		why := Acceptance{Paths: tc.paths, Context: tc.ctx}.accepts(tc.path)
		if (why != "") != tc.wantAccepted || !strings.HasSuffix(why, tc.wantWhySuffix) {
			t.Errorf("%s: accepts(%q) = %q, want accepted=%v (%q)", tc.name, tc.path, why, tc.wantAccepted, tc.wantWhySuffix)
		}
	}
}

// A mixed change set still blocks, and the report names both the accepted and the still-blocked path.
func TestAssessMixedChangeSet(t *testing.T) {
	v := assess([]change{
		{path: "AGENTS.md", oldMode: 0o100644, newMode: 0o100644},
		{path: ".raven/git-hooks/pre-commit", oldMode: modeExec, newMode: modeExec},
	}, Acceptance{Paths: []string{"AGENTS.md", ".raven"}})
	r := branchReport{branch: "f", cur: "main", count: "1", v: v}
	if !r.blocks() {
		t.Error("mixed change set does not block")
	}
	want := "   HOOKS AND AGENT CONFIG (run on commit, merge or agent start):\n" +
		"     .raven/git-hooks/pre-commit  (git hooks)\n" +
		"   ACCEPTED BY HOST POLICY (do not block; review before merging):\n" +
		"     AGENTS.md  (agent config; accept_risky_paths AGENTS.md)\n"
	if got := r.String(); !strings.Contains(got, want) {
		t.Errorf("report = %q, want it to contain %q", got, want)
	}
}

// Against real git: accepted changes (a deletion included) import and are listed as accepted; one blocked path next
// to them stops the whole import and both are named; --accept-risky still lets everything through.
func TestImportBundleAcceptRiskyPaths(t *testing.T) {
	accept := []string{"AGENTS.md", ".raven"}
	for _, tc := range []struct {
		name     string
		edit     []string // files the agent writes
		remove   []string // files the agent deletes
		all      bool
		imported bool
		accepted []string
		blocked  []string
	}{
		{"accepted edit and deletion", []string{"AGENTS.md"}, []string{".raven/config.toml"}, false, true,
			[]string{"AGENTS.md", ".raven/config.toml"}, nil},
		{"mixed", []string{"AGENTS.md", ".raven/git-hooks/pre-commit"}, nil, false, false,
			[]string{"AGENTS.md"}, []string{".raven/git-hooks/pre-commit"}},
		{"hook deleted under an accepted dir", nil, []string{".raven/git-hooks/pre-commit"}, false, false,
			nil, []string{".raven/git-hooks/pre-commit"}},
		{"accept-risky stays all or nothing", []string{".raven/git-hooks/pre-commit", ".mcp.json"}, nil, true, true,
			nil, []string{".raven/git-hooks/pre-commit", ".mcp.json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, agent := t.TempDir(), filepath.Join(t.TempDir(), "agent")
			gitT(t, host, "init", "-q", "-b", "main")
			for _, f := range []string{"AGENTS.md", ".raven/config.toml", ".raven/git-hooks/pre-commit"} {
				writeFile(t, host, f)
			}
			gitT(t, host, "add", "-A")
			gitT(t, host, "commit", "-qm", "base")
			gitT(t, host, "clone", "-q", host, agent)
			for _, f := range tc.edit {
				if err := os.WriteFile(filepath.Join(agent, f), []byte("changed\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range tc.remove {
				gitT(t, agent, "rm", "-q", f)
			}
			gitT(t, agent, "add", "-A")
			gitT(t, agent, "commit", "-qm", "agent")
			bundle := filepath.Join(t.TempDir(), "export.bundle")
			gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")

			var err error
			a := Acceptance{All: tc.all, Paths: accept}
			out := captureStdout(t, func() { err = ImportBundle(host, repo.Slug{S: "s"}, bundle, a, Verification{}) })
			if (err == nil) != tc.imported {
				t.Fatalf("import err = %v, want imported=%v\n%s", err, tc.imported, out)
			}
			if got := gitT(t, host, "for-each-ref", "refs/agent/"); (got != "") != tc.imported {
				t.Errorf("refs/agent/* = %q, want imported=%v", got, tc.imported)
			}
			for _, p := range tc.accepted {
				if l := reportLine(out, p); !strings.Contains(l, "accept_risky_paths") {
					t.Errorf("accepted %s not named as accepted (%q):\n%s", p, l, out)
				}
			}
			for _, p := range tc.blocked {
				if l := reportLine(out, p); l == "" || strings.Contains(l, "accept_risky_paths") {
					t.Errorf("blocked %s not named as blocked (%q):\n%s", p, l, out)
				}
			}
			if shown := strings.Contains(out, "ACCEPTED BY HOST POLICY"); shown != (len(tc.accepted) > 0) {
				t.Errorf("accepted section shown = %v, want %v:\n%s", shown, len(tc.accepted) > 0, out)
			}
		})
	}
}

// reportLine is the report's flag line for path, or "".
func reportLine(out, path string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "     "+path+"  (") {
			return l
		}
	}
	return ""
}

// A context path in a branch blocks whether or not a rule lists it; only All lets it through, and accept_risky_paths
// naming it does not.
func TestAssessBlocksCommittedContextPath(t *testing.T) {
	for _, tc := range []struct{ name, path, ctx string }{
		{"risky path", ".claude/settings.json", ".claude"},
		{"hook path", ".claude/hooks/x.sh", ".claude"},
		{"path on no list", "NOTES.md", "NOTES.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, agent := t.TempDir(), filepath.Join(t.TempDir(), "agent")
			gitT(t, host, "init", "-q", "-b", "main")
			writeFile(t, host, "README.md")
			gitT(t, host, "add", "-A")
			gitT(t, host, "commit", "-qm", "base")
			gitT(t, host, "clone", "-q", host, agent)
			writeFile(t, agent, tc.path)
			gitT(t, agent, "add", "-f", tc.path)
			gitT(t, agent, "commit", "-qm", "agent")
			bundle := filepath.Join(t.TempDir(), "export.bundle")
			gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")

			for _, a := range []Acceptance{
				{Context: []string{tc.ctx}},
				{Context: []string{tc.ctx}, Paths: []string{tc.path, tc.ctx}},
				{Context: []string{tc.ctx}, All: true},
			} {
				var err error
				out := captureStdout(t, func() { err = ImportBundle(host, repo.Slug{S: "s"}, bundle, a, Verification{}) })
				if (err == nil) != a.All {
					t.Fatalf("%+v: import err = %v, want imported=%v\n%s", a, err, a.All, out)
				}
				if l := reportLine(out, tc.path); !strings.Contains(l, "context "+tc.ctx+": committed in the session") {
					t.Errorf("%+v: %s not named with the context reason (%q):\n%s", a, tc.path, l, out)
				}
			}
			if got := gitT(t, host, "for-each-ref", "refs/agent/"); got == "" {
				t.Error("--accept-risky did not import")
			}
		})
	}
}

// #207: the harness, editor and environment paths block, at the root and nested, in any case, as add and delete.
func TestAssessBlocksHarnessPaths(t *testing.T) {
	root := []string{".omp/agents/a.md", ".opencode/x.json", "opencode.json", "opencode.jsonc", "mcp.json", ".cursorrules", ".windsurfrules",
		".clinerules", ".continue/config.yaml", ".roo/rules.md", ".aider.conf.yml", "AGENTS.override.md",
		".github/copilot-instructions.md", ".zed/settings.json", ".idea/workspace.xml", ".devcontainer/devcontainer.json",
		".env", ".env.production"}
	nested := []string{"pkg/x/.omp/agents/a.md", "pkg/opencode.json", "pkg/.cursorrules", "pkg/AGENTS.override.md", "pkg/.zed/tasks.json"}
	for _, p := range append(root, nested...) {
		for _, path := range []string{p, strings.ToUpper(p)} {
			for _, c := range []change{
				{path: path, oldMode: 0, newMode: 0o100644},
				{path: path, oldMode: 0o100644, newMode: 0},
			} {
				if v := assess([]change{c}, Acceptance{}); len(v.block) != 1 {
					t.Errorf("%s (%o -> %o) does not block: %+v", path, c.oldMode, c.newMode, v)
				}
			}
		}
	}
	for _, p := range []string{".envrc", "pkg/.env", "src/main.go", "xmcp.json", "mcp.jsonl", "mcp.json5", "mcp.json.md", "opencode.jsonl", "opencode.json5", "myopencode.jsonc", "docs/mcp.json/x"} {
		if v := assess([]change{{path: p, newMode: 0o100644}}, Acceptance{}); len(v.block) != 0 {
			t.Errorf("%s blocks: %+v", p, v)
		}
	}
	if r, _ := classify(change{path: ".envrc", newMode: 0o100644}); r != riskReview {
		t.Errorf(".envrc risk = %v, want review", r)
	}
}

// block_paths blocks at and below its entry; only a strictly deeper accept_risky_paths entry accepts.
func TestAssessBlockPaths(t *testing.T) {
	for _, tc := range []struct {
		name         string
		accept       []string
		path         string
		block, accpt int
	}{
		{"at the entry", nil, "tools/agent-rules", 1, 0},
		{"below, other case", nil, "Tools/Agent-Rules/a.md", 1, 0},
		{"unrelated", nil, "tools/other.md", 0, 0},
		{"accepted by a deeper entry", []string{"tools/agent-rules/docs"}, "tools/agent-rules/docs/a.md", 0, 1},
		{"same entry does not accept", []string{"tools/agent-rules"}, "tools/agent-rules/a.md", 1, 0},
		{"parent does not accept", []string{"tools"}, "tools/agent-rules/a.md", 1, 0},
		{"deeper entry elsewhere", []string{"tools/agent-rules/docs"}, "tools/agent-rules/a.md", 1, 0},
	} {
		v := assess([]change{{path: tc.path, newMode: 0o100644}}, Acceptance{Block: []string{"tools/agent-rules"}, Paths: tc.accept})
		if len(v.block) != tc.block || len(v.accepted) != tc.accpt {
			t.Errorf("%s: %+v", tc.name, v)
		}
		if tc.block == 1 && v.block[0].why != "block_paths tools/agent-rules" {
			t.Errorf("%s: why = %q", tc.name, v.block[0].why)
		}
	}
}

// Spellings a case-insensitive macOS volume opens as a blocked path block too.
func TestLookalikePathsBlock(t *testing.T) {
	a := Acceptance{Block: []string{"host", "caf\u00e9"}, Context: []string{"docs/first"}}
	for _, p := range []string{".pre-commit-con\ufb01g.yaml", ".lfscon\ufb01g", "ho\ufb06/new.sh", "docs/\ufb01rst/x", "cafe\u0301/x",
		".c\u200claude/x"} {
		if v := assess([]change{{path: p, newMode: 0o100644}}, a); len(v.block) != 1 || v.block[0].path != p {
			t.Errorf("%q does not block: %+v", p, v)
		}
	}
	if v := assess([]change{{path: "docs/\u00fcber.md", newMode: 0o100644}}, a); len(v.block)+len(v.accepted)+len(v.review) != 0 {
		t.Errorf("docs/über.md is listed: %+v", v)
	}
}

func TestFoldPath(t *testing.T) {
	for r, s := range asciiFolds {
		if got := foldPath("a" + string(r) + "b"); got != "a"+s+"b" {
			t.Errorf("foldPath(%U) = %q, want %q", r, got, "a"+s+"b")
		}
	}
	for _, same := range [][2]string{{"\u00e9", "e\u0301"}, {"\ud55c\uae00", "\u1112\u1161\u11ab\u1100\u1173\u11af"}, {"x/\u2260", "x/=\u0338"}} {
		if a, b := foldPath(same[0]), foldPath(same[1]); a != b {
			t.Errorf("foldPath(%+q) = %+q, foldPath(%+q) = %+q", same[0], a, same[1], b)
		}
	}
	if got := foldPath("Src/.LFSConfig\t;"); got != "src/.lfsconfig\t;" {
		t.Errorf("ASCII = %q", got)
	}
	if foldPath("cafe") == foldPath("caf\u00e9") {
		t.Error("cafe and café compare equal")
	}
	for _, p := range []string{"\u0301", "a/\u0301"} {
		if got := foldPath(p); !strings.HasSuffix(got, "\ufffd") {
			t.Errorf("foldPath(%+q) = %+q", p, got)
		}
	}
}

// The wider comparison never accepts: an entry for the plain name leaves another spelling blocked, and a spelling of
// an executable path counts as that path.
func TestLookalikeIsNotAccepted(t *testing.T) {
	blocked := func(a Acceptance, p string) bool {
		return len(assess([]change{{path: p, newMode: 0o100644}}, a).block) == 1
	}
	if !blocked(Acceptance{Paths: []string{".lfsconfig"}}, ".lfscon\ufb01g") {
		t.Error(".lfsconﬁg is accepted by .lfsconfig")
	}
	raven := Acceptance{Paths: []string{".raven"}}
	if !blocked(raven, ".raven/git-hoo\u212as/pre-commit") {
		t.Error("a spelling of .raven/git-hooks is accepted by .raven")
	}
	if blocked(raven, ".raven/notes.md") {
		t.Error(".raven/notes.md is not accepted")
	}
}

func TestBlockedLogNamesIgnoredSubmodules(t *testing.T) {
	if got := blockedLog("/r", head{sha: "abc"}, ""); !strings.Contains(got, " --ignore-submodules=none ") {
		t.Errorf("blockedLog = %q", got)
	}
}
