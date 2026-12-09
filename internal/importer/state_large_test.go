package importer

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	repopkg "github.com/jpease/emu/internal/repo"
)

// TestBranchStatesLargeRepo times BranchStates on a big repo (#290, docs/design-host-tasks.md section 4.5). It is
// skipped unless EMU_LARGE_REPO names a throwaway `git clone --local --no-checkout` copy of a large repo (it writes
// refs there; never name a repo you care about). EMU_LARGE_BRANCHES is the number of imported refs (default 50).
//
//	EMU_LARGE_REPO=$TMPDIR/copy go test ./internal/importer -run LargeRepo -v
func TestBranchStatesLargeRepo(t *testing.T) {
	repo := os.Getenv("EMU_LARGE_REPO")
	if repo == "" {
		t.Skip("EMU_LARGE_REPO not set")
	}
	n := 50
	if s := os.Getenv("EMU_LARGE_BRANCHES"); s != "" {
		n, _ = strconv.Atoi(s)
	}
	slug, err := repopkg.SlugOf(repopkg.Path{Root: repo})
	if err != nil {
		t.Fatal(err)
	}
	// Imported refs off older commits, as an agent's branches are: a third are ancestors of HEAD (cheap), a third
	// are a squash of an older commit's tree (landed by content, so merge-tree runs and says "no change"), a third
	// add a file (not landed: merge-tree runs and says "changed").
	idx := t.TempDir() + "/index"
	for i := range n {
		base := gitT(t, repo, "rev-parse", fmt.Sprintf("HEAD~%d", 3+i*7))
		var sha string
		switch i % 3 {
		case 0:
			sha = base
		case 1:
			tree := gitT(t, repo, "rev-parse", fmt.Sprintf("HEAD~%d^{tree}", 2+i*7))
			sha = gitT(t, repo, "commit-tree", tree, "-p", base, "-m", "squash")
		default:
			t.Setenv("GIT_INDEX_FILE", idx)
			gitT(t, repo, "read-tree", base)
			b := hashBlob(t, repo, fmt.Sprintf("work %d\n", i))
			gitT(t, repo, "update-index", "--add", "--cacheinfo", "100644,"+b+",emu-large-"+strconv.Itoa(i)+".txt")
			tree := gitT(t, repo, "write-tree")
			t.Setenv("GIT_INDEX_FILE", "")
			sha = gitT(t, repo, "commit-tree", tree, "-p", base, "-m", "work")
		}
		gitT(t, repo, "update-ref", fmt.Sprintf("refs/agent/%s/b%02d", slug, i), sha)
	}
	var lastLanded string
	v := Verification{Store: t.TempDir() + "/verify.json", Reviewed: t.TempDir() + "/reviewed.json"}
	for _, run := range []string{"no cache", "cache cold", "cache warm"} {
		if run != "no cache" {
			v.Landed = t.TempDir() + "/landed.json"
		}
		if run == "cache warm" {
			v.Landed = lastLanded
		}
		lastLanded = v.Landed
		start := time.Now()
		got, err := BranchStates(repo, slug, nil, v)
		if err != nil {
			t.Fatal(err)
		}
		counts := map[string]int{}
		for _, s := range got {
			counts[s.State]++
		}
		t.Logf("BranchStates %s: %d branches in %v (%v)", run, len(got), time.Since(start), counts)
	}
}

func hashBlob(t *testing.T, repo, content string) string {
	t.Helper()
	cmd := exec.Command("git", "-C", repo, "hash-object", "-w", "--stdin")
	cmd.Stdin = strings.NewReader(content)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}
