package sys

import (
	"os"
	"path/filepath"
	"testing"
)

// /dev/null is a character device but not a terminal; `emu run </dev/null >/dev/null` (a test harness, a
// LaunchAgent) must not request a TTY, or docker refuses to start the container.
func TestIsTTYRejectsNonTerminals(t *testing.T) {
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = null.Close() })
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	for name, f := range map[string]*os.File{"/dev/null": null, "regular file": file} {
		if IsTTY(f) {
			t.Errorf("isTTY(%s) = true", name)
		}
	}
}
