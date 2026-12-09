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
// reports a ### heading without a {#D-NNN} anchor, an ID that repeats or is not the next one in file order, an ID
// missing from the topics index, and an index line that names an ID with no entry.
func checkDecisions(text string) []string {
	var problems []string
	have := map[int]bool{}
	next := 1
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
			case n != next:
				problems = append(problems, fmt.Sprintf("%s: D-%03d where D-%03d is next in file order", at, n, next))
			}
			have[n] = true
			next = n + 1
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
	for n := 1; n < next; n++ {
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
	good := "## Topics index\n\n- **A**: D-001, D-002\n\n## S\n\n### One {#D-001}\n\n### Two {#D-002}\n"
	if p := checkDecisions(good); len(p) != 0 {
		t.Fatalf("good file reported: %v", p)
	}
	cases := map[string]string{
		"no ID":        "## Topics index\n\n- D-001\n\n### One {#D-001}\n\n### Two\n",
		"duplicate":    "## Topics index\n\n- D-001\n\n### One {#D-001}\n\n### Two {#D-001}\n",
		"gap":          "## Topics index\n\n- D-001, D-003\n\n### One {#D-001}\n\n### Two {#D-003}\n",
		"missing":      "## Topics index\n\n- D-001\n\n### One {#D-001}\n\n### Two {#D-002}\n",
		"phantom":      "## Topics index\n\n- D-001, D-009\n\n### One {#D-001}\n",
		"after header": "## Topics index\n\n- D-001\n\n### One {#D-001} trailing\n",
	}
	for name, text := range cases {
		if len(checkDecisions(text)) == 0 {
			t.Errorf("%s: no problem reported", name)
		}
	}
	if p := citedDecisions("x.go", "// see DECISIONS D-001 and D-007\n", map[int]bool{1: true}); len(p) != 1 {
		t.Errorf("citedDecisions = %v, want one problem", p)
	}
}
