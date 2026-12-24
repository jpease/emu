package importer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The conflict check answers a pair from git merge-tree, then from its cache: a kept answer is used as is, a failure
// git reported is kept too, and a save keeps only the pairs asked about since the Merger was made. A clean merge into
// a commit that already holds the other is held.
func TestMergerMergesAndKeepsItsAnswers(t *testing.T) {
	t.Parallel()
	host, _ := agentClone(t)
	base := gitT(t, host, "rev-parse", "HEAD")
	commit := func(name, text string) string {
		gitT(t, host, "reset", "-q", "--hard", base)
		if err := os.WriteFile(filepath.Join(host, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		gitT(t, host, "add", "-A")
		gitT(t, host, "commit", "-qm", name)
		return gitT(t, host, "rev-parse", "HEAD")
	}
	a, b, c := commit("f.txt", "a\n"), commit("f.txt", "b\n"), commit("g.txt", "g\n")
	orphan := gitT(t, host, "commit-tree", "-m", "orphan", gitT(t, host, "rev-parse", c+"^{tree}"))
	cache := filepath.Join(t.TempDir(), "conflicts", "x.json")

	m, err := NewMerger(host, cache)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := m.Merge(a, b); err != nil || !r.Conflicted || !slices.Equal(r.Paths, []string{"f.txt"}) || r.Count != 1 || r.Held {
		t.Fatalf("Merge(a, b) = %+v, %v; want a conflict in f.txt", r, err)
	}
	if r, err := m.Merge(a, c); err != nil || r.Conflicted || r.Held {
		t.Fatalf("Merge(a, c) = %+v, %v; want a clean merge a does not hold", r, err)
	}
	if r, err := m.Merge(a, base); err != nil || r.Conflicted || !r.Held {
		t.Fatalf("Merge(a, base) = %+v, %v; want a held merge", r, err)
	}
	if r, err := m.Merge(a, orphan); err == nil || !strings.Contains(r.Failed, "unrelated histories") {
		t.Fatalf("Merge(a, orphan) = %+v, %v; want git's refusal", r, err)
	}
	m.Save(true)

	kept := loadPairs[MergeAnswer](cache, conflictsVersion, "")
	if r, ok := kept.get(a, orphan); !ok || r.Failed == "" {
		t.Fatalf("kept (a, orphan) = %+v, %v; want the failure kept", r, ok)
	}
	kept.put(a, c, MergeAnswer{Conflicted: true, Paths: []string{"kept.txt"}, Count: 3})
	kept.save()

	m, err = NewMerger(host, cache)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := m.Merge(a, c); err != nil || !slices.Equal(r.Paths, []string{"kept.txt"}) || r.Count != 3 {
		t.Fatalf("Merge(a, c) = %+v, %v; want the kept answer", r, err)
	}
	if _, err := m.Merge(a, orphan); err == nil || !strings.Contains(err.Error(), "unrelated histories") {
		t.Fatalf("Merge(a, orphan) from the cache = %v; want the kept failure", err)
	}
	m.Save(true)
	if _, ok := loadPairs[MergeAnswer](cache, conflictsVersion, "").get(a, b); ok {
		t.Error("a pair not asked about was kept")
	}

	// A save without pruning, after a run that asked about some pairs only, keeps the rest.
	if m, err = NewMerger(host, cache); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Merge(b, c); err != nil {
		t.Fatal(err)
	}
	m.Save(false)
	kept = loadPairs[MergeAnswer](cache, conflictsVersion, "")
	for _, p := range [][2]string{{a, c}, {a, orphan}, {b, c}} {
		if _, ok := kept.get(p[0], p[1]); !ok {
			t.Errorf("a save without pruning dropped %s %s", p[0][:7], p[1][:7])
		}
	}
}
