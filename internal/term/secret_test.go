package term

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestReadSecretLine(t *testing.T) {
	for in, want := range map[string]string{
		"token\r":            "token",
		"token\nrest\n":      "token",
		"token":              "token",
		"tokem\x7fn\r":       "token",
		"\x7fa\x08\x08b\r":   "b",
		"wrong\x15token\r":   "token",
		"token\x04":          "token",
		"\r":                 "",
		"kéy\x7f\x7f\x7fx\r": "x",
	} {
		if got, err := readSecret(strings.NewReader(in)); got != want || err != nil {
			t.Errorf("readSecret(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if got, err := readSecret(strings.NewReader("tok\x03en\r")); got != "" || !errors.Is(err, ErrInterrupted) {
		t.Errorf("Ctrl-C: %q, %v; want ErrInterrupted", got, err)
	}
}

// The terminal shows nothing of the secret, and echoes again afterwards.
func TestReadSecretDoesNotEcho(t *testing.T) {
	master, slave, err := Open()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = slave.Close() }()
	shown := make(chan string, 64)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := master.Read(buf)
			if err != nil {
				return
			}
			shown <- string(buf[:n])
		}
	}()
	type answer struct {
		secret string
		err    error
	}
	got := make(chan answer, 1)
	go func() {
		s, err := ReadSecret(slave)
		got <- answer{s, err}
	}()
	// Typed once the terminal is in raw mode; a byte typed before that would be echoed by the terminal, not by emu.
	for deadline := time.Now().Add(5 * time.Second); echoes(t, slave); {
		if time.Now().After(deadline) {
			t.Fatal("the terminal still echoes after 5 s")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := master.WriteString("sk-secret\r"); err != nil {
		t.Fatal(err)
	}
	select {
	case a := <-got:
		if a.err != nil || a.secret != "sk-secret" {
			t.Fatalf("ReadSecret = %q, %v", a.secret, a.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadSecret did not return")
	}
	if !echoes(t, slave) {
		t.Error("the terminal does not echo after ReadSecret")
	}
	if _, err := slave.WriteString("end"); err != nil {
		t.Fatal(err)
	}
	var out string
	for !strings.Contains(out, "end") {
		select {
		case s := <-shown:
			out += s
		case <-time.After(5 * time.Second):
			t.Fatalf("the terminal showed only %q", out)
		}
	}
	if strings.Contains(out, "secret") {
		t.Errorf("the terminal showed %q", out)
	}
}

// echoes reports whether the terminal f shows what is typed.
func echoes(t *testing.T, f *os.File) bool {
	t.Helper()
	req := uintptr(0x5401) // TCGETS
	if runtime.GOOS == "darwin" {
		req = 0x40487413 // TIOCGETA
	}
	var modes syscall.Termios
	if err := ioctl(f, req, unsafe.Pointer(&modes)); err != nil {
		t.Fatal(err)
	}
	return modes.Lflag&syscall.ECHO != 0
}
