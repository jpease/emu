package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/sys"
)

const accessLog = "1700000000.123    5 172.18.0.3 TCP_DENIED/403 3920 CONNECT evil.example:443 - HIER_NONE/- text/html\n" +
	"garbage\n" +
	"1700000100.000   40 172.18.0.4 TCP_DENIED/403 0 GET http://x.example/a - HIER_NONE/- -\n"

func TestParseLogKeepsTheLastEntries(t *testing.T) {
	es := ParseLog(accessLog, 40)
	if len(es) != 2 {
		t.Fatalf("entries = %+v", es)
	}
	e := es[0]
	if e.Time.Unix() != 1700000000 || e.Client != "172.18.0.3" || e.Result != "TCP_DENIED" || e.Status != "403" ||
		e.Bytes != 3920 || e.Method != "CONNECT" || e.URL != "evil.example:443" {
		t.Errorf("entry = %+v", e)
	}
	if last := ParseLog(accessLog, 1); len(last) != 1 || last[0].URL != "http://x.example/a" {
		t.Errorf("last 1 = %+v", last)
	}
	if es := ParseLog("", 5); es == nil || len(es) != 0 {
		t.Errorf("empty log = %#v, want an empty non-nil slice", es)
	}
}

func TestPrintLogText(t *testing.T) {
	var b bytes.Buffer
	if err := printLog(&b, ParseLog(accessLog, 1), false, logNow); err != nil {
		t.Fatal(err)
	}
	want := time.Unix(1700000100, 0).Format("15:04:05") + " 172.18.0.4 - TCP_DENIED http://x.example/a\n"
	if b.String() != want {
		t.Errorf("text = %q, want %q", b.String(), want)
	}
}

func TestPrintLogJSON(t *testing.T) {
	var b bytes.Buffer
	if err := printLog(&b, ParseLog(accessLog, 40), true, logNow); err != nil {
		t.Fatal(err)
	}
	var got []LogEntry
	if err := json.Unmarshal(b.Bytes(), &got); err != nil || len(got) != 2 || got[1].Method != "GET" || !got[0].Time.Equal(time.Unix(1700000000, 0)) {
		t.Errorf("decoded %+v, %v from %s", got, err, b.String())
	}
	for _, key := range []string{`"time"`, `"client"`, `"result"`, `"status"`, `"bytes"`, `"method"`, `"url"`} {
		if !strings.Contains(b.String(), key) {
			t.Errorf("missing key %s in %s", key, b.String())
		}
	}
	b.Reset()
	if err := printLog(&b, ParseLog("", 5), true, logNow); err != nil || strings.TrimSpace(b.String()) != "[]" {
		t.Errorf("empty = %q, %v; want []", b.String(), err)
	}
}

// sh stands in for the docker exec of grep: a reader that runs script.
func sh(script string) func() ([]byte, error) {
	return func() ([]byte, error) { return exec.Command("/bin/sh", "-c", script).Output() }
}

// printOne is printProxyLog of the log read by read, its sessions named by who.
func printOne(w *bytes.Buffer, read func() ([]byte, error), who SessionOf, q LogQuery, now time.Time) (int, error) {
	hidden, _, err := printProxyLog(w, LogSource{Read: read, Who: who, Fix: DockerLogFix}, q, now)
	return hidden, err
}

// A macOS proxy VM log that cannot be read names the VM's restart, not `emu up` alone, which finds the VM running.
func TestUnreadableVMProxyLogNamesTheVMRestart(t *testing.T) {
	var b bytes.Buffer
	read := func() ([]byte, error) { return nil, errors.New("ssh: connection reset") }
	_, _, err := printProxyLog(&b, LogSource{Read: read, Fix: VMLogFix}, LogQuery{Count: 40}, logNow)
	var r sys.Refusal
	if !errors.As(err, &r) || r.Try != VMLogFix || !strings.Contains(r.What, "connection reset") {
		t.Errorf("err = %v, want a sys.Refusal with the ssh error and try %q", err, VMLogFix)
	}
}

func TestUnreadableProxyLogFailsWithNothingOnStdout(t *testing.T) {
	for _, asJSON := range []bool{true, false} {
		var b bytes.Buffer
		_, err := printOne(&b, sh("echo 'Error: No such container: emu-proxy' >&2; exit 1"), nil, LogQuery{Count: 40, JSON: asJSON}, logNow)
		var r sys.Refusal
		if !errors.As(err, &r) || r.Try != DockerLogFix || !strings.Contains(r.What, "No such container") {
			t.Errorf("json=%v: err = %v, want a sys.Refusal with the docker error and try %q", asJSON, err, DockerLogFix)
		}
		if b.Len() != 0 {
			t.Errorf("json=%v: stdout = %q, want nothing", asJSON, b.String())
		}
		b.Reset()
		if _, err := printOne(&b, sh("exit 125"), nil, LogQuery{Count: 40, JSON: asJSON}, logNow); err == nil || b.Len() != 0 {
			t.Errorf("json=%v: exit 125: err = %v, stdout %q", asJSON, err, b.String())
		}
		if _, err := printOne(&b, func() ([]byte, error) { return nil, errors.New("docker: not found") }, nil, LogQuery{Count: 40, JSON: asJSON}, logNow); err == nil || b.Len() != 0 {
			t.Errorf("json=%v: start failure: err = %v, stdout %q", asJSON, err, b.String())
		}
	}
}

// The caller learns that a listed request names a GitHub host, to say that dev reads GitHub through the proxy.
func TestProxyLogReportsGitHub(t *testing.T) {
	for host, want := range map[string]bool{"github.com": true, "codeload.github.com": true, "gist.github.com": false, "example.com": false} {
		line := "1700000000.000      1 172.18.0.3 TCP_DENIED/403 3900 CONNECT " + host + ":443 - HIER_NONE/- text/html\n"
		var b bytes.Buffer
		read := func() ([]byte, error) { return []byte(line), nil }
		_, got, err := printProxyLog(&b, LogSource{Read: read}, LogQuery{Count: 40}, logNow)
		if err != nil || got != want || !strings.Contains(b.String(), host) {
			t.Errorf("%s: %v, %v, %q", host, got, err, b.String())
		}
	}
}

func TestNoMatchIsAnEmptyLogNotAnError(t *testing.T) {
	var b bytes.Buffer
	if _, err := printOne(&b, sh("exit 1"), nil, LogQuery{Count: 40, JSON: true}, logNow); err != nil || strings.TrimSpace(b.String()) != "[]" {
		t.Errorf("grep no match: %q, %v; want [] and no error", b.String(), err)
	}
}

// Each entry carries the session the resolver names for its client and time, in the text and the JSON.
func TestProxyLogNamesTheSession(t *testing.T) {
	who := func(client string, _ int, at time.Time) string {
		if client == "172.18.0.4" && at.Equal(time.Unix(1700000100, 0)) {
			return "emu-claude-x-1"
		}
		return ""
	}
	var b bytes.Buffer
	if _, err := printOne(&b, sh("printf '%s' '"+accessLog+"'"), who, LogQuery{Count: 40}, logNow); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), " 172.18.0.3 - TCP_DENIED") || !strings.Contains(b.String(), " 172.18.0.4 emu-claude-x-1 TCP_DENIED") {
		t.Errorf("text = %q", b.String())
	}
	b.Reset()
	if _, err := printOne(&b, sh("printf '%s' '"+accessLog+"'"), who, LogQuery{Count: 40, JSON: true}, logNow); err != nil {
		t.Fatal(err)
	}
	var got []LogEntry
	if err := json.Unmarshal(b.Bytes(), &got); err != nil || len(got) != 2 || got[0].Session != "" || got[1].Session != "emu-claude-x-1" {
		t.Errorf("decoded %+v, %v", got, err)
	}
}

func TestParseLogNegativeCountIsEmpty(t *testing.T) {
	if got := ParseLog("1700000000.0 1 c TCP_DENIED/403 0 GET http://a/ - - -\n", -1); got == nil || len(got) != 0 {
		t.Errorf("ParseLog(-1) = %v, want empty non-nil", got)
	}
}

func TestEntryTextSanitizesEveryField(t *testing.T) {
	e := LogEntry{Client: "c\x1b[2J", Result: "R\u202e", URL: "http://a/\n"}
	if got, want := e.Text(logNow), sys.SanitizeLine(e.Text(logNow)); got != want {
		t.Errorf("Text = %q", got)
	}
}

// logNow is the day of accessLog's entries.
var logNow = time.Unix(1700000200, 0)

// An entry of an earlier day prints its date, one of the day of now only the time (#240).
func TestEntryTextCarriesTheDateUnlessToday(t *testing.T) {
	e := LogEntry{Time: time.Date(2026, 11, 29, 23, 44, 5, 0, time.Local), Client: "c", Result: "TCP_DENIED", URL: "u"}
	for _, tc := range []struct {
		now  time.Time
		want string
	}{
		{time.Date(2026, 11, 29, 23, 59, 0, 0, time.Local), "23:44:05 c - TCP_DENIED u"},
		{time.Date(2026, 11, 30, 0, 1, 0, 0, time.Local), "2026-11-29 23:44:05 c - TCP_DENIED u"},
		{time.Date(2027, 11, 29, 8, 0, 0, 0, time.Local), "2026-11-29 23:44:05 c - TCP_DENIED u"},
	} {
		if got := e.Text(tc.now); got != tc.want {
			t.Errorf("now %s: %q, want %q", tc.now.Format(time.DateTime), got, tc.want)
		}
	}
}

// A log that spans two days prints dates on the older entries only.
func TestProxyLogCrossDay(t *testing.T) {
	yesterday := time.Date(2026, 11, 29, 23, 44, 0, 0, time.Local)
	today := time.Date(2026, 11, 30, 9, 30, 0, 0, time.Local)
	log := fmt.Sprintf("%d.0 1 10.0.0.1 TCP_DENIED/403 0 GET http://a/ - - -\n%d.0 1 10.0.0.1 TCP_DENIED/403 0 GET http://b/ - - -\n", yesterday.Unix(), today.Unix())
	var b bytes.Buffer
	if _, err := printOne(&b, sh("printf '%s' '"+log+"'"), nil, LogQuery{Count: 40}, today.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	want := "2026-11-29 23:44:00 10.0.0.1 - TCP_DENIED http://a/\n09:30:00 10.0.0.1 - TCP_DENIED http://b/\n"
	if b.String() != want {
		t.Errorf("text = %q, want %q", b.String(), want)
	}
}

// Two Squids' logs come one after the other: the entries print in time order, and the last ones asked for are the
// latest of both.
func TestProxyLogMergesTwoSquids(t *testing.T) {
	line := func(at int, url string) string {
		return fmt.Sprintf("%d.500 1 172.29.254.1 TCP_DENIED/403 0 GET %s - - -\n", 1700000000+at, url)
	}
	log := line(1, "http://a1/") + line(5, "http://a5/") + line(2, "http://b2/") + line(4, "http://b4/")
	read := func() ([]byte, error) { return []byte(log), nil }
	var b bytes.Buffer
	if _, err := printOne(&b, read, nil, LogQuery{Count: 3, JSON: true}, logNow); err != nil {
		t.Fatal(err)
	}
	var es []LogEntry
	if err := json.Unmarshal(b.Bytes(), &es); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range es {
		got = append(got, e.URL)
	}
	if want := []string{"http://b2/", "http://b4/", "http://a5/"}; !slices.Equal(got, want) {
		t.Errorf("the last 3 entries: %q, want %q", got, want)
	}
}

const filterLog = "1700000000.0 1 172.30.1.5 TCP_DENIED/403 0 GET http://a1/ - - -\n" +
	"1700000001.0 1 172.20.0.1 TCP_DENIED/403 0 CONNECT sylvan.apple.com:443 - - -\n" +
	"1700000002.0 1 172.30.2.5 TCP_DENIED/403 0 GET http://b1/ - - -\n" +
	"1700000003.0 1 172.20.0.1 TCP_DENIED/403 0 CONNECT gateway.icloud.com:443 - - -\n" +
	"1700000004.0 1 172.30.1.5 TCP_DENIED/403 0 GET http://a2/ - - -\n"

func filterWho(client string, _ int, _ time.Time) string {
	switch client {
	case "172.30.1.5":
		return "sess-a"
	case "172.30.2.5":
		return "sess-b"
	case "172.20.0.1":
		return VMBackground
	}
	return ""
}

func urls(t *testing.T, q LogQuery) (urls []string, hidden int) {
	t.Helper()
	q.JSON = true
	var b bytes.Buffer
	hidden, err := printOne(&b, sh("printf '%s' '"+filterLog+"'"), filterWho, q, logNow)
	if err != nil {
		t.Fatal(err)
	}
	var got []LogEntry
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, e := range got {
		urls = append(urls, e.URL)
	}
	return urls, hidden
}

// VM background traffic is labelled, hidden when asked (with a count) and kept otherwise.
func TestProxyLogVMBackground(t *testing.T) {
	got, hidden := urls(t, LogQuery{Count: 40, HideBackground: true})
	if want := "http://a1/ http://b1/ http://a2/"; strings.Join(got, " ") != want || hidden != 2 {
		t.Errorf("hidden: %v, %d hidden; want %s, 2", got, hidden, want)
	}
	got, hidden = urls(t, LogQuery{Count: 40})
	if len(got) != 5 || hidden != 0 {
		t.Errorf("shown: %v, %d hidden", got, hidden)
	}
	var b bytes.Buffer
	if _, err := printOne(&b, sh("printf '%s' '"+filterLog+"'"), filterWho, LogQuery{Count: 40}, logNow); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), " 172.20.0.1 vm-background TCP_DENIED sylvan.apple.com:443\n") {
		t.Errorf("text = %q lacks the vm-background label", b.String())
	}
}

// The count applies after the filters: dropped background entries never push the wanted ones out.
func TestProxyLogCountAfterFilters(t *testing.T) {
	got, _ := urls(t, LogQuery{Count: 2, HideBackground: true})
	if want := "http://b1/ http://a2/"; strings.Join(got, " ") != want {
		t.Errorf("last 2 = %v, want %s", got, want)
	}
}

// A session filter keeps that session's entries (and never the background, whatever HideBackground says).
func TestProxyLogSessionFilter(t *testing.T) {
	got, _ := urls(t, LogQuery{Count: 40, Sessions: map[string]bool{"sess-a": true}})
	if want := "http://a1/ http://a2/"; strings.Join(got, " ") != want {
		t.Errorf("sess-a = %v, want %s", got, want)
	}
	got, _ = urls(t, LogQuery{Count: 40, Sessions: map[string]bool{}})
	if len(got) != 0 {
		t.Errorf("empty set = %v, want none", got)
	}
}

// writeAccessLogs makes dir hold access.log, and access.log.0 when rotated is not "".
func writeAccessLogs(t *testing.T, rotated, current string) string {
	t.Helper()
	dir := t.TempDir()
	if rotated != "" {
		if err := os.WriteFile(filepath.Join(dir, "access.log.0"), []byte(rotated), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "access.log"), []byte(current), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// readLogDir runs readLogArgs's script, without the docker exec in front, over dir.
func readLogDir(dir, kind string) func() ([]byte, error) {
	args := readLogArgs(dir, kind)
	return func() ([]byte, error) { return exec.Command(args[2], args[3:]...).Output() }
}

// emu denied and emu allowed read the rotated log and then the current one: an entry from before the rotation still
// shows, in time order, and the log files' names do not reach the output.
func TestProxyLogReadsAcrossRotation(t *testing.T) {
	old := "1700000000.000    5 172.18.0.3 TCP_DENIED/403 0 CONNECT old.example:443 - HIER_NONE/- -\n" +
		"1700000010.000    5 172.18.0.3 TCP_TUNNEL/200 0 CONNECT ok-old.example:443 - HIER_DIRECT/1.1.1.1 -\n"
	cur := "1700000100.000    5 172.18.0.3 TCP_DENIED/403 0 CONNECT new.example:443 - HIER_NONE/- -\n"
	for _, tc := range []struct {
		name, rotated string
		want          []string
	}{
		{"rotated", old, []string{"old.example:443", "new.example:443"}},
		{"never rotated", "", []string{"new.example:443"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeAccessLogs(t, tc.rotated, cur)
			var b bytes.Buffer
			if _, err := printOne(&b, readLogDir(dir, "TCP_DENIED"), nil, LogQuery{Count: 40, JSON: true}, logNow); err != nil {
				t.Fatal(err)
			}
			var es []LogEntry
			if err := json.Unmarshal(b.Bytes(), &es); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, e := range es {
				got = append(got, e.URL)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("denied = %v, want %v", got, tc.want)
			}
		})
	}
	dir := writeAccessLogs(t, old, cur)
	var b bytes.Buffer
	if _, err := printOne(&b, readLogDir(dir, "TCP_TUNNEL"), nil, LogQuery{Count: 40, JSON: true}, logNow); err != nil || !strings.Contains(b.String(), "ok-old.example:443") {
		t.Errorf("allowed after rotation: %v %s", err, b.String())
	}
	// Nothing matching in either file is an empty log, as before.
	if _, err := printOne(&b, readLogDir(dir, "TCP_NOPE"), nil, LogQuery{Count: 40}, logNow); err != nil {
		t.Errorf("no match: %v", err)
	}
}

// proxyHealthCheck is the command of the proxy's health check in the shipped compose.yaml, as compose runs it.
func proxyHealthCheck(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(b), "\n  proxy:\n")
	_, rest, _ = strings.Cut(rest, "\n      test: ")
	line, _, _ := strings.Cut(rest, "\n")
	var cmd []string
	if err := json.Unmarshal([]byte(line), &cmd); err != nil || len(cmd) != 4 || cmd[0] != "CMD" {
		t.Fatalf("the proxy's health check %q: %v", line, err)
	}
	cmd[3] = strings.ReplaceAll(cmd[3], "$$", "$")
	return cmd[1:]
}

// The proxy's health check rotates a log above 8 MiB, and its status is the probe's whether or not it rotated. It runs
// here over a directory of its own, with a squid that records its call.
func TestHealthCheckRotatesALargeLog(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	marker := filepath.Join(dir, "rotated")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	check := proxyHealthCheck(t)
	script := strings.ReplaceAll(check[2], AccessLogDir, dir)
	if !strings.Contains(script, dir) {
		t.Fatalf("health check %q does not name the log directory", check)
	}
	_, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "squid"), []byte("#!/bin/sh\necho \"$@\" > "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(size int64) (rotated, healthy bool) {
		_ = os.Remove(marker)
		log := filepath.Join(dir, "access.log")
		if err := os.WriteFile(log, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(log, size); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(check[0], check[1], script)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "EMU_PROBE_PORT="+port)
		healthy = cmd.Run() == nil
		_, err := os.Stat(marker)
		return err == nil, healthy
	}
	if rotated, healthy := run(7 << 20); rotated || !healthy {
		t.Errorf("a log under the cap: rotated %v, healthy %v", rotated, healthy)
	}
	if rotated, healthy := run(9 << 20); !rotated || !healthy {
		t.Errorf("a log over the cap: rotated %v, healthy %v", rotated, healthy)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if rotated, healthy := run(9 << 20); !rotated || healthy {
		t.Errorf("a log over the cap with no Squid listening: rotated %v, healthy %v", rotated, healthy)
	}
}
