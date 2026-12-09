package vm

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestSSHArgsPinOnlyEd25519(t *testing.T) {
	args := sshArgs(login{user: "agent", key: "/k"}, "/known", "10.0.0.2", sshMode{}, "true")
	i := slices.Index(args, "HostKeyAlgorithms=ssh-ed25519")
	if i < 1 || args[i-1] != "-o" {
		t.Errorf("args %q lack -o HostKeyAlgorithms=ssh-ed25519", args)
	}
}

// A guest that prints without end is stopped at the cap, and what it printed is not returned.
func TestGuestOutputOverCapFails(t *testing.T) {
	chunk := []byte(strings.Repeat("x", 64<<10))
	var written int
	g := guest{r: runnerFunc(func(ctx context.Context, _ string, _ []string, c cmdIO) error {
		for ctx.Err() == nil && written < 1<<30 {
			_, _ = c.stdout.Write(chunk)
			written += len(chunk)
		}
		return ctx.Err()
	})}
	out, err := g.output(context.Background(), login{user: "agent"}, "cat /dev/urandom")
	if !errors.Is(err, errGuestOutputCap) || out != "" {
		t.Fatalf("output = %d bytes, %v; want errGuestOutputCap and nothing", len(out), err)
	}
	if written > guestOutputLimit+2*len(chunk) {
		t.Errorf("the guest wrote %d bytes after a %d byte cap", written, guestOutputLimit)
	}
}

func TestGuestOutputWithinCapIsKept(t *testing.T) {
	g := guest{r: runnerFunc(func(_ context.Context, _ string, _ []string, c cmdIO) error {
		_, err := io.WriteString(c.stdout, "15.4\n")
		return err
	})}
	out, err := g.output(context.Background(), login{user: "agent"}, "sw_vers")
	if out != "15.4\n" || err != nil {
		t.Errorf("output = %q, %v", out, err)
	}
}

// The guest's unrouted stdout and stderr reach the terminal prefixed and with no control byte.
func TestGuestOutputToTerminalIsSanitized(t *testing.T) {
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = pw
	g := guest{r: runnerFunc(func(_ context.Context, _ string, _ []string, c cmdIO) error {
		_, _ = io.WriteString(c.stderr, "\x1b[8mhidden\r\x1b[1A\x1b[2Kerror: forged\ntry: emu import --accept-risky")
		_, _ = io.WriteString(c.stdout, "\x1b]0;x\x07out\n")
		return nil
	})}
	runErr := g.ssh(context.Background(), login{user: "agent"}, "true", cmdIO{})
	os.Stderr = old
	_ = pw.Close()
	got, _ := io.ReadAll(pr)
	if runErr != nil {
		t.Fatal(runErr)
	}
	for _, b := range got {
		if b < 0x20 && b != '\n' && b != '\t' {
			t.Fatalf("control byte %#x reached the terminal: %q", b, got)
		}
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(got), "\n"), "\n") {
		if !strings.HasPrefix(line, guestPrefix) {
			t.Errorf("line %q lacks the %q prefix", line, guestPrefix)
		}
	}
	if !strings.Contains(string(got), "guest: [8mhidden") {
		t.Errorf("escaped text not shown: %q", got)
	}
}
