package vm

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The extracted disk keeps the archive's zero runs as holes, and its bytes as they were.
func TestWriteSparseLeavesZeroRunsAsHoles(t *testing.T) {
	data := make([]byte, 8<<20)
	copy(data, "start")
	copy(data[5<<20:], "middle")
	copy(data[len(data)-3:], "end")
	dst := filepath.Join(t.TempDir(), "disk.raw")
	n, err := writeSparse(bytes.NewReader(data), dst, int64(len(data)))
	if err != nil || n != int64(len(data)) {
		t.Fatalf("writeSparse = %d, %v", n, err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("the disk's bytes changed (%v)", err)
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if used := st.Sys().(*syscall.Stat_t).Blocks * 512; used > 1<<20 {
		t.Errorf("an 8 MiB disk of three short runs takes %d bytes: the zeros were written", used)
	}
	if _, err := writeSparse(bytes.NewReader(data), filepath.Join(t.TempDir(), "big"), int64(len(data))-1); err == nil {
		t.Error("a disk over the limit was written")
	}
}

// Publishing a golden that is there already leaves a usable one, whose disk and host key pin are the second run's.
func TestPublishLinuxGoldenTwice(t *testing.T) {
	m := images{dir: t.TempDir()}
	golden := m.golden("linux-golden-0123456789ab.bundle")
	gi := goldenImages{Base: goldenImage{Ref: "emu:latest", Host: testImageID("1"), Guest: testImageID("2")}}
	for _, run := range []string{"linux-1.bundle", "linux-2.bundle"} {
		partial := m.golden(run)
		writeFile(t, filepath.Join(partial, "Disk.img"), run)
		if err := publishLinuxGolden(partial, golden, "pin of "+run+"\n", "assets", gi); err != nil {
			t.Errorf("%s: %v", run, err)
		}
	}
	if g, err := newestLinuxGolden(m); err != nil || m.golden(g) != golden {
		t.Errorf("the newest Linux golden is %q, %v", g, err)
	}
	disk, _ := os.ReadFile(filepath.Join(golden, "Disk.img"))
	pin, _ := os.ReadFile(goldenKnownHosts(golden))
	if string(disk) != "linux-2.bundle" || string(pin) != "pin of linux-2.bundle\n" {
		t.Errorf("the golden holds disk %q with pin %q", disk, pin)
	}
}

// A golden or build bundle counts as made only with both its directory and its host key pin.
func TestLinuxGoldenComplete(t *testing.T) {
	m := images{dir: t.TempDir()}
	dirOnly, pinOnly, both := m.golden("dir.bundle"), m.golden("pin.bundle"), m.golden("both.bundle")
	for _, b := range []string{dirOnly, both} {
		sparseDisk(t, b, 32)
	}
	for _, b := range []string{pinOnly, both} {
		writeFile(t, goldenKnownHosts(b), "pin")
	}
	g := linuxGolden{img: m, diskGB: 32}
	for b, want := range map[string]bool{dirOnly: false, pinOnly: false, both: true} {
		if got := g.complete(b); got != want {
			t.Errorf("%s: complete %v, want %v", filepath.Base(b), got, want)
		}
	}
}

// With the golden and the build bundle there already, create makes nothing and makes that golden the newest again.
func TestCreateKeepsACompleteGolden(t *testing.T) {
	m := images{dir: t.TempDir()}
	digest := "sha256:" + strings.Repeat("a", 64)
	golden, build := m.golden(linuxGoldenName(digest, goldenImages{}, 32)), m.golden(linuxBuildName(digest, 32))
	other := m.golden("linux-golden-0123456789ab.bundle")
	for i, b := range []string{golden, other, build} {
		sparseDisk(t, b, 32)
		writeFile(t, goldenKnownHosts(b), "pin")
		at := time.Now().Add(time.Duration(i-10) * time.Minute)
		if err := os.Chtimes(goldenKnownHosts(b), at, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := (linuxGolden{img: m, diskGB: 32}).create(context.Background(), t.TempDir(), "", digest, ""); err != nil {
		t.Fatal(err)
	}
	if g, err := newestLinuxGolden(m); err != nil || m.golden(g) != golden {
		t.Errorf("the newest Linux golden is %q, %v; want the one for these inputs", g, err)
	}
}

// sparseDisk makes bundle's Disk.img, sparse, gb GB long.
func sparseDisk(t *testing.T, bundle string, gb int64) {
	t.Helper()
	disk := filepath.Join(bundle, "Disk.img")
	writeFile(t, disk, "")
	if err := os.Truncate(disk, gb<<30); err != nil {
		t.Fatal(err)
	}
}

// A golden whose disk has another size than the one asked for is not the one asked for.
func TestCompleteNeedsTheDiskSize(t *testing.T) {
	golden := filepath.Join(t.TempDir(), "linux-golden-0123456789ab.bundle")
	writeFile(t, goldenKnownHosts(golden), "pin")
	sparseDisk(t, golden, 32)
	if !(linuxGolden{diskGB: 32}).complete(golden) {
		t.Error("a golden with a 32 GB disk is not complete for --disk-gb 32")
	}
	if (linuxGolden{diskGB: 64}).complete(golden) {
		t.Error("a golden with a 32 GB disk counts as made for --disk-gb 64")
	}
}

// Without --disk-gb the size is the newest golden's, else the newest build bundle's, else the default.
func TestCurrentLinuxDisk(t *testing.T) {
	m := images{dir: t.TempDir()}
	want := func(what string, gb int) {
		t.Helper()
		if got, err := currentLinuxDisk(m); err != nil || got != gb {
			t.Errorf("%s: %d, %v; want %d", what, got, err, gb)
		}
	}
	want("an empty vm_dir", 32)
	build, golden := m.golden("linux-build-0123456789ab.bundle"), m.golden("linux-golden-0123456789ab.bundle")
	writeFile(t, goldenKnownHosts(build), "pin")
	sparseDisk(t, build, 64)
	want("a build bundle alone", 64)
	writeFile(t, goldenKnownHosts(golden), "pin")
	sparseDisk(t, golden, 32)
	want("a golden beside it", 32)
	if err := os.Remove(filepath.Join(golden, "Disk.img")); err != nil {
		t.Fatal(err)
	}
	want("a golden without a disk", 64)
}
