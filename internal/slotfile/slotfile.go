// Package slotfile is the lock files that limit what runs on the host at once: the machine cap's slots and the VM
// pools'. A holder keeps an flock on its file and writes into it who it is. The kernel drops the lock when the last
// process that has the file open exits, so a crash never leaks a slot.
package slotfile

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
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

func trimNewline(b []byte) []byte {
	if n := len(b); n > 0 && b[n-1] == '\n' {
		return b[:n-1]
	}
	return b
}
