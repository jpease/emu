package sys

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// Detached is a process started to outlive the one that starts it: in a session of its own (so a terminal's hangup
// or the starter's process group never reaches it), stdin on /dev/null, stderr appended to Log, and stdout there too
// when LogStdout is set (else /dev/null). Extra become its file descriptors 3, 4, ... The session watcher (emu watch)
// and a task's runner (emu task start) start this way.
type Detached struct {
	Exe       string
	Args      []string
	Log       string
	LogStdout bool
	Extra     []*os.File
}

// Start starts d without waiting for it and returns its pid. A goroutine reaps the child when it exits, so a starter
// that outlives it (emu host serve) is not left holding a zombie that still looks like a running process.
func (d Detached) Start() (int, error) {
	if err := os.MkdirAll(filepath.Dir(d.Log), 0o755); err != nil {
		return 0, err
	}
	logf, err := os.OpenFile(d.Log, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer func() { _ = logf.Close() }()
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer func() { _ = null.Close() }()
	cmd := exec.Command(d.Exe, d.Args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = null, null, logf
	if d.LogStdout {
		cmd.Stdout = logf
	}
	cmd.ExtraFiles = d.Extra
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, nil
}
