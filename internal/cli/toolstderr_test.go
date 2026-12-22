package cli

import (
	"bytes"
	"os"
	"path/filepath"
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

// Stderr with no newline is not held until exit or grown without bound: at 64 KiB it is written out.
func TestToolStderrFlushesALongLine(t *testing.T) {
	var dst, log bytes.Buffer
	w := &toolStderr{dst: &dst, log: &log}
	chunk := bytes.Repeat([]byte("x"), 16<<10)
	for i := 0; i < 3; i++ {
		_, _ = w.Write(chunk)
	}
	if dst.Len() != 0 {
		t.Fatalf("flushed %d bytes before the cap", dst.Len())
	}
	_, _ = w.Write(chunk)
	if dst.Len() != maxToolStderrLine || len(w.buf) != 0 {
		t.Errorf("at the cap: terminal got %d bytes, %d held", dst.Len(), len(w.buf))
	}
}

// The NSLog file is emptied at a launch when it has reached the cap, and a launch stops writing at the cap.
func TestOpenToolLogIsCapped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tool.log")
	if err := os.WriteFile(path, bytes.Repeat([]byte("o"), maxToolLog), 0o600); err != nil {
		t.Fatal(err)
	}
	w, closeLog := openToolLog(path)
	line := bytes.Repeat([]byte("n"), 1000)
	for i := 0; i < 2*maxToolLog/len(line); i++ {
		if n, err := w.Write(line); err != nil || n != len(line) {
			t.Fatalf("write: %d, %v", n, err)
		}
	}
	closeLog()
	b, _ := os.ReadFile(path)
	if len(b) != maxToolLog || bytes.Contains(b, []byte("o")) {
		t.Errorf("log is %d bytes (old content kept: %v), want %d of this launch's", len(b), bytes.Contains(b, []byte("o")), maxToolLog)
	}
}
