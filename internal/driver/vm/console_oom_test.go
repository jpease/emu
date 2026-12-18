package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const killLine = "[  12.3] Out of memory: Killed process 4242 (oxlint) total-vm:1kB, anon-rss:1kB\n"

func TestOOMFact(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"none", "boot ok\noom-kill:constraint=CONSTRAINT_NONE\n", ""},
		{"one", killLine, "the guest kernel killed 1 process for memory (oxlint)"},
		{"same pid twice", killLine + killLine, "the guest kernel killed 1 process for memory (oxlint)"},
		{"cgroup and repeats", killLine + "Memory cgroup out of memory: Killed process 7 (node) x\nOut of memory: Killed process 8 (node) x\n",
			"the guest kernel killed 3 processes for memory (node x2, oxlint)"},
		{"odd name ignored", "Out of memory: Killed process 9 (a b;rm)\n", ""},
	}
	for _, c := range cases {
		if got := oomFact(c.text); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestConsoleOOMReadsRotatedAndOnlyTheTail(t *testing.T) {
	dir := t.TempDir()
	c := filepath.Join(dir, linuxConsole)
	if err := os.WriteFile(c+".1", []byte(killLine), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := consoleOOM(dir); !strings.Contains(got, "1 process") {
		t.Errorf("rotated file: %q", got)
	}
	// A kill older than the tail is not read; one inside it is.
	old := killLine + strings.Repeat("x", consoleOOMTail+10)
	if err := os.WriteFile(c, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(c + ".1")
	if got := consoleOOM(dir); got != "" {
		t.Errorf("kill before the tail: %q", got)
	}
	if err := os.WriteFile(c, []byte(old+"\n"+strings.Replace(killLine, "4242", "4243", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := consoleOOM(dir); !strings.Contains(got, "1 process") {
		t.Errorf("kill in the tail: %q", got)
	}
}
