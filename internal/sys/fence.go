package sys

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"sync"
)

// Fence marks text a session wrote (commit subjects, diffs, verify output, outbox drafts) when emu's output goes to
// a program rather than a person: a host agent reading `emu review` must be able to tell emu's words from the
// session's. Nonce is random per run, so session text that writes its own END line cannot close the block early.
// The zero Fence (stdout is a terminal) wraps nothing.
type Fence struct{ Nonce string }

// NewFence is a Fence with a fresh random nonce.
func NewFence() Fence {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return Fence{Nonce: hex.EncodeToString(b)}
}

var outFence struct {
	once sync.Once
	f    Fence
}

// OutputFence is this run's Fence for stdout: active when stdout is not a terminal, the same nonce all run.
func OutputFence() Fence {
	outFence.once.Do(func() {
		if !IsTTY(os.Stdout) {
			outFence.f = NewFence()
		}
	})
	return outFence.f
}

// SetOutputFence replaces this run's Fence; tests use it to see a report as a program reading stdout sees it.
func SetOutputFence(f Fence) {
	outFence.once.Do(func() {})
	outFence.f = f
}

// Wrap is text between BEGIN and END lines naming what it is, or text unchanged when f is inactive.
func (f Fence) Wrap(what, text string) string {
	if f.Nonce == "" {
		return text
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return "-----BEGIN SESSION-AUTHORED " + what + " " + f.Nonce + "-----\n" + text +
		"-----END SESSION-AUTHORED " + what + " " + f.Nonce + "-----\n"
}
