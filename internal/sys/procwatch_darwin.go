package sys

import (
	"encoding/binary"
	"errors"
	"syscall"
	"time"
	"unsafe"
)

// sysctl(3) names: CTL_KERN, KERN_PROC, KERN_PROC_PID.
const (
	ctlKern     = 1
	kernProc    = 14
	kernProcPID = 1
	// kinfoProcSize is sizeof(struct kinfo_proc) on 64-bit macOS. Its first field, kp_proc.p_un.__p_starttime, is a
	// struct timeval: a 64-bit tv_sec then a 32-bit tv_usec.
	kinfoProcSize = 648
	// pStatOffset is the offset of kp_proc.p_stat in that struct, and szomb its value for a zombie.
	pStatOffset = 36
	szomb       = 5
)

// StartOf reads pid's start time from the kernel; ok is false when no process has that pid or it is a zombie (exited,
// not yet reaped), which holds nothing and runs nothing.
func StartOf(pid int) (start ProcStart, ok bool, err error) {
	if pid <= 0 {
		return 0, false, Errorf("bad pid %d", pid)
	}
	mib := [4]int32{ctlKern, kernProc, kernProcPID, int32(pid)}
	buf := make([]byte, kinfoProcSize)
	n := uintptr(len(buf))
	if _, _, e := syscall.Syscall6(syscall.SYS___SYSCTL, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)), 0, 0); e != 0 {
		return 0, false, Errorf("sysctl kern.proc.pid.%d: %v", pid, e)
	}
	if n == 0 { // the kernel returns no record for a pid nothing holds
		return 0, false, nil
	}
	if n != kinfoProcSize {
		return 0, false, Errorf("sysctl kern.proc.pid.%d: %d bytes, want %d", pid, n, kinfoProcSize)
	}
	if buf[pStatOffset] == szomb {
		return 0, false, nil
	}
	sec := int64(binary.LittleEndian.Uint64(buf[0:8]))
	usec := int64(int32(binary.LittleEndian.Uint32(buf[8:12])))
	return ProcStart(sec*1_000_000 + usec), true, nil
}

// exitPoll bounds each kevent wait, so NotifyExit's goroutine notices stop.
const exitPoll = time.Second

// NotifyExit waits for pid to exit, through kqueue's EVFILT_PROC/NOTE_EXIT, which works for any process the caller
// may signal, not only its children. The channel yields nil when pid exits (at once if it already has) or the error
// that ended the wait. Closing stop ends the wait without a value.
func NotifyExit(pid int, stop <-chan struct{}) (<-chan error, error) {
	kq, err := syscall.Kqueue()
	if err != nil {
		return nil, Errorf("kqueue: %v", err)
	}
	ev := []syscall.Kevent_t{{Ident: uint64(pid), Filter: syscall.EVFILT_PROC, Flags: syscall.EV_ADD | syscall.EV_ONESHOT, Fflags: syscall.NOTE_EXIT}}
	exited := make(chan error, 1)
	if _, err := syscall.Kevent(kq, ev, nil, nil); err != nil {
		_ = syscall.Close(kq)
		if errors.Is(err, syscall.ESRCH) {
			exited <- nil
			return exited, nil
		}
		return nil, Errorf("kevent on pid %d: %v", pid, err)
	}
	go func() {
		defer func() { _ = syscall.Close(kq) }()
		timeout := syscall.NsecToTimespec(int64(exitPoll))
		out := make([]syscall.Kevent_t, 1)
		for {
			n, err := syscall.Kevent(kq, nil, out, &timeout)
			switch {
			case err != nil && !errors.Is(err, syscall.EINTR):
				exited <- Errorf("kevent on pid %d: %v", pid, err)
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
