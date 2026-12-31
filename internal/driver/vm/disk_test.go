package vm

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Each vm_dir bundle carries the command that frees it; what sessions or provisioning need, or a VM runs, has none.
func TestDiskImages(t *testing.T) {
	dir := t.TempDir()
	older := goldenName(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC), "aaaaaaaaaaaa")
	newer := goldenName(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC), "bbbbbbbbbbbb")
	linux := "linux-golden-2016a5562719.bundle"
	want := map[string]string{
		baseBundle:           "",
		older:                "emu vm golden rm " + older,
		newer:                "",
		"trial-xcode.bundle": "emu vm golden rm xcode",
		"trial-busy.bundle":  "",
		linux:                "",
		"provision-1.bundle": "emu reap",
	}
	for name := range want {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "disk.img"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// a Linux golden is one once its host key pin is written
	if err := os.WriteFile(goldenKnownHosts(filepath.Join(dir, linux)), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	held := func(b string) (bool, error) { return filepath.Base(b) == "trial-busy.bundle", nil }
	dead := func(int) (bool, error) { return false, nil }

	got, err := diskImages(images{dir: dir}, held, dead)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Errorf("got %d images, want %d: %+v", len(got), len(want), got)
	}
	for _, im := range got {
		if try, ok := want[im.Name]; !ok || im.Try != try {
			t.Errorf("%s: command %q, want %q", im.Name, im.Try, try)
		}
		if im.Size <= 0 {
			t.Errorf("%s: size %d not measured", im.Name, im.Size)
		}
	}
}
