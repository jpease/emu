package vm

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// provisionTailLines is how many of a failed step's last output lines emu prints.
const provisionTailLines = 40

// provisionLog is the file one provisioning run writes its steps' child output to ($EMU_STATE/vm/provision-TIME.log,
// mode 600): resolver logs, npm warnings and simctl lines would otherwise flood the scrollback. Nothing of it shows
// unless a step fails.
type provisionLog struct {
	f    *os.File
	path string
}

// provisionLogsKept is how many provision logs stay under $EMU_STATE/vm: the newest, by the time in their names.
const provisionLogsKept = 5

// provisionLogName matches the name openProvisionLog gives a log: provision-YYYYMMDD-HHMMSS.log.
var provisionLogName = regexp.MustCompile(`^provision-\d{8}-\d{6}\.log$`)

// openProvisionLog creates the log of a run that starts at now, then removes all but the newest provisionLogsKept
// provision logs. Its directory is created mode 700 when missing.
func openProvisionLog(stateDir string, now time.Time) (*provisionLog, error) {
	dir := filepath.Join(stateDir, "vm")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "provision-"+now.UTC().Format("20060102-150405")+".log")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return nil, err
	}
	pruneProvisionLogs(dir, provisionLogsKept, filepath.Base(path))
	return &provisionLog{f: f, path: path}, nil
}

// pruneProvisionLogs removes the oldest provision logs in dir until keep remain, which the zero-padded UTC time in
// their names orders; the log named current, just opened, is never removed. It is best effort: a log that will not
// go stays and never fails the run that wrote the new one.
func pruneProvisionLogs(dir string, keep int, current string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var logs []string
	for _, e := range entries { // ReadDir sorts by name
		if e.Type().IsRegular() && provisionLogName.MatchString(e.Name()) {
			logs = append(logs, e.Name())
		}
	}
	left := len(logs)
	for _, name := range logs {
		if left <= keep {
			return
		}
		if name != current && os.Remove(filepath.Join(dir, name)) == nil {
			left--
		}
	}
}

func (l *provisionLog) Write(p []byte) (int, error) { return l.f.Write(p) }

func (l *provisionLog) Close() error { return l.f.Close() }

// begin starts a step's section of the log and returns where its output starts.
func (l *provisionLog) begin(what string) int64 {
	_, _ = fmt.Fprintf(l.f, "==> %s\n", what)
	st, err := l.f.Stat()
	if err != nil {
		return 0
	}
	return st.Size()
}

// tail is the last n lines written since offset from, each with its control characters made visible.
func (l *provisionLog) tail(from int64, n int) []string {
	st, err := l.f.Stat()
	if err != nil || st.Size() <= from {
		return nil
	}
	b := make([]byte, st.Size()-from)
	if _, err := l.f.ReadAt(b, from); err != nil && err != io.EOF {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i, s := range lines {
		lines[i] = sys.SanitizeLine(s)
	}
	return lines
}

// logRunner runs host programs with a nil stdout or stderr going to w, not to emu's stderr.
type logRunner struct {
	r runner
	w io.Writer
}

func (l logRunner) run(ctx context.Context, name string, args []string, c cmdIO) error {
	if c.stdout == nil {
		c.stdout = l.w
	}
	if c.stderr == nil {
		c.stderr = l.w
	}
	return l.r.run(ctx, name, args, c)
}
