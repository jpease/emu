package transcripts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const ageLimit = 30 * 24 * time.Hour

// Only snapshots past the limit lose their files; their manifests stay and say so, and their bytes leave the
// archive's size. A later save does not take an unchanged file again under a new date, and does take a changed one.
func TestPrune(t *testing.T) {
	c := testConfig(t)
	body := strings.Repeat("a", 4096)
	old := save(t, c, limits, "old", -40*24*time.Hour, file(".codex/sessions/a.jsonl", body))
	young := save(t, c, limits, "young", -10*24*time.Hour, file(".codex/sessions/b.jsonl", "bbbb"))
	before, err := UsageOf(c, owner)
	if err != nil {
		t.Fatal(err)
	}
	got, quarantined, err := Prune(c, owner, ageLimit, day)
	if err != nil || quarantined || got != (Aged{Snapshots: 1, Size: 4096}) {
		t.Fatalf("Prune = %+v, %v, %v", got, quarantined, err)
	}
	if _, err := os.Stat(filepath.Join(old.Dir, homeDir)); !os.IsNotExist(err) {
		t.Errorf("the old snapshot's files are there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(young.Dir, homeDir, ".codex/sessions/b.jsonl")); err != nil {
		t.Errorf("the young snapshot's file is gone: %v", err)
	}
	snaps, err := List(c, owner)
	if err != nil || len(snaps) != 2 || snaps[0].Pruned == nil || !snaps[0].Pruned.Equal(day) || len(snaps[0].Files) != 1 || snaps[1].Pruned != nil {
		t.Fatalf("List = %+v, %v", snaps, err)
	}
	if after, err := UsageOf(c, owner); err != nil || after.Size >= before.Size || after.Snapshots != 2 {
		t.Errorf("UsageOf = %+v (was %+v), %v", after, before, err)
	}
	if again, err := AgedOf(c, owner, ageLimit, day); err != nil || again != (Aged{}) {
		t.Errorf("AgedOf after Prune = %+v, %v", again, err)
	}

	if s := save(t, c, limits, "same", time.Hour, file(".codex/sessions/a.jsonl", body)); s.Dir != "" || s.Unchanged != 1 {
		t.Errorf("an unchanged pruned file was archived again: %+v", s)
	}
	if s := save(t, c, limits, "changed", 2*time.Hour, file(".codex/sessions/a.jsonl", body+"b")); len(s.Files) != 1 {
		t.Errorf("a changed file was not archived: %+v", s)
	}
}

// A pruning cut short after it marked a snapshot is finished by the next one.
func TestPruneFinishesAnInterruptedOne(t *testing.T) {
	c := testConfig(t)
	s := save(t, c, limits, "old", -40*24*time.Hour, file(".codex/sessions/a.jsonl", "aaaa"))
	if _, _, err := Prune(c, owner, ageLimit, day); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.Dir, homeDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, _, err := Prune(c, owner, ageLimit, day.Add(time.Hour)); err != nil || got.Snapshots != 1 {
		t.Fatalf("Prune = %+v, %v", got, err)
	}
	if snaps, err := List(c, owner); err != nil || !snaps[0].Pruned.Equal(day) {
		t.Errorf("List = %+v, %v", snaps, err)
	}
}
