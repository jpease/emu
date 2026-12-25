package vm

import (
	"bytes"
	"strings"
	"testing"
)

// While emu stops the VM, the two lines emu-vm logs about emu's signals are dropped. Every other line passes whole,
// however the writes split it, and the failure reason keeps all of them.
func TestStoppingTheVMHidesOnlyItsOwnSignalLines(t *testing.T) {
	const asked = "emu-vm: SIGTERM: asking the guest to shut down (forced after 30s)\n"
	var shown bytes.Buffer
	w := &tailWriter{w: &shown}
	write := func(s string) {
		if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("write %q: %d, %v", s, n, err)
		}
	}
	write(asked) // before emu stops the VM it is someone else's signal, and news
	w.stopping()
	write("emu-vm: SIGTERM: asking the guest to shut")
	write(" down (forced after 30s)\nemu-vm: SIG")
	write("TERM again: stopping the VM\nemu-vm: error: stop: boom\nemu-vm: last")
	w.flush()
	if want := asked + "emu-vm: error: stop: boom\nemu-vm: last"; shown.String() != want {
		t.Errorf("shown %q, want %q", shown.String(), want)
	}
	if !strings.Contains(w.String(), "SIGTERM again") {
		t.Errorf("the kept tail lacks a hidden line: %q", w.String())
	}
}
