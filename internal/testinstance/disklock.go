package testinstance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

// The disk-floor tests measure the free space of Docker's disk, which every instance on the host shares, to within
// 256 MiB. They hold a lock alone (QuietDisk) that the tests of the other process share while they build images or run
// sessions (WritesDisk).

// QuietDisk keeps every test that called WritesDisk, in any process of this user, off the disk until t ends. It waits
// for those that are writing.
func QuietDisk(t testing.TB) { holdDisk(t, syscall.LOCK_EX) }

// WritesDisk waits while a test holds the disk (QuietDisk) and keeps it from being held until t and its later cleanups
// end, or until release: a test that goes on to wait for minutes without writing calls it. A test calls WritesDisk
// once, before it writes or registers a cleanup.
func WritesDisk(t testing.TB) (release func()) { return holdDisk(t, syscall.LOCK_SH) }

func holdDisk(t testing.TB, how int) (release func()) {
	t.Helper()
	f, err := lockDisk(filepath.Join(os.TempDir(), "emu-it-disk-"+strconv.Itoa(os.Getuid())), how)
	if err != nil {
		t.Fatalf("locking Docker's disk against the other integration tests: %v", err)
	}
	release = func() { _ = f.Close() }
	t.Cleanup(release)
	return release
}

// lockDisk takes the lock at path+".lock" as how says; closing the file gives it up. Whoever waits for it holds
// path+".turn" meanwhile, so a process that shares the lock again and again cannot keep out one that wants it alone.
func lockDisk(path string, how int) (*os.File, error) {
	turn, err := openLocked(path+".turn", syscall.LOCK_EX)
	if err != nil {
		return nil, err
	}
	defer func() { _ = turn.Close() }()
	return openLocked(path+".lock", how)
}

func openLocked(path string, how int) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), how)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
	}
}
