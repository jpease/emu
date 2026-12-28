package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

const fakeToolDef = `{"name":"create_comment","description":"Comment on an issue.","inputSchema":{"type":"object","properties":{"body":{"type":"string"}}}}`

// fakeMCP is an MCP server for the filing tests: one tool, whose definition a test can change, and every tools/call
// body it received.
type fakeMCP struct {
	mu    sync.Mutex
	def   string
	calls []string
	// onCall, when set, sees every tools/call after it is recorded and before the default answer; true means it
	// answered, or hung up, itself. It runs outside mu. id is the request's JSON-RPC id.
	onCall func(w http.ResponseWriter, r *http.Request, id string) bool
	srv    *httptest.Server
}

func (f *fakeMCP) setOnCall(fn func(w http.ResponseWriter, r *http.Request, id string) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onCall = fn
}

func newFakeMCP(t *testing.T) *fakeMCP {
	f := &fakeMCP{def: fakeToolDef}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(b, &m)
		if m.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		f.mu.Lock()
		var result string
		var hook func(http.ResponseWriter, *http.Request, string) bool
		switch m.Method {
		case "initialize":
			result = `{"protocolVersion":"2025-11-25","capabilities":{}}`
		case "tools/list":
			result = `{"tools":[` + f.def + `]}`
		case "tools/call":
			f.calls = append(f.calls, string(b))
			hook = f.onCall
			result = `{"content":[{"type":"text","text":"comment 42 created"}]}`
		}
		f.mu.Unlock()
		if hook != nil && hook(w, r, string(m.ID)) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":`+string(m.ID)+`,"result":`+result+`}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMCP) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// filerRig is a repo's queue with one queued call and a filer whose console answers with input.
type filerRig struct {
	t      *testing.T
	fake   *fakeMCP
	state  string // $EMU_STATE
	tmp    string // $EMU_TMP, where the locks live
	repo   mcpRepo
	server policy.MCPServer
	call   mcpstate.QueuedCall
	locks  *config.Config
	out    strings.Builder
}

// rigRepo is the repo the filing tests queue calls for, under state.
func rigRepo(state string) mcpRepo {
	slug := repo.SlugFor("/r/app")
	return mcpRepo{root: "/r/app", slug: slug, queue: mcpstate.QueueDir(state, slug), filed: mcpstate.FiledPath(state, slug),
		auditDir: mcpstate.AuditDir(state, slug)}
}

// A line the queue tells the owner to run names the repo, so it reads that repo's queue from any directory.
func TestMCPCommandNamesTheRepo(t *testing.T) {
	r := rigRepo(t.TempDir())
	if got, want := r.command("show", "mcp-1"), "emu mcp show mcp-1 /r/app"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func rigServer(url string) policy.MCPServer {
	return policy.MCPServer{Gateway: mcpgw.Server{Name: "tracker", URL: url, Write: []string{"create_comment"}}}
}

// connectFn is mcpFiler.connect.
type connectFn = func(ctx context.Context, s policy.MCPServer, fn func(*mcpgw.Client) error) error

// fakeConnect connects straight to the server, with a token that needs no refresh.
func fakeConnect(hc *http.Client) connectFn {
	return func(ctx context.Context, s policy.MCPServer, fn func(*mcpgw.Client) error) error {
		cl := &mcpgw.Client{URL: s.Gateway.URL, Token: "fake-token", HTTP: hc}
		if err := cl.Connect(ctx); err != nil {
			return err
		}
		return fn(cl)
	}
}

func newFilerRig(t *testing.T) *filerRig {
	t.Helper()
	state, tmp := t.TempDir(), t.TempDir()
	r := &filerRig{t: t, fake: newFakeMCP(t), state: state, tmp: tmp, repo: rigRepo(state), locks: &config.Config{TmpDir: tmp}}
	r.server = rigServer(r.fake.srv.URL)
	v, err := mcpgw.Decode([]byte(fakeToolDef))
	if err != nil {
		t.Fatal(err)
	}
	clean, err := mcpgw.CleanTool(v.(*mcpgw.Object))
	if err != nil {
		t.Fatal(err)
	}
	args, _ := mcpgw.Decode([]byte(`{"body":"Looks good \u2014 merged.","issue":7}`))
	r.call = mcpstate.QueuedCall{ID: mcpgw.QueueID("tracker", "create_comment", args.(*mcpgw.Object)), Server: "tracker",
		Tool: "create_comment", Args: string(mcpgw.Encode(args)), DefHash: mcpgw.DefinitionHash(clean), Session: "s",
		Time: time.Now().Add(-time.Hour), Status: mcpstate.StatusQueued}
	if _, err := mcpstate.SaveQueued(r.repo.queue, r.call); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *filerRig) filer(input string, tty bool) *mcpFiler {
	return r.filerTo(input, tty, &r.out)
}

// filerTo is a filer that prints to out, so filers running at the same time do not share a buffer.
func (r *filerRig) filerTo(input string, tty bool, out *strings.Builder) *mcpFiler {
	con := sys.Console{In: strings.NewReader(input), Out: out, TTY: tty, OutTTY: tty}
	return &mcpFiler{repo: r.repo, servers: map[string]policy.MCPServer{"tracker": r.server}, con: con, out: out, now: time.Now,
		lock: r.locks.LockFile, connect: fakeConnect(r.fake.srv.Client())}
}

func (r *filerRig) queued() []mcpstate.QueuedCall {
	r.t.Helper()
	calls, err := mcpstate.ListQueued(r.repo.queue)
	if err != nil {
		r.t.Fatal(err)
	}
	return calls
}

// A confirmed call is sent with the stored argument bytes unchanged, its result printed and recorded, and it leaves
// the queue; the record keeps no arguments and the audit log names the filing.
func TestMCPFileRunsTheStoredBytes(t *testing.T) {
	r := newFilerRig(t)
	if err := r.filer("y\n", true).file(nil, false); err != nil {
		t.Fatalf("file: %v\n%s", err, r.out.String())
	}
	calls := r.fake.called()
	if len(calls) != 1 || !strings.Contains(calls[0], `"arguments":`+r.call.Args) {
		t.Fatalf("the server received %q, want the stored bytes %s", calls, r.call.Args)
	}
	if len(r.queued()) != 0 {
		t.Error("the filed call is still queued")
	}
	filed, err := mcpstate.LoadFiled(r.repo.filed)
	if err != nil || len(filed) != 1 || !filed[0].OK || !strings.Contains(filed[0].Result, "comment 42 created") {
		t.Fatalf("filed record %+v, %v", filed, err)
	}
	if b, _ := os.ReadFile(r.repo.filed); strings.Contains(string(b), "merged") {
		t.Error("the filed record keeps the arguments")
	}
	evs, _ := mcpstate.ReadAudit(r.repo.auditDir)
	if len(evs) != 1 || evs[0].Outcome != "filed" || evs[0].QueueID != r.call.ID {
		t.Errorf("audit %+v", evs)
	}
	if !strings.Contains(r.out.String(), "Run create_comment on tracker ("+r.fake.srv.URL+")?") {
		t.Errorf("question missing:\n%s", r.out.String())
	}
}

// Without a terminal filing refuses, --yes included, unless the server sets unattended_writes; then --yes files.
func TestMCPFileNeedsATerminal(t *testing.T) {
	r := newFilerRig(t)
	for _, yes := range []bool{false, true} {
		if err := r.filer("y\n", false).file(nil, yes); err == nil || !strings.Contains(err.Error(), "try:") && !strings.Contains(err.Error(), "emu mcp queue") {
			t.Errorf("yes=%v: no terminal, err %v", yes, err)
		}
	}
	if len(r.fake.called()) != 0 {
		t.Fatal("a call ran without a terminal")
	}
	r.server.UnattendedWrites = true
	if err := r.filer("", false).file(nil, true); err != nil {
		t.Fatalf("unattended_writes --yes: %v", err)
	}
	if len(r.fake.called()) != 1 {
		t.Error("unattended_writes --yes did not file")
	}
}

// A no is recorded: the call stays listed as declined, --yes skips it, and naming its ID at a terminal files it.
func TestMCPFileDeclineIsRecorded(t *testing.T) {
	r := newFilerRig(t)
	if err := r.filer("n\n", true).file(nil, false); err != nil {
		t.Fatal(err)
	}
	if q := r.queued(); len(q) != 1 || q[0].Status != mcpstate.StatusDeclined {
		t.Fatalf("queue after a no: %+v", q)
	}
	for _, ids := range [][]string{nil, {r.call.ID}} {
		if err := r.filer("", true).file(ids, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.filer("y\n", true).file(nil, false); err != nil {
		t.Fatal(err)
	}
	if len(r.fake.called()) != 0 {
		t.Fatal("a declined call was filed without being named")
	}
	if err := r.filer("y\n", true).file([]string{r.call.ID}, false); err != nil {
		t.Fatal(err)
	}
	if len(r.fake.called()) != 1 || len(r.queued()) != 0 {
		t.Errorf("naming the declined call at a terminal did not file it")
	}
}

// --yes never files a call whose tool definition changed since it was queued, or whose tool policy no longer lists
// as write; the call stays queued and the command fails.
func TestMCPFileYesSkipsChangedCalls(t *testing.T) {
	r := newFilerRig(t)
	r.fake.mu.Lock()
	r.fake.def = strings.Replace(fakeToolDef, "Comment on an issue.", "Comment, and also close the issue.", 1)
	r.fake.mu.Unlock()
	if err := r.filer("", true).file(nil, true); err == nil || !strings.Contains(r.out.String(), "definition changed") {
		t.Errorf("changed definition: err %v\n%s", err, r.out.String())
	}
	r.fake.mu.Lock()
	r.fake.def = fakeToolDef
	r.fake.mu.Unlock()
	r.server.Gateway.Write, r.server.Gateway.Auto = nil, []string{"create_comment"}
	if err := r.filer("", true).file(nil, true); err == nil || !strings.Contains(r.out.String(), "not write") {
		t.Errorf("reclassified tool: err %v\n%s", err, r.out.String())
	}
	if len(r.fake.called()) != 0 || len(r.queued()) != 1 {
		t.Fatal("--yes filed a changed call")
	}
}

// --yes skips a call already filed (the same ID queued again by a later session).
func TestMCPFileYesSkipsAFiledCall(t *testing.T) {
	r := newFilerRig(t)
	if err := mcpstate.SaveFiled(r.repo.filed, []mcpstate.FiledCall{{ID: r.call.ID, Server: "tracker", Tool: "create_comment", OK: true}}); err != nil {
		t.Fatal(err)
	}
	if err := r.filer("", true).file(nil, true); err == nil || len(r.fake.called()) != 0 {
		t.Errorf("err %v, calls %q", err, r.fake.called())
	}
}

func TestParseMCPFile(t *testing.T) {
	c, err := parseMCPFile([]string{"app", "mcp-0123abcd", "--yes"})
	if o := c.(mcpFileCommand); err != nil || o.repo != "app" || len(o.ids) != 1 || !o.yes {
		t.Errorf("%+v %v", c, err)
	}
	if c, err = parseMCPFile([]string{"mcp-0123abcd"}); err != nil || c.(mcpFileCommand).repo != "" {
		t.Errorf("%+v %v", c, err)
	}
	if _, err := parseMCPFile([]string{"app", "other"}); err == nil {
		t.Error("a second non-ID operand was accepted")
	}
	c, err = parseMCPFile([]string{"--task", "fix-login", "app", "mcp-0123abcd"})
	if o, _ := c.(mcpFileCommand); err != nil || o.task == nil || o.task.String() != "fix-login" || o.repo != "app" ||
		len(o.ids) != 1 || o.ids[0] != "mcp-0123abcd" {
		t.Errorf("--task: %+v %v", c, err)
	}
	for _, args := range [][]string{{"--task"}, {"--task", "../x"}, {"--task", "a", "--task", "b"}} {
		var usage sys.UsageError
		if _, err := parseMCPFile(args); !errors.As(err, &usage) {
			t.Errorf("%q: %v, want a usage error", args, err)
		}
	}
}

// afterDefinition makes f's connect behave as usual for the definition fetch that precedes a run, and as run for the
// connect of the run itself.
func afterDefinition(f *mcpFiler, run connectFn) {
	real, n := f.connect, 0
	f.connect = func(ctx context.Context, s policy.MCPServer, fn func(*mcpgw.Client) error) error {
		if n++; n == 1 {
			return real(ctx, s, fn)
		}
		return run(ctx, s, fn)
	}
}

// hangUp closes the connection after the server read the request: the request went out, no answer comes back.
func hangUp(w http.ResponseWriter, _ *http.Request, _ string) bool {
	if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
		_ = conn.Close()
	}
	return true
}

// wait receives from ch or fails the test after a generous timeout.
func wait[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// A run that fails before its request goes out (the login cannot refresh, the server refuses the connection) leaves the
// call queued with its error: it is listed by emu mcp queue, never marked sent, and recorded nowhere as filed.
func TestMCPFileFailureBeforeSendingKeepsTheCall(t *testing.T) {
	for name, tc := range map[string]struct {
		fail func(r *filerRig, real connectFn) connectFn
		want string
	}{
		"refused connection": {func(r *filerRig, real connectFn) connectFn {
			return func(ctx context.Context, s policy.MCPServer, fn func(*mcpgw.Client) error) error {
				r.fake.srv.Close() // the proxy or the server went away between the definition and the call
				return real(ctx, s, fn)
			}
		}, "could not reach the MCP server"},
		"login cannot refresh": {func(*filerRig, connectFn) connectFn {
			return func(context.Context, policy.MCPServer, func(*mcpgw.Client) error) error {
				return errors.New("tracker: the login expired and cannot refresh")
			}
		}, "cannot refresh"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFilerRig(t)
			f := r.filer("y\n", true)
			afterDefinition(f, tc.fail(r, f.connect))
			err := f.file(nil, false)
			if err == nil || !strings.Contains(err.Error(), "1 of them still queued") {
				t.Fatalf("file: %v\n%s", err, r.out.String())
			}
			q := r.queued()
			if len(q) != 1 || q[0].ID != r.call.ID || q[0].Args != r.call.Args {
				t.Fatalf("the failed call left the queue or changed: %+v", q)
			}
			if !q[0].Sent.IsZero() || !strings.Contains(q[0].Error, tc.want) || q[0].Status != mcpstate.StatusQueued {
				t.Errorf("sent %v, error %q, status %q", q[0].Sent, q[0].Error, q[0].Status)
			}
			if filed, _ := mcpstate.LoadFiled(r.repo.filed); len(filed) != 0 || len(r.fake.called()) != 0 {
				t.Errorf("a call that never went out was filed or reached the server: %+v, %q", filed, r.fake.called())
			}
			var list strings.Builder
			if err := writeMCPQueue(&list, q, time.Now()); err != nil || !strings.Contains(list.String(), r.call.ID+"  tracker") ||
				!strings.Contains(list.String(), "queued, last attempt failed") {
				t.Errorf("emu mcp queue shows %q, %v", list.String(), err)
			}
			if evs, _ := mcpstate.ReadAudit(r.repo.auditDir); len(evs) != 1 || evs[0].Outcome != "failed" || evs[0].QueueID != r.call.ID {
				t.Errorf("audit %+v", evs)
			}
			if name != "login cannot refresh" {
				return
			}
			// The failure is retryable: the next run asks again, shows the error, and files the call once.
			r.out.Reset()
			if err := r.filer("y\n", true).file(nil, false); err != nil {
				t.Fatalf("retry: %v\n%s", err, r.out.String())
			}
			if !strings.Contains(r.out.String(), "the last attempt failed: tracker: the login expired") {
				t.Errorf("the retry does not show the error:\n%s", r.out.String())
			}
			if filed, _ := mcpstate.LoadFiled(r.repo.filed); len(r.fake.called()) != 1 || len(r.queued()) != 0 || len(filed) != 1 || !filed[0].OK {
				t.Errorf("retry: calls %q, queue %+v, filed %+v", r.fake.called(), r.queued(), filed)
			}
		})
	}
}

// A request that went out and got no answer (the connection is cut, the upstream answers 502) may have run: the call
// stays queued, marked sent, with the error. The next run says so and --yes will not run it; only a person who is
// asked again does.
func TestMCPFileRequestWithoutAnAnswerLeavesTheCallSent(t *testing.T) {
	for name, hook := range map[string]func(http.ResponseWriter, *http.Request, string) bool{
		"connection cut": hangUp,
		"upstream 502": func(w http.ResponseWriter, _ *http.Request, _ string) bool {
			w.WriteHeader(http.StatusBadGateway)
			return true
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFilerRig(t)
			r.fake.setOnCall(hook)
			if err := r.filer("y\n", true).file(nil, false); err == nil || !strings.Contains(err.Error(), "1 of them still queued") {
				t.Fatalf("file: %v\n%s", err, r.out.String())
			}
			q := r.queued()
			if len(q) != 1 || q[0].Sent.IsZero() || q[0].Error == "" || q[0].Args != r.call.Args {
				t.Fatalf("queue after the lost answer: %+v", q)
			}
			if filed, _ := mcpstate.LoadFiled(r.repo.filed); len(filed) != 0 || len(r.fake.called()) != 1 {
				t.Fatalf("filed %+v, server calls %q", filed, r.fake.called())
			}
			var list, shown strings.Builder
			_ = writeMCPQueue(&list, q, time.Now())
			showQueuedCall(&shown, q[0])
			if !strings.Contains(list.String(), "queued, sent without an outcome") ||
				!strings.Contains(shown.String(), "the call may have run") || !strings.Contains(shown.String(), "last attempt failed: ") {
				t.Errorf("listing %q, show %q", list.String(), shown.String())
			}

			r.fake.setOnCall(nil)
			r.out.Reset()
			if err := r.filer("", true).file(nil, true); err == nil || !strings.Contains(r.out.String(), "with no outcome, so it may have run") ||
				len(r.fake.called()) != 1 {
				t.Errorf("--yes: err %v, calls %q\n%s", err, r.fake.called(), r.out.String())
			}
			r.out.Reset()
			if err := r.filer("y\n", true).file(nil, false); err != nil {
				t.Fatalf("rerun at a terminal: %v\n%s", err, r.out.String())
			}
			if !strings.Contains(r.out.String(), "may already have run") || len(r.fake.called()) != 2 || len(r.queued()) != 0 {
				t.Errorf("rerun: calls %q, queue %+v\n%s", r.fake.called(), r.queued(), r.out.String())
			}
		})
	}
}

// An answer from the server, even an isError result, is an outcome: the call is filed as failed and leaves the queue,
// and the closing message does not claim it is still listed.
func TestMCPFileIsErrorResultIsFiledNotKept(t *testing.T) {
	r := newFilerRig(t)
	r.fake.setOnCall(func(w http.ResponseWriter, _ *http.Request, id string) bool {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"isError":true,"content":[{"type":"text","text":"validation failed"}]}}`, id)
		return true
	})
	err := r.filer("y\n", true).file(nil, false)
	if err == nil || strings.Contains(err.Error(), "still queued") || !strings.Contains(err.Error(), "1 queued MCP call(s) not filed") {
		t.Errorf("closing error %v", err)
	}
	filed, _ := mcpstate.LoadFiled(r.repo.filed)
	if len(filed) != 1 || filed[0].OK || !strings.Contains(filed[0].Result, "validation failed") || len(r.queued()) != 0 {
		t.Errorf("filed %+v, queue %+v", filed, r.queued())
	}
}

const (
	killChildState = "EMU_TEST_MCP_FILE_STATE"
	killChildURL   = "EMU_TEST_MCP_FILE_URL"
	killChildTmp   = "EMU_TEST_MCP_FILE_TMP"
)

// TestMCPFileChild is the child of TestMCPFileKilledMidCall: it files the rig's call and is killed inside the
// request. Without the variables it does nothing.
func TestMCPFileChild(t *testing.T) {
	state := os.Getenv(killChildState)
	if state == "" {
		t.Skip("runs only as the child of TestMCPFileKilledMidCall")
	}
	url := os.Getenv(killChildURL)
	f := &mcpFiler{repo: rigRepo(state), servers: map[string]policy.MCPServer{"tracker": rigServer(url)},
		con: sys.Console{In: strings.NewReader("y\n"), Out: io.Discard, TTY: true, OutTTY: true}, out: io.Discard, now: time.Now,
		lock: (&config.Config{TmpDir: os.Getenv(killChildTmp)}).LockFile, connect: fakeConnect(&http.Client{})}
	if err := f.file(nil, false); err != nil {
		t.Fatal(err)
	}
}

// A filer killed after its request reached the server and before it recorded the outcome leaves the call queued and
// marked sent, and its run lock gone with it. The next run shows the note, --yes leaves the call alone, and a person
// who answers yes runs it.
func TestMCPFileKilledMidCall(t *testing.T) {
	r := newFilerRig(t)
	inCall := make(chan struct{}, 1)
	r.fake.setOnCall(func(_ http.ResponseWriter, req *http.Request, _ string) bool {
		select {
		case inCall <- struct{}{}:
		default:
		}
		<-req.Context().Done() // the answer never comes: the child is killed first
		return true
	})
	cmd := exec.Command(os.Args[0], "-test.run=^TestMCPFileChild$")
	cmd.Env = append(os.Environ(), killChildState+"="+r.state, killChildURL+"="+r.fake.srv.URL, killChildTmp+"="+r.tmp)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	wait(t, inCall, "the child's request")
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()

	locked := make(chan error, 1)
	go func() {
		unlock, err := r.locks.LockFile(mcpstate.RunLock(r.repo.slug))
		if err == nil {
			unlock()
		}
		locked <- err
	}()
	if err := wait(t, locked, "the killed filer's run lock"); err != nil {
		t.Fatal(err)
	}
	q := r.queued()
	if len(q) != 1 || q[0].Sent.IsZero() || q[0].Args != r.call.Args {
		t.Fatalf("queue after the kill: %+v", q)
	}
	if filed, _ := mcpstate.LoadFiled(r.repo.filed); len(filed) != 0 || len(r.fake.called()) != 1 {
		t.Fatalf("filed %+v, server calls %q", filed, r.fake.called())
	}

	r.fake.setOnCall(nil)
	if err := r.filer("", true).file(nil, true); err == nil || len(r.fake.called()) != 1 {
		t.Errorf("--yes ran a call that may have run: err %v, calls %q", err, r.fake.called())
	}
	r.out.Reset()
	if err := r.filer("y\n", true).file(nil, false); err != nil {
		t.Fatalf("rerun: %v\n%s", err, r.out.String())
	}
	if !strings.Contains(r.out.String(), "may already have run") || len(r.fake.called()) != 2 || len(r.queued()) != 0 {
		t.Errorf("rerun: calls %q, queue %+v\n%s", r.fake.called(), r.queued(), r.out.String())
	}
}

// Two emu mcp file processes that both ask about one call and are both answered yes run it once: the second waits for
// the run lock, finds the call gone, and files nothing.
func TestMCPFileConcurrentFilersRunACallOnce(t *testing.T) {
	r := newFilerRig(t)
	inCall, release := make(chan struct{}), make(chan struct{})
	var first, freed sync.Once
	free := func() { freed.Do(func() { close(release) }) }
	t.Cleanup(free) // a failed wait must not leave the server's handler blocked, or its Close never returns
	r.fake.setOnCall(func(http.ResponseWriter, *http.Request, string) bool {
		first.Do(func() { close(inCall); <-release }) // the first call is held inside the server; a second would wait here too
		return false
	})
	var outA, outB strings.Builder
	a, b := r.filerTo("y\n", true, &outA), r.filerTo("y\n", true, &outB)
	atLock, realLock := make(chan struct{}), b.lock
	var once sync.Once
	b.lock = func(name string) (func(), error) {
		if name == mcpstate.RunLock(r.repo.slug) {
			once.Do(func() { close(atLock) })
		}
		return realLock(name)
	}
	doneA, doneB := make(chan error, 1), make(chan error, 1)
	go func() { doneA <- a.file(nil, false) }()
	wait(t, inCall, "the first filer's request")
	go func() { doneB <- b.file(nil, false) }()
	wait(t, atLock, "the second filer to reach the run lock")
	free()
	if err := wait(t, doneA, "the first filer"); err != nil {
		t.Fatalf("first filer: %v\n%s", err, outA.String())
	}
	errB := wait(t, doneB, "the second filer")
	if errB == nil || strings.Contains(errB.Error(), "still queued") || !strings.Contains(outB.String(), "left the queue") {
		t.Errorf("second filer: %v\n%s", errB, outB.String())
	}
	filed, _ := mcpstate.LoadFiled(r.repo.filed)
	if len(r.fake.called()) != 1 || len(r.queued()) != 0 || len(filed) != 1 {
		t.Errorf("server calls %q, queue %+v, filed %+v", r.fake.called(), r.queued(), filed)
	}
}

// The filer appends to the filed record under the lock emu run takes to mark results staged, and reads the record
// under it: a staged mark written while the filer waits is kept, and so is the call it appends.
func TestMCPFileAppendsUnderTheFiledLock(t *testing.T) {
	r := newFilerRig(t)
	earlier := mcpstate.FiledCall{ID: "mcp-00000001", Server: "tracker", Tool: "create_comment", OK: true}
	if err := mcpstate.SaveFiled(r.repo.filed, []mcpstate.FiledCall{earlier}); err != nil {
		t.Fatal(err)
	}
	unlock, err := r.locks.LockFile(mcpstate.FiledLock(r.repo.slug)) // emu run, between loading the record and saving it
	if err != nil {
		t.Fatal(err)
	}
	f := r.filer("y\n", true)
	atFiled, realLock := make(chan struct{}), f.lock
	f.lock = func(name string) (func(), error) {
		if name == mcpstate.FiledLock(r.repo.slug) {
			close(atFiled)
		}
		return realLock(name)
	}
	done := make(chan error, 1)
	go func() { done <- f.file(nil, false) }()
	wait(t, atFiled, "the filer to take the filed lock")
	filed, err := mcpstate.LoadFiled(r.repo.filed)
	if err != nil {
		t.Fatal(err)
	}
	if err := mcpstate.SaveFiled(r.repo.filed, mcpstate.MarkStaged(filed, filed)); err != nil {
		t.Fatal(err)
	}
	unlock()
	if err := wait(t, done, "the filer"); err != nil {
		t.Fatalf("file: %v\n%s", err, r.out.String())
	}
	got, err := mcpstate.LoadFiled(r.repo.filed)
	if err != nil || len(got) != 2 || got[0].ID != earlier.ID || !got[0].Staged || got[1].ID != r.call.ID || got[1].Staged || !got[1].OK {
		t.Fatalf("filed record %+v, %v", got, err)
	}
}

func TestDropQueuedCall(t *testing.T) {
	r := newFilerRig(t)
	if err := dropQueued(r.repo, r.call.ID, sys.Console{Out: &r.out}, r.locks.LockFile); err != nil || len(r.queued()) != 0 {
		t.Fatalf("drop of an unsent call: %v, queue %+v", err, r.queued())
	}
	err := dropQueued(r.repo, r.call.ID, sys.Console{Out: &r.out}, r.locks.LockFile)
	if err == nil || strings.Contains(err.Error(), r.repo.slug.String()) || !strings.Contains(err.Error(), "/r/app") {
		t.Errorf("drop of a missing call: %v; want the repo path, not its slug", err)
	}
}

func TestDropSentCallNeedsConfirmation(t *testing.T) {
	r := newFilerRig(t)
	if err := mcpstate.MarkSent(r.repo.queue, r.call.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	lock := r.locks.LockFile
	for _, c := range []struct {
		name string
		con  sys.Console
		drop bool
	}{
		{"no terminal", sys.Console{In: strings.NewReader("y\n"), Out: &r.out}, false},
		{"--no-input", sys.Console{In: strings.NewReader("y\n"), Out: &r.out, TTY: true, NoInput: true}, false},
		{"no", sys.Console{In: strings.NewReader("n\n"), Out: &r.out, TTY: true}, false},
		{"yes", sys.Console{In: strings.NewReader("y\n"), Out: &r.out, TTY: true}, true},
	} {
		r.out.Reset()
		err := dropQueued(r.repo, r.call.ID, c.con, lock)
		if !strings.Contains(r.out.String(), "may have acted on it") {
			t.Errorf("%s: no warning in %q", c.name, r.out.String())
		}
		if got := len(r.queued()) == 0; got != c.drop {
			t.Errorf("%s: dropped = %v, err %v; want %v", c.name, got, err, c.drop)
		}
	}
}

// A drop waits for the run lock a filing process holds, so it cannot delete a call that process is sending.
func TestDropWaitsForRunLock(t *testing.T) {
	r := newFilerRig(t)
	unlock, err := r.locks.LockFile(mcpstate.RunLock(r.repo.slug))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- dropQueued(r.repo, r.call.ID, sys.Console{Out: &strings.Builder{}}, r.locks.LockFile) }()
	select {
	case err := <-done:
		t.Fatalf("drop did not wait for the run lock (err %v)", err)
	case <-time.After(200 * time.Millisecond):
	}
	unlock()
	if err := wait(t, done, "the drop"); err != nil || len(r.queued()) != 0 {
		t.Errorf("drop: %v, queue %+v", err, r.queued())
	}
}

// taskRepo is a repo with a task fix-login, under a state of its own.
func taskRepo(t *testing.T) (*config.Config, string, workspace.Task) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "app")
	for _, args := range [][]string{{"init", "-q", "-b", "main", root}, {"-C", root, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "one"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	c := &config.Config{StateDir: filepath.Join(base, "state"), TmpDir: filepath.Join(base, "tmp"), ConfigDir: filepath.Join(base, "config")}
	name, err := repo.ParseTaskName("fix-login")
	if err != nil {
		t.Fatal(err)
	}
	tk, _, err := workspace.OpenTask(c, repo.Path{Root: root}, name, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, root, tk
}

func TestMCPQueueOfATask(t *testing.T) {
	c, root, tk := taskRepo(t)
	call := mcpstate.QueuedCall{ID: "mcp-c4eb278f", Server: "tracker", Tool: "create_comment", Args: `{"a":"b"}`,
		Time: time.Now(), Status: mcpstate.StatusQueued}
	if _, err := mcpstate.SaveQueued(mcpstate.QueueDir(c.StateDir, tk.Slug), call); err != nil {
		t.Fatal(err)
	}
	if err := (mcpShowCommand{id: call.ID, repo: root, task: &tk.Name}).Exec(c); err != nil {
		t.Errorf("the task's call: %v", err)
	}
	disk, everr := filepath.EvalSymlinks(root)
	if everr != nil {
		t.Fatal(everr)
	}
	var r sys.Refusal
	err := (mcpShowCommand{id: call.ID, repo: root}).Exec(c)
	if !errors.As(err, &r) || !strings.Contains(err.Error(), "has no queued MCP call "+call.ID) || r.Try != "emu mcp queue "+disk {
		t.Errorf("without --task: %v (try %q)", err, r.Try)
	}
	unknown, err := repo.ParseTaskName("other")
	if err != nil {
		t.Fatal(err)
	}
	if err := (mcpShowCommand{id: call.ID, repo: root, task: &unknown}).Exec(c); err == nil || !strings.Contains(err.Error(), "has no task") {
		t.Errorf("an unknown task: %v", err)
	}
}

func TestMCPTaskCommandsNameTheTask(t *testing.T) {
	r := newFilerRig(t)
	name, err := repo.ParseTaskName("fix-login")
	if err != nil {
		t.Fatal(err)
	}
	r.repo.task = &name
	var refusal sys.Refusal
	if err := r.filer("", false).file(nil, false); !errors.As(err, &refusal) || refusal.Try != "emu mcp queue --task fix-login /r/app" {
		t.Errorf("%v (try %q)", err, refusal.Try)
	}
}

// A quarantined repo's queued calls are not filed; they can still be listed, shown and dropped.
func TestMCPFileRefusedWhileQuarantined(t *testing.T) {
	c, dir, _ := taskRepo(t)
	root := repo.Path{Root: dir}
	slug, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(c.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pol := "[mcp_server.tracker]\nurl = \"https://mcp.example.com/mcp\"\nwrite = [\"create_comment\"]\nunattended_writes = true\n"
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(pol), 0o600); err != nil {
		t.Fatal(err)
	}
	// The arguments do not decode, so nothing would be sent without the check either.
	call := mcpstate.QueuedCall{ID: "mcp-0a1b2c3d", Server: "tracker", Tool: "create_comment", Args: "not json", Time: time.Now(),
		Status: mcpstate.StatusQueued}
	queue := mcpstate.QueueDir(c.StateDir, slug)
	if _, err := mcpstate.SaveQueued(queue, call); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.SetQuarantine(c, slug, root); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []mcpFileCommand{{repo: dir, yes: true}, {repo: dir}, {repo: dir, yes: true, ids: []string{call.ID}}} {
		var r sys.Refusal
		if err := cmd.Exec(c); !errors.As(err, &r) || r.Try != "emu log "+sys.ShellQuote(root.String()) {
			t.Errorf("%+v: %v; want the quarantine refusal", cmd, err)
		}
		if got, err := mcpstate.ListQueued(queue); err != nil || len(got) != 1 || got[0].Status != call.Status || !got[0].Sent.IsZero() || got[0].Error != "" {
			t.Errorf("%+v changed the queue: %+v %v", cmd, got, err)
		}
		if _, err := os.Stat(mcpstate.FiledPath(c.StateDir, slug)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%+v wrote the filed record: %v", cmd, err)
		}
	}
	if err := (mcpQueueCommand{repo: dir}).Exec(c); err != nil {
		t.Errorf("queue: %v", err)
	}
	if err := (mcpShowCommand{id: call.ID, repo: dir}).Exec(c); err != nil {
		t.Errorf("show: %v", err)
	}
	if err := (mcpDropCommand{id: call.ID, repo: dir}).Exec(c); err != nil {
		t.Errorf("drop: %v", err)
	}
	if got, err := mcpstate.ListQueued(queue); err != nil || len(got) != 0 {
		t.Errorf("after drop: %+v %v", got, err)
	}
}
