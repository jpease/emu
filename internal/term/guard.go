package term

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
)

// guardScript saves the modes of the terminal on its stdin, says so, and puts them back unless emu writes a line on
// descriptor 3 before that descriptor closes. It leads a process group of its own and ignores the signals a terminal
// sends, SIGTTOU among them, which would stop a background process that sets a terminal's modes.
const guardScript = `trap '' HUP INT QUIT TERM TSTP TTIN TTOU
saved=$(stty -g) || exit 1
echo ready
exec >/dev/null
IFS= read -r _ <&3 || stty "$saved"`

// guardModes starts a process that restores tty's present modes if emu ends without calling release: a panic in any
// goroutine and a SIGKILL both leave emu no chance to do it. Call release once emu has restored them itself.
func guardModes(tty *os.File) (release func(), err error) {
	alive, line, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = alive.Close() }()
	cmd := exec.Command("/bin/sh", "-c", guardScript)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stdin = tty
	cmd.ExtraFiles = []*os.File{alive}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		_ = line.Close()
		return nil, err
	}
	release = func() {
		_, _ = io.WriteString(line, "\n")
		_ = line.Close()
		_ = cmd.Wait()
	}
	if _, err := io.ReadFull(out, make([]byte, len("ready\n"))); err != nil {
		release()
		return nil, errors.New("cannot save the terminal's modes with stty")
	}
	return release, nil
}
