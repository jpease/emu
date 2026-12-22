package emu

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	decisionHeading = regexp.MustCompile(`^### .*\S \{#D-(\d{3})\}$`)
	decisionCite    = regexp.MustCompile(`\bD-(\d{3})\b`)
)

// checkDecisions returns one message per breach of the DECISIONS.md ID convention. text is DECISIONS.md. It
// reports a ### heading without a {#D-NNN} anchor, an ID that repeats or is lower than the one before it in file
// order, an ID missing from the topics index, and an index line that names an ID with no entry. Gaps between IDs
// are allowed, so parallel branches can each take an ID from their own block (DECISIONS D-200).
func checkDecisions(text string) []string {
	var problems []string
	have := map[int]bool{}
	prev, highest := 0, 0
	inIndex := false
	indexed := map[int]bool{}
	var indexedOrder []int
	for i, line := range strings.Split(text, "\n") {
		at := fmt.Sprintf("DECISIONS.md:%d", i+1)
		switch {
		case strings.HasPrefix(line, "## "):
			inIndex = line == "## Topics index"
		case strings.HasPrefix(line, "### "):
			m := decisionHeading.FindStringSubmatch(line)
			if m == nil {
				problems = append(problems, at+": entry heading has no trailing {#D-NNN} anchor: "+line)
				continue
			}
			n, _ := strconv.Atoi(m[1])
			switch {
			case have[n]:
				problems = append(problems, fmt.Sprintf("%s: D-%03d is used twice", at, n))
			case n < prev:
				problems = append(problems, fmt.Sprintf("%s: D-%03d after D-%03d; IDs increase in file order", at, n, prev))
			}
			have[n] = true
			prev = n
			highest = max(highest, n)
		case inIndex:
			for _, m := range decisionCite.FindAllStringSubmatch(line, -1) {
				n, _ := strconv.Atoi(m[1])
				if !indexed[n] {
					indexedOrder = append(indexedOrder, n)
				}
				indexed[n] = true
			}
		}
	}
	for _, n := range indexedOrder {
		if !have[n] {
			problems = append(problems, fmt.Sprintf("topics index names D-%03d, which has no entry", n))
		}
	}
	for n := 1; n <= highest; n++ {
		if have[n] && !indexed[n] {
			problems = append(problems, fmt.Sprintf("D-%03d is not in the topics index", n))
		}
	}
	return problems
}

// citedDecisions returns the IDs cited in text that no entry defines, as "file:line: D-NNN".
func citedDecisions(name, text string, have map[int]bool) []string {
	var problems []string
	for i, line := range strings.Split(text, "\n") {
		for _, m := range decisionCite.FindAllStringSubmatch(line, -1) {
			n, _ := strconv.Atoi(m[1])
			if !have[n] {
				problems = append(problems, fmt.Sprintf("%s:%d: cites D-%03d, which does not exist", name, i+1, n))
			}
		}
	}
	return problems
}

// readTree reads every directory under root except .git. filepath.WalkDir reads each directory it enters, so the test
// cache records them.
func readTree(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" && p != root {
			return filepath.SkipDir
		}
		return nil
	})
}

// decisionFiles lists the files of the repository at dir that TestDecisionsIDs scans: the tracked files and the
// untracked ones git does not ignore, so a new file is checked before it is committed. Ignored files are left out.
func decisionFiles(dir string) ([]string, error) {
	cmd := exec.Command("git", "-C", dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files: %w", err)
	}
	var names []string
	for _, name := range strings.Split(string(out), "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

func TestDecisionsIDs(t *testing.T) {
	raw, err := os.ReadFile("DECISIONS.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, p := range checkDecisions(text) {
		t.Error(p)
	}
	have := map[int]bool{}
	for _, line := range strings.Split(text, "\n") {
		if m := decisionHeading.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			have[n] = true
		}
	}
	// Go's test cache reruns a test only when a file or directory it reads changes. The files to scan come from git,
	// which the cache cannot see, so the tree is walked here too: a file added or removed anywhere changes its
	// directory, and a cached pass is not reused. Each scanned file is read below, which the cache also tracks.
	if err := readTree("."); err != nil {
		t.Fatalf("read the tree: %v", err)
	}
	names, err := decisionFiles(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			continue // listed but deleted in the working tree
		}
		if bytes.IndexByte(b, 0) >= 0 {
			continue // binary
		}
		for _, p := range citedDecisions(name, string(b), have) {
			t.Error(p)
		}
	}
}

func TestCheckDecisionsFlagsBreaches(t *testing.T) {
	const head = "## Topics index\n\n"
	good := map[string]string{
		"contiguous": head + "- **A**: D-001, D-002\n\n## S\n\n### One {#D-001}\n\n### Two {#D-002}\n",
		"gap":        head + "- D-001, D-003, D-010\n\n### One {#D-001}\n\n### Two {#D-003}\n\n### Three {#D-010}\n",
		"first gap":  head + "- D-005\n\n### One {#D-005}\n",
	}
	for name, text := range good {
		if p := checkDecisions(text); len(p) != 0 {
			t.Errorf("%s: good file reported: %v", name, p)
		}
	}
	// Each case must report a problem containing want, so a case cannot pass on an unrelated breach.
	cases := map[string]struct{ text, want string }{
		"no ID":     {head + "- D-001\n\n### One {#D-001}\n\n### Two\n", "no trailing {#D-NNN}"},
		"duplicate": {head + "- D-001\n\n### One {#D-001}\n\n### Two {#D-001}\n", "D-001 is used twice"},
		"duplicate after gap": {head + "- D-001, D-004\n\n### One {#D-001}\n\n### Two {#D-004}\n\n### Three {#D-004}\n",
			"D-004 is used twice"},
		"decreasing": {head + "- D-001, D-002\n\n### Two {#D-002}\n\n### One {#D-001}\n",
			"D-001 after D-002; IDs increase in file order"},
		"lower than earlier": {head + "- D-001, D-003, D-005\n\n### One {#D-001}\n\n### Five {#D-005}\n\n" +
			"### Three {#D-003}\n", "D-003 after D-005; IDs increase in file order"},
		"missing":           {head + "- D-001\n\n### One {#D-001}\n\n### Two {#D-002}\n", "D-002 is not in the topics index"},
		"missing after gap": {head + "- D-001\n\n### One {#D-001}\n\n### Two {#D-007}\n", "D-007 is not in the topics index"},
		"phantom":           {head + "- D-001, D-009\n\n### One {#D-001}\n", "names D-009, which has no entry"},
		"after header":      {head + "- D-001\n\n### One {#D-001} trailing\n", "no trailing {#D-NNN}"},
	}
	for name, c := range cases {
		p := checkDecisions(c.text)
		if !strings.Contains(strings.Join(p, "\n"), c.want) {
			t.Errorf("%s: problems %q, want one containing %q", name, p, c.want)
		}
	}
	if p := citedDecisions("x.go", "// see DECISIONS D-001 and D-007\n", map[int]bool{1: true}); len(p) != 1 {
		t.Errorf("citedDecisions = %v, want one problem", p)
	}
}

// The scan's file list: tracked files and untracked files that git does not ignore, and nothing ignored.
func TestDecisionFilesListsUntrackedNotIgnored(t *testing.T) {
	dir := t.TempDir()
	// -c core.hooksPath= keeps the repo's commit hooks, which the environment may set, out of this throwaway repo.
	git := func(args ...string) {
		t.Helper()
		full := append([]string{"-C", dir, "-c", "core.hooksPath=", "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)
		if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("tracked.go", "x\n")
	write(".gitignore", "*.log\n")
	git("add", "-A")
	git("commit", "-qm", "base")
	write("untracked.go", "x\n")
	write("sub/untracked.go", "x\n")
	write("ignored.log", "x\n")
	write("sub/ignored.log", "x\n")
	names, err := decisionFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, n := range names {
		got[n] = true
	}
	for _, want := range []string{"tracked.go", "untracked.go", "sub/untracked.go", ".gitignore"} {
		if !got[want] {
			t.Errorf("%s is not scanned: %v", want, names)
		}
	}
	for _, not := range []string{"ignored.log", "sub/ignored.log"} {
		if got[not] {
			t.Errorf("%s is ignored but scanned: %v", not, names)
		}
	}
}
