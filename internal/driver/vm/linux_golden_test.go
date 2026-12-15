package vm

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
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
