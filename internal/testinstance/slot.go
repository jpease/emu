package testinstance

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// HoldSlot holds slot file name of the pool at dir under hostState (config.HostStateDir) until t ends, as another emu
// process whose holder line is holder does.
func HoldSlot(t testing.TB, hostState, dir, name, holder string) {
	t.Helper()
	path := filepath.Join(hostState, dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := openLocked(path, syscall.LOCK_EX)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if _, err := f.WriteString(holder + "\n"); err != nil {
		t.Fatal(err)
	}
}
