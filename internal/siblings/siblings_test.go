package siblings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/homeseed"
)

func TestParseName(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"../../acme/scripts", "../../acme/scripts"},
		{"../x/", "../x"},
		{"../a/../b", "../b"},
		{"./../x", "../x"},
		{"../tools", "../tools"},
		{"../../repo", "../../repo"}, // two levels up is not in the workspace
	} {
		if got, err := ParseName(tc.in); err != nil || got != tc.want {
			t.Errorf("ParseName(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	for _, in := range []string{"", "/abs/scripts", "scripts", "./scripts", "..", "../", "a/../b", "../*", "../a\nb", "../a?", "..\\x",
		"../repo", "../.emu-verify-repo", "../.emu-verify-home", "../.emu-verify.lock", "../.seed", "../.context", "../.context.AbC", "../emu-verify.bundle", "../REPO", "../x/../repo"} {
		if got, err := ParseName(in); err == nil {
			t.Errorf("ParseName(%q) = %q, want an error", in, got)
		}
	}
}

// tree builds <base>/org/repo (the repo) beside <base>/org/scripts and returns base and both paths.
func tree(t *testing.T) (repo, scripts string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo = filepath.Join(base, "org", "repo")
	scripts = filepath.Join(base, "org", "scripts")
	for _, d := range []string{repo, filepath.Join(scripts, "bin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(scripts, "bin", "gate.sh"), "#!/bin/sh\n", 0o755)
	write(t, filepath.Join(scripts, "README"), "hi\n", 0o644)
	return repo, scripts
}

func write(t *testing.T, p, s string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), mode); err != nil {
		t.Fatal(err)
	}
}

func TestCheckCopyPlan(t *testing.T) {
	repo, scripts := tree(t)
	if err := os.Symlink("gate.sh", filepath.Join(scripts, "bin", "alias")); err != nil {
		t.Fatal(err)
	}
	p, err := Check(repo, t.TempDir(), nil, []string{"../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Empty() || len(p.Rels) != 1 || p.Rels[0] != "../scripts" {
		t.Fatalf("plan = %+v", p)
	}
	out := t.TempDir()
	if err := p.Seed.Extract(out); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{"0/bin/gate.sh": 0o555, "0/README": 0o444} {
		fi, err := os.Lstat(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o222 != 0 || fi.Mode().Perm()&0o444 != 0o444 || (mode&0o111 != 0) != (fi.Mode().Perm()&0o111 != 0) {
			t.Errorf("%s mode %v, want read-only for all, execute bits kept", name, fi.Mode().Perm())
		}
	}
	if l, err := os.Readlink(filepath.Join(out, "0/bin/alias")); err != nil || l != "gate.sh" {
		t.Errorf("alias -> %q, %v", l, err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "0/README")); string(b) != "hi\n" {
		t.Errorf("README = %q", b)
	}
}

func TestCheckRefusals(t *testing.T) {
	repo, scripts := tree(t)
	home := t.TempDir()
	elsewhere := t.TempDir()
	write(t, filepath.Join(elsewhere, "secret"), "x", 0o644)
	for name, tc := range map[string]struct {
		setup func()
		rel   string
		want  string
	}{
		"missing":      {func() {}, "../nope", "does not exist"},
		"the repo":     {func() {}, "../repo/../repo/x/..", "inside the repo"}, // cleaned by the policy; here lexically ../repo/x/.. is the repo
		"holds repo":   {func() {}, "../../org", "holds the repo"},
		"inside repo":  {func() { _ = os.MkdirAll(filepath.Join(repo, "vendor"), 0o755) }, "../repo/vendor", "inside the repo"},
		"link escapes": {func() { _ = os.Symlink(elsewhere, filepath.Join(scripts, "out")) }, "../scripts", "leaves"},
		"credentials":  {func() { write(t, filepath.Join(scripts, ".env"), "K=v", 0o644) }, "../scripts", ".env"},
		"key file":     {func() { write(t, filepath.Join(scripts, "deploy.pem"), "k", 0o644) }, "../scripts", "deny list"},
		"dangling":     {func() { _ = os.Symlink("nothing", filepath.Join(scripts, "dangling")) }, "../scripts", "symlink to nothing"},
	} {
		t.Run(name, func(t *testing.T) {
			tc.setup()
			rel, err := ParseName(tc.rel)
			if err != nil {
				rel = tc.rel
			}
			if _, err := Check(repo, home, nil, []string{rel}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one containing %q", err, tc.want)
			}
		})
		_ = os.RemoveAll(filepath.Join(scripts, "out"))
		_ = os.Remove(filepath.Join(scripts, ".env"))
		_ = os.Remove(filepath.Join(scripts, "deploy.pem"))
		_ = os.Remove(filepath.Join(scripts, "dangling"))
	}
}

// A symlink inside the sibling that stays inside it is kept; one that points at another file of the sibling through a
// subdirectory too.
func TestCheckKeepsLinksInside(t *testing.T) {
	repo, scripts := tree(t)
	if err := os.Symlink("../README", filepath.Join(scripts, "bin", "readme")); err != nil {
		t.Fatal(err)
	}
	p, err := Check(repo, t.TempDir(), nil, []string{"../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := p.Seed.Extract(out); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(out, "0/bin/readme")); err != nil || string(b) != "hi\n" {
		t.Errorf("link: %q, %v", b, err)
	}
}

func TestCheckSizeCap(t *testing.T) {
	repo, scripts := tree(t)
	big := filepath.Join(scripts, "big")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(homeseed.MaxSize) + 1); err != nil { // sparse
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := Check(repo, t.TempDir(), nil, []string{"../scripts"}); err == nil || !strings.Contains(err.Error(), "exceed") || !strings.Contains(err.Error(), Label) {
		t.Errorf("err = %v, want the size cap under %q", err, Label)
	}
}

func TestCheckRefusesEmusOwnDirs(t *testing.T) {
	repo, scripts := tree(t)
	if _, err := Check(repo, t.TempDir(), []string{scripts}, []string{"../scripts"}); err == nil || !strings.Contains(err.Error(), "never seeded") {
		t.Errorf("err = %v, want a refusal of an emu directory", err)
	}
}

func TestCheckNothing(t *testing.T) {
	if p, err := Check("/nonexistent", "/nonexistent", nil, nil); err != nil || !p.Empty() {
		t.Errorf("Check(nil) = %+v, %v", p, err)
	}
}

func TestSessionPaths(t *testing.T) {
	none := func(string) string { return "" }
	got, err := SessionPaths("/work/repo", []string{"../../acme/scripts", "../../b"}, none)
	if err != nil || got[0] != "/acme/scripts" || got[1] != "/b" {
		t.Errorf("container: %v, %v", got, err)
	}
	if got, err = SessionPaths("/Users/agent/work/repo", []string{"../../../acme/scripts"}, none); err != nil || got[0] != "/Users/acme/scripts" {
		t.Errorf("guest: %v, %v", got, err)
	}
	for name, rels := range map[string][]string{
		"holds the repo": {"../../../.."}, "parent": {"../x", "../x/y"}, "same": {"../a", "../a"},
		"over the repo": {"../../../../../.."}, "the root's own": {"../repo"},
	} {
		if _, err := SessionPaths("/work/repo", rels, none); err == nil {
			t.Errorf("%s: no error for %v", name, rels)
		}
	}
	_, err = SessionPaths("/work/repo", []string{"../../usr"}, func(p string) string { return "reserved " + p })
	if err == nil || !strings.Contains(err.Error(), "reserved /usr") {
		t.Errorf("route rule not applied: %v", err)
	}
}

func TestCheckSkipsGitMetadata(t *testing.T) {
	repo, scripts := tree(t)
	if err := os.MkdirAll(filepath.Join(scripts, ".git", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(scripts, ".git", "config"), "[remote]\n", 0o644)
	write(t, filepath.Join(scripts, ".git", "hooks", "pre-commit"), "x", 0o755)
	p, err := Check(repo, t.TempDir(), nil, []string{"../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := p.Seed.Extract(out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(out, "0", ".git")); !os.IsNotExist(err) {
		t.Errorf(".git was copied: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(out, "0", "README")); err != nil {
		t.Errorf("README missing: %v", err)
	}
}

// A sibling root named like a credential store is refused, as home_seed refuses ~/.kube.
func TestCheckRefusesDeniedRootName(t *testing.T) {
	repo, _ := tree(t)
	kube := filepath.Join(filepath.Dir(repo), ".kube")
	write2 := filepath.Join(kube, "config")
	if err := os.MkdirAll(kube, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, write2, "x", 0o644)
	if _, err := Check(repo, t.TempDir(), nil, []string{"../.kube"}); err == nil || !strings.Contains(err.Error(), ".kube") || !strings.Contains(err.Error(), "deny list") {
		t.Errorf("err = %v", err)
	}
}
