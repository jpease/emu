package sys

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type rec struct {
	ID      uint64           `json:"id"`
	Parent  uint64           `json:"parent"`
	Name    string           `json:"name"`
	Kind    string           `json:"kind"`
	Start   int64            `json:"start_ns"`
	End     int64            `json:"end_ns"`
	Error   bool             `json:"error"`
	Open    bool             `json:"open"`
	WaitsOn []uint64         `json:"waits_on"`
	Attrs   map[string]int64 `json:"attrs"`
}

// traced starts a trace in a temp file, and returns the file's path and a stop that returns its spans by name.
func traced(t *testing.T) (path string, stop func() map[string]rec) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "trace.jsonl")
	end, err := startTrace(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { curTrace.Store(nil) })
	return path, func() map[string]rec {
		end()
		return readTrace(t, path)
	}
}

func readTrace(t *testing.T, path string) map[string]rec {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	var hdr struct {
		Trace  int   `json:"trace"`
		Anchor int64 `json:"anchor_unix_ns"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &hdr); err != nil || hdr.Trace != 1 || hdr.Anchor == 0 {
		t.Fatalf("header %q: %v", lines[0], err)
	}
	out := map[string]rec{}
	for _, l := range lines[1:] {
		var r rec
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("line %q: %v", l, err)
		}
		out[r.Name] = r
	}
	return out
}

func TestSpansNestAndRecordEdges(t *testing.T) {
	_, stop := traced(t)
	ctx, outer := StartSpan(context.Background(), "outer")
	_, bg := StartSpan(ctx, "background")
	_, inner := StartSpan(ctx, "inner", WithKind(KindPoll), WaitsOn(bg.ID()), WaitsOn(0))
	inner.Set(Polls(3), ProbeNS(5*time.Millisecond), SleepNS(7*time.Millisecond))
	inner.Set(ReadyBetween(time.Second, 2*time.Second)...)
	inner.End(errors.New("secret /home/x"))
	bg.End(nil)
	outer.End(nil)
	outer.End(errors.New("again")) // a second End is ignored
	got := stop()

	if got["emu.run"].Parent != 0 || got["outer"].Parent != got["emu.run"].ID {
		t.Errorf("unparented spans must hang under the root: %+v", got)
	}
	in := got["inner"]
	if in.Parent != got["outer"].ID || in.Kind != "poll" || !in.Error {
		t.Errorf("inner = %+v", in)
	}
	if len(in.WaitsOn) != 1 || in.WaitsOn[0] != got["background"].ID {
		t.Errorf("waits_on = %v, want the background span only", in.WaitsOn)
	}
	want := map[string]int64{"polls": 3, "probe_ns": 5e6, "sleep_ns": 7e6, "ready_lo_ns": 1e9, "ready_hi_ns": 2e9}
	for k, v := range want {
		if in.Attrs[k] != v {
			t.Errorf("attr %s = %d, want %d", k, in.Attrs[k], v)
		}
	}
	if got["outer"].Error {
		t.Error("a second End must not change the record")
	}
	if in.End < in.Start || got["emu.run"].End < got["outer"].End {
		t.Errorf("times out of order: %+v", got)
	}
}

func TestOpenSpansAreFlaggedAtStop(t *testing.T) {
	path, stop := traced(t)
	_, late := StartSpan(context.Background(), "never.ended")
	got := stop()
	if r := got["never.ended"]; !r.Open || r.End < r.Start {
		t.Errorf("never.ended = %+v, want open with an end at stop", r)
	}
	if got["emu.run"].Open {
		t.Error("the root ends normally")
	}
	late.End(nil) // a goroutine still running at exit ends its span after stop wrote it
	raw, _ := os.ReadFile(path)
	if n := bytes.Count(raw, []byte(`"name":"never.ended"`)); n != 1 {
		t.Errorf("never.ended written %d times, want once:\n%s", n, raw)
	}
}

func TestOptionsAreCopied(t *testing.T) {
	_, stop := traced(t)
	opts := []SpanOpt{WithKind(KindQueue), Polls(1)}
	_, s := StartSpan(context.Background(), "copied", opts...)
	opts[0], opts[1] = WithKind(KindChild), Polls(99)
	more := []SpanOpt{ExitStatus(4)}
	s.Set(more...)
	more[0] = ExitStatus(5)
	s.End(nil)
	if r := stop()["copied"]; r.Kind != "queue" || r.Attrs["polls"] != 1 || r.Attrs["exit"] != 4 {
		t.Errorf("copied = %+v, want the options as passed, not as changed after", r)
	}
}

func TestConcurrentSpansAllWritten(t *testing.T) {
	path, stop := traced(t)
	ctx, parent := StartSpan(context.Background(), "parent")
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			_, s := StartSpan(ctx, "child")
			s.End(nil)
		})
	}
	wg.Wait()
	parent.End(nil)
	stop()
	raw, _ := os.ReadFile(path)
	if n := bytes.Count(raw, []byte(`"name":"child"`)); n != 32 {
		t.Errorf("%d child spans written, want 32", n)
	}
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if !json.Valid([]byte(l)) {
			t.Errorf("torn line %q", l)
		}
	}
}

func TestSpanOffAllocatesNothing(t *testing.T) {
	curTrace.Store(nil)
	ctx := context.Background()
	for name, f := range map[string]func(){
		"no options": func() { _, s := StartSpan(ctx, "x"); s.End(nil) },
		"3 options": func() {
			_, s := StartSpan(ctx, "x", WithKind(KindPoll), Polls(1), WaitsOn(2))
			s.Set(ExitStatus(0))
			s.End(nil)
		},
		"cmd": func() { CmdSpan(ctx, &exec.Cmd{Args: []string{"docker", "run"}}).EndCmd(&exec.Cmd{}, nil) },
	} {
		if n := testing.AllocsPerRun(100, f); n != 0 {
			t.Errorf("%s: %v allocations with tracing off, want 0", name, n)
		}
	}
}

// A detached child that runs emu's own trace start, as the session watcher and a task runner do, must neither see
// EMU_TRACE nor write to the parent's file. The child is this test binary running TestTracedChildHelper.
func TestStartTraceUnsetsTheVariableAndChildrenDoNotWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	t.Setenv(TraceEnv, path)
	t.Setenv(childHelperEnv, "1")
	stop := StartTrace()
	t.Cleanup(func() { curTrace.Store(nil) })
	if _, ok := os.LookupEnv(TraceEnv); ok {
		t.Fatal("EMU_TRACE is still set after StartTrace")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "child.log")
	pid, err := Detached{Exe: exe, Args: []string{"-test.run=^TestTracedChildHelper$"}, Log: log, LogStdout: true}.Start()
	if err != nil || pid == 0 {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, func() bool {
		b, _ := os.ReadFile(log)
		return bytes.Contains(b, []byte("PASS")) || bytes.Contains(b, []byte("FAIL"))
	})
	if b, _ := os.ReadFile(log); !bytes.Contains(b, []byte("child untraced")) {
		t.Errorf("child output:\n%s", b)
	}
	stop()
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("trace file: %v, %v; want mode 0600", fi, err)
	}
	raw, _ := os.ReadFile(path)
	if n := bytes.Count(raw, []byte(`"trace":1`)); n != 1 || bytes.Contains(raw, []byte("child.span")) {
		t.Errorf("the child wrote to the trace:\n%s", raw)
	}
}

const childHelperEnv = "EMU_TRACE_TEST_CHILD"

func TestTracedChildHelper(t *testing.T) {
	if os.Getenv(childHelperEnv) != "1" {
		t.Skip("run by TestStartTraceUnsetsTheVariableAndChildrenDoNotWrite")
	}
	stop := StartTrace()
	_, s := StartSpan(context.Background(), "child.span")
	s.End(nil)
	stop()
	if Tracing() || os.Getenv(TraceEnv) != "" {
		t.Fatal("child traced")
	}
	if _, err := os.Stdout.WriteString("child untraced\n"); err != nil {
		t.Fatal(err)
	}
}

func TestTraceFileInsideASessionRootIsRefused(t *testing.T) {
	state := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(state, link); err != nil {
		t.Fatal(err)
	}
	roots := []string{filepath.Join(t.TempDir(), "other"), state}
	for _, p := range []string{filepath.Join(state, "t.jsonl"), filepath.Join(state, "not", "yet", "t.jsonl"),
		filepath.Join(link, "t.jsonl"), filepath.Join(link, "not", "yet", "t.jsonl")} {
		if got := underAny(p, roots); got != state {
			t.Errorf("underAny(%s) = %q, want %s", p, got, state)
		}
	}
	if got := underAny(filepath.Join(state+"-sibling", "t.jsonl"), roots); got != "" {
		t.Errorf("a sibling with the root as its name's prefix is inside %q", got)
	}

	t.Setenv(TraceEnv, filepath.Join(link, "t.jsonl"))
	stop := StartTrace(roots...)
	if Tracing() {
		t.Error("traced inside a session root")
	}
	stop()
	curTrace.Store(nil)
	if _, err := os.Lstat(filepath.Join(state, "t.jsonl")); err == nil {
		t.Error("trace file created inside a session root")
	}
	t.Setenv(TraceEnv, filepath.Join(t.TempDir(), "t.jsonl"))
	stop = StartTrace(roots...)
	if !Tracing() {
		t.Error("a path outside every root is refused")
	}
	stop()
	curTrace.Store(nil)
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("condition not met in 10 s")
}

func TestTraceFileRefusesSymlinkAndOtherFiles(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := startTrace(link); err == nil {
		curTrace.Store(nil)
		t.Error("a symlink was followed")
	}
	if _, err := startTrace(dir); err == nil {
		curTrace.Store(nil)
		t.Error("a directory was accepted")
	}
	// A regular file of ours is appended to, not truncated.
	if err := os.WriteFile(target, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop, err := startTrace(target)
	if err != nil {
		t.Fatal(err)
	}
	stop()
	curTrace.Store(nil)
	if b, _ := os.ReadFile(target); !strings.HasPrefix(string(b), "keep\n") {
		t.Errorf("existing content lost: %q", b)
	}
}

func TestUnusablePathContinuesUntraced(t *testing.T) {
	t.Setenv(TraceEnv, filepath.Join(t.TempDir(), "no", "such", "dir", "t"))
	stop := StartTrace()
	defer stop()
	if Tracing() {
		t.Error("tracing is on for an unusable path")
	}
	_, s := StartSpan(context.Background(), "x")
	s.End(nil) // must not panic
}

func TestNamesOutsideTheAlphabetAreReplaced(t *testing.T) {
	_, stop := traced(t)
	bad := "x\",\"id\":9" // a name built at run time, which the SpanName conversion makes visible
	_, s := StartSpan(context.Background(), SpanName(bad))
	s.End(nil)
	got := stop()
	if _, ok := got["invalid"]; !ok {
		t.Errorf("spans = %v, want the name replaced by invalid", got)
	}
}

func TestCmdNameUsesOnlyTheTables(t *testing.T) {
	for _, c := range []struct {
		args []string
		want SpanName
	}{
		{[]string{"/usr/local/bin/docker", "network", "create", "--internal", "emu-secret-net"}, "docker network create"},
		{[]string{"docker", "--context", "colima", "run", "-e", "TOKEN=hunter2", "img"}, "docker run"},
		{[]string{"docker", "container", "hunter2"}, "docker container"},
		{[]string{"git", "-C", "/home/me/secret", "merge-base", "a", "b"}, "git merge-base"},
		{[]string{"ssh", "agent@10.0.0.2", "cat /etc/secret"}, "ssh"},
		{[]string{"./weird-prog", "arg"}, "exec other"},
		{nil, "exec other"},
	} {
		if got := cmdName(c.args); got != c.want {
			t.Errorf("cmdName(%q) = %q, want %q", c.args, got, c.want)
		}
	}
}

func TestCmdSpanRecordsExitAndKeepsArgvOut(t *testing.T) {
	path, stop := traced(t)
	const sentinel = "SENTINEL-hunter2"
	cmd := exec.Command("/bin/sh", "-c", "exit 3", sentinel)
	err := RunCmd(context.Background(), cmd)
	if err == nil {
		t.Fatal("want exit 3")
	}
	out, _ := OutputCmd(context.Background(), exec.Command("git", "--version", sentinel))
	_ = out
	stop()
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte(sentinel)) || bytes.Contains(raw, []byte("exit 3")) {
		t.Errorf("argv reached the trace:\n%s", raw)
	}
	got := readTrace(t, path)
	if r := got["exec other"]; !r.Error || r.Kind != "child" || r.Attrs["exit"] != 3 {
		t.Errorf("sh span = %+v, want a failed child span with exit 3", r)
	}
	if _, ok := got["git"]; !ok {
		t.Errorf("no git span in %v", got)
	}
}
