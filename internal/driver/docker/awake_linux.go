package docker

import (
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// clockMonotonic is CLOCK_MONOTONIC, which on Linux stands still while the host is suspended.
const clockMonotonic = 1

var bootID = sync.OnceValue(func() string {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
})

// readAwake reads this boot's id and how long the host has been awake in it, the clock emu run's timers count on.
// emu run, emu watch and emu reap all run on the host, so they read the same two.
func readAwake() (boot string, up time.Duration, ok bool) {
	var ts syscall.Timespec
	_, _, e := syscall.Syscall(syscall.SYS_CLOCK_GETTIME, clockMonotonic, uintptr(unsafe.Pointer(&ts)), 0)
	boot = bootID()
	return boot, time.Duration(ts.Nano()), e == 0 && boot != ""
}
