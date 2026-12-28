package slotfile

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// However many takers race, the budget is used in full and never passed, and reading it meanwhile refuses none of them.
func TestBudgetConcurrentTakers(t *testing.T) {
	b := Budget{Dir: filepath.Join(t.TempDir(), "slots"), Limit: 14}
	if h, err := b.Holders(); err != nil || h != nil {
		t.Fatalf("an unused budget: %q, %v", h, err)
	}
	if _, err := os.Stat(b.Dir); err == nil {
		t.Error("reading made the directory")
	}
	for round := range 20 {
		var mu sync.Mutex
		var held []*Held
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				h, used, holders, err := b.Take("app session", 6)
				if err != nil {
					t.Error(err)
				}
				if h == nil && (used != 12 || len(holders) != 2) {
					t.Errorf("round %d: refused with %d GiB in use by %q; want 12 by two", round, used, holders)
				}
				mu.Lock()
				defer mu.Unlock()
				if h != nil {
					held = append(held, h)
				}
			})
			wg.Go(func() {
				if _, err := b.Holders(); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if len(held) != 2 {
			t.Fatalf("round %d: %d of 10 takers of 6 GiB hold 14; want 2", round, len(held))
		}
		for _, h := range held {
			h.Release()
		}
	}
	entries, err := os.ReadDir(b.Dir)
	if err != nil || len(entries) > 4 {
		t.Errorf("%d files after 200 takers, %v; want the slots used again", len(entries), err)
	}
}

// A slot given up with Unlock is free although another open file, as a child's, still has it. One given up with Release
// is held until that one closes.
func TestUnlockFreesASharedSlot(t *testing.T) {
	b := Budget{Dir: t.TempDir(), Limit: 6}
	for _, tc := range []struct {
		name string
		end  func(*Held)
		free bool
	}{{"unlock", (*Held).Unlock, true}, {"release", (*Held).Release, false}} {
		h, _, _, err := b.Take("app session", 6)
		if err != nil || h == nil {
			t.Fatal(h, err)
		}
		child := dup(t, h.File())
		tc.end(h)
		next, _, holders, err := b.Take("next session", 6)
		if err != nil || (next != nil) != tc.free {
			t.Errorf("%s: the next taker holds a slot: %v, %v; want %v", tc.name, next != nil, err, tc.free)
		}
		if !tc.free && !slices.ContainsFunc(holders, func(h string) bool { return strings.HasPrefix(h, "app session, 6 GiB, pid ") }) {
			t.Errorf("%s: refused by %q; want the first session", tc.name, holders)
		}
		next.Release()
		_ = child.Close()
	}
}
