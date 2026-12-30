package mcpstate

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/repo"
)

var (
	slug = repo.Slug{S: "acme-tracker-0123456789"}
	t0   = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
)

const (
	secretArg   = "s3cret-argument-value"
	secretToken = "tok-ABCDEF-never-logged"
)

// queueLine is a gateway queue event for create_comment with args, as the gateway emits it.
func queueLine(t *testing.T, server, tool, args string) (string, string) {
	t.Helper()
	v, err := mcpgw.Decode([]byte(args))
	if err != nil {
		t.Fatal(err)
	}
	id := mcpgw.QueueID(server, tool, v.(*mcpgw.Object))
	b, err := json.Marshal(mcpgw.Event{Event: "queue", Server: server,
		Queued: &mcpgw.Queued{ID: id, Server: server, Tool: tool, Args: json.RawMessage(args), DefHash: strings.Repeat("a", 64)}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b), id
}

func recorder(t *testing.T, state string, max int) (*Recorder, *[]string, *[]string) {
	t.Helper()
	var warns, tokens []string
	rec := &Recorder{
		Audit:    OpenAudit(AuditDir(state, slug), max, func() time.Time { return t0 }),
		QueueDir: QueueDir(state, slug),
		Session:  "emu-acme-1",
		Route:    "docker",
		Servers:  map[string]bool{"tracker": true},
		Token:    func(s string, _ int) { tokens = append(tokens, s) },
		Warn:     func(m string) { warns = append(warns, m) },
		Now:      func() time.Time { return t0 },
	}
	return rec, &warns, &tokens
}

// The recorder writes audit lines to the month file and queued calls to the queue, with owner-only modes, takes the
// session from emu run rather than the gateway, and keeps arguments and tokens out of the audit log.
func TestRecorderLayoutModesAndSecrets(t *testing.T) {
	state := t.TempDir()
	rec, warns, tokens := recorder(t, state, mcpgw.MaxEventBytes)
	q, id := queueLine(t, "tracker", "create_comment", `{"body":"`+secretArg+`","n":1.50}`)
	audit, _ := json.Marshal(mcpgw.Event{Event: "audit", Session: "forged", Server: "tracker", Method: "tools/call",
		Tool: "create_comment", Class: mcpgw.ClassWrite, Outcome: "queued", QueueID: id, ArgsSHA: strings.Repeat("b", 64)})
	tok, _ := json.Marshal(mcpgw.Event{Event: "token", Server: "tracker"})
	in := strings.Join([]string{q, string(audit), string(tok), q}, "\n") + "\n"
	if err := rec.Consume(strings.NewReader(in)); err != nil {
		t.Fatal(err)
	}
	if len(*warns) != 0 || len(*tokens) != 1 || (*tokens)[0] != "tracker" {
		t.Fatalf("warns %q tokens %q", *warns, *tokens)
	}
	month := filepath.Join(AuditDir(state, slug), "2026-11.jsonl")
	b, err := os.ReadFile(month)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte(secretArg)) || bytes.Contains(b, []byte("forged")) {
		t.Errorf("audit log holds arguments or the gateway's session: %s", b)
	}
	for p, want := range map[string]os.FileMode{month: 0o600, AuditDir(state, slug): 0o700, QueueDir(state, slug): 0o700,
		filepath.Join(QueueDir(state, slug), id+".json"): 0o600} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %v", p, fi.Mode().Perm(), err, want)
		}
	}
	calls, err := ListQueued(QueueDir(state, slug))
	if err != nil || len(calls) != 1 {
		t.Fatalf("queue %v %v, want one call (the duplicate adds nothing)", calls, err)
	}
	c := calls[0]
	if string(c.Args) != `{"body":"`+secretArg+`","n":1.50}` || c.Session != "emu-acme-1" || c.Status != StatusQueued {
		t.Errorf("queued %+v: want the gateway's bytes unchanged, emu run's session", c)
	}
	evs, err := ReadAudit(AuditDir(state, slug))
	if err != nil || len(evs) != 1 || evs[0].Session != "emu-acme-1" || evs[0].Route != "docker" || evs[0].QueueID != id {
		t.Errorf("audit %+v %v", evs, err)
	}
}

// The host does not trust the gateway's queue events: a forged ID, an unknown server, non-object or loosely decoded
// arguments and a path in the ID are refused and write nothing.
func TestRecorderRefusesForgedQueueEvents(t *testing.T) {
	state := t.TempDir()
	rec, warns, _ := recorder(t, state, mcpgw.MaxEventBytes)
	good, id := queueLine(t, "tracker", "create_comment", `{"a":1}`)
	other, _ := queueLine(t, "other", "create_comment", `{"a":1}`)
	bad := []string{
		strings.Replace(good, id, "mcp-00000000", 2),
		strings.Replace(good, id, "../../x", 2),
		other,
		strings.Replace(good, `{"a":1}`, `{"a":1,"a":2}`, 1),
		strings.Replace(good, `{"a":1}`, `[1]`, 1),
		`not json`,
		`{"event":"mystery"}`,
	}
	if err := rec.Consume(strings.NewReader(strings.Join(bad, "\n"))); err != nil {
		t.Fatal(err)
	}
	if len(*warns) != len(bad) {
		t.Errorf("warns %q: want one per bad line", *warns)
	}
	if calls, _ := ListQueued(QueueDir(state, slug)); len(calls) != 0 {
		t.Errorf("queued %v", calls)
	}
	for _, w := range *warns {
		if strings.Contains(w, "mcp-00000000") || strings.Contains(w, "../") {
			t.Errorf("warning %q repeats the line", w)
		}
	}
}

// emu run's log has room for every line the gateway found room for, so a call the gateway forwards is recorded.
func TestRecorderKeepsWhatTheGatewayEmits(t *testing.T) {
	const limit = 16 << 10
	state := t.TempDir()
	rec, _, _ := recorder(t, state, limit)
	var out bytes.Buffer
	e := mcpgw.NewEmitter(&out, limit, func() time.Time { return t0 })
	emitted := 0
	for e.Emit(mcpgw.Event{Event: "audit", Session: rec.Session, Route: rec.Route, Server: "tracker",
		Method: strings.Repeat("<", 100), Outcome: "forwarded"}) {
		emitted++
	}
	if err := rec.Consume(&out); err != nil {
		t.Fatal(err)
	}
	evs, err := ReadAudit(AuditDir(state, slug))
	if err != nil {
		t.Fatal(err)
	}
	kept := 0
	for _, ev := range evs {
		if ev.Event == "audit" {
			kept++
		}
	}
	if emitted == 0 || kept != emitted {
		t.Errorf("the gateway emitted %d calls, the log holds %d", emitted, kept)
	}
}

// emu run's byte cap covers audit lines and queue files: past it, one capped line and then nothing, whatever the
// gateway sends.
func TestRecorderByteCap(t *testing.T) {
	state := t.TempDir()
	rec, _, _ := recorder(t, state, 4096)
	var lines []string
	for i := range 40 {
		ev, _ := json.Marshal(mcpgw.Event{Event: "audit", Server: "tracker", Method: "tools/call", Tool: "get_issue",
			Class: mcpgw.ClassRead, Outcome: "forwarded", Ms: int64(i)})
		lines = append(lines, string(ev))
	}
	q, _ := queueLine(t, "tracker", "update_issue", `{"a":"late"}`)
	lines = append(lines, q)
	if err := rec.Consume(strings.NewReader(strings.Join(lines, "\n"))); err != nil {
		t.Fatal(err)
	}
	evs, err := ReadAudit(AuditDir(state, slug))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(evs); n == 0 || n >= 40 || evs[n-1].Event != "capped" {
		t.Fatalf("%d entries, last %+v: want a capped line ending a short log", n, evs[len(evs)-1])
	}
	fi, _ := os.Stat(filepath.Join(AuditDir(state, slug), "2026-11.jsonl"))
	if fi.Size() > 4096 {
		t.Errorf("log is %d bytes, over the cap", fi.Size())
	}
	if calls, _ := ListQueued(QueueDir(state, slug)); len(calls) != 0 {
		t.Errorf("a call was queued past the cap: %v", calls)
	}
}

// An over-long line is dropped whole and reading goes on.
func TestRecorderLongLine(t *testing.T) {
	state := t.TempDir()
	rec, warns, _ := recorder(t, state, mcpgw.MaxEventBytes)
	ev, _ := json.Marshal(mcpgw.Event{Event: "audit", Server: "tracker", Outcome: "forwarded"})
	in := strings.Repeat("x", maxEventLine+10) + "\n" + string(ev) + "\n"
	if err := rec.Consume(strings.NewReader(in)); err != nil {
		t.Fatal(err)
	}
	evs, _ := ReadAudit(AuditDir(state, slug))
	if len(*warns) != 1 || len(evs) != 1 {
		t.Errorf("warns %q, entries %d", *warns, len(evs))
	}
}

// Month files whose month ended more than 90 days ago go; younger ones and other files stay.
func TestPruneAudit(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"2026-07.jsonl", "2026-08.jsonl", "2026-09.jsonl", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The 2026-08 audit file ended 2026-09-01; 90 days later is 2026-11-30.
	if err := PruneAudit(dir, time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	for n, want := range map[string]bool{"2026-07.jsonl": false, "2026-08.jsonl": false, "2026-09.jsonl": true, "notes.txt": true} {
		if _, err := os.Stat(filepath.Join(dir, n)); (err == nil) != want {
			t.Errorf("%s kept=%v, want %v", n, err == nil, want)
		}
	}
	if err := PruneAudit(filepath.Join(dir, "missing"), t0); err != nil {
		t.Error(err)
	}
}

func TestPruneLogs(t *testing.T) {
	state := t.TempDir()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	files := map[string]bool{"2026-07.jsonl": false, "2026-08.jsonl": false, "2026-09.jsonl": true, "notes.txt": true}
	write := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for n := range files {
			if err := os.WriteFile(filepath.Join(dir, n), []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(dir string) {
		t.Helper()
		for n, want := range files {
			if _, err := os.Stat(filepath.Join(dir, n)); (err == nil) != want {
				t.Errorf("%s/%s kept=%v, want %v", filepath.Base(dir), n, err == nil, want)
			}
		}
	}
	write(AuthAuditDir(state))
	if err := PruneLogs(state, slug, now); err != nil {
		t.Errorf("with the login log alone: %v", err)
	}
	check(AuthAuditDir(state))

	write(AuditDir(state, slug))
	write(AuthAuditDir(state))
	if err := PruneLogs(state, slug, now); err != nil {
		t.Fatal(err)
	}
	check(AuditDir(state, slug))
	check(AuthAuditDir(state))

	// A repo's log that cannot be read does not keep the login log from being pruned.
	state = t.TempDir()
	write(AuthAuditDir(state))
	if err := os.WriteFile(AuditDir(state, slug), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := PruneLogs(state, slug, now); err == nil {
		t.Error("PruneLogs over a regular file succeeded")
	}
	check(AuthAuditDir(state))
}

// A decline is recorded and survives a re-queue of the same call; drop and repo removal delete the files.
func TestQueueDeclineDropRemove(t *testing.T) {
	state := t.TempDir()
	dir := QueueDir(state, slug)
	line, id := queueLine(t, "tracker", "create_comment", `{"a":1}`)
	var ev mcpgw.Event
	if err := json.Unmarshal([]byte(line), &ev); err != nil {
		t.Fatal(err)
	}
	c, err := FromEvent(ev.Queued, map[string]bool{"tracker": true}, "s1", t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SaveQueued(dir, c); err != nil {
		t.Fatal(err)
	}
	if err := Decline(dir, id); err != nil {
		t.Fatal(err)
	}
	if added, err := SaveQueued(dir, c); added || err != nil {
		t.Errorf("re-queue added=%v err=%v", added, err)
	}
	if got, _ := LoadQueued(dir, id); got.Status != StatusDeclined {
		t.Errorf("status %q", got.Status)
	}
	if _, err := LoadQueued(dir, "../x"); err == nil {
		t.Error("a path as ID loaded")
	}
	if err := SaveFiled(FiledPath(state, slug), []FiledCall{{ID: id, OK: true}}); err != nil {
		t.Fatal(err)
	}
	if err := DropQueued(dir, id); err != nil {
		t.Fatal(err)
	}
	if err := RemoveRepo(state, slug); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, FiledPath(state, slug)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s remains", p)
		}
	}
}

// Login and refresh lines go to the auth log and never hold a token.
func TestAuthEvent(t *testing.T) {
	state := t.TempDir()
	AuthEvent(state, "tracker", "refresh", t0)
	evs, err := ReadAudit(AuthAuditDir(state))
	if err != nil || len(evs) != 1 || evs[0].Outcome != "refresh" || evs[0].Server != "tracker" {
		t.Fatalf("%+v %v", evs, err)
	}
	b, _ := os.ReadFile(filepath.Join(AuthAuditDir(state), "2026-11.jsonl"))
	if bytes.Contains(b, []byte(secretToken)) {
		t.Error("token in the auth log")
	}
}

const sentID = "mcp-0123abcd"

func queuedForSend(t *testing.T) string {
	t.Helper()
	dir := QueueDir(t.TempDir(), slug)
	c := QueuedCall{ID: sentID, Server: "tracker", Tool: "create_comment", Args: `{"a":1}`, Session: "s1", Time: t0, Status: StatusQueued}
	if _, err := SaveQueued(dir, c); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A request about to go out is marked first: the mark is on disk before any outcome exists, so a process killed after
// the request leaves the call marked sent, still queued, and still a declined call if the owner had declined it.
func TestMarkSentSurvivesAKillBeforeTheOutcome(t *testing.T) {
	dir := queuedForSend(t)
	if err := Decline(dir, sentID); err != nil {
		t.Fatal(err)
	}
	sentAt := t0.Add(time.Minute)
	if err := MarkSent(dir, sentID, sentAt); err != nil {
		t.Fatal(err)
	}
	// The process dies here. A later process reads the queue afresh.
	calls, err := ListQueued(dir)
	if err != nil || len(calls) != 1 {
		t.Fatalf("queue %+v, %v", calls, err)
	}
	if c := calls[0]; !c.Sent.Equal(sentAt) || c.Status != StatusDeclined || c.Error != "" {
		t.Errorf("after the mark: sent %v, status %q, error %q", c.Sent, c.Status, c.Error)
	}
}

// A failure whose request never went out restores the mark it had; one whose request did keeps it. Either way the call
// stays queued with its arguments and the error, and the owner's decline is not undone.
func TestRecordFailureKeepsTheCall(t *testing.T) {
	dir := queuedForSend(t)
	if err := MarkSent(dir, sentID, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := RecordFailure(dir, sentID, "could not reach the MCP server", time.Time{}); err != nil {
		t.Fatal(err)
	}
	c, err := LoadQueued(dir, sentID)
	if err != nil || !c.Sent.IsZero() || c.Error != "could not reach the MCP server" || c.Args != `{"a":1}` || c.Status != StatusQueued {
		t.Fatalf("request never sent: %+v, %v", c, err)
	}
	sentAt := t0.Add(2 * time.Minute)
	if err := MarkSent(dir, sentID, sentAt); err != nil {
		t.Fatal(err)
	}
	if err := RecordFailure(dir, sentID, "EOF", sentAt); err != nil {
		t.Fatal(err)
	}
	if err := Decline(dir, sentID); err != nil {
		t.Fatal(err)
	}
	c, err = LoadQueued(dir, sentID)
	if err != nil || !c.Sent.Equal(sentAt) || c.Error != "EOF" || c.Status != StatusDeclined {
		t.Fatalf("request sent, then declined: %+v, %v", c, err)
	}
}

// A queue file written before the mark existed loads as never sent, and a call never attempted writes neither field.
func TestQueuedCallWithoutAttemptFields(t *testing.T) {
	dir := queuedForSend(t)
	b, err := os.ReadFile(filepath.Join(dir, sentID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte(`"sent"`)) || bytes.Contains(b, []byte(`"error"`)) {
		t.Errorf("a call never attempted carries attempt fields:\n%s", b)
	}
	c, err := LoadQueued(dir, sentID)
	if err != nil || !c.Sent.IsZero() || c.Error != "" {
		t.Errorf("%+v, %v", c, err)
	}
	if err := MarkSent(dir, "mcp-ffffffff", t0); err == nil {
		t.Error("marked a call that is not queued")
	}
}

// Appending reads the record afresh, so what another process wrote since is kept, a Staged mark included.
func TestAppendFiledKeepsTheRecord(t *testing.T) {
	path := FiledPath(t.TempDir(), slug)
	if err := SaveFiled(path, []FiledCall{{ID: "mcp-00000001", OK: true, Staged: true}, {ID: "mcp-00000002", OK: false}}); err != nil {
		t.Fatal(err)
	}
	if err := AppendFiled(path, FiledCall{ID: "mcp-00000003", OK: true}); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFiled(path)
	if err != nil || len(got) != 3 || !got[0].Staged || got[1].Staged || got[2].ID != "mcp-00000003" || got[2].Staged {
		t.Fatalf("%+v, %v", got, err)
	}
	if err := AppendFiled(filepath.Join(t.TempDir(), "none", "x.json"), FiledCall{ID: "mcp-00000004"}); err != nil {
		t.Errorf("appending to a missing record: %v", err)
	}
}
