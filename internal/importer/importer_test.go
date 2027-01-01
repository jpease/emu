package importer

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func TestParseImport(t *testing.T) {
	t.Parallel()
	cases := []struct {
		args []string
		want ImportOptions
	}{
		{nil, ImportOptions{RepoArg: "."}},
		{[]string{"repo"}, ImportOptions{RepoArg: "repo"}},
		{[]string{"--accept-risky"}, ImportOptions{RepoArg: ".", Accept: Overrides{Risky: true}}},
		{[]string{"repo", "--accept-risky"}, ImportOptions{RepoArg: "repo", Accept: Overrides{Risky: true}}},
		{[]string{"--accept-secrets"}, ImportOptions{RepoArg: ".", Accept: Overrides{Secrets: true}}},
		{[]string{"--accept-secrets", "repo", "--accept-risky"}, ImportOptions{RepoArg: "repo", Accept: Overrides{Risky: true, Secrets: true}}},
	}
	for _, c := range cases {
		got, err := ParseImport(c.args)
		if err != nil || got != c.want {
			t.Errorf("ParseImport(%q) = %+v, %v; want %+v", c.args, got, err, c.want)
		}
	}
	got, err := ParseImport([]string{"--task", "fix-login", "repo", "--accept-risky"})
	if err != nil || got.Task == nil || got.Task.String() != "fix-login" || got.RepoArg != "repo" || got.Accept != (Overrides{Risky: true}) {
		t.Errorf("--task: %+v, %v", got, err)
	}
	for _, args := range [][]string{{"-h"}, {"--bogus"}, {"a", "b"}, {"--task"}, {"--task", "Bad"}, {"--task", "../x"}} {
		var ue sys.UsageError
		if _, err := ParseImport(args); !errors.As(err, &ue) {
			t.Errorf("ParseImport(%q) err = %v, want UsageError", args, err)
		}
	}
}

func TestParseRawDiff(t *testing.T) {
	t.Parallel()
	out := ":000000 100644 0000000 587be6b A\x00.claude/s.json\x00:100644 100755 1111111 2222222 M\x00a b\nc\x00"
	want := []change{
		{path: ".claude/s.json", oldMode: 0, newMode: 0o100644},
		{path: "a b\nc", oldMode: 0o100644, newMode: modeExec},
	}
	if got, err := parseRawDiff(out); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("parseRawDiff = %+v, %v; want %+v", got, err, want)
	}
	if got, err := parseRawDiff(""); err != nil || len(got) != 0 {
		t.Errorf("parseRawDiff(\"\") = %+v, %v", got, err)
	}
	for _, bad := range []string{
		":000000 100644 0000000 587be6b A\x00",          // no path
		"000000 100644 0000000 587be6b A\x00x\x00",      // no leading colon
		":000000 100644 0000000 A\x00x\x00",             // missing field
		":000000 10x644 0000000 587be6b A\x00x\x00",     // mode not octal
		":000000 100644 0000000 587be6b A\x00x\x00junk", // dangling entry
	} {
		if _, err := parseRawDiff(bad); err == nil {
			t.Errorf("parseRawDiff(%q) accepted", bad)
		}
	}
}

func TestParseHeads(t *testing.T) {
	t.Parallel()
	sha1, sha256 := strings.Repeat("a", 40), strings.Repeat("b", 64)
	got, err := parseHeads(sha1 + " refs/heads/main\n\n" + sha256 + " refs/heads/feat/x\n")
	want := []head{{branch: "main", sha: sha1}, {branch: "feat/x", sha: sha256}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("parseHeads = %+v, %v; want %+v", got, err, want)
	}
	for _, bad := range []string{
		sha1 + " refs/tags/v1",
		sha1 + " HEAD",
		sha1 + " refs/heads/",
		sha1 + " refs/heads/x:refs/heads/victim",
		sha1 + " refs/heads/a*",
		"xyz refs/heads/main",
		sha1,
	} {
		if _, err := parseHeads(bad); err == nil {
			t.Errorf("parseHeads(%q) accepted", bad)
		}
	}
}

const blob fileMode = 0o100644

func mod(p string) change { return change{path: p, oldMode: blob, newMode: blob} }

type classifyCase struct {
	c   change
	why string
}

func checkClassify(t *testing.T, want risk, cases []classifyCase) {
	t.Helper()
	for _, c := range cases {
		if r, why := classify(c.c); r != want || why != c.why {
			t.Errorf("classify(%+v) = %d %q, want %d %q", c.c, r, why, want, c.why)
		}
	}
}

func TestClassifyBlock(t *testing.T) {
	t.Parallel()
	checkClassify(t, riskBlock, []classifyCase{
		{mod(".claude/settings.json"), "agent config"},
		{mod(".claude/hooks/guard.py"), "agent config"},
		{mod(".Claude/settings.json"), "agent config"},
		{change{path: ".claude", newMode: modeSymlink}, "agent config"},
		{change{path: ".claude/settings.json", oldMode: blob}, "agent config"},
		{mod(".codex/config.toml"), "agent config"},
		{mod(".gemini/settings.json"), "agent config"},
		{mod(".agents/skills/x/SKILL.md"), "agent config"},
		{mod(".mcp.json"), "agent config"},
		{mod("mcp.json"), "agent config"},
		{mod("pkg/mcp.json"), "agent config"},
		{mod("opencode.jsonc"), "agent config"},
		{mod("pkg/opencode.jsonc"), "agent config"},
		{mod("AGENTS.md"), "agent config"},
		{mod("CLAUDE.md"), "agent config"},
		{mod("docs/CLAUDE.md"), "agent config"},
		{mod("GEMINI.md"), "agent config"},
		{mod(".raven/git-hooks/commit-msg"), "git hooks"},
		{mod(".githooks/pre-commit"), "git hooks"},
		{mod(".husky/pre-push"), "git hooks"},
		{mod(".pre-commit-config.yaml"), "git hooks"},
		{mod("lefthook.yml"), "git hooks"},
		{mod(".gitattributes"), "git checkout config"},
		{mod("sub/.gitattributes"), "git checkout config"},
		{change{path: ".gitattributes", oldMode: blob}, "git checkout config"},
		{mod(".lfsconfig"), "git checkout config"},
		{mod(".gitmodules"), "git checkout config"},
		{mod(".vscode/tasks.json"), "editor config"},
		{mod(".vscode/settings.json"), "editor config"},
		{mod(".devcontainer/Dockerfile"), "editor config"},
		{mod(".devcontainer/compose.yaml"), "editor config"},
	})
}

func TestClassifyReview(t *testing.T) {
	t.Parallel()
	checkClassify(t, riskReview, []classifyCase{
		{change{path: "docs/link", newMode: modeSymlink}, "symlink"},
		{change{path: "vendor/lib", newMode: modeGitlink}, "submodule"},
		{change{path: "bin/tool", oldMode: blob, newMode: modeExec}, "made executable"},
		{change{path: "bin/new", newMode: modeExec}, "made executable"},
		{mod(".cargo/config.toml"), "build, CI or toolchain"},
		{mod(".yarnrc.yml"), "build, CI or toolchain"},
		{mod(".npmrc"), "build, CI or toolchain"},
		{mod("justfile"), "build, CI or toolchain"},
		{mod("Justfile"), "build, CI or toolchain"},
		{mod("App.xcodeproj/xcshareddata/xcschemes/App.xcscheme"), "build, CI or toolchain"},
		{mod("rust-toolchain.toml"), "build, CI or toolchain"},
		{mod("mise.toml"), "build, CI or toolchain"},
		{mod("tools/gen.py"), "build, CI or toolchain"},
		{mod("Makefile"), "build, CI or toolchain"},
		{mod("src/build.rs"), "build, CI or toolchain"},
		{mod(".github/workflows/ci.yml"), "build, CI or toolchain"},
		{mod("scripts/run.sh"), "build, CI or toolchain"},
		{mod("Package.swift"), "build, CI or toolchain"},
		{mod("app/App.xcodeproj/project.pbxproj"), "build, CI or toolchain"},
		{mod("go.mod"), "build, CI or toolchain"},
		{mod(".envrc"), "build, CI or toolchain"},
		{mod("x/package.json"), "build, CI or toolchain"},
		{mod("Dockerfile"), "container build"},
		{mod("dockerfile"), "container build"},
		{mod("svc/api/Dockerfile"), "container build"},
		{mod("Dockerfile.dev"), "container build"},
		{mod("docker/api.Dockerfile"), "container build"},
		{mod("Containerfile"), "container build"},
		{mod("images/Containerfile.ci"), "container build"},
		{mod("worker.containerfile"), "container build"},
		{mod("compose.yaml"), "container build"},
		{mod("compose.yml"), "container build"},
		{mod("compose.override.yaml"), "container build"},
		{mod("Dockerfile-prod"), "container build"},
		{mod("build/Containerfile_ci"), "container build"},
		{mod("docker-compose-dev.yml"), "container build"},
		{mod("compose_ci.yaml"), "container build"},
		{mod("docker-bake-release.hcl"), "container build"},
		{mod("deploy/docker-compose.yml"), "container build"},
		{mod("docker-compose.prod.yaml"), "container build"},
		{mod("Docker-Compose.YML"), "container build"},
		{mod("docker-bake.hcl"), "container build"},
		{mod("docker-bake.override.hcl"), "container build"},
		{mod("ci/docker-bake.json"), "container build"},
		{change{path: "Dockerfile", oldMode: blob}, "container build"},
		{change{path: "compose.yaml", newMode: modeSymlink}, "symlink"},
		{mod(".github/docker/Dockerfile"), "build, CI or toolchain"},
		{mod(".dockerignore"), "dotfile"},
		{mod("lib/.Dockerfile"), "dotfile"},
		{mod(".editorconfig"), "dotfile"},
		{mod("web/.eslintrc.cjs"), "dotfile"},
	})
}

func TestClassifyNone(t *testing.T) {
	t.Parallel()
	checkClassify(t, riskNone, []classifyCase{
		{mod("src/main.rs"), ""},
		{mod("README.md"), ""},
		{mod("lib/notmakefile.txt"), ""},
		{mod("docs/package.jsonl"), ""},
		{mod("docs/AGENTS.md.txt"), ""},
		{mod("docs/dockerfiles.md"), ""},
		{mod("src/mydockerfile"), ""},
		{mod("composer.json"), ""},
		{mod("composer.lock"), ""},
		{mod("docs/compose.md"), ""},
		{mod("compose.yaml.txt"), ""},
		{mod("docker-bake.hcl.bak"), ""},
		{mod("Dockerfile/README.md"), ""},
		{mod("src/claude/main.go"), ""},
		{change{path: "bin/tool", oldMode: modeExec, newMode: modeExec}, ""},
		{change{path: "docs/link", oldMode: modeSymlink}, ""},
	})
}

// A changeset that is a plain file is not listed; every other path under .changeset, and a changeset with another
// mode, is.
func TestClassifyChangeset(t *testing.T) {
	t.Parallel()
	checkClassify(t, riskNone, []classifyCase{
		{mod(".changeset/a.md"), ""},
		{change{path: ".changeset/a.md", newMode: blob}, ""},
		{change{path: ".changeset/a.md", oldMode: modeExec, newMode: blob}, ""},
		{change{path: ".changeset/a.md", oldMode: modeSymlink, newMode: blob}, ""},
		{change{path: ".changeset/a.md", oldMode: blob}, ""},
		{mod(".changeset/A.MD"), ""},
		{mod(".CHANGESET/a.md"), ""},
	})
	checkClassify(t, riskReview, []classifyCase{
		{change{path: ".changeset/a.md", newMode: modeSymlink}, "symlink"},
		{change{path: ".changeset/a.md", newMode: modeGitlink}, "submodule"},
		{change{path: ".changeset/a.md", oldMode: blob, newMode: modeExec}, "made executable"},
		{change{path: ".changeset/a.md", newMode: modeExec}, "made executable"},
		{change{path: ".changeset/a.md", oldMode: modeExec, newMode: modeExec}, "dotfile"},
		{change{path: ".changeset/a.md", oldMode: blob, newMode: 0o100664}, "dotfile"},
		{change{path: ".changeset", newMode: modeSymlink}, "symlink"},
		{mod(".changeset/config.json"), "dotfile"},
		{change{path: ".changeset/config.json", oldMode: blob}, "dotfile"},
		{mod(".changeset/README.md"), "dotfile"},
		{mod(".changeset/readme.MD"), "dotfile"},
		{mod(".changeset/x/y.md"), "dotfile"},
		{mod("pkg/.changeset/a.md"), "dotfile"},
		{mod(".changeset/Dockerfile.md"), "container build"},
	})
	checkClassify(t, riskBlock, []classifyCase{
		{mod(".changeset/CLAUDE.md"), "agent config"},
		{mod(".changeset/AGENTS.md"), "agent config"},
	})
}

func TestAssess(t *testing.T) {
	t.Parallel()
	v := assess([]change{
		{path: "README.md", oldMode: 0o100644, newMode: 0o100644},
		{path: ".claude/settings.json", newMode: 0o100644},
		{path: "Makefile", oldMode: 0o100644, newMode: 0o100644},
	}, Acceptance{})
	want := verdict{
		block:  []flag{{path: ".claude/settings.json", why: "agent config"}},
		review: []flag{{path: "Makefile", why: "build, CI or toolchain"}},
	}
	if !reflect.DeepEqual(v, want) {
		t.Errorf("assess = %+v, want %+v", v, want)
	}
	if v := assess(nil, Acceptance{}); v.block != nil || v.review != nil {
		t.Errorf("assess(nil) = %+v", v)
	}
}

// gitT turns off auto-maintenance: a commit would otherwise start a detached `git maintenance run` that creates and
// removes .git/objects/maintenance.lock while a test copies or lists the repo (#13).
func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	pre := []string{"-c", "gc.auto=0", "-c", "maintenance.auto=false", "-C", dir}
	out, err := exec.Command("git", append(pre, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, dir, name string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// importBundle against real git: a branch touching agent config must not reach refs/agent/* without --accept-risky,
// also when it shares no history with HEAD.
func TestImportBundleBlocksAgentConfig(t *testing.T) {
	cases := []struct {
		name     string
		file     string
		orphan   bool
		accept   bool
		imported bool
	}{
		{"agent config blocked", ".claude/settings.json", false, false, false},
		{"agent config accepted", ".claude/settings.json", false, true, true},
		{"plain file", "notes.txt", false, false, true},
		{"unrelated history, agent config", ".claude/settings.json", true, false, false},
		{"unrelated history, plain file", "notes.txt", true, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			host, agent := t.TempDir(), filepath.Join(t.TempDir(), "agent")
			gitT(t, host, "init", "-q", "-b", "main")
			writeFile(t, host, "README.md")
			gitT(t, host, "add", "-A")
			gitT(t, host, "commit", "-qm", "base")
			gitT(t, host, "clone", "-q", host, agent)
			if c.orphan {
				gitT(t, agent, "checkout", "-q", "--orphan", "other")
			}
			writeFile(t, agent, c.file)
			gitT(t, agent, "add", "-A")
			gitT(t, agent, "commit", "-qm", "agent")
			bundle := filepath.Join(t.TempDir(), "export.bundle")
			gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")

			err := ImportBundle(host, repo.Slug{S: "slug"}, bundle, Acceptance{Accept: Overrides{Risky: c.accept}}, Verification{})
			if (err == nil) != c.imported {
				t.Fatalf("importBundle err = %v, want imported=%v", err, c.imported)
			}
			got := gitT(t, host, "for-each-ref", "--format=%(objectname)", "refs/agent/slug/")
			want := ""
			if c.imported {
				want = gitT(t, agent, "for-each-ref", "--format=%(objectname)", "refs/heads/")
			}
			if got != want {
				t.Errorf("refs/agent/slug/* = %q, want %q", got, want)
			}
		})
	}
}

// The bundle fetch brings in objects only: no FETCH_HEAD and no ref but refs/agent/<slug>/*.
func TestImportBundleWritesOnlyNamespacedRefs(t *testing.T) {
	host, agent := agentClone(t)
	writeFile(t, agent, "one.txt")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "one")
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	if err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if _, err := os.Stat(filepath.Join(host, ".git", "FETCH_HEAD")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("FETCH_HEAD after import: stat err = %v, want not exist", err)
	}
	got := gitT(t, host, "for-each-ref", "--format=%(refname)")
	if want := "refs/agent/s/main\nrefs/heads/main"; got != want {
		t.Errorf("refs after import = %q, want %q", got, want)
	}
}

// forgeBundleHead writes a copy of bundle whose header also lists sha as refs/heads/<name>, as a sandbox that
// controls the export stream can: git verifies such a bundle and list-heads prints the name verbatim.
func forgeBundleHead(t *testing.T, bundle, sha, name string) string {
	t.Helper()
	data, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	end := strings.Index(s, "\n\n")
	if end < 0 {
		t.Fatalf("no header end in %s", bundle)
	}
	out := filepath.Join(t.TempDir(), "forged.bundle")
	if err := os.WriteFile(out, []byte(s[:end+1]+sha+" refs/heads/"+name+"\n"+s[end+1:]), 0o644); err != nil {
		t.Fatal(err)
	}
	return out
}

// A bundle head whose name is not a branch name git accepts is refused before the fetch, so no ref anywhere in the
// host repo moves, even with every gate waived: a ':' makes the fetch's source refspec a src:dst that git writes.
func TestImportBundleRefusesHostileHeadNames(t *testing.T) {
	host, agent := agentClone(t)
	base := gitT(t, host, "rev-parse", "HEAD")
	writeFile(t, agent, "one.txt")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "one")
	tip := gitT(t, agent, "rev-parse", "HEAD")
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	for _, name := range []string{
		"main:refs/heads/victim",
		"main:refs/replace/" + base,
		"main:refs/tags/v1",
		"main:refs/notes/commits",
		"main:refs/agent/other/main",
		"^main", "main~1", "a b", `a\b`, "a\x01b", "a\x7fb", "a..b", "a@{1}", "-main", "HEAD", "@", "a.lock", ".a", "a/",
		"a//b", "a.", "*", "a?", "[a]",
	} {
		t.Run(name, func(t *testing.T) {
			forged := forgeBundleHead(t, bundle, tip, name)
			gitT(t, host, "bundle", "verify", "-q", forged)
			before := gitT(t, host, "for-each-ref", "--format=%(refname) %(objectname)")
			err := ImportBundle(host, repo.Slug{S: "s"}, forged, Acceptance{Accept: Overrides{Risky: true, Secrets: true}}, Verification{})
			if err == nil || !strings.Contains(err.Error(), "unexpected bundle head") {
				t.Errorf("import err = %v, want an unexpected bundle head refusal", err)
			}
			if after := gitT(t, host, "for-each-ref", "--format=%(refname) %(objectname)"); after != before {
				t.Errorf("refs moved:\nbefore %q\nafter  %q", before, after)
			}
		})
	}
}

// On the macOS VM route a retry cannot help, so the caller's advice replaces "run the import again".
func TestFetchBundleFailureAdviceFollowsTheRoute(t *testing.T) {
	t.Parallel()
	repo := initRepo(t)
	bad := filepath.Join(t.TempDir(), "bad.bundle")
	if err := os.WriteFile(bad, []byte("not a bundle"), 0o644); err != nil {
		t.Fatal(err)
	}
	vm := Acceptance{Retry: "start another session (emu run) and import then"}
	_, err := fetchBundle(repo, bad, vm.retryAdvice())
	if err == nil || !strings.Contains(err.Error(), "start another session (emu run)") || strings.Contains(err.Error(), "run the import again") {
		t.Errorf("err = %v; want the VM advice only", err)
	}
}

// A bundle git cannot read fails with what to do next, not the bare fact.
func TestFetchBundleFailureNamesTheNextStep(t *testing.T) {
	t.Parallel()
	repo := initRepo(t)
	bad := filepath.Join(t.TempDir(), "bad.bundle")
	if err := os.WriteFile(bad, []byte("not a bundle"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := fetchBundle(repo, bad, Acceptance{}.retryAdvice())
	if err == nil || !strings.Contains(err.Error(), "bundle failed verification") || strings.Contains(err.Error(), bad) || !strings.Contains(err.Error(), "run the import again") {
		t.Errorf("err = %v; want a retry and no path of a bundle that is deleted on return", err)
	}
}
