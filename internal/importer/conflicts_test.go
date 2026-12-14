package importer

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The conflict check answers a pair from git merge-tree, then from its cache: a kept answer is used as is, and a
// save keeps only the pairs asked about since the Merger was made.
func TestMergerConflictsAndKeepsItsAnswers(t *testing.T) {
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
	cache := filepath.Join(t.TempDir(), "conflicts", "x.json")

	m, err := NewMerger(host, cache)
	if err != nil {
		t.Fatal(err)
	}
	if paths, n, err := m.Conflicts(a, b); err != nil || !slices.Equal(paths, []string{"f.txt"}) || n != 1 {
		t.Fatalf("Conflicts(a, b) = %q, %d, %v; want f.txt", paths, n, err)
	}
	if paths, n, err := m.Conflicts(a, c); err != nil || paths != nil || n != 0 {
		t.Fatalf("Conflicts(a, c) = %q, %d, %v; want a clean merge", paths, n, err)
	}
	m.Save()

	kept := loadPairs[conflictAnswer](cache, conflictsVersion, "")
	if r, ok := kept.get(a, b); !ok || !r.Conflicted || r.Count != 1 {
		t.Fatalf("kept (a, b) = %+v, %v; want the conflict", r, ok)
	}
	kept.put(a, c, conflictAnswer{Conflicted: true, Paths: []string{"kept.txt"}, Count: 3})
	kept.save()

	m, err = NewMerger(host, cache)
	if err != nil {
		t.Fatal(err)
	}
	if paths, n, err := m.Conflicts(a, c); err != nil || !slices.Equal(paths, []string{"kept.txt"}) || n != 3 {
		t.Fatalf("Conflicts(a, c) = %q, %d, %v; want the kept answer", paths, n, err)
	}
	m.Save()
	if _, ok := loadPairs[conflictAnswer](cache, conflictsVersion, "").get(a, b); ok {
		t.Error("a pair not asked about was kept")
	}
	if _, _, err := (&Merger{repo: host}).Conflicts(a, "0000000000000000000000000000000000000000"); err == nil {
		t.Error("a merge with a missing commit answered")
	}
}
