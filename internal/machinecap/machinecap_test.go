package machinecap

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func mustTake(t *testing.T, state string, limit int, holder string, vm []string) Slot {
	t.Helper()
	s, err := Take(state, limit, holder, vm)
	if err != nil {
		t.Fatalf("take %s: %v", holder, err)
	}
	return s
}

// A start beyond the cap is refused at once, naming who holds the machine, and a freed slot is taken again.
func TestTakeRefusesBeyondTheCap(t *testing.T) {
	state := t.TempDir()
	a := mustTake(t, state, 2, "emu-aaaaaa task a", nil)
	b := mustTake(t, state, 2, "emu-bbbbbb schedule nightly", nil)
	_, err := Take(state, 2, "emu-cccccc task c", nil)
	var full Full
	if !errors.As(err, &full) || full.Limit != 2 || len(full.Holders) != 2 ||
		!strings.Contains(err.Error(), "emu-aaaaaa task a") || !strings.Contains(err.Error(), "emu-bbbbbb schedule nightly") {
		t.Fatalf("third take: %v; want Full naming both holders", err)
	}
	a.Release()
	c := mustTake(t, state, 2, "emu-cccccc task c", nil)
	c.Release()
	b.Release()
}

// VM slots in use (macOS and Linux) count against the cap, once: a VM of a slug a slot already counts is the same work.
func TestTakeCountsVMSlotsOnce(t *testing.T) {
	state := t.TempDir()
	vm := []string{"emu-vvvvvv session, pid 9"}
	a := mustTake(t, state, 2, "emu-aaaaaa task a", vm)
	if _, err := Take(state, 2, "emu-bbbbbb task b", vm); !errors.As(err, &Full{}) {
		t.Fatalf("a task and another VM fill a cap of 2: %v", err)
	}
	a.Release()
	own := []string{"emu-aaaaaa session, pid 9"}
	a = mustTake(t, state, 2, "emu-aaaaaa task a", own)
	b := mustTake(t, state, 2, "emu-bbbbbb task b", own)
	b.Release()
	a.Release()
}

// Every instance shares the slots (D-189): a named instance's holder says so, a refusal names it, and its VM on a repo
// the other instance also works on is separate work, counted again.
func TestTakeAcrossInstances(t *testing.T) {
	host := t.TempDir()
	t.Setenv("EMU_INSTANCE", "it")
	theirs := mustTake(t, host, 2, "emu-bbbbbb task a", nil)
	defer theirs.Release()
	t.Setenv("EMU_INSTANCE", "")
	vm := []string{"emu-aaaaaa session, pid 9, instance it"}
	_, err := Take(host, 2, "emu-aaaaaa task b", vm)
	if !errors.As(err, &Full{}) || !strings.Contains(err.Error(), "emu-bbbbbb task a, instance it") ||
		!strings.Contains(err.Error(), "VM: emu-aaaaaa session, pid 9, instance it") {
		t.Fatalf("the default instance with the other's task and VM on the machine: %v; want Full naming both", err)
	}
	own := []string{"emu-aaaaaa session, pid 9"}
	mine := mustTake(t, host, 2, "emu-aaaaaa task b", own) // its own VM is the same work as its task
	mine.Release()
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
			s, err := Take(state, limit, "emu-racer task r", nil)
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
		held = append(held, mustTake(t, state, 3, h, nil))
	}
	held[0].Release()
	if _, err := Take(state, 2, "emu-d task d", nil); !errors.As(err, &Full{}) {
		t.Fatalf("two slots held past a cap lowered to 2: %v; want Full", err)
	}
	for _, s := range held[1:] {
		s.Release()
	}
}

// A runner adopts the slot start handed down; it cannot adopt another file or a slot someone else holds.
func TestAdopt(t *testing.T) {
	state := t.TempDir()
	s := mustTake(t, state, 1, "emu-a task a", nil)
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

// InUse counts the slots held now and the VM slots no held slot counts, holds nothing afterwards, and reads an empty
// state as none in use.
func TestInUseCountsHoldersAndTakesNothing(t *testing.T) {
	state := t.TempDir()
	if n, err := InUse(state, nil); err != nil || n != 0 {
		t.Fatalf("no slots dir: %d, %v; want 0", n, err)
	}
	a := mustTake(t, state, 3, "emu-aaaaaa task a", nil)
	b := mustTake(t, state, 3, "emu-bbbbbb task b", nil)
	b.Release()
	vm := []string{"emu-aaaaaa session, pid 9", "emu-vvvvvv session, pid 10"}
	if n, err := InUse(state, vm); err != nil || n != 2 {
		t.Fatalf("one held slot, its own VM and another VM: %d, %v; want 2", n, err)
	}
	// The probe left every free slot free: two more takes fit beside a under a cap of 3.
	c := mustTake(t, state, 3, "emu-cccccc task c", nil)
	d := mustTake(t, state, 3, "emu-dddddd task d", nil)
	if n, err := InUse(state, nil); err != nil || n != 3 {
		t.Fatalf("three held slots: %d, %v; want 3", n, err)
	}
	for _, s := range []Slot{a, c, d} {
		s.Release()
	}
	if n, err := InUse(state, nil); err != nil || n != 0 {
		t.Fatalf("after every release: %d, %v; want 0", n, err)
	}
}
