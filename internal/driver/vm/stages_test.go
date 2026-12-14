package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseStartStages(t *testing.T) {
	st, ok := parseStartStages([]byte(`{"bundle":"/v/s.bundle","mac":"02:00:00:00:00:01","pid":42,"platform":"macos","proto":"` + startLineProtocol +
		`","stages":{"call_ns":20,"callback_ns":3000000000,"config_ns":1500}}`))
	if !ok || len(st) != 3 || st[0] != (stage{"vm.config", 1500}) || st[1] != (stage{"vm.start-call", 20}) || st[2] != (stage{"vm.start-callback", 3 * time.Second}) {
		t.Errorf("stages = %v, %v", st, ok)
	}
	for name, line := range map[string]string{
		"an old line without durations": `{"bundle":"/v/s.bundle","mac":"02:00:00:00:00:01","pid":42}`,
		"a missing stage":               `{"stages":{"call_ns":1,"config_ns":1}}`,
		"a negative duration":           `{"stages":{"call_ns":-1,"callback_ns":1,"config_ns":1}}`,
		"text":                          `{`,
	} {
		if st, ok := parseStartStages([]byte(line)); ok || st != nil {
			t.Errorf("%s: parsed as %v", name, st)
		}
	}
}

func TestParseCloneStages(t *testing.T) {
	st, ok := parseCloneStages("emu-vm: cloned /a to /b in 0.1s\nemu-vm: clone stages copy_ns=5 identity_ns=6 restrict_ns=7\n")
	if !ok || len(st) != 3 || st[0] != (stage{"clone.copy", 5}) || st[1] != (stage{"clone.identity", 6}) || st[2] != (stage{"clone.restrict", 7}) {
		t.Errorf("stages = %v, %v", st, ok)
	}
	for name, text := range map[string]string{
		"an old emu-vm":    "emu-vm: cloned /a to /b in 0.1s\n",
		"reordered fields": "emu-vm: clone stages identity_ns=1 copy_ns=2 restrict_ns=3\n",
		"a bad number":     "emu-vm: clone stages copy_ns=x identity_ns=1 restrict_ns=1\n",
		"a negative one":   "emu-vm: clone stages copy_ns=-1 identity_ns=1 restrict_ns=1\n",
		"a missing field":  "emu-vm: clone stages copy_ns=1 identity_ns=1\n",
	} {
		if st, ok := parseCloneStages(text); ok || st != nil {
			t.Errorf("%s: parsed as %v", name, st)
		}
	}
}

func TestEmuVMStaleNamesAnEmuVMWithoutTheStartLineFormat(t *testing.T) {
	dir := t.TempDir()
	cur, old := filepath.Join(dir, "cur"), filepath.Join(dir, "old")
	if err := os.WriteFile(cur, []byte("\x00bin"+startLineProtocol+"\x00"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("\x00bin emu-vm-start-line/2\x00"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := emuVMStale(cur); got != "" {
		t.Errorf("current emu-vm: %q", got)
	}
	if got := emuVMStale(old); !strings.Contains(got, old) || !strings.Contains(got, startLineProtocol) || !strings.Contains(got, "just install") {
		t.Errorf("old emu-vm: %q, want it named with the fix", got)
	}
}
