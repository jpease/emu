package emu

import (
	"os"
	"testing"
)

// withPseudoTerminal makes a new pseudo-terminal the process's stdin and stdout until the test ends, as an agent that
// runs emu inside one it opened does.
func withPseudoTerminal(t *testing.T) {
	t.Helper()
	master, slave := openPseudoTerminal(t)
	// What emu prints to the terminal is read off the master, so a full buffer never blocks it.
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := master.Read(buf); err != nil {
				return
			}
		}
	}()
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = slave, slave
	t.Cleanup(func() {
		os.Stdin, os.Stdout = stdin, stdout
		_ = slave.Close()
	})
}
