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

// A table is looked up by a repo's root, so one naming a directory around or inside a repo applies to no session. A
// table that does apply gets no warning: a repo's root, a linked worktree with a table of its own, the main repo a
// worktree inherits from, and a directory that holds a bare .git with worktrees beside it.
func TestLoadWarnsOfATableWhoseDirectoryIsNoRepoRoot(t *testing.T) {
	main, wt := worktreeFixture(t)
	base := filepath.Dir(main)
	sub, plain, odd, bare := filepath.Join(main, "sub"), filepath.Join(base, "plain"), filepath.Join(base, "odd"), filepath.Join(base, "bare")
	for _, d := range []string{sub, plain, odd, bare} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, base, "clone", "-q", "--bare", main, filepath.Join(bare, ".git"))
	feat := filepath.Join(bare, "feat")
	gitIn(t, bare, "worktree", "add", "-q", "-b", "other", feat)
	gitIn(t, base, "clone", "-q", "--bare", main, filepath.Join(odd, ".bare"))
	if err := os.WriteFile(filepath.Join(odd, ".git"), []byte("gitdir: ./.bare\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, dir string
		warn      bool
	}{
		{"parent of a repo", base, true},
		{"directory inside a repo", sub, true},
		{"no repo at all", plain, true},
		{"a .git file naming a bare repo", odd, true},
		{"repo root", main, false},
		{"linked worktree", wt, false},
		{"bare .git with worktrees", bare, false},
	} {
		out := loadWarnings(t, "[repo.\""+tc.dir+"\"]\nnet = \"llm\"\n")
		if got := strings.Contains(out, "[repo.\""+tc.dir+"\"]: ") && strings.Contains(out, "no session"); got != tc.warn {
			t.Errorf("%s: warned %v, want %v: %q", tc.name, got, tc.warn, out)
		}
	}
	for dir, table := range map[string]string{wt: main, feat: bare} {
		p := loadPolicyText(t, "[repo.\""+table+"\"]\nnet = \"llm\"\n")
		if got, ok := p.RepoTable(dir); !ok || got != table {
			t.Errorf("RepoTable(%s) = %q, %v; want %s", dir, got, ok, table)
		}
	}
}
