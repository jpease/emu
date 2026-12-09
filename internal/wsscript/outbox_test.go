package wsscript

import (
	"testing"
)

func TestOutboxSkipped(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		read bool
	}{{"emu-outbox-skipped 0\n", 0, true}, {"tar: x\nemu-outbox-skipped 3\n", 3, true}, {"boom\n", 0, false}, {"emu-outbox-skipped -1", -1, false}} {
		if n, ok := OutboxSkipped(tc.in); n != tc.n || ok != tc.read {
			t.Errorf("%q: %d %v", tc.in, n, ok)
		}
	}
}
