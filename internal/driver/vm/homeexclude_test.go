package vm

import (
	"archive/tar"
	"bytes"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// runHomeTar runs the remote command line cmd on the host with HOME at home, as the guest's login shell would run it,
// and returns the entry names of the tar it writes. It needs the system's bsdtar, which the guest has.
func runHomeTar(t *testing.T, home, cmd string) []string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the guest's tar is macOS's bsdtar")
	}
	c := exec.Command("/bin/sh", "-c", cmd)
	c.Env = append(os.Environ(), "HOME="+home)
	var out bytes.Buffer
	c.Stdout = &out
	var errb bytes.Buffer
	c.Stderr = &errb
	if err := c.Run(); err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, errb.String())
	}
	if errb.Len() > 0 {
		t.Errorf("the export wrote to stderr: %q", errb.String())
	}
	var names []string
	r := tar.NewReader(&out)
	for {
		h, err := r.Next()
		if err == io.EOF {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/"))
	}
}

func writeTree(t *testing.T, home string, files ...string) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(home, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The built-in entry has a space in its name: it reaches the guest's tar as one argument and leaves that directory,
// at HOME's top and nowhere else, out of the tar; the siblings of it stay.
func TestHomeTarLeavesOutTheBuiltInDirectory(t *testing.T) {
	home := t.TempDir()
	const photos = "Pictures/Photos Library.photoslibrary"
	writeTree(t, home, photos+"/database/search/index", "Pictures/keep.png", "a/"+photos+"/deeper", ".npm/_cacache/x", "src/main.go")
	got := runHomeTar(t, home, builtinHomeTar)
	for _, n := range got {
		if n == photos || strings.HasPrefix(n, photos+"/") {
			t.Errorf("home.tar holds %q", n)
		}
	}
	for _, want := range []string{"Pictures/keep.png", "a/" + photos + "/deeper", ".npm/_cacache/x", "src/main.go"} {
		if !slices.Contains(got, want) {
			t.Errorf("home.tar lacks %q: %q", want, got)
		}
	}
}

// A socket cannot be archived and tar warns about each, so the export removes them first and stores the rest.
func TestHomeTarLeavesSocketsOutSilently(t *testing.T) {
	// A socket's path has to fit in 104 bytes, which t.TempDir's does not leave room for.
	home, err := os.MkdirTemp("/tmp", "emu-sock-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	writeTree(t, home, ".omp/run/daemon/log")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(home, ".omp/run/daemon/d.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false) // a killed daemon leaves its socket behind
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	got := runHomeTar(t, home, builtinHomeTar)
	if !slices.Contains(got, ".omp/run/daemon/log") || slices.Contains(got, ".omp/run/daemon/d.sock") {
		t.Errorf("home.tar holds %q", got)
	}
}

// A directory an earlier home.tar held leaves the store at the next export once it is listed: the guest got it back
// from that tar, the export no longer writes it, and the new home.tar replaces the old one whole. Without the entry
// the directory is written again.
func TestHomeTarDropsAListedDirectoryAnEarlierTarHeld(t *testing.T) {
	home := t.TempDir()
	writeTree(t, home, ".npm/_cacache/content-v2/a", ".cargo/registry/cache/b", "keep/k")
	if got := runHomeTar(t, home, builtinHomeTar); !slices.Contains(got, ".npm/_cacache/content-v2/a") {
		t.Fatalf("without the key the cache is stored: %q", got)
	}
	cmd := macLayout.homeTarCommand([]string{".npm/_cacache", ".cargo/registry/cache"})
	got := runHomeTar(t, home, cmd)
	for _, n := range got {
		if strings.HasPrefix(n, ".npm/_cacache") || strings.HasPrefix(n, ".cargo/registry/cache") {
			t.Errorf("home.tar holds %q", n)
		}
	}
	for _, want := range []string{"keep/k", ".npm", ".cargo/registry"} {
		if !slices.Contains(got, want) {
			t.Errorf("home.tar lacks %q: %q", want, got)
		}
	}
	// The directory is still in the guest.
	if _, err := os.Stat(filepath.Join(home, ".npm/_cacache/content-v2/a")); err != nil {
		t.Error(err)
	}
}

// The list reaches the export as arguments of the guest script, and the session's export sends exactly that command.
func TestExportSendsTheHomeExcludeList(t *testing.T) {
	r := newRig(t)
	r.seed()
	o := r.opts()
	o.HomeExclude = []string{".npm/_cacache", "My Caches/x y"}
	want := macLayout.homeTarCommand([]string{".npm/_cacache", "My Caches/x y"})
	r.labels[want] = "tar home"
	if rc, err := r.runSession(o); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if !slices.Contains(r.remotes, want) {
		t.Errorf("no remote command is %s", want)
	}
	if !strings.Contains(want, "'My Caches/x y'") {
		t.Errorf("a name with spaces is not one quoted word: %s", want)
	}
}
