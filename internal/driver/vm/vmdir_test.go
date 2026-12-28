package vm

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
)

// defaultVMDirForTest is vm_dir's default under a temporary home directory, not made yet, and a policy without a file.
func defaultVMDirForTest(t *testing.T) (string, *policy.Policy) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	p, err := policy.LoadPolicy(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return p.VMDir, p
}

func onVolume(fi fsInfo) func(string) (fsInfo, error) {
	return func(string) (fsInfo, error) { return fi, nil }
}

// With no policy.toml a golden command makes the default vm_dir, owner-only, and keeps it on a second run.
func TestMakeVMDirMakesTheDefault(t *testing.T) {
	dir, p := defaultVMDirForTest(t)
	for range 2 {
		if err := makeVMDir(p, onVolume(fsInfo{typ: "apfs"})); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v, %v; want a directory of mode 0700", dir, fi, err)
		}
	}
}

// The default is held to every check of a vm_dir the policy names, and the refusal says which key moves it.
func TestMakeVMDirChecksTheDefault(t *testing.T) {
	for _, tc := range []struct {
		name string
		fi   fsInfo
		mode fs.FileMode
		want string
	}{
		{"not APFS", fsInfo{typ: "hfs"}, 0o700, "set vm_dir in policy.toml"},
		{"ignores ownership", fsInfo{typ: "apfs", ignoresOwnership: true}, 0o700, "set vm_dir in policy.toml"},
		{"open to others", fsInfo{typ: "apfs"}, 0o755, "chmod 700"},
	} {
		dir, p := defaultVMDirForTest(t)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, tc.mode); err != nil {
			t.Fatal(err)
		}
		err := makeVMDir(p, onVolume(tc.fi))
		if err == nil || !strings.Contains(err.Error(), "vm_dir "+dir) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want a refusal naming vm_dir %s and %q", tc.name, err, dir, tc.want)
		}
	}
}

// A missing vm_dir that the policy names is refused, not made: its volume may not be mounted.
func TestMakeVMDirNeverMakesANamedDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "images")
	p, err := policy.ParsePolicy("p.toml", "vm_dir = \""+dir+"\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := makeVMDir(p, onVolume(fsInfo{typ: "apfs"})); err == nil || !strings.Contains(err.Error(), "mkdir -p -m 700 "+dir) {
		t.Errorf("a missing vm_dir: %v", err)
	}
	if exists(dir) {
		t.Error("made the vm_dir the policy names")
	}
}

// Before the first golden the default vm_dir does not exist. The routes then say that they have no golden, emu vm golden
// ls names the command that makes one, and emu ls still reads the free space of the volume it will be on.
func TestDefaultVMDirBeforeTheFirstGolden(t *testing.T) {
	dir, _ := defaultVMDirForTest(t)
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir()}
	for _, d := range []*Driver{New(c), NewLinux(c)} {
		if why := d.notSetUp(dir); !strings.Contains(why, "golden image in "+dir) {
			t.Errorf("%s: notSetUp %q", d.plat.name, why)
		}
	}
	if got := strings.Join(vmDirProblems(dir, onVolume(fsInfo{typ: "apfs"})), "\n"); !strings.Contains(got, "try: emu vm golden linux") {
		t.Errorf("problems %q", got)
	}
	disks, err := New(c).Disks()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range disks {
		if free, err := d.Free(); err != nil || free <= 0 {
			t.Errorf("%s: %s free, %v", d.Where, free, err)
		}
	}
}
