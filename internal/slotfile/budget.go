package slotfile

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Budget is memory that the holders of the slot files in Dir share, one file a holder.
type Budget struct {
	Dir   string
	Limit uint64 // GiB
}

// guardFile is the lock in a budget's directory that is held while its slots are looked at. Takers and readers thus
// never take each other's probe of a free slot for a holder.
const guardFile = "lock"

// Take holds gib of the budget for purpose without waiting, or returns nil with what is in use and its holders. A
// holder of no recorded size counts as gib.
func (b Budget) Take(purpose string, gib uint64) (h *Held, used uint64, holders []string, err error) {
	if err := os.MkdirAll(b.Dir, 0o700); err != nil {
		return nil, 0, nil, err
	}
	release, err := b.guard(os.O_RDWR | os.O_CREATE)
	if err != nil {
		return nil, 0, nil, err
	}
	defer release()
	paths, err := b.slots()
	if err != nil {
		return nil, 0, nil, err
	}
	for i := 0; i < len(paths) || h == nil; i++ { // a new file only when every slot is taken
		p := b.slot(i)
		f, ok, err := TryLock(p)
		switch {
		case err != nil:
			h.Release()
			return nil, 0, nil, err
		case !ok:
			text, _ := os.ReadFile(p) // best effort: names the holder in a refusal
			holders = append(holders, strings.TrimSpace(string(text)))
		case h == nil:
			h = Hold(f)
		default:
			_ = f.Close()
		}
	}
	if used = SumMem(holders, gib); used+gib > b.Limit {
		h.Release()
		return nil, used, holders, nil
	}
	if err := Write(h.File(), Holder(Sized(purpose, gib))); err != nil {
		h.Release()
		return nil, 0, nil, err
	}
	return h, used, holders, nil
}

// Adopt is held as this budget's, for purpose and at least gib, or nil when the caller must take its own (Held.Adopt).
func (b Budget) Adopt(held *Held, purpose string, gib uint64) (*Held, error) {
	paths, err := b.slots()
	if err != nil {
		return nil, err
	}
	_, f, err := held.Adopt(paths, purpose, gib)
	if err != nil || f == nil {
		return nil, err
	}
	return Hold(f), nil
}

// Holders is what the budget's holders wrote. It creates no file.
func (b Budget) Holders() ([]string, error) {
	release, err := b.guard(os.O_RDWR)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer release()
	return Holders(b.Dir)
}

func (b Budget) slot(n int) string { return filepath.Join(b.Dir, strconv.Itoa(n)) }

// slots are the paths of the slot files, which are numbered from 0 without gaps.
func (b Budget) slots() (paths []string, err error) {
	for {
		p := b.slot(len(paths))
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			return paths, nil
		} else if err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
}

// guard waits for the budget's guard, which every holder gives up at once.
func (b Budget) guard(flags int) (release func(), err error) {
	f, err := os.OpenFile(filepath.Join(b.Dir, guardFile), flags, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, err
		}
	}
}
