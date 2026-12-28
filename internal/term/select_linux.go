package term

import "syscall"

// waitReadable blocks until a descriptor of set, each below n, is readable, and leaves only those in set.
func waitReadable(n int, set *syscall.FdSet) error {
	_, err := syscall.Select(n, set, nil, nil, nil)
	return err
}
