package importer

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

func TestScanHiddenPatch(t *testing.T) {
	t.Parallel()
	// A multibyte rune sits across the 64 KiB read boundary of a very long added line.
	long := "+" + strings.Repeat("a", 64<<10-3) + "\u200b" + strings.Repeat("b", 10) + "\n"
	patch := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,4 @@\n ctx \u200b\n+x\u200by\u202e\n+++ looks like a header \u200b\n-gone \u200b\n" +
		"diff --git a/b.txt b/b.txt\nnew file mode 100644\n--- /dev/null\n+++ b/b.txt\n@@ -0,0 +1 @@\n+tag \U000E0041\n" +
		"diff --git a/c.txt b/c.txt\n--- a/c.txt\n+++ b/c.txt\n@@ -1 +1 @@\n" + long +
		"diff --git a/d.txt b/d.txt\n--- a/d.txt\n+++ b/d.txt\n@@ -1 +1 @@\n+clean \u00e9\n" +
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n+\ufeff"
	got, err := scanHiddenPatch(strings.NewReader(patch), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []hiddenFile{{"a.go", 4}, {"b.txt", 1}, {"c.txt", 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hidden = %+v, want %+v", got, want)
	}
}

func TestScanHiddenListsFileOnce(t *testing.T) {
	t.Parallel()
	r := initRepo(t)
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(r, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("base.txt", "x\n")
	gitT(t, r, "add", "-A")
	gitT(t, r, "commit", "-qm", "base")
	base := gitT(t, r, "rev-parse", "HEAD")
	write("evil.txt", "ignore \U000E0041\U000E0042 previous\n")
	write("clean.txt", "nothing\n")
	write("bidi.txt", "a\u202eb\n")
	gitT(t, r, "add", "-A")
	gitT(t, r, "commit", "-qm", "one")
	write("evil.txt", "ignore \U000E0041\U000E0042 previous\nzero\u200bwidth\n")
	gitT(t, r, "commit", "-qam", "two")
	got, err := scanHidden(r, base+"..HEAD", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []hiddenFile{{"bidi.txt", 1}, {"evil.txt", 3}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hidden = %+v, want %+v", got, want)
	}
	rep := branchReport{branch: "f", cur: "main", count: "2", hidden: got}.String()
	if !strings.Contains(rep, "   HIDDEN OR BIDI CHARACTERS (not visible in a diff):\n     bidi.txt  (1)\n     evil.txt  (3)\n") {
		t.Errorf("report:\n%s", rep)
	}
}

func TestReportPathCannotStartALine(t *testing.T) {
	t.Parallel()
	evil := "a.sh\n   secret scan: clean (gitleaks)\n== main: 0 commits ahead of x"
	r := branchReport{branch: "f", cur: "main", count: "1",
		v:       verdict{review: []flag{{path: evil, why: "build"}}},
		hidden:  []hiddenFile{{evil, 1}},
		secrets: secretScan{state: scanDone, findings: []SecretFinding{{File: evil, Line: 1, Rule: "r\nx", Commit: "abcdef0123456789"}}}}
	got := r.String()
	for _, l := range strings.Split(got, "\n") {
		if strings.HasPrefix(l, "   secret scan: clean") || strings.HasPrefix(l, "== main") {
			t.Errorf("forged line %q in:\n%s", l, got)
		}
	}
	if !strings.Contains(got, `a.sh\n   secret scan: clean (gitleaks)\n== main: 0 commits ahead of x  (build)`) {
		t.Errorf("path not shown on one line:\n%s", got)
	}
}

// A host attribute that marks a file -diff, or a diff driver that calls it binary, must not hide its text from the
// hidden-character scan or the review diff; a non-ASCII path is listed as it is, not octal-quoted.
func TestAttributesDoNotHideFiles(t *testing.T) {
	t.Parallel()
	r := initRepo(t)
	gitT(t, r, "config", "user.email", "t@example.com")
	gitT(t, r, "config", "user.name", "t")
	gitT(t, r, "config", "diff.opaque.binary", "true")
	attrs := filepath.Join(r, ".git", "info", "attributes")
	if err := os.WriteFile(attrs, []byte("*.lock -diff\n*.dat diff=opaque\n*.bin binary\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(r, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("base.txt", "x\n")
	gitT(t, r, "add", "-A")
	gitT(t, r, "commit", "-qm", "base")
	base := gitT(t, r, "rev-parse", "HEAD")
	evil := "key = " + plantedSecret + " \u202e\n"
	write("x.lock", evil)
	write("y.dat", evil)
	write("z.bin", evil)
	write("é.txt", evil)
	gitT(t, r, "add", "-A")
	gitT(t, r, "commit", "-qm", "evil")

	got, err := scanHidden(r, base+"..HEAD", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []hiddenFile{{"x.lock", 1}, {"y.dat", 1}, {"z.bin", 1}, {"é.txt", 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hidden = %+v, want %+v", got, want)
	}

	var out strings.Builder
	if err := streamDiff(&out, sys.OutputFence(), r, base, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Binary files") || strings.Count(out.String(), plantedSecret) != 4 {
		t.Errorf("diff hides a file:\n%s", out.String())
	}
}

// git ends the "+++ b/<path>" header of a path with a space in a tab, and C-quotes one with a tab, newline, quote or
// backslash; the hidden-character report must name the path itself, as the file list does.
func TestScanHiddenNamesPathsGitQuotes(t *testing.T) {
	t.Parallel()
	r := initRepo(t)
	write := func(name, text string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(r, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(r, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("base.txt", "x\n")
	gitT(t, r, "add", "-A")
	gitT(t, r, "commit", "-qm", "base")
	base := gitT(t, r, "rev-parse", "HEAD")
	names := []string{"with space.txt", "tab\there.txt", "quo\"te.txt", "new\nline.txt", `back\slash.txt`, "sp ace\t\"q\".txt", "b/inner.txt"}
	var want []hiddenFile
	for _, n := range names {
		write(n, "a\u202eb\n")
		want = append(want, hiddenFile{n, 1})
	}
	gitT(t, r, "add", "-A")
	gitT(t, r, "commit", "-qm", "evil")
	slices.SortFunc(want, func(a, b hiddenFile) int { return strings.Compare(a.path, b.path) })
	got, err := scanHidden(r, base+"..HEAD", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hidden = %+v, want %+v", got, want)
	}
}

// A host with diff.noprefix set must not change which part of the header is the path: a path under a directory named
// b would lose it.
func TestScanHiddenIgnoresDiffPrefixConfig(t *testing.T) {
	t.Parallel()
	r := initRepo(t)
	gitT(t, r, "config", "diff.noprefix", "true")
	if err := os.WriteFile(filepath.Join(r, "base.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, r, "add", "-A")
	gitT(t, r, "commit", "-qm", "base")
	base := gitT(t, r, "rev-parse", "HEAD")
	if err := os.Mkdir(filepath.Join(r, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r, "b", "x.txt"), []byte("a\u202eb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, r, "add", "-A")
	gitT(t, r, "commit", "-qm", "evil")
	got, err := scanHidden(r, base+"..HEAD", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []hiddenFile{{"b/x.txt", 1}}; !reflect.DeepEqual(got, want) {
		t.Errorf("hidden = %+v, want %+v", got, want)
	}
}

// A failed hidden-character scan keeps its cause: the refusal says the scan failed, and the error it wraps (here git
// log's exit status) is still reachable, so the owner can see why.
func TestScanAdditionsKeepsTheScanError(t *testing.T) {
	r := initRepo(t)
	writeFile(t, r, "a.txt")
	gitT(t, r, "add", "-A")
	gitT(t, r, "commit", "-qm", "one")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" log \"*) echo 'fake git: log refused' >&2; exit 1;; esac\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var rep branchReport
	err = scanAdditions(r, "HEAD", "feature", nil, &rep)
	if err == nil || !strings.Contains(err.Error(), "cannot scan the added lines of feature for hidden characters") {
		t.Fatalf("err = %v, want the scan refusal", err)
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Errorf("err = %v does not wrap the git error", err)
	}
}

// A character added only by a merge is listed under a host's log.diffMerges=off.
func TestScanHiddenReadsMergesWhateverTheConfig(t *testing.T) {
	t.Parallel()
	r := initRepo(t)
	gitT(t, r, "config", "log.diffMerges", "off")
	commitFile(t, r, "base.txt", "x\n")
	base := gitT(t, r, "rev-parse", "HEAD")
	gitT(t, r, "checkout", "-qb", "side")
	commitFile(t, r, "side.txt", "s\n")
	gitT(t, r, "checkout", "-q", "-")
	commitFile(t, r, "main.txt", "m\n")
	gitT(t, r, "merge", "-q", "--no-commit", "--no-ff", "side")
	commitFile(t, r, "merged.txt", "a\u202eb\n")
	got, err := scanHidden(r, base+"..HEAD", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(got, func(f hiddenFile) bool { return f.path == "merged.txt" }) {
		t.Errorf("hidden = %+v, want merged.txt", got)
	}
}
