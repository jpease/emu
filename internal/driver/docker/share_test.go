package docker

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Under a strict umask a shared tree becomes readable by any uid; a symlink's target outside it keeps its mode. The
// umask is process-wide, so this and the other umask tests are not parallel.
func TestShareTree(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	base := t.TempDir()
	dir, outside := filepath.Join(base, "stage"), filepath.Join(base, "outside")
	nested := filepath.Join(dir, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	plain, exe := filepath.Join(nested, "plain"), filepath.Join(nested, "exe")
	for p, mode := range map[string]os.FileMode{plain: 0o600, exe: 0o700, outside: 0o600} {
		if err := os.WriteFile(p, nil, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := shareTree(dir); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{dir: 0o755, nested: 0o755, plain: 0o644, exe: 0o755, outside: 0o600} {
		wantPerm(t, p, want)
	}
}

// wantPerm checks the permission bits of p.
func wantPerm(t *testing.T, p string, want os.FileMode) {
	t.Helper()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != want {
		t.Errorf("%s: %v, want %v", p, st.Mode().Perm(), want)
	}
}
