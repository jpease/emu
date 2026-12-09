package driver

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Stamp sets the modification time of the file at path to now, creating it (and its directory, mode 0700) when it is
// missing. A stamp is a file whose time is its content: the reaper's backstops use them to tell when they last looked.
func Stamp(path string, now time.Time) error {
	err := os.Chtimes(path, now, now)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chtimes(path, now, now)
}

// StampDue reports whether the stamp at path is older than every at now. A stamp that is missing, cannot be read or
// is dated in the future is due: the reaper then looks, which is the safe side.
func StampDue(path string, every time.Duration, now time.Time) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return true
	}
	age := now.Sub(fi.ModTime())
	return age < 0 || age >= every
}

// OnceToShow is msg, unless an unattended run already printed it: the stamp file holds the last message an unattended
// run printed. An attended run (a person at a terminal) always gets msg. An empty msg removes the stamp, so the same
// message is printed again after a run without it. It backs the reaper's logs, whose stderr is a file that nothing
// rotates: a standing condition must not add a line per 10 s tick.
func OnceToShow(stamp, msg string, attended bool) string {
	if msg == "" {
		_ = os.Remove(stamp)
		return ""
	}
	if attended {
		return msg
	}
	if prev, err := os.ReadFile(stamp); err == nil && string(prev) == msg {
		return ""
	}
	if err := os.MkdirAll(filepath.Dir(stamp), 0o700); err == nil {
		_ = os.WriteFile(stamp, []byte(msg), 0o600)
	}
	return msg
}
