package slotfile

import (
	"os"
	"syscall"
	"testing"

	"github.com/jpease/emu/internal/testinstance"
)

func TestMain(m *testing.M) {
	testinstance.UseDefault()
	m.Run()
}

// dup is f as a child process has it: another descriptor of the same open file.
func dup(t *testing.T, f *os.File) *os.File {
	t.Helper()
	fd, err := syscall.Dup(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	return os.NewFile(uintptr(fd), f.Name())
}
