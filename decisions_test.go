package emu

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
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
	out, err := exec.Command("git", "ls-files", "-z").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	for _, name := range strings.Split(string(out), "\x00") {
		if name == "" {
			continue
		}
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
