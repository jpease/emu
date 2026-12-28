package term

import "syscall"

// waitReadable blocks until a descriptor of set, each below n, is readable, and leaves only those in set. macOS cannot
// poll /dev/tty, but it can select on it.
func waitReadable(n int, set *syscall.FdSet) error { return syscall.Select(n, set, nil, nil, nil) }
