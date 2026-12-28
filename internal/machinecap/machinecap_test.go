package machinecap

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jpease/emu/internal/testinstance"
)

func mustTake(t *testing.T, state string, limit int, holder string) Slot {
	t.Helper()
	s, err := Take(state, limit, holder)
	if err != nil {
		t.Fatalf("take %s: %v", holder, err)
	}
	return s
}

// A start beyond the cap is refused at once, naming who holds the machine, and a freed slot is taken again.
func TestTakeRefusesBeyondTheCap(t *testing.T) {
	state := t.TempDir()
	a := mustTake(t, state, 2, "emu-aaaaaa task a")
	b := mustTake(t, state, 2, "emu-bbbbbb schedule nightly")
	_, err := Take(state, 2, "emu-cccccc task c")
	var full Full
	if !errors.As(err, &full) || full.Limit != 2 || len(full.Holders) != 2 ||
		!strings.Contains(err.Error(), "emu-aaaaaa task a") || !strings.Contains(err.Error(), "emu-bbbbbb schedule nightly") {
		t.Fatalf("third take: %v; want Full naming both holders", err)
	}
	a.Release()
	c := mustTake(t, state, 2, "emu-cccccc task c")
	c.Release()
	b.Release()
}

// Only tasks and ticks count (D-600): VM slots held beside them, macOS or Linux, neither refuse a Take nor show in
// Holders.
func TestVMSlotsDoNotCount(t *testing.T) {
	state := t.TempDir()
	testinstance.HoldSlot(t, state, "vm/slots", "0", "emu-vvvvvv session, pid 9")
	testinstance.HoldSlot(t, state, "vm/linux-slots", "0", "emu-wwwwww session, 6 GiB, pid 10")
	a := mustTake(t, state, 2, "emu-aaaaaa task a")
	defer a.Release()
	b := mustTake(t, state, 2, "emu-bbbbbb schedule nightly")
	defer b.Release()
	if h, err := Holders(state); err != nil || !slices.Equal(h, []string{"emu-aaaaaa task a", "emu-bbbbbb schedule nightly"}) {
		t.Errorf("a task, a tick and two VMs: held by %q, %v; want the task and the tick", h, err)
	}
}

// Every instance shares the slots (D-189): a named instance's holder says so, and a refusal names it.
func TestTakeAcrossInstances(t *testing.T) {
	host := t.TempDir()
	t.Setenv("EMU_INSTANCE", "it")
	theirs := mustTake(t, host, 1, "emu-bbbbbb task a")
	defer theirs.Release()
	t.Setenv("EMU_INSTANCE", "")
	_, err := Take(host, 1, "emu-aaaaaa task b")
	if !errors.As(err, &Full{}) || !strings.Contains(err.Error(), "emu-bbbbbb task a, instance it") {
		t.Fatalf("the default instance with the other's task on the machine: %v; want Full naming it", err)
	}
}

// However many starts race, no more than the cap hold a slot.
func TestTakeNeverExceedsTheCap(t *testing.T) {
	state := t.TempDir()
	const limit, racers = 3, 12
	var mu sync.Mutex
	var held []Slot
	var wg sync.WaitGroup
	for range racers {
		wg.Go(func() {
			s, err := Take(state, limit, "emu-racer task r")
			if err == nil {
				mu.Lock()
				held = append(held, s)
				mu.Unlock()
			} else if !errors.As(err, &Full{}) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(held) == 0 || len(held) > limit {
		t.Fatalf("%d racers hold a slot; want 1 to %d", len(held), limit)
	}
	for _, s := range held {
		s.Release()
	}
}

// A slot held past a lowered cap still counts.
func TestTakeCountsSlotsPastALoweredCap(t *testing.T) {
	state := t.TempDir()
	var held []Slot
	for _, h := range []string{"emu-a task a", "emu-b task b", "emu-c task c"} {
		held = append(held, mustTake(t, state, 3, h))
	}
	held[0].Release()
	if _, err := Take(state, 2, "emu-d task d"); !errors.As(err, &Full{}) {
		t.Fatalf("two slots held past a cap lowered to 2: %v; want Full", err)
	}
	for _, s := range held[1:] {
		s.Release()
	}
}

// A runner adopts the slot start handed down; it cannot adopt another file or a slot someone else holds.
func TestAdopt(t *testing.T) {
	state := t.TempDir()
	s := mustTake(t, state, 1, "emu-a task a")
	if _, err := Adopt(state, s.File()); err != nil {
		t.Fatalf("adopting the held slot's own file: %v", err)
	}
	other, err := os.OpenFile(filepath.Join(slotsDir(state), "0"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	if _, err := Adopt(state, other); err == nil {
		t.Error("adopted a slot another open file holds")
	}
	stray, err := os.Create(filepath.Join(t.TempDir(), "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stray.Close() }()
	if _, err := Adopt(state, stray); err == nil {
		t.Error("adopted a file that is not a slot")
	}
	s.Release()
}

// Holders names the slots held now, holds nothing afterwards, and reads an empty state as none in use, creating nothing.
func TestHoldersTakesNothing(t *testing.T) {
	state := t.TempDir()
	count := func(when string, want int) {
		t.Helper()
		if h, err := Holders(state); err != nil || len(h) != want {
			t.Fatalf("%s: %q, %v; want %d", when, h, err, want)
		}
	}
	count("no slots dir", 0)
	if _, err := os.Stat(slotsDir(state)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("reading made the slots directory: %v", err)
	}
	a := mustTake(t, state, 3, "emu-aaaaaa task a")
	b := mustTake(t, state, 3, "emu-bbbbbb task b")
	b.Release()
	count("one held slot and one released", 1)
	// The probe left every free slot free: two more takes fit beside a under a cap of 3.
	c := mustTake(t, state, 3, "emu-cccccc task c")
	d := mustTake(t, state, 3, "emu-dddddd task d")
	count("three held slots", 3)
	for _, s := range []Slot{a, c, d} {
		s.Release()
	}
	count("after every release", 0)
}
