package vm

import (
	"fmt"
	"syscall"
)

// statfsInfo reports the file system holding path. Linux has no APFS, so vm_dir is refused there as not APFS: emu is
// built and tested on Linux in its own sessions (#244), but the macOS VM route runs on a Mac only.
func statfsInfo(path string) (fsInfo, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return fsInfo{}, err
	}
	return fsInfo{typ: fmt.Sprintf("Linux file system type %#x", st.Type)}, nil
}
