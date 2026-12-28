// Package slotfile is the lock files that limit what runs on the host at once: the machine cap's slots, the VM pools'
// and the containers' memory budget. A holder keeps an flock on its file and writes into it who it is. The kernel drops
// the lock when the last process that has the file open exits, so a crash never leaks a slot.
package slotfile

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/jpease/emu/internal/instance"
)

// TryLock takes an exclusive flock on path, creating it, without waiting; ok is false while another holds it.
func TryLock(path string) (f *os.File, ok bool, err error) {
	f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, err
	}
	if ok, err = Lock(f); !ok || err != nil {
		_ = f.Close()
		return nil, false, err
	}
	return f, true, nil
}

// Lock takes an exclusive flock on f without waiting; ok is false while another open file holds it. It succeeds for a
// file handed down by the process that locked it.
func Lock(f *os.File) (ok bool, err error) {
	switch err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); {
	case errors.Is(err, syscall.EWOULDBLOCK):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("lock %s: %w", f.Name(), err)
	}
	return true, nil
}

// Write replaces what f says about its holder.
func Write(f *os.File, text string) error {
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err := f.WriteAt([]byte(text+"\n"), 0)
	return err
}

// Holder is the holder line of this process for purpose. It names the instance, as every instance reads the slots.
func Holder(purpose string) string {
	return fmt.Sprintf("%s, pid %d%s", purpose, os.Getpid(), instance.HolderSuffix())
}

// Sized is a holder line's purpose with the memory it holds, as MemOf reads it.
func Sized(purpose string, memGiB uint64) string { return fmt.Sprintf("%s, %d GiB", purpose, memGiB) }

// memMark is how a holder line records memory (Sized).
var memMark = regexp.MustCompile(`, ([0-9]+) GiB(?:,|$)`)

// MemOf is the GiB a holder line records; ok is false for a line without it (a holder still writing it).
func MemOf(holder string) (gib uint64, ok bool) {
	m := memMark.FindStringSubmatch(holder)
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseUint(m[1], 10, 32)
	return n, err == nil
}

// SumMem is the GiB that holder lines record together. A line without it counts as unsized.
func SumMem(holders []string, unsized uint64) (gib uint64) {
	for _, h := range holders {
		n, ok := MemOf(h)
		if !ok {
			n = unsized
		}
		gib += n
	}
	return gib
}

// Holders is what the holders of the slot files in dir, named by their numbers, wrote. It holds nothing afterwards and
// creates no file. It probes each slot with a shared lock it drops at once, so a start at that very instant may count
// the probe as a holder and refuse; a start with wait queues instead and takes the slot when it tries again (D-557).
func Holders(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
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
			return nil, err
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			b, _ := os.ReadFile(path) // best effort: a holder that wrote nothing yet still counts
			held = append(held, strings.TrimSpace(string(b)))
		}
		_ = f.Close()
		if err != nil && !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
	}
	return held, nil
}

// Held is a slot taken for a session before the session runs, on its way to it: the slot's locked file, or nothing. A
// nil Held holds nothing.
type Held struct{ f *os.File }

// Hold is f, a locked slot file, as a Held.
func Hold(f *os.File) *Held { return &Held{f: f} }

// FromFD is the slot a parent process handed down as descriptor fd. No process this one starts inherits it.
func FromFD(fd int) *Held {
	f := os.NewFile(uintptr(fd), "slot")
	if f == nil {
		return nil
	}
	syscall.CloseOnExec(fd)
	return &Held{f: f}
}

// File is the slot's open file, nil for none: a child given it (exec.Cmd.ExtraFiles) holds the slot too, until it
// exits.
func (h *Held) File() *os.File {
	if h == nil {
		return nil
	}
	return h.f
}

// Take is File for a new owner, which closes it: h holds nothing afterwards.
func (h *Held) Take() *os.File {
	f := h.File()
	if f != nil {
		h.f = nil
	}
	return f
}

// Put gives back the file that Take returned.
func (h *Held) Put(f *os.File) { h.f = f }

// Release gives up this process's hold on the slot, if h still has one; a child that inherited it still holds it.
func (h *Held) Release() {
	if f := h.Take(); f != nil {
		_ = f.Close()
	}
}

// Label rewrites the holder line for this process and purpose, and keeps the memory the line records.
func (h *Held) Label(purpose string) error {
	f := h.File()
	if f == nil {
		return nil
	}
	if gib, ok := h.Mem(); ok {
		purpose = Sized(purpose, gib)
	}
	return Write(f, Holder(purpose))
}

// Mem is the GiB the slot was taken for, as its holder line records it.
func (h *Held) Mem() (gib uint64, ok bool) {
	f := h.File()
	if f == nil {
		return 0, false
	}
	b, err := io.ReadAll(io.NewSectionReader(f, 0, 4<<10))
	if err != nil {
		return 0, false
	}
	return MemOf(string(trimNewline(b)))
}

// Adopt hands over the slot h holds, relabelled for purpose, when it is one of the files paths and was taken for at
// least gib: its index in paths and its file, which the caller closes. Any other slot is given up, so that the caller
// takes one of its own; the file is then nil. h holds nothing afterwards.
func (h *Held) Adopt(paths []string, purpose string, gib uint64) (n int, f *os.File, err error) {
	defer h.Release()
	if h.File() == nil {
		return 0, nil, nil
	}
	fi, err := h.File().Stat()
	if err != nil {
		return 0, nil, err
	}
	if mem, sized := h.Mem(); !sized || mem < gib {
		return 0, nil, nil
	}
	n = slices.IndexFunc(paths, func(p string) bool { pi, err := os.Stat(p); return err == nil && os.SameFile(fi, pi) })
	if n < 0 {
		return 0, nil, nil
	}
	if locked, err := Lock(h.File()); err != nil || !locked {
		return 0, nil, err
	}
	if err := h.Label(purpose); err != nil {
		return 0, nil, err
	}
	return n, h.Take(), nil
}

// Unlock gives up the slot for every process that has its file open.
func (h *Held) Unlock() {
	if f := h.Take(); f != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
}

func trimNewline(b []byte) []byte {
	if n := len(b); n > 0 && b[n-1] == '\n' {
		return b[:n-1]
	}
	return b
}
