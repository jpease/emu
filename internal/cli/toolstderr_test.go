package cli

import (
	"bytes"
	"strings"
	"testing"
)

// NSLog lines, in whatever pieces the pipe delivers them, go to the log; every other stderr line reaches the terminal
// unchanged, and an unfinished last line is not lost.
func TestToolStderrMovesNSLogLinesAway(t *testing.T) {
	const ns = `2026-12-18 16:18:18.751 omp[34552:1637324] Spell server connection invalidated`
	var dst, log bytes.Buffer
	w := &toolStderr{dst: &dst, log: &log}
	for _, piece := range []string{"error: no model\n" + ns[:20], ns[20:] + "\n", "2026 not a log line\n", ns + "\nfinal no newline"} {
		if n, err := w.Write([]byte(piece)); err != nil || n != len(piece) {
			t.Fatalf("write %q: %d, %v", piece, n, err)
		}
	}
	if got := dst.String(); got != "error: no model\n2026 not a log line\n" {
		t.Errorf("terminal got %q", got)
	}
	if got := strings.Count(log.String(), "Spell server connection invalidated\n"); got != 2 {
		t.Errorf("log got %d NSLog lines: %q", got, log.String())
	}
	if err := w.Close(); err != nil || !strings.HasSuffix(dst.String(), "final no newline") {
		t.Errorf("close: %v, terminal %q", err, dst.String())
	}
}
