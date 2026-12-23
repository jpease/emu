package proxy

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// DockerCompose runs `docker compose ARGS` on emu's proxy project (emu down), holding the proxy lock (LockUp) so it
// never runs beside another emu's start or recreate of the project.
func DockerCompose(c *config.Config, args ...string) error {
	lock, err := LockUp(c)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := setInstanceEnv(); err != nil {
		return err
	}
	cmd := composeCmd(lock, append([]string{"compose", "-f", ComposeFile(c)}, args...)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// LogEntry is one line of the proxy's access log. Time is RFC 3339 in the local zone.
type LogEntry struct {
	Time   time.Time `json:"time"`
	Client string    `json:"client"`
	Result string    `json:"result"` // squid's result code: TCP_DENIED or TCP_TUNNEL
	Status string    `json:"status"` // the HTTP status squid logged
	Bytes  int64     `json:"bytes"`
	Method string    `json:"method"`
	URL    string    `json:"url"`
	// Untrusted is always true: URL (the host and path) is what a session asked for, so it is the session's text.
	Untrusted bool `json:"untrusted"`
	// Session is the session that had Client's address at Time, from the session record; "" when none did (a macOS
	// VM's traffic comes through its tunnel, and the record may lack the session).
	Session string `json:"session"`
	// Port is the proxy's listener port, in its container, that the request came in on; 0 when the line does not
	// say (logged before D-188). It tells the macOS VM slots' requests apart.
	Port int `json:"-"`
	// VMBackground marks traffic of the macOS VM route that no macOS session's record covers: the guest's own
	// background requests (Apple services), which reach the proxy through the tunnel from the egress network's
	// gateway address. emu denied hides it unless --all.
	VMBackground bool `json:"vm_background"`
}

// VMBackground is the name SessionOf gives traffic of the macOS VM route that no macOS session covers.
const VMBackground = "vm-background"

// EgressGateway is the address the proxy sees the macOS VM route's connections from: they arrive on the host-published
// listener ports, so their source is the gateway of the egress network. "" when it cannot be read.
func EgressGateway() string {
	out, err := docker.Docker("network", "inspect", "--format", `{{range .IPAM.Config}}{{.Gateway}} {{end}}`, EgressNetwork()).Output()
	if err != nil {
		return ""
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// Text is e as `emu denied` and `emu allowed` print it; "-" stands for an unknown session. The time carries its date
// unless e happened on the same day as now, so that an older entry never reads as today's.
func (e LogEntry) Text(now time.Time) string {
	session := cmp.Or(sys.SanitizeLine(e.Session), "-")
	if e.VMBackground {
		session = VMBackground
	}
	layout := "2006-01-02 15:04:05"
	at := e.Time.In(now.Location())
	if y, m, d := at.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		layout = "15:04:05"
	}
	return fmt.Sprintf("%s %s %s %s %s", at.Format(layout), sys.SanitizeLine(e.Client), session, sys.SanitizeLine(e.Result), sys.SanitizeLine(e.URL))
}

// ParseLog parses squid's access.log lines (time elapsed client result/status bytes method url user hierarchy type
// port: squid's native format with the listener's port added, squid.conf.in's logformat emu) and returns the last
// count entries; a line that does not parse is skipped, and a line in the native format has no port. Never nil.
func ParseLog(out string, count int) []LogEntry {
	count = max(count, 0)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	entries := []LogEntry{}
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) < 7 {
			continue
		}
		ts, _ := strconv.ParseFloat(f[0], 64)
		result, status, _ := strings.Cut(f[3], "/")
		n, _ := strconv.ParseInt(f[4], 10, 64)
		e := LogEntry{Time: time.Unix(int64(ts), 0), Client: f[2], Result: result, Status: status, Bytes: n, Method: f[5], URL: f[6], Untrusted: true}
		if len(f) > 10 {
			e.Port, _ = strconv.Atoi(f[10])
		}
		entries = append(entries, e)
	}
	return entries
}

// SessionOf names the session that had a client address at a time, its request having come in on the listener at
// container port port (0: unknown); "" for none, VMBackground for the macOS VM route's traffic that no macOS session
// covers.
type SessionOf func(client string, port int, at time.Time) string

// LogQuery is what ProxyLog shows: the last Count entries of Kind that pass the filters.
type LogQuery struct {
	Kind  string
	Count int
	JSON  bool
	// Sessions, when non-nil, keeps only the entries of these sessions (emu denied --session, --repo).
	Sessions map[string]bool
	// HideBackground drops the VM background entries (emu denied without --all).
	HideBackground bool
}

// LogSource is the host's Squid access log: on macOS the proxy VM's, which both VM routes use (D-511), on Linux the
// Docker stack's (D-512).
type LogSource struct {
	Read   func() ([]byte, error) // the lines of the query's kind, as readLogArgs's grep prints them
	Who    SessionOf              // names each entry's session; nil names none
	Rotate func()                 // bounds the log once it has been read (RotateAccessLog); nil for nothing
	Fix    string                 // the command that brings the log back when Read fails
}

// DockerLogFix is the fix for an unreadable Docker stack log: `emu up` starts the proxy container again.
const DockerLogFix = "emu up"

// VMLogFix is the fix for an unreadable proxy VM log: the VM is up and ready, so a stop and a start remake it. `emu up`
// alone would find it running and change nothing.
const VMLogFix = "emu vm proxy stop; emu up"

// DockerLog is the Docker stack's proxy log of kind, its sessions named by who.
func DockerLog(kind string, who SessionOf) LogSource {
	return LogSource{Who: who,
		Read:   func() ([]byte, error) { return docker.Docker(readLogArgs(AccessLogDir, kind)...).Output() },
		Rotate: func() { RotateAccessLog(context.Background()) },
		Fix:    DockerLogFix}
}

// ProxyLog prints the log entries q selects from src, one per line or, with q.JSON, as one JSON array. A log that
// cannot be read fails, printing nothing. A count of the entries the background filter dropped goes to stderr. The
// log is rotated after the read: the entries shown came from the files as they were.
func ProxyLog(q LogQuery, src LogSource) error {
	hidden, err := printProxyLog(os.Stdout, src, q, time.Now())
	if src.Rotate != nil {
		src.Rotate()
	}
	if err == nil && hidden > 0 {
		fmt.Fprintf(os.Stderr, "%d macOS VM background request(s) hidden; --all shows them\n", hidden)
	}
	return err
}

// AccessLogDir is where the proxy container keeps squid's access.log, and access.log.0, the log it was rotated to
// (logfile_rotate 1 in squid.conf.in).
const AccessLogDir = "/var/log/squid"

// AccessLogCapKiB is the size of access.log above which RotateAccessLog rotates it.
const AccessLogCapKiB = 8 << 10

// readLogArgs is the docker command that prints the lines of the access log in dir that match kind: the rotated log
// first, when there is one, then the current one, so the entries stay in time order and the recent ones survive a
// rotation. -a: squid leaves NUL bytes in the log (a restart or crash mid-write); without it grep stops printing lines
// at the first one and reports "binary file matches" instead, hiding everything newer. -h: one file or two,
// the lines are the same. kind is the script's $0, not part of its text.
func readLogArgs(dir, kind string) []string { return ReadLogArgs(ProxyContainer(), dir, kind) }

// ReadLogArgs is readLogArgs for the proxy container named container: the proxy VM's is emu-proxy whatever the
// instance (D-462).
func ReadLogArgs(container, dir, kind string) []string {
	script := `a=` + dir + `/access.log; if [ -e "$a.0" ]; then set -- "$a.0" "$a"; else set -- "$a"; fi; exec grep -haE "$0" "$@"`
	return []string{"exec", container, "sh", "-c", script, kind}
}

// rotateLogArgs is the docker command that runs `squid -k rotate` when the access log in dir is above capKiB.
func rotateLogArgs(dir string, capKiB int) []string {
	return RotateLogArgs(ProxyContainer(), dir, capKiB)
}

// RotateLogArgs is rotateLogArgs for the proxy container named container.
func RotateLogArgs(container, dir string, capKiB int) []string {
	script := fmt.Sprintf(`if [ -n "$(find %s/access.log -size +%dk 2>/dev/null)" ]; then squid -k rotate; fi`, dir, capKiB)
	return []string{"exec", container, "sh", "-c", script}
}

// RotateAccessLog bounds squid's access.log: when it is above AccessLogCapKiB the running proxy rotates it to
// access.log.0, which replaces the one before. It is called where a docker call is already paid and no session start
// waits for it: Up when it started or replaced the proxy (never on its fast path), emu reload, and emu denied / emu
// allowed after they read the log. The log so holds at most about twice the cap, plus what a long-lived proxy writes
// between those. A proxy that cannot be asked is not an error: the next call tries again.
func RotateAccessLog(ctx context.Context) {
	_ = docker.DockerQuiet(ctx, rotateLogArgs(AccessLogDir, AccessLogCapKiB)...)
}

// printProxyLog prints what src returns, the grep of its log, as q selects it, and reports how many entries it
// dropped as VM background traffic. now decides which entries print their date.
func printProxyLog(w io.Writer, src LogSource, q LogQuery, now time.Time) (hidden int, err error) {
	b, rerr := src.Read()
	out, err := logOutput(b, rerr, src.Fix)
	if err != nil {
		return 0, err
	}
	all := ParseLog(out, math.MaxInt)
	if src.Who != nil {
		for i, e := range all {
			all[i].Session = src.Who(e.Client, e.Port, e.Time)
			if all[i].Session == VMBackground {
				all[i].Session, all[i].VMBackground = "", true
			}
		}
	}
	// The filters run before the last-count cut, so that entries they drop never push the wanted ones out.
	kept := []LogEntry{}
	for _, e := range all {
		switch {
		case q.Sessions != nil && !q.Sessions[e.Session]:
		case q.Sessions == nil && q.HideBackground && e.VMBackground:
			hidden++
		default:
			kept = append(kept, e)
		}
	}
	if len(kept) > q.Count {
		kept = kept[len(kept)-max(q.Count, 0):]
	}
	return hidden, printLog(w, kept, q.JSON, now)
}

// logOutput is the grep's output, or an error when the log could not be read. grep exits 1 with no stderr when
// nothing matches, which is an empty log; any other failure (no proxy container, docker failing) is an error.
func logOutput(out []byte, err error, fix string) (string, error) {
	if err == nil {
		return string(out), nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 && len(bytes.TrimSpace(ee.Stderr)) == 0 {
		return string(out), nil
	}
	why := err.Error()
	if errors.As(err, &ee) && len(bytes.TrimSpace(ee.Stderr)) > 0 {
		why = sys.Sanitize(strings.TrimSpace(string(ee.Stderr)))
	}
	return "", sys.Refuse("cannot read the proxy log: "+why, fix)
}

func printLog(w io.Writer, entries []LogEntry, asJSON bool, now time.Time) error {
	if asJSON {
		return sys.WriteJSON(w, entries)
	}
	for _, e := range entries {
		if _, err := fmt.Fprintln(w, e.Text(now)); err != nil {
			return err
		}
	}
	return nil
}

func ComposeFile(c *config.Config) string { return filepath.Join(c.Root, "compose.yaml") }
