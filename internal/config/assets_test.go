package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
)

func TestMaterializeAssets(t *testing.T) {
	fsys := fstest.MapFS{
		"compose.yaml":        {Data: []byte("name: emu\n")},
		"vm/host/install.sh":  {Data: []byte("#!/bin/bash\necho hi\n")},
		"image/Dockerfile":    {Data: []byte("FROM scratch\n")},
		"vm/host/vm-pf":       {Data: []byte("#!/bin/bash\nexec pfctl\n")},
		"proxy/allow-dev.txt": {Data: []byte("github.com\n")},
	}
	base := t.TempDir()
	dir, err := materializeAssets(fsys, base)
	if err != nil {
		t.Fatal(err)
	}
	wantMode := map[string]os.FileMode{
		"compose.yaml": 0o644, "vm/host/install.sh": 0o755, "image/Dockerfile": 0o644,
		"vm/host/vm-pf": 0o755, "proxy/allow-dev.txt": 0o644,
	}
	check := func() {
		t.Helper()
		for name, mode := range wantMode {
			p := filepath.Join(dir, filepath.FromSlash(name))
			st, err := os.Lstat(p)
			if err != nil {
				t.Fatal(err)
			}
			if !st.Mode().IsRegular() || st.Mode().Perm() != mode {
				t.Errorf("%s: mode %v, want regular %v", name, st.Mode(), mode)
			}
			got, _ := os.ReadFile(p)
			if string(got) != string(fsys[name].Data) {
				t.Errorf("%s: content %q, want %q", name, got, fsys[name].Data)
			}
		}
	}
	check()

	// Tampering on disk never survives the next load: edited content, a dropped exec bit, a planted symlink.
	install := filepath.Join(dir, "vm", "host", "install.sh")
	if err := os.WriteFile(install, []byte("#!/bin/bash\nrm -rf /\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "vm", "host", "vm-pf"), 0o644); err != nil {
		t.Fatal(err)
	}
	decoy := filepath.Join(t.TempDir(), "decoy")
	if err := os.WriteFile(decoy, []byte("name: emu\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	compose := filepath.Join(dir, "compose.yaml")
	if err := os.Remove(compose); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(decoy, compose); err != nil {
		t.Fatal(err)
	}
	again, err := materializeAssets(fsys, base)
	if err != nil {
		t.Fatal(err)
	}
	if again != dir {
		t.Errorf("same content materialized to %s, then %s", dir, again)
	}
	check()

	// Different content (another emu version) gets its own directory, leaving the first one alone.
	other := fstest.MapFS{"compose.yaml": {Data: []byte("name: emu2\n")}}
	otherDir, err := materializeAssets(other, base)
	if err != nil {
		t.Fatal(err)
	}
	if otherDir == dir {
		t.Errorf("different content shares directory %s", dir)
	}
}

func TestMaterializeAssetsRemovesPlantedAndRepairsDirs(t *testing.T) {
	fsys := fstest.MapFS{
		"internal/keyproxy/a.go": {Data: []byte("package keyproxy\n")},
		"vm/host/install.sh":     {Data: []byte("#!/bin/bash\n")},
	}
	base := t.TempDir()
	dir, err := materializeAssets(fsys, base)
	if err != nil {
		t.Fatal(err)
	}
	planted := filepath.Join(dir, "internal", "keyproxy", "evil.go")
	if err := os.WriteFile(planted, []byte("package keyproxy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "extra.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// a symlinked directory and a 0777 directory
	target := t.TempDir()
	if err := os.RemoveAll(filepath.Join(dir, "vm", "host")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "vm", "host")); err != nil {
		t.Fatal(err)
	}
	kp := filepath.Join(dir, "internal", "keyproxy")
	if err := os.Chmod(kp, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := materializeAssets(fsys, base); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{planted, filepath.Join(dir, "extra.txt")} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s survived: %v", p, err)
		}
	}
	for _, p := range []string{kp, filepath.Join(dir, "vm", "host")} {
		st, err := os.Lstat(p)
		if err != nil || !st.IsDir() || st.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v, %v; want real directory 0755", p, st, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "vm", "host", "install.sh")); err != nil || string(b) != "#!/bin/bash\n" {
		t.Errorf("install.sh: %q, %v", b, err)
	}
}

func TestLoadConfigStateIsOwnerOnly(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(state, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMU_STATE", state)
	if _, err := LoadConfig(); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(state); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("state mode %v, %v; want 0700", st, err)
	}
}

// LoadLocations resolves the same locations as LoadConfig, with the same owner-only state directory, and writes no
// assets: the reaper that runs every 10 s reads none of them.
func TestLoadLocationsWritesNoAssets(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(state, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMU_STATE", state)
	c, err := LoadLocations()
	if err != nil {
		t.Fatal(err)
	}
	if c.StateDir != state || c.Root != "" {
		t.Errorf("StateDir %q, Root %q; want %q and no root", c.StateDir, c.Root, state)
	}
	if st, err := os.Stat(state); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("state mode %v, %v; want 0700", st, err)
	}
	if _, err := os.Lstat(filepath.Join(state, "assets")); !os.IsNotExist(err) {
		t.Errorf("LoadLocations wrote the assets: %v", err)
	}
	full, err := LoadConfig()
	if err != nil || full.Root == "" || full.StateDir != c.StateDir || full.TmpDir != c.TmpDir || full.ConfigDir != c.ConfigDir {
		t.Errorf("LoadConfig %+v, %v; want the same locations and a root", full, err)
	}
}

func writeDigestDir(t *testing.T, base, name string) string {
	t.Helper()
	dir := filepath.Join(base, name)
	if err := os.MkdirAll(filepath.Join(dir, "proxy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "proxy", "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// An extraction removes the directories of builds that no process holds, and keeps the current one, one a process
// holds (another open file description on its lock, as another process has), and entries that are not digests.
func TestMaterializeAssetsPrunesSupersededDirs(t *testing.T) {
	base := t.TempDir()
	stale := writeDigestDir(t, base, "0123456789abcdef")
	staleLock := filepath.Join(base, "0123456789abcdef.lock")
	if err := os.WriteFile(staleLock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	inUse := writeDigestDir(t, base, "fedcba9876543210")
	holder, err := os.OpenFile(filepath.Join(base, "fedcba9876543210.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Close() }()
	if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	foreign := writeDigestDir(t, base, "not-a-digest")
	upper := writeDigestDir(t, base, "0123456789abcdeg")

	dir, err := materializeAssets(fstest.MapFS{"compose.yaml": {Data: []byte("name: prune\n")}}, base)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, inUse, foreign, upper} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed: %v", p, err)
		}
	}
	for _, p := range []string{stale, staleLock} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists (%v)", p, err)
		}
	}
	// Once the holder is gone the next extraction removes its directory.
	_ = holder.Close()
	if _, err := materializeAssets(fstest.MapFS{"compose.yaml": {Data: []byte("name: prune\n")}}, base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(inUse); !os.IsNotExist(err) {
		t.Errorf("%s of a process that exited still exists (%v)", inUse, err)
	}
}

// The directory this process extracted stays while it runs, though a later extraction of other assets supersedes it.
func TestMaterializeAssetsKeepsDirOfThisProcess(t *testing.T) {
	base := t.TempDir()
	first, err := materializeAssets(fstest.MapFS{"compose.yaml": {Data: []byte("name: a\n")}}, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := materializeAssets(fstest.MapFS{"compose.yaml": {Data: []byte("name: b\n")}}, base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(first, "compose.yaml")); err != nil {
		t.Errorf("the directory this process uses was removed: %v", err)
	}
}

// WriteAtomic replaces the file whole with the mode asked for, leaves no temporary file, and fails on a missing parent.
func TestWriteAtomicLandsAndFailsOnMissingParent(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "f")
	for _, content := range []string{"one", "two, longer"} {
		if err := WriteAtomic(dst, []byte(content), 0o640); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(dst)
		if err != nil || string(got) != content {
			t.Fatalf("read %q, %v; want %q", got, err, content)
		}
	}
	if st, _ := os.Stat(dst); st.Mode().Perm() != 0o640 {
		t.Errorf("mode %v, want 0640", st.Mode().Perm())
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("directory holds %d entries, want only the file", len(ents))
	}
	if err := WriteAtomic(filepath.Join(dir, "missing", "f"), []byte("x"), 0o600); err == nil {
		t.Error("a missing parent did not fail")
	}
}

// The directory sync is a real call (a missing directory fails it), and only the "no directory fsync" errnos are
// forgiven: an I/O error is not.
func TestSyncDir(t *testing.T) {
	if err := syncDir(t.TempDir()); err != nil {
		t.Errorf("syncing a directory: %v", err)
	}
	if err := syncDir(filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Error("syncing a missing directory succeeded")
	}
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{syscall.EINVAL, true}, {syscall.ENOTSUP, true}, {syscall.EOPNOTSUPP, true}, {syscall.ENOSYS, true},
		{&os.PathError{Op: "sync", Path: "/d", Err: syscall.EINVAL}, true},
		{syscall.EIO, false}, {syscall.ENOSPC, false}, {syscall.EACCES, false},
	} {
		if got := dirSyncUnsupported(tc.err); got != tc.want {
			t.Errorf("dirSyncUnsupported(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestPermissionHintNamesOwnerAndFix(t *testing.T) {
	denied := &os.PathError{Op: "open", Path: "/s/assets/h.lock", Err: os.ErrPermission}
	owner := func(string) string { return "root" }
	err := permissionHint(denied, "/s/assets/h.lock", "/s/assets", owner, os.Getuid())
	for _, want := range []string{"/s/assets/h.lock is owned by root", "sudo chown -R ", " /s/assets"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q lacks %q", err, want)
		}
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Error("the permission error is not wrapped")
	}
	other := errors.New("disk full")
	if got := permissionHint(other, "l", "b", owner, 1); got != other {
		t.Errorf("non-permission error changed: %v", got)
	}
}
