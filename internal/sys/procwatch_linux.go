package sys

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// userHZ is the clock tick /proc reports times in: USER_HZ, 100 on every Linux architecture (part of the ABI, unlike
// the kernel's own HZ).
const userHZ = 100

// StartOf reads pid's start time from /proc/PID/stat (field 22, starttime, in ticks since boot); ok is false when no
// process has that pid or it is a zombie
// (exited, not yet reaped), which runs nothing.
func StartOf(pid int) (start ProcStart, ok bool, err error) {
	if pid <= 0 {
		return 0, false, Errorf("bad pid %d", pid)
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, Errorf("read /proc/%d/stat: %v", pid, err)
	}
	// The command name (field 2) is in parentheses and may hold spaces or parentheses; the fields after its last ')'
	// start at field 3.
	i := strings.LastIndexByte(string(b), ')')
	f := strings.Fields(string(b[i+1:]))
	if i < 0 || len(f) < 20 {
		return 0, false, Errorf("/proc/%d/stat: unexpected format", pid)
	}
	if f[0] == "Z" || f[0] == "X" {
		return 0, false, nil
	}
	ticks, err := strconv.ParseInt(f[19], 10, 64)
	if err != nil {
		return 0, false, Errorf("/proc/%d/stat starttime: %v", pid, err)
	}
	return ProcStart(ticks * (1_000_000 / userHZ)), true, nil
}

// sysPidfdOpen is pidfd_open(2)'s number, the same on every architecture (Linux 5.3 and later).
const sysPidfdOpen = 434

// exitPoll bounds each epoll wait, so NotifyExit's goroutine notices stop.
const exitPoll = time.Second

// NotifyExit waits for pid to exit through a pidfd, which becomes readable when the process exits and works for any
// process, not only the caller's children. The channel yields nil when pid exits (at once if it already has) or the
// error that ended the wait. Closing stop ends the wait without a value.
func NotifyExit(pid int, stop <-chan struct{}) (<-chan error, error) {
	exited := make(chan error, 1)
	fd, _, e := syscall.Syscall(sysPidfdOpen, uintptr(pid), 0, 0)
	if e == syscall.ESRCH {
		exited <- nil
		return exited, nil
	}
	if e != 0 {
		return nil, Errorf("pidfd_open on pid %d: %v", pid, e)
	}
	ep, err := syscall.EpollCreate1(syscall.EPOLL_CLOEXEC)
	if err != nil {
		_ = syscall.Close(int(fd))
		return nil, Errorf("epoll_create1: %v", err)
	}
	if err := syscall.EpollCtl(ep, syscall.EPOLL_CTL_ADD, int(fd), &syscall.EpollEvent{Events: syscall.EPOLLIN, Fd: int32(fd)}); err != nil {
		_ = syscall.Close(ep)
		_ = syscall.Close(int(fd))
		return nil, Errorf("epoll_ctl on pid %d: %v", pid, err)
	}
	go func() {
		defer func() { _ = syscall.Close(ep); _ = syscall.Close(int(fd)) }()
		out := make([]syscall.EpollEvent, 1)
		for {
			n, err := syscall.EpollWait(ep, out, int(exitPoll/time.Millisecond))
			switch {
			case err != nil && !errors.Is(err, syscall.EINTR):
				exited <- Errorf("epoll_wait on pid %d: %v", pid, err)
				return
			case n > 0:
				exited <- nil
				return
			}
			select {
			case <-stop:
				return
			default:
			}
		}
	}()
	return exited, nil
}
