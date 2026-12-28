package importer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
)

// The command that stands in for a landing a host cannot confirm lands what the confirmation lists, in its order and
// into its branch, with the owner's hooks, filters and merge drivers off. For one commit it is the merge command emu
// review --branch prints.
func TestMergeByHandLandsTheConfirmedCommits(t *testing.T) {
	for _, tc := range []struct {
		name, into string
		branches   []string
	}{
		{"one commit", "main", []string{"a"}},
		{"a series", "main", []string{"a", "b"}},
		{"a new branch", "land/1-2", []string{"a", "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, agent := agentClone(t)
			c := Confirmation{Repo: host, Target: TargetLocal, Into: tc.into}
			for _, b := range tc.branches {
				gitT(t, agent, "checkout", "-q", "-b", b, "origin/main")
				if err := os.WriteFile(filepath.Join(agent, ".gitattributes"), []byte("*.txt filter=demo\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				writeFile(t, agent, b+".txt")
				gitT(t, agent, "add", "-A")
				gitT(t, agent, "commit", "-qm", b)
				gitT(t, host, "fetch", "-q", agent, "+"+b+":refs/agent/s/"+b)
				c.Landings = append(c.Landings, ConfirmLanding{Commit: gitT(t, host, "rev-parse", "refs/agent/s/"+b)})
			}
			marks := hostFilters(t)
			for _, h := range []string{"post-merge", "post-checkout", "pre-merge-commit"} {
				hook := "#!/bin/sh\ntouch '" + marks + "/" + h + "'\n"
				if err := os.WriteFile(filepath.Join(host, ".git", "hooks", h), []byte(hook), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			cmd, err := MergeByHand(c)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.Landings) == 1 {
				drivers, err := repo.DriversOff(host)
				if err != nil {
					t.Fatal(err)
				}
				if want := mergeCommand(host, c.Landings[0].Commit, drivers); cmd != want {
					t.Errorf("command = %s\nwant the one review prints: %s", cmd, want)
				}
			}
			main := gitT(t, host, "rev-parse", "refs/heads/main")
			run := exec.Command("sh", "-c", cmd)
			run.Env = append(os.Environ(), "GIT_MERGE_AUTOEDIT=no")
			if out, err := run.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", cmd, err, out)
			}
			if got := gitT(t, host, "symbolic-ref", "--short", "HEAD"); got != tc.into {
				t.Errorf("landed into %s, want %s", got, tc.into)
			}
			if tc.into != "main" && gitT(t, host, "rev-parse", "refs/heads/main") != main {
				t.Error("main moved")
			}
			for _, b := range tc.branches {
				if got := readFile(t, host, b+".txt"); got != b+".txt\n" {
					t.Errorf("%s.txt = %q, want its blob", b, got)
				}
			}
			if n := strings.Count(cmd, " merge "); n != len(tc.branches) {
				t.Errorf("%d merges for %d commits: %s", n, len(tc.branches), cmd)
			}
			noMarks(t, marks)
		})
	}
}
