package mcpstate

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// Retention is how long a month file of the audit log stays after its month ended (design section 9).
const Retention = 90 * 24 * time.Hour

// AuditDir is the audit log of slug's sessions: one YYYY-MM.jsonl file per month.
func AuditDir(stateDir string, slug repo.Slug) string {
	return filepath.Join(Dir(stateDir), "audit", slug.String())
}

// AuthAuditDir is the audit log of logins and refreshes, which belong to no repo.
func AuthAuditDir(stateDir string) string { return filepath.Join(Dir(stateDir), "audit", "auth") }

var monthFile = regexp.MustCompile(`^(\d{4}-\d{2})\.jsonl$`)

// AuditLog appends audit entries to one directory, at most max bytes for its lifetime: past that it appends one
// capped line and nothing more, so a session cannot fill the host's disk through it.
type AuditLog struct {
	mu      sync.Mutex
	dir     string
	max     int
	written int
	capped  bool
	now     func() time.Time
}

// OpenAudit is an audit log in dir with a cap of max bytes.
func OpenAudit(dir string, max int, now func() time.Time) *AuditLog {
	return &AuditLog{dir: dir, max: max, now: now}
}

// Capped reports whether the log reached its cap.
func (a *AuditLog) Capped() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.capped
}

// Append writes ev as one line of the current month's file. The line never holds a queued call's arguments. It
// reports whether the line was written: false once the cap is reached.
func (a *AuditLog) Append(ev mcpgw.Event) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.capped {
		return false, nil
	}
	ev.Queued = nil
	t := a.now().UTC()
	if ev.Time == "" {
		ev.Time = t.Format(time.RFC3339)
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return false, err
	}
	b = append(b, '\n')
	if ok, err := a.takeLocked(t, len(b), ev.Session, ev.Route); !ok {
		return false, err
	}
	return true, a.write(t, b)
}

// Reserve counts n bytes written elsewhere for the same session (a queued call's file) against the cap, and reports
// whether they fit; when they do not, it writes the capped line.
func (a *AuditLog) Reserve(n int, session, route string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.capped {
		return false, nil
	}
	return a.takeLocked(a.now().UTC(), n, session, route)
}

// takeLocked takes n bytes of the cap, or caps the log: one capped line, then nothing.
func (a *AuditLog) takeLocked(t time.Time, n int, session, route string) (bool, error) {
	if a.written+n > a.max-1024 {
		a.capped = true
		c, _ := json.Marshal(mcpgw.Event{Time: t.Format(time.RFC3339), Event: "capped", Session: session, Route: route, Outcome: "capped"})
		return false, a.write(t, append(c, '\n'))
	}
	a.written += n
	return true, nil
}

func (a *AuditLog) write(t time.Time, b []byte) error {
	if err := mcpauth.PrivateDir(a.dir); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(a.dir, t.Format("2006-01")+".jsonl"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// AuthEvent appends one login or refresh entry to the auth log; a failure to write it is reported on stderr and does
// not stop the login.
func AuthEvent(stateDir, server, outcome string, now time.Time) {
	a := OpenAudit(AuthAuditDir(stateDir), mcpgw.MaxEventBytes, func() time.Time { return now })
	if _, err := a.Append(mcpgw.Event{Event: "audit", Server: server, Outcome: outcome}); err != nil {
		sys.Interject(sys.WarnLine, "could not write the MCP audit log: %v", err)
	}
}

// PruneAudit deletes the month files of dir whose month ended more than Retention before now.
func PruneAudit(dir string, now time.Time) error {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range ents {
		m := monthFile.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		start, err := time.Parse("2006-01", m[1])
		if err != nil {
			continue
		}
		if now.Sub(start.AddDate(0, 1, 0)) > Retention {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// PruneLogs deletes the expired month files of slug's audit log and of the login and refresh log (PruneAudit).
func PruneLogs(stateDir string, slug repo.Slug, now time.Time) error {
	return errors.Join(PruneAudit(AuditDir(stateDir, slug), now), PruneAudit(AuthAuditDir(stateDir), now))
}

// ReadAudit returns the entries of dir's month files, oldest month first and in file order within a month. A line
// that does not parse is skipped.
func ReadAudit(dir string) ([]mcpgw.Event, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range ents {
		if monthFile.MatchString(e.Name()) && e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	var out []mcpgw.Event
	for _, n := range names {
		f, err := os.Open(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			var ev mcpgw.Event
			if json.Unmarshal(sc.Bytes(), &ev) == nil && strings.TrimSpace(ev.Event) != "" {
				out = append(out, ev)
			}
		}
		err = sc.Err()
		_ = f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(dir, n), err)
		}
	}
	return out, nil
}
