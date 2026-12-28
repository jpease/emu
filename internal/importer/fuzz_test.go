package importer

import (
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/jpease/emu/internal/repo"
)

const fuzzSHA = "0123456789abcdef0123456789abcdef01234567"

func rawEntry(c change) string {
	return fmt.Sprintf(":%06o %06o %s %s M\x00%s\x00", c.oldMode, c.newMode, fuzzSHA, fuzzSHA, c.path)
}

// FuzzParseRawDiff: every change parseRawDiff returns has a non-empty path, and writing the changes back as
// `git diff --raw -z` output and parsing that again gives the same changes (a path survives byte for byte).
func FuzzParseRawDiff(f *testing.F) {
	f.Add(":100644 100755 " + fuzzSHA + " " + fuzzSHA + " M\x00.githooks/pre-commit\x00")
	f.Add(":000000 120000 " + fuzzSHA + " " + fuzzSHA + " A\x00link\x00:160000 000000 a b D\x00sub\x00")
	f.Add(":100644 100644 a b M\x00path with \n newline and \x01 SOH\x00")
	f.Add("")
	f.Add(":1 2 3\x00")
	f.Fuzz(func(t *testing.T, out string) {
		cs, err := parseRawDiff(out)
		if err != nil {
			return
		}
		var b strings.Builder
		for _, c := range cs {
			if c.path == "" {
				t.Fatalf("empty path in %q", out)
			}
			b.WriteString(rawEntry(c))
		}
		again, err := parseRawDiff(b.String())
		if err != nil || len(again) != len(cs) {
			t.Fatalf("round trip of %+v failed: %+v, %v", cs, again, err)
		}
		for i := range cs {
			if again[i] != cs[i] {
				t.Errorf("round trip changed %+v into %+v", cs[i], again[i])
			}
		}
	})
}

// FuzzParseLogRaw: every commit name it returns is a full object name, every path is non-empty, and a log it accepts
// that is rebuilt from its own result parses to the same result.
func FuzzParseLogRaw(f *testing.F) {
	f.Add("\x01" + fuzzSHA + "\x01\x00:100644 100644 a b M\x00x.go\x00")
	f.Add("\x01" + fuzzSHA + "\x01\n\x01" + fuzzSHA + "\x01\x00:100644 100755 a b M\x00a\x01b\x00")
	f.Add("\x01short\x01")
	f.Add(":100644 100644 a b M\x00x\x00")
	f.Add("")
	f.Fuzz(func(t *testing.T, out string) {
		cs, err := parseLogRaw(out)
		if err != nil {
			return
		}
		var b strings.Builder
		for _, c := range cs {
			if !commitNameRE.MatchString(c.commit) || c.path == "" {
				t.Fatalf("bad entry %+v from %q", c, out)
			}
			b.WriteString("\x01" + c.commit + "\x01\x00" + rawEntry(c.change))
		}
		again, err := parseLogRaw(b.String())
		if err != nil || len(again) != len(cs) {
			t.Fatalf("round trip of %+v failed: %+v, %v", cs, again, err)
		}
		for i := range cs {
			if again[i] != cs[i] {
				t.Errorf("round trip changed %+v into %+v", cs[i], again[i])
			}
		}
	})
}

func swapASCIICase(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 32
		case r >= 'A' && r <= 'Z':
			return r + 32
		}
		return r
	}, s)
}

// FuzzClassify: the verdict for a path equals the verdict for its case-swapped form (the default macOS filesystem
// treats them as one file), and a deletion, which has no new mode, still gets the verdict of its path rules.
func FuzzClassify(f *testing.F) {
	for _, p := range []string{".Claude/settings.json", ".GITHUB/workflows/x.yml", "A/.husky/pre-commit", "Makefile", "Svc/DOCKERFILE.dev", "Docker-Compose.yml", ".ENV.local", "src/main.go", "x/CLAUDE.md"} {
		f.Add(p, uint32(0o100644), uint32(0o100755))
	}
	for _, p := range []string{".changeset/a.md", ".changeset/A.MD"} {
		f.Add(p, uint32(0o100644), uint32(0o100644))
	}
	f.Fuzz(func(t *testing.T, path string, oldMode, newMode uint32) {
		a, why := classify(change{path, fileMode(oldMode), fileMode(newMode)})
		b, whyB := classify(change{swapASCIICase(path), fileMode(oldMode), fileMode(newMode)})
		if a != b || (a != riskNone && why == "") || (b != riskNone && whyB == "") {
			t.Errorf("%q: %v %q, case-swapped: %v %q", path, a, why, b, whyB)
		}
	})
}

// FuzzParseHeads: an accepted bundle listing holds only full object names and refs/heads branches that
// `git check-ref-format --branch` accepts (a ':' would make the fetch refspec src:dst, a glob character a pattern),
// and re-listing the result parses to the same heads.
func FuzzParseHeads(f *testing.F) {
	f.Add(fuzzSHA + " refs/heads/main\n" + fuzzSHA + " refs/heads/feat/x\n")
	f.Add(fuzzSHA + " refs/heads/*\n")
	f.Add(fuzzSHA + " refs/tags/v1\n")
	f.Add(fuzzSHA + " HEAD\n")
	f.Add("\n\n")
	f.Add(fuzzSHA + " refs/heads/a b\n")
	for _, name := range []string{"x:refs/heads/victim", "^x", "x~1", `a\b`, "a\x01b", "a\x7fb", "a..b", "a@{1}", "-x", "a.lock"} {
		f.Add(fuzzSHA + " refs/heads/" + name + "\n")
	}
	outside := f.TempDir() // check-ref-format --branch reads no repository here
	f.Fuzz(func(t *testing.T, out string) {
		hs, err := parseHeads(out)
		if err != nil {
			return
		}
		var b strings.Builder
		for _, h := range hs {
			if !repo.ObjectID.MatchString(h.sha) || strings.ContainsAny(h.branch, ":^~ \\*?[") || strings.Contains(h.branch, "..") ||
				strings.Contains(h.branch, "@{") || strings.ContainsFunc(h.branch, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				t.Fatalf("bad head %+v from %q", h, out)
			}
			cmd := exec.Command("git", "check-ref-format", "--branch", h.branch)
			cmd.Dir = outside
			if msg, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("accepted %q, which git check-ref-format --branch rejects: %v %s", h.branch, err, msg)
			}
			b.WriteString(h.sha + " refs/heads/" + h.branch + "\n")
		}
		again, err := parseHeads(b.String())
		if err != nil || len(again) != len(hs) {
			t.Fatalf("round trip of %+v failed: %+v, %v", hs, again, err)
		}
		for i := range hs {
			if again[i].branch != hs[i].branch || again[i].sha != hs[i].sha {
				t.Errorf("round trip changed %+v into %+v", hs[i], again[i])
			}
		}
	})
}

// FuzzScanHiddenPatch: reading a patch one byte at a time gives the same files as reading it whole, the files are
// sorted by path with a positive count each, and the counts add up to no more than the hidden characters in the
// whole input.
func FuzzScanHiddenPatch(f *testing.F) {
	hunk := "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1,2 @@\n a\n+h\u200bi\u202e\n"
	f.Add(hunk)
	f.Add(hunk + "+++ b/not-a-header\u200b\n")
	f.Add("diff --git a/y b/y\n+++ \"b/q\\303\"\n@@ -0,0 +1 @@\n+\U000e0041\n")
	f.Add("@@ -1 +1 @@\n+\u200b\n")
	f.Add(hunk + "+" + strings.Repeat("a", 64<<10-1) + "\u200b" + strings.Repeat("\u200b", 3) + "\n")
	f.Add("")
	f.Fuzz(func(t *testing.T, patch string) {
		whole, err := scanHiddenPatch(strings.NewReader(patch), nil)
		if err != nil {
			t.Fatal(err)
		}
		slow, err := scanHiddenPatch(iotest.OneByteReader(strings.NewReader(patch)), nil)
		if err != nil || fmt.Sprint(slow) != fmt.Sprint(whole) {
			t.Fatalf("chunked read gave %v, %v; whole read gave %v", slow, err, whole)
		}
		if !sort.SliceIsSorted(whole, func(i, j int) bool { return whole[i].path < whole[j].path }) {
			t.Errorf("files not sorted: %v", whole)
		}
		total, seen := 0, map[string]bool{}
		for _, h := range whole {
			if h.count <= 0 || seen[h.path] {
				t.Errorf("bad file entry %+v in %v", h, whole)
			}
			seen[h.path] = true
			total += h.count
		}
		if all := countHidden([]byte(patch)); total > all {
			t.Errorf("counted %d hidden characters in a patch holding %d", total, all)
		}
	})
}
