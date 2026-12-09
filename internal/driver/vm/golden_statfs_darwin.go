package vm

import "syscall"

// mntIgnoreOwnership is MNT_IGNORE_OWNERSHIP from <sys/mount.h>; package syscall does not export it.
const mntIgnoreOwnership = 0x00200000

// statfsInfo reports the file system holding path.
func statfsInfo(path string) (fsInfo, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return fsInfo{}, err
	}
	b := make([]byte, 0, len(st.Fstypename))
	for _, c := range st.Fstypename {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return fsInfo{typ: string(b), ignoresOwnership: st.Flags&mntIgnoreOwnership != 0}, nil
}
