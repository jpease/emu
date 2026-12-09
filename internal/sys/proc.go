// Package sys holds the helpers every emu package shares: child processes, units, disk space, quoting and
// sanitizing, and the error types main understands.
package sys

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
	"unsafe"
)

// ExecScript replaces this process with a privileged installer script so it owns the terminal.
func ExecScript(path string, args []string) error {
	return syscall.Exec(path, append([]string{path}, args...), os.Environ())
}

func IsHelp(a string) bool { return a == "-h" || a == "--help" }

// Info prints one "==> " line on standard error, above the status line when one is showing.
func Info(format string, a ...any) { statusPrint(fmt.Sprintf("==> "+format+"\n", a...)) }

// CmdContext is exec.CommandContext that stops the child with SIGTERM rather than SIGKILL, so `docker run`
// forwards the stop to its container instead of orphaning it.
func CmdContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

// StatusOf converts a finished command's error into a shell-style exit status (128+signal when killed).
func StatusOf(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	return 127
}

// Passthrough runs cmd attached to our terminal and returns its exit status; a Stdout or Stderr the caller set (a
// writer that watches the output) is kept. onStart (if set) runs once cmd has started. SIGTERM/SIGHUP sent to us
// alone are forwarded, then onStop (if set) runs, for a child that survives them by design; SIGINT is not forwarded,
// because a terminal Ctrl-C already reaches the whole foreground group and forwarding it would deliver it twice.
func Passthrough(cmd *exec.Cmd, onStart, onStop func()) int {
	cmd.Stdin = os.Stdin
	if cmd.Stdout == nil {
		cmd.Stdout = os.Stdout
	}
	if cmd.Stderr == nil {
		cmd.Stderr = os.Stderr
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 127
	}
	if onStart != nil {
		onStart()
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				if s != syscall.SIGINT {
					_ = cmd.Process.Signal(s)
					if onStop != nil {
						onStop()
					}
				}
			case <-done:
				return
			}
		}
	}()
	err := cmd.Wait()
	close(done)
	return StatusOf(err)
}

// IsTTY reports whether f is a terminal. A character-device check is not enough: /dev/null is one too, and treating
// it as a terminal makes `docker run -t` refuse to start.
func IsTTY(f *os.File) bool {
	rc, err := f.SyscallConn()
	if err != nil {
		return false
	}
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		var t syscall.Termios
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlReadTermios, uintptr(unsafe.Pointer(&t)))
	}); err != nil {
		return false
	}
	return errno == 0
}

// TermRows is the height of f's terminal in rows, or 0 when f is not a terminal or does not say.
func TermRows(f *os.File) int { r, _ := termSize(f); return r }

// TermCols is the width of f's terminal in columns, or 0 when f is not a terminal or does not say.
func TermCols(f *os.File) int { _, c := termSize(f); return c }

func termSize(f *os.File) (rows, cols int) {
	rc, err := f.SyscallConn()
	if err != nil {
		return 0, 0
	}
	var ws struct{ Row, Col, X, Y uint16 }
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&ws)))
	}); err != nil || errno != 0 {
		return 0, 0
	}
	return int(ws.Row), int(ws.Col)
}

// InterruptOr turns any failure after ctx was cancelled into the conventional SIGINT exit status.
func InterruptOr(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		Info("interrupted")
		return ExitError{Code: 130}
	}
	return err
}
