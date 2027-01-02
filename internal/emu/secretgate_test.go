package emu

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
)

// A start scans what it would copy once every check by name has passed. A secret in home_seed or siblings refuses it,
// naming key, file, line and rule. One in an include path joins that path's warning, and the start goes on.
func TestRunScansWhatItCopies(t *testing.T) {
	root := hostRepo(t, "README.md")
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	beside, err := os.MkdirTemp(filepath.Dir(root.String()), "scripts-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(beside) })
	put := func(file, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const leak = "LEAK-value"
	seeded, sibling := filepath.Join(home, ".claude/skills/a.md"), filepath.Join(beside, "gate.sh")
	fixture := filepath.Join(root.String(), "fixtures/keys.txt")
	c := &config.Config{ConfigDir: t.TempDir(), TmpDir: t.TempDir(), StateDir: t.TempDir()}
	put(filepath.Join(c.ConfigDir, policy.PolicyFile), "tool = \"shell\"\nhome_seed = [{ from = \"~/.claude/skills\" }]\n\n[repo.\""+
		root.String()+"\"]\nsiblings = [\"../"+filepath.Base(beside)+"\"]\ninclude = [\"fixtures\", \"plain\"]\n")

	scans := 0
	missing := false
	old := scanFiles
	t.Cleanup(func() { scanFiles = old })
	scanFiles = func(_ *config.Config, files []importer.ScanFile) importer.FileScan {
		scans++
		s := importer.FileScan{Skipped: missing}
		for i, f := range files {
			b, err := os.ReadFile(f.Path)
			if err != nil {
				t.Error(err)
			}
			if strings.Contains(string(b), leak) && !missing {
				s.Findings = append(s.Findings, importer.FileFinding{File: i, TextFinding: importer.TextFinding{Rule: "github-pat", Line: 3}})
			}
		}
		return s
	}
	// resolve writes the four files, each with the body given, and returns what was printed and the refusal.
	resolve := func(inSeed, inSibling, inInclude string) (said string, err error) {
		t.Helper()
		put(seeded, inSeed)
		put(sibling, inSibling)
		put(fixture, inInclude)
		put(filepath.Join(root.String(), "plain/x"), "x")
		o, perr := ParseRun([]string{root.String()})
		if perr != nil {
			t.Fatal(perr)
		}
		said = captureStderr(t, func() { _, err = resolveRun(context.Background(), c, o, root, docker.Driver{Config: c}) })
		return said, err
	}

	_, err = resolve(leak, leak, leak)
	if err == nil || !strings.Contains(err.Error(), "policy home_seed "+seeded+":3  github-pat") ||
		!strings.Contains(err.Error(), "policy siblings "+sibling+":3  github-pat") || strings.Contains(err.Error(), leak) {
		t.Errorf("secrets in home_seed and siblings: %v", err)
	}
	if scans != 1 {
		t.Errorf("%d scans for a refused start, want the one that refused it", scans)
	}
	said, err := resolve("ok", "ok", leak)
	if err != nil || strings.Count(said, "warning:") != 1 || !strings.Contains(said, "include fixtures will be copied") ||
		!strings.Contains(said, "  fixtures/keys.txt:3  github-pat") || strings.Contains(said, leak) {
		t.Errorf("a secret in an include path: %v\n%s", err, said)
	}
	missing = true
	if said, err = resolve(leak, leak, leak); err != nil || strings.Count(said, "gitleaks is not installed") != 1 {
		t.Errorf("without gitleaks: %v\n%s", err, said)
	}
	put(filepath.Join(beside, ".env"), "x")
	scans = 0
	if _, err = resolve("ok", "ok", "ok"); err == nil || !strings.Contains(err.Error(), ".env") || scans != 0 {
		t.Errorf("a start refused by name: %v, after %d scans", err, scans)
	}
}

// An include path above the size limit is named and not scanned.
func TestIncludeOverTheLimitIsNotScanned(t *testing.T) {
	t.Parallel()
	root := hostRepo(t, "README.md")
	writeAll(t, root.String(), "big/a", "big/b")
	p, err := repo.ParseIncludePath(root, "--include", "big")
	if err != nil {
		t.Fatal(err)
	}
	size := func(limit int64) (int, bool) {
		files, ok, err := p.Files(root, limit)
		if err != nil {
			t.Fatal(err)
		}
		return len(files), ok
	}
	if n, ok := size(1 << 20); n != 2 || !ok {
		t.Errorf("below the limit: %d files, %v", n, ok)
	}
	if _, ok := size(1); ok {
		t.Error("above the limit: every file is listed")
	}
}

// A secret in a policy context file refuses the start, as one in home_seed does, naming key, file, line and rule.
func TestRunRefusesASecretInContext(t *testing.T) {
	root := hostRepo(t, "README.md")
	writeAll(t, root.String(), "notes/deep/keys.txt")
	c := &config.Config{ConfigDir: t.TempDir(), TmpDir: t.TempDir(), StateDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile),
		[]byte("tool = \"shell\"\n\n[repo.\""+root.String()+"\"]\ncontext = [\"notes\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := scanFiles
	t.Cleanup(func() { scanFiles = old })
	scanFiles = func(_ *config.Config, files []importer.ScanFile) importer.FileScan {
		var s importer.FileScan
		for i, f := range files {
			if f.Name == "notes/deep/keys.txt" {
				s.Findings = append(s.Findings, importer.FileFinding{File: i, TextFinding: importer.TextFinding{Rule: "github-pat", Line: 3}})
			}
		}
		return s
	}
	o, err := ParseRun([]string{root.String()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = resolveRun(context.Background(), c, o, root, docker.Driver{Config: c})
	want := "policy context " + filepath.Join(root.String(), "notes/deep/keys.txt") + ":3  github-pat"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("resolveRun = %v, want a refusal with %q", err, want)
	}
}
