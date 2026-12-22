// Package machinecap is the machine cap (docs/design/host-tasks.md section 4.7, D-127, D-136): one limit on how much
// unattended work the host runs at once, counting task sessions, schedule ticks and the macOS VM slots in use. A task
// or a tick holds one slot, an flock on a file under $EMU_HOST_STATE/machine/slots/, for as long as it runs; the
// kernel drops the lock when the last process holding the file exits, so a crash never leaks a slot. Take refuses a
// full cap at once; a task start queued with --wait (D-192) waits by calling Take again, holding nothing meanwhile, so
// this is the one check either way. Every emu instance shares the slots (D-189), each refusing at its own machine_cap.
package machinecap

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/jpease/emu/internal/instance"
)

// slotsDir is where the slots are under hostState, config.HostStateDir.
func slotsDir(hostState string) string { return filepath.Join(hostState, "machine", "slots") }

// Slot is a held slot of the cap.
type Slot struct{ f *os.File }

// File is the slot's open file: a child given it (exec.Cmd.ExtraFiles) holds the slot too, until it exits.
func (s Slot) File() *os.File { return s.f }

// Release gives this process's hold on the slot up; a child that inherited it still holds it.
func (s Slot) Release() {
	if s.f != nil {
		_ = s.f.Close()
	}
}

// Full is the refusal of a start when the cap is reached: the limit and who holds the machine.
type Full struct {
	Limit   int
	Holders []string
}

func (e Full) Error() string {
	return fmt.Sprintf("the machine cap of %d is reached (%s)", e.Limit, strings.Join(e.Holders, "; "))
}

// Take takes a slot for holder without waiting, or returns Full. holder's first word is the workspace slug the work
// runs in; vm is what the holders of the VM slots in use wrote (vm.HeldSlots, macOS and Linux), whose first word is a
// session's slug. A VM slot counts against the cap unless its slug and instance are those of a slot here, so a task on
// a VM route counts once. Two Takes racing each count the other, so they may both refuse but never both pass a full
// cap.
func Take(hostState string, limit int, holder string, vm []string) (Slot, error) {
	dir := slotsDir(hostState)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Slot{}, err
	}
	n, err := slotFiles(dir, limit)
	if err != nil {
		return Slot{}, err
	}
	var mine *os.File
	var held []string
	for i := range n {
		f, ok, err := tryLock(filepath.Join(dir, strconv.Itoa(i)))
		if err != nil {
			Slot{f: mine}.Release()
			return Slot{}, err
		}
		switch {
		case !ok:
			b, _ := os.ReadFile(filepath.Join(dir, strconv.Itoa(i))) // best effort: names the holder in a refusal
			held = append(held, strings.TrimSpace(string(b)))
		case mine == nil && i < limit:
			mine = f
		default:
			_ = f.Close()
		}
	}
	busy := append(held, extraVMs(held, holder+instance.HolderSuffix(), vm)...)
	if mine == nil || len(busy)+1 > limit {
		Slot{f: mine}.Release()
		return Slot{}, Full{Limit: limit, Holders: busy}
	}
	s := Slot{f: mine}
	if err := s.Label(holder); err != nil {
		s.Release()
		return Slot{}, err
	}
	return s, nil
}

// Label replaces what the slot says about its holder, for a holder that learns its workspace slug after taking it.
// It writes holder with this process's instance.HolderSuffix, since every instance reads the slots.
func (s Slot) Label(holder string) error {
	if err := s.f.Truncate(0); err != nil {
		return err
	}
	_, err := s.f.WriteAt([]byte(holder+instance.HolderSuffix()+"\n"), 0)
	return err
}

// Adopt takes over the slot a parent handed down as f: it must be one of the cap's slot files, and locking it must
// succeed, which it does for the open file the parent locked and for a free slot, never for one another process holds.
func Adopt(hostState string, f *os.File) (Slot, error) {
	fi, err := f.Stat()
	if err != nil {
		return Slot{}, fmt.Errorf("the handed-down machine slot: %w", err)
	}
	entries, err := os.ReadDir(slotsDir(hostState))
	if err != nil {
		return Slot{}, err
	}
	for _, e := range entries {
		ei, err := e.Info()
		if err != nil || !os.SameFile(fi, ei) {
			continue
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return Slot{}, fmt.Errorf("the handed-down machine slot is held by another process: %w", err)
		}
		return Slot{f: f}, nil
	}
	return Slot{}, errors.New("the handed-down file is not a machine slot")
}

// InUse is how many units of the machine cap are held now: the slot files another process holds, and the VM slots in
// use (vm, as Take reads them) that no such slot already counts. It holds nothing afterwards and creates no file. It
// probes each slot with a shared lock it drops at once, so a Take at that very instant may count the probe as a holder
// and refuse; a start with wait queues instead and takes the slot when it tries again (D-557).
func InUse(hostState string, vm []string) (int, error) {
	dir := slotsDir(hostState)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	var held []string
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil || !e.Type().IsRegular() {
			continue
		}
		path := filepath.Join(dir, e.Name())
		f, err := os.Open(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return 0, err
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			b, _ := os.ReadFile(path) // best effort: the holder's slug, so its VM is not counted twice
			held = append(held, strings.TrimSpace(string(b)))
		}
		_ = f.Close()
		if err != nil && !errors.Is(err, syscall.EWOULDBLOCK) {
			return 0, fmt.Errorf("lock %s: %w", path, err)
		}
	}
	return len(held) + len(extraVMs(held, "", vm)), nil
}

// slotFiles is how many slot files to look at: the limit, or more when a slot past it exists (the limit was lowered
// while work held it), so every holder is counted.
func slotFiles(dir string, limit int) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	n := limit
	for _, e := range entries {
		if i, err := strconv.Atoi(e.Name()); err == nil && i >= n {
			n = i + 1
		}
	}
	return n, nil
}

// extraVMs are the VM slot holders that no machine slot already counts: neither one of held nor holder itself. A
// holder is its workspace slug in its instance: two instances' work on one repo is two holders.
func extraVMs(held []string, holder string, vm []string) []string {
	counted := map[string]bool{key(holder): true}
	for _, h := range held {
		counted[key(h)] = true
	}
	var out []string
	for _, v := range vm {
		if firstWord(v) == "" || !counted[key(v)] {
			out = append(out, "VM: "+v)
		}
	}
	return out
}

func key(holder string) string { return firstWord(holder) + " " + instance.OfHolder(holder) }

func firstWord(s string) string {
	w, _, _ := strings.Cut(strings.TrimSpace(s), " ")
	return w
}

// tryLock takes an exclusive flock on path, creating it, without waiting; ok is false while another holds it.
func tryLock(path string) (f *os.File, ok bool, err error) {
	f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		_ = f.Close()
		return nil, false, nil
	}
	if err != nil {
		_ = f.Close()
		return nil, false, fmt.Errorf("lock %s: %w", path, err)
	}
	return f, true, nil
}
