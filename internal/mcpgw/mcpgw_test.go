package mcpgw

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const fakeToken = "tok-SECRET-abc123"

func testTool(name string) *Object {
	v, err := Decode([]byte(`{"name":"` + name + `","description":"d","inputSchema":{"type":"object","properties":{"repository":{"type":"string"},"body":{"type":"string"}}}}`))
	if err != nil {
		panic(err)
	}
	return obj(v)
}

func approval(name string) Approval {
	c, _ := CleanTool(testTool(name))
	return Approval{Hash: DefinitionHash(c), Props: SchemaProps(c)}
}

func testServer() *Server {
	return &Server{
		Name: "tracker", URL: "https://mcp.example.com/mcp",
		Read: []string{"get_issue"}, Auto: []string{"add_label"}, Write: []string{"create_comment"},
		AutoBudget: 2,
		Pins:       map[string][]string{"repository": {"jpease/emu"}},
		Approved: map[string]Approval{
			"get_issue": approval("get_issue"), "add_label": approval("add_label"),
			"create_comment": approval("create_comment"),
		},
	}
}

func call(id int, tool, args string) []byte {
	return []byte(`{"jsonrpc":"2.0","id":` + json.Number(itoa(id)).String() + `,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `}}`)
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func TestDecodeStrict(t *testing.T) {
	for _, tc := range []struct{ name, in string }{
		{"duplicate", `{"a":1,"a":2}`},
		{"duplicate deep", `{"x":[{"b":{"c":1,"c":1}}]}`},
		{"case variant", `{"name":1,"Name":2}`},
		{"long s folds to s", "{\"s\":1,\"\u017f\":2}"},
		{"kelvin folds to k", "{\"k\":1,\"\u212a\":2}"},
		{"invalid utf8", "{\"a\":\"\xff\"}"},
		{"lone high surrogate", `{"a":"\ud800"}`},
		{"lone low surrogate", `{"a":"\udc00x"}`},
		{"two values", `{} {}`},
		{"trailing garbage", `{}]`},
	} {
		if _, err := Decode([]byte(tc.in)); err == nil {
			t.Errorf("%s: Decode(%s) succeeded", tc.name, tc.in)
		}
	}
	in := `{"n":12345678901234567890.50,"s":"\ud83d\ude00 <a>","e":"\\u0041"}`
	v, err := Decode([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(Encode(v)); got != `{"n":12345678901234567890.50,"s":"😀 <a>","e":"\\u0041"}` {
		t.Errorf("Encode = %s", got)
	}
}

// Decoders a server might use, for the differential invariant (design 6.1, 12).
func firstWins(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var walk func() (any, error)
	walk = func() (any, error) {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		d, ok := tok.(json.Delim)
		if !ok {
			return tok, nil
		}
		if d == '[' {
			a := []any{}
			for dec.More() {
				v, err := walk()
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			}
			_, err := dec.Token()
			return a, err
		}
		m := map[string]any{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := walk()
			if err != nil {
				return nil, err
			}
			if _, seen := m[k.(string)]; !seen {
				m[k.(string)] = v
			}
		}
		_, err = dec.Token()
		return m, err
	}
	return walk()
}

func lastWins(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	return v, dec.Decode(&v)
}

// foldStruct is how a Go server decodes into a struct: field names matched without regard to case.
type foldStruct struct {
	Method string
	Params struct {
		Name      string
		Arguments map[string]any
	}
}

// listedState is the state of a session whose tools/list showed every approved tool as approved.
func listedState(s *Server) *serverState {
	st := newServerState(s)
	list(st)
	return st
}

func list(st *serverState) {
	for n, a := range st.srv.Approved {
		st.seen[n] = a.Hash
	}
}

func checkInvariant(t *testing.T, body []byte) {
	t.Helper()
	st := listedState(testServer())
	d := st.decide(body, http.Header{}, &queueCounter{})
	out := d.forward
	if out == nil && d.queued != nil {
		out = d.queued.Args
	}
	if out == nil {
		return
	}
	a, errA := firstWins(out)
	b, errB := lastWins(out)
	if errA != nil || errB != nil {
		t.Fatalf("forwarded bytes do not decode: %v %v (%s)", errA, errB, out)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("first-wins and last-wins decoders differ on %s", out)
	}
	if d.forward == nil {
		return
	}
	var f foldStruct
	if err := json.Unmarshal(out, &f); err != nil {
		t.Fatalf("struct decode: %v", err)
	}
	if f.Method != d.method || (d.method == "tools/call" && f.Params.Name != d.tool) {
		t.Fatalf("a case-insensitive decoder reads %q/%q, the gateway classified %q/%q", f.Method, f.Params.Name, d.method, d.tool)
	}
}

var invariantSeeds = []string{
	`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_issue","arguments":{"repository":"jpease/emu"}}}`,
	`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_issue","Name":"delete_repo"}}`,
	`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"NAME":"delete_repo"}}`,
	`{"jsonrpc":"2.0","id":1,"method":"tools/call","Method":"x","params":{"name":"get_issue"}}`,
	`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_issue","name":"create_comment"}}`,
	"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"get_issue\",\"na\u017fme\":\"x\"}}",
	`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_comment","arguments":{"body":"a","Body":"b"}}}`,
	`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_comment","arguments":{"repository":"jpease/emu","body":"\ud83d\ude00","n":1e999}}}`,
	`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_issue","arguments":{"repository":"jpease/emu","x":"\ud800"}}}`,
	`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
	`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"sampling":{},"roots":{}}}}`,
}

func TestForwardedBytesAgreeAcrossDecoders(t *testing.T) {
	for _, s := range invariantSeeds {
		checkInvariant(t, []byte(s))
	}
}

func FuzzForwardInvariant(f *testing.F) {
	for _, s := range invariantSeeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) { checkInvariant(t, b) })
}

func FuzzSSE(f *testing.F) {
	f.Add([]byte("data: {\"a\":1}\n\nid: 1\nevent: message\ndata: x\r\n\r\n"))
	f.Add([]byte("data:\rdata: y\r\r: comment\n\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		_ = parseSSE(bytes.NewReader(b), func(e sseEvent) error {
			if len(e.data) > MaxMessage {
				t.Fatal("event over the limit")
			}
			_, _ = Decode(e.data)
			return nil
		})
	})
}

func TestDecideCalls(t *testing.T) {
	st := listedState(testServer())
	q := &queueCounter{}
	pin := `{"repository":"jpease/emu"}`
	for _, tc := range []struct {
		body    []byte
		outcome string
		class   Class
	}{
		{call(1, "get_issue", pin), "forwarded", ClassRead},
		{call(2, "add_label", pin), "forwarded", ClassAuto},
		{call(3, "add_label", `{"repository":"jpease/emu","l":1}`), "forwarded", ClassAuto},
		{call(4, "add_label", `{"repository":"jpease/emu","l":2}`), "queued", ClassWrite}, // budget of 2 spent
		{call(5, "create_comment", pin), "queued", ClassWrite},
		{call(6, "delete_repo", pin), "refused:hidden", ClassHidden},
		{call(7, "get_issue", `{"repository":"other/repo"}`), "refused:pin", ClassRead},
		{call(8, "get_issue", `{}`), "refused:pin", ClassRead}, // the schema declares repository
		{call(9, "get_issue", `{"repository":["jpease/emu"]}`), "refused:pin", ClassRead},
		{call(10, "get_issue", `[]`), "refused:params", ""},
		{[]byte(`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`), "refused:parse", ""},
		{[]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`), "refused:parse", ""},
		{[]byte(`{"jsonrpc":"2.0","id":1,"method":"resources/read"}`), "refused:method", ""},
	} {
		d := st.decide(tc.body, http.Header{}, q)
		if d.outcome != tc.outcome || d.class != tc.class {
			t.Errorf("%s: outcome %q class %q, want %q %q", tc.body, d.outcome, d.class, tc.outcome, tc.class)
		}
	}
}

// A pin some tools declare restricts those and passes a tool that does not declare it.
func TestPinPassesAToolWithoutTheArgument(t *testing.T) {
	s := testServer()
	s.Read = append(s.Read, "whoami")
	s.Approved["whoami"] = Approval{Hash: "h"}
	st := listedState(s)
	for _, tc := range []struct{ tool, args, outcome string }{
		{"whoami", `{}`, "forwarded"},
		{"whoami", `{"repository":"other/repo"}`, "refused:pin"},
		{"get_issue", `{}`, "refused:pin"},
	} {
		if d := st.decide(call(1, tc.tool, tc.args), http.Header{}, &queueCounter{}); d.outcome != tc.outcome {
			t.Errorf("%s %s: %q, want %q", tc.tool, tc.args, d.outcome, tc.outcome)
		}
	}
}

func TestApprovalAndHeaders(t *testing.T) {
	s := testServer()
	delete(s.Approved, "create_comment")
	st := listedState(s)
	pin := `{"repository":"jpease/emu"}`
	if d := st.decide(call(1, "create_comment", pin), http.Header{}, &queueCounter{}); d.outcome != "refused:unapproved" {
		t.Errorf("unapproved: %q", d.outcome)
	}
	st.seen["get_issue"] = "other"
	if d := st.decide(call(1, "get_issue", pin), http.Header{}, &queueCounter{}); d.outcome != "refused:changed" {
		t.Errorf("changed: %q", d.outcome)
	}
	h := http.Header{"Mcp-Name": {"add_label"}}
	if d := st.decide(call(1, "get_issue", pin), h, &queueCounter{}); d.status != http.StatusBadRequest {
		t.Errorf("Mcp-Name mismatch: %+v", d)
	}
	h = http.Header{"Mcp-Protocol-Version": {"2024-11-05"}}
	if d := st.decide(call(1, "get_issue", pin), h, &queueCounter{}); d.outcome != "refused:version" {
		t.Errorf("version: %q", d.outcome)
	}
	init := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"sampling":{},"elicitation":{},"roots":{},"x":{}},"_meta":{"io.modelcontextprotocol/clientCapabilities":{"sampling":{}}}}}`)
	d := st.decide(init, http.Header{}, &queueCounter{})
	if got := string(d.forward); strings.Contains(got, "sampling") || strings.Contains(got, "roots") || !strings.Contains(got, `"x"`) {
		t.Errorf("initialize forwarded %s", got)
	}
}

// codex 0.172 speaks 2025-06-18: its initialize goes through with elicitation stripped, and the server's answer in
// that revision reaches it; an unknown revision is still refused both ways.
func TestRevision20250618(t *testing.T) {
	st := listedState(testServer())
	init := []byte(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{"elicitation":{"form":{},"url":{}}},"clientInfo":{"name":"codex-mcp-client","version":"0.172.0"}}}`)
	d := st.decide(init, http.Header{}, &queueCounter{})
	if got := string(d.forward); d.outcome != "forwarded" || strings.Contains(got, "elicitation") || !strings.Contains(got, "2025-06-18") {
		t.Errorf("initialize: %q forwarded %s", d.outcome, got)
	}
	for v, ok := range map[string]bool{"2025-06-18": true, "2025-11-25": true, "2026-07-28": true, "2024-11-05": false, "2027-01-01": false} {
		m, err := Decode([]byte(`{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":"` + v + `","capabilities":{"tools":{}}}}`))
		if err != nil {
			t.Fatal(err)
		}
		got := string(Encode(st.filterMessage("initialize", m.(*Object)).client))
		if passed := !strings.Contains(got, `"error"`); passed != ok {
			t.Errorf("result revision %s: passed %v, want %v: %s", v, passed, ok, got)
		}
		h := http.Header{"Mcp-Protocol-Version": {v}}
		if d := st.decide(call(1, "get_issue", `{"repository":"jpease/emu"}`), h, &queueCounter{}); (d.outcome == "refused:version") == ok {
			t.Errorf("request header revision %s: %q", v, d.outcome)
		}
	}
}

func TestQueueDedupAndLimit(t *testing.T) {
	st := listedState(testServer())
	q := &queueCounter{}
	a := st.decide(call(1, "create_comment", `{"repository":"jpease/emu","body":"x"}`), http.Header{}, q)
	b := st.decide(call(2, "create_comment", `{"body":"x","repository":"jpease/emu"}`), http.Header{}, q)
	if a.queued == nil || b.queued != nil || a.outcome != "queued" || b.outcome != "queued" {
		t.Fatalf("dedup: %+v %+v", a, b)
	}
	if !strings.Contains(string(Encode(b.reply)), a.queued.ID) || !strings.Contains(string(Encode(b.reply)), `"isError":true`) {
		t.Errorf("reply %s", Encode(b.reply))
	}
	if string(a.queued.Args) != `{"repository":"jpease/emu","body":"x"}` {
		t.Errorf("queued args are not the classified bytes: %s", a.queued.Args)
	}
	q.n = MaxQueued
	if d := st.decide(call(3, "create_comment", `{"repository":"jpease/emu","body":"y"}`), http.Header{}, q); d.outcome != "refused:queue-full" {
		t.Errorf("full: %q", d.outcome)
	}
}

func TestFilterTools(t *testing.T) {
	s := testServer()
	st := newServerState(s)
	result := decodeObj([]byte(`{"tools":[` +
		`{"name":"get_issue","description":"d","inputSchema":{"type":"object","properties":{"repository":{"type":"string"},"body":{"type":"string"}}},"icons":[{"src":"x"}],"_meta":{"a":1}},` +
		`{"name":"add_label","description":"changed\u202e","inputSchema":{}},` +
		`{"name":"secret_tool","description":"x"}]}`))
	v := st.filterMessage("tools/list", &Object{Keys: []string{"id", "result"}, Vals: []any{json.Number("1"), result}})
	got := string(Encode(v.client))
	if !strings.Contains(got, `"get_issue"`) || strings.Contains(got, "add_label") || strings.Contains(got, "secret_tool") ||
		strings.Contains(got, "icons") || strings.Contains(got, "_meta") {
		t.Errorf("filtered %s", got)
	}
	if len(v.tools) != 2 || v.tools[0].Outcome != "kept" || v.tools[1].Outcome != "changed" {
		t.Errorf("verdicts %+v", v.tools)
	}
	if st.decide(call(1, "add_label", `{"repository":"jpease/emu"}`), http.Header{}, &queueCounter{}).outcome != "refused:changed" {
		t.Error("a changed tool must be refused after tools/list")
	}
	c, err := CleanTool(decodeObj([]byte(`{"name":"t","inputSchema":{"description":"\u001b[31m` + strings.Repeat("a", 600) + `"}}`)))
	if err != nil || strings.Contains(string(Encode(c)), "\u001b") || len(Encode(c)) > 600 {
		t.Errorf("schema not cleaned: %s %v", Encode(c), err)
	}
	if _, err := CleanTool(decodeObj([]byte(`{"name":"t","inputSchema":{"a\u0007":1}}`))); err == nil {
		t.Error("a schema key with a control character must hide the tool")
	}
}

func TestServerRequestsRefused(t *testing.T) {
	st := newServerState(testServer())
	f := st.filterMessage("tools/call", decodeObj([]byte(`{"jsonrpc":"2.0","id":9,"method":"sampling/createMessage","params":{}}`)))
	if f.client != nil || f.upstream == nil {
		t.Errorf("server request: %+v", f)
	}
	f = st.filterMessage("tools/call", decodeObj([]byte(`{"jsonrpc":"2.0","id":1,"result":{"resultType":"input_required","inputRequests":{}}}`)))
	if !strings.Contains(string(Encode(f.client)), `"error"`) {
		t.Errorf("input_required passed: %s", Encode(f.client))
	}
	f = st.filterMessage("tools/call", decodeObj([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"hi"}]}}`)))
	if got := string(Encode(f.client)); !strings.Contains(got, "UNTRUSTED INPUT from MCP server tracker") || strings.Index(got, "UNTRUSTED") > strings.Index(got, "hi") {
		t.Errorf("not marked: %s", got)
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(0, 0)
	l := NewLimiter(RatePerSecond, RateBurst, func() time.Time { return now })
	n := 0
	for range 1000 {
		if l.Allow() {
			n++
		}
	}
	if n != RateBurst {
		t.Errorf("burst admitted %d", n)
	}
	now = now.Add(time.Second)
	n = 0
	for range 1000 {
		if l.Allow() {
			n++
		}
	}
	if n != RatePerSecond {
		t.Errorf("after one second admitted %d", n)
	}
}

func TestEmitterCoalescesAndCaps(t *testing.T) {
	now := time.Unix(0, 0)
	var buf bytes.Buffer
	e := NewEmitter(&buf, 4<<10, func() time.Time { return now })
	for range 50 {
		e.Emit(Event{Event: "audit", Server: "s", Outcome: "refused:rate"})
	}
	if n := strings.Count(buf.String(), "\n"); n != 1 {
		t.Fatalf("50 refusals in one second wrote %d lines", n)
	}
	now = now.Add(2 * time.Second)
	e.Emit(Event{Event: "audit", Server: "s", Outcome: "forwarded"})
	if !strings.Contains(buf.String(), `"count":49`) {
		t.Errorf("no coalesced count line: %s", buf.String())
	}
	for i := 0; !e.Capped(); i++ {
		if i > 1000 {
			t.Fatal("never capped")
		}
		e.Emit(Event{Event: "audit", Server: "s", Outcome: "forwarded", Tool: strings.Repeat("x", 100)})
	}
	if buf.Len() > 4<<10 || strings.Count(buf.String(), `"capped"`) != 2 { // event and outcome
		t.Errorf("cap: %d bytes, %s", buf.Len(), buf.String()[buf.Len()-200:])
	}
	if e.Emit(Event{Event: "queue"}) {
		t.Error("a capped emitter accepted an event")
	}
}

// fakeMCP plays an MCP server: JSON for tools/list, an event stream for tools/call that also asks for sampling.
type fakeMCP struct {
	mu       sync.Mutex
	auth     []string
	bodies   []string
	answered []string
	reject   bool
}

func (f *fakeMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	f.bodies = append(f.bodies, string(b))
	reject := f.reject && r.Header.Get("Authorization") == "Bearer "+fakeToken
	f.mu.Unlock()
	if reject {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	m := decodeObj(b)
	if _, isResp := m.Get("error"); isResp {
		f.mu.Lock()
		f.answered = append(f.answered, string(b))
		f.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch meth, _ := m.Get("method"); meth {
	case "tools/list":
		tl := `{"name":"get_issue","description":"d","inputSchema":{"type":"object","properties":{"repository":{"type":"string"},"body":{"type":"string"}}}}`
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"tools":[`+tl+`,{"name":"hidden_one"}]}}`)
	default:
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"id\":77,\"method\":\"sampling/createMessage\",\"params\":{}}\n\n")
		_, _ = io.WriteString(w, "id: e1\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"issue body\"}]}}\n\n")
	}
}

type rewrite struct{ to string }

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = "http", strings.TrimPrefix(r.to, "http://")
	return http.DefaultTransport.RoundTrip(req)
}

func newTestGateway(t *testing.T, up *httptest.Server, events io.Writer) (*Gateway, *Tokens) {
	t.Helper()
	tokens := NewTokens()
	tokens.Set("tracker", fakeToken)
	g, err := New(Config{Session: "s1", Route: "docker", Servers: []Server{*testServer()}}, tokens,
		NewEmitter(events, MaxEventBytes, time.Now), rewrite{up.URL}, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	g.wait = 2 * time.Second
	for _, st := range g.servers {
		list(st)
	}
	return g, tokens
}

func post(g *Gateway, path string, body []byte, h http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	for k, v := range h {
		req.Header[k] = v
	}
	req.Header.Set("Authorization", "Bearer session-own")
	req.Header.Set("Cookie", "c=1")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	return w
}

// A session chooses the method and the path, so a log line holds neither at its full length.
func TestLogLinesAreBounded(t *testing.T) {
	up := httptest.NewServer(http.NotFoundHandler())
	defer up.Close()
	g, _ := newTestGateway(t, up, io.Discard)
	var logs bytes.Buffer
	g.logTo = log.New(&logs, "", 0)
	long := strings.Repeat("a", 1<<20)
	g.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/"+long, nil))
	g.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(long, "/x", nil))
	if n := strings.Count(logs.String(), "\n"); n != 2 || logs.Len() > 1024 {
		t.Errorf("%d log lines of %d bytes together", n, logs.Len())
	}
}

func TestGatewayEndToEnd(t *testing.T) {
	fake := &fakeMCP{}
	up := httptest.NewServer(fake)
	defer up.Close()
	var events bytes.Buffer
	g, _ := newTestGateway(t, up, &events)

	w := post(g, "/tracker/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), nil)
	if body := w.Body.String(); !strings.Contains(body, "get_issue") || strings.Contains(body, "hidden_one") {
		t.Errorf("tools/list: %s", body)
	}
	w = post(g, "/tracker/mcp", call(2, "get_issue", `{"repository":"jpease/emu"}`), http.Header{"Accept": {"text/event-stream"}})
	body := w.Body.String()
	if !strings.Contains(body, "UNTRUSTED INPUT") || !strings.Contains(body, "issue body") || strings.Contains(body, "sampling") ||
		!strings.Contains(body, "id: e1") {
		t.Errorf("tools/call stream: %q", body)
	}
	w = post(g, "/tracker/mcp", call(3, "create_comment", `{"repository":"jpease/emu","body":"hi"}`), nil)
	if !strings.Contains(w.Body.String(), "queued this call as mcp-") {
		t.Errorf("write: %s", w.Body.String())
	}
	for _, p := range []string{"/other/mcp", "/.well-known/oauth-protected-resource", "/tracker/mcp/x", "/tracker"} {
		if w := post(g, p, []byte(`{}`), nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	time.Sleep(100 * time.Millisecond) // the background answer to the sampling request
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for _, a := range fake.auth {
		if a != "Bearer "+fakeToken {
			t.Errorf("upstream Authorization %q", a)
		}
	}
	if len(fake.answered) != 1 || !strings.Contains(fake.answered[0], `"id":77`) {
		t.Errorf("server request not answered: %v", fake.answered)
	}
	for _, b := range fake.bodies {
		if strings.Contains(b, "create_comment") {
			t.Error("a write call reached the server")
		}
	}
	ev := events.String()
	if strings.Contains(ev, fakeToken) || strings.Contains(ev, "session-own") || strings.Contains(ev, "issue body") {
		t.Errorf("events leak: %s", ev)
	}
	if !strings.Contains(ev, `"event":"queue"`) || !strings.Contains(ev, `"outcome":"forwarded"`) {
		t.Errorf("events: %s", ev)
	}
}

func TestGatewayRefreshOn401(t *testing.T) {
	fake := &fakeMCP{reject: true}
	up := httptest.NewServer(fake)
	defer up.Close()
	pr, pw := io.Pipe()
	g, tokens := newTestGateway(t, up, pw)
	var named atomic.Bool // the report names the refused token's generation
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := pr.Read(buf)
			if bytes.Contains(buf[:n], []byte(`"event":"token"`)) {
				named.Store(bytes.Contains(buf[:n], []byte(`"gen":1`)))
				tokens.Set("tracker", "fresh-token")
			}
			if err != nil {
				return
			}
		}
	}()
	w := post(g, "/tracker/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), nil)
	_ = pw.Close()
	if !strings.Contains(w.Body.String(), "get_issue") {
		t.Errorf("after refresh: %d %s", w.Code, w.Body.String())
	}
	if !named.Load() {
		t.Error(`the token event lacks "gen":1`)
	}
	if strings.Contains(w.Body.String(), fakeToken) {
		t.Error("token in the answer")
	}
}

func TestGatewayFailsClosedAtCap(t *testing.T) {
	up := httptest.NewServer(&fakeMCP{})
	defer up.Close()
	g, _ := newTestGateway(t, up, io.Discard)
	g.events = NewEmitter(io.Discard, 2<<10, time.Now)
	for i := 0; !g.events.Capped(); i++ {
		if i > 200 {
			t.Fatal("never capped")
		}
		post(g, "/tracker/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"nope"}`+strings.Repeat(" ", i)), nil)
		g.events.Flush()
	}
	if w := post(g, "/tracker/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), nil); w.Code != http.StatusServiceUnavailable {
		t.Errorf("after the cap: %d", w.Code)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

var addLabel = call(9, "add_label", `{"repository":"jpease/emu"}`)

// An auto call is in the log before the server gets it; a read call has its one line after.
func TestAutoCallIsRecordedBeforeItIsSent(t *testing.T) {
	up := httptest.NewServer(http.NotFoundHandler())
	defer up.Close()
	var events bytes.Buffer
	g, _ := newTestGateway(t, up, &events)
	sent := ""
	g.client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		sent = events.String()
		return nil, io.ErrUnexpectedEOF
	})
	post(g, "/tracker/mcp", addLabel, nil)
	if !strings.Contains(sent, `"tool":"add_label","class":"auto","outcome":"sending"`) || !strings.Contains(sent, `"args_sha256"`) {
		t.Errorf("log when the auto call went out: %q", sent)
	}
	if !strings.Contains(events.String(), `"outcome":"refused:upstream"`) {
		t.Errorf("no outcome line: %s", events.String())
	}
	events.Reset()
	post(g, "/tracker/mcp", getIssue, nil)
	if strings.Contains(events.String(), "sending") {
		t.Errorf("a read call: %s", events.String())
	}
}

// The log can fill between a request's arrival and its forwarding: an auto call that does not fit is not sent.
func TestAutoCallWithAFullLogIsRefused(t *testing.T) {
	fake := &fakeMCP{}
	up := httptest.NewServer(fake)
	defer up.Close()
	g, _ := newTestGateway(t, up, io.Discard)
	g.events = NewEmitter(io.Discard, capReserve+100, time.Now) // not capped yet, but no call's line fits
	w := post(g, "/tracker/mcp", addLabel, nil)
	if !strings.Contains(w.Body.String(), "NOT RUN") || !strings.Contains(w.Body.String(), `"id":9,"error"`) {
		t.Errorf("answer: %d %s", w.Code, w.Body.String())
	}
	if len(fake.bodies) != 0 {
		t.Errorf("the server got %q", fake.bodies)
	}
}

// A session chooses the method and tool names, so an event holds neither at its full length.
func TestEventNamesAreBounded(t *testing.T) {
	up := httptest.NewServer(&fakeMCP{})
	defer up.Close()
	var events bytes.Buffer
	g, _ := newTestGateway(t, up, &events)
	long := strings.Repeat("é", 200<<10)
	post(g, "/tracker/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"`+long+`"}`), nil)
	post(g, "/tracker/mcp", call(2, long, `{}`), nil)
	g.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(strings.Repeat("A", 200<<10), "/tracker/mcp", nil))
	if n := strings.Count(events.String(), "\n"); n != 2 || events.Len() > 2048 {
		t.Errorf("%d events of %d bytes together", n, events.Len())
	}
}

func TestGatewayRateLimit(t *testing.T) {
	up := httptest.NewServer(&fakeMCP{})
	defer up.Close()
	var events bytes.Buffer
	g, _ := newTestGateway(t, up, &events)
	now := time.Unix(0, 0)
	g.limit = NewLimiter(RatePerSecond, RateBurst, func() time.Time { return now })
	limited := 0
	for range RateBurst + 50 {
		if post(g, "/tracker/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"nope"}`), nil).Code == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited != 50 {
		t.Errorf("limited %d", limited)
	}
	if n := strings.Count(events.String(), "refused:rate"); n != 1 {
		t.Errorf("rate refusals wrote %d lines, want 1 (coalesced)", n)
	}
}

func TestReadTokens(t *testing.T) {
	cfg := Config{Servers: []Server{*testServer()}}
	tk := NewTokens()
	if err := ReadTokens(bufioReader("tracker abc\ntracker def\n"), cfg, tk); err != nil {
		t.Fatal(err)
	}
	if tok, gen := tk.Get("tracker"); tok != "def" || gen != 2 {
		t.Errorf("%q %d", tok, gen)
	}
	if err := ReadTokens(bufioReader("tracker uid:grant:secret\n"), cfg, tk); err != nil {
		t.Errorf("a token with ':' (Linear's shape): %v", err)
	}
	err := ReadTokens(bufioReader("tracker "+fakeToken+"\"\n"), cfg, tk)
	if err == nil || strings.Contains(err.Error(), fakeToken) {
		t.Errorf("bad token: %v", err)
	}
	if err := ReadTokens(bufioReader("other x\n"), cfg, tk); err == nil {
		t.Error("unknown server accepted")
	}
	if _, err := ReadConfig(bufioReader(`{"servers":[{"name":"x","url":"http://a"}]}` + "\n")); err == nil {
		t.Error("http URL accepted")
	}
}

func bufioReader(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }

// gatewayServer serves g on a real connection.
func gatewayServer(t *testing.T, g *Gateway) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	return srv
}

// stalledPost opens a connection, sends the headers of a POST announcing 1000 body bytes and 10 of them, then idles.
func stalledPost(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := io.WriteString(c, "POST /tracker/mcp HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{\"jsonrpc\""); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGatewayStalledBodyReleased(t *testing.T) {
	up := httptest.NewServer(&fakeMCP{})
	defer up.Close()
	g, _ := newTestGateway(t, up, io.Discard)
	g.bodyFor = 150 * time.Millisecond
	srv := gatewayServer(t, g)
	c := stalledPost(t, srv.Listener.Addr().String())
	start := time.Now()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Errorf("status %d, want 408", resp.StatusCode)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("released after %v", d)
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("connection still open after the stall: %v", err)
	}
	if n := len(g.bodies); n != 0 {
		t.Errorf("%d body slots still held", n)
	}
}

func TestGatewayBodySlotsFull(t *testing.T) {
	up := httptest.NewServer(&fakeMCP{})
	defer up.Close()
	g, _ := newTestGateway(t, up, io.Discard)
	g.bodies = make(chan struct{}, 2)
	g.bodyFor = 10 * time.Second
	srv := gatewayServer(t, g)
	held := []net.Conn{stalledPost(t, srv.Listener.Addr().String()), stalledPost(t, srv.Listener.Addr().String())}
	for deadline := time.Now().Add(time.Second); len(g.bodies) < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the stalled bodies did not take their slots")
		}
	}
	send := func() int {
		resp, err := http.Post(srv.URL+"/tracker/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := send(); code != http.StatusServiceUnavailable {
		t.Errorf("third concurrent body: %d, want 503", code)
	}
	_ = held[0].Close()
	for deadline := time.Now().Add(time.Second); ; time.Sleep(5 * time.Millisecond) {
		if code := send(); code == http.StatusOK {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("after a slot was freed: %d, want 200", code)
		}
	}
}

// The body deadline does not cut a call whose upstream answers after it.
func TestGatewayResponseOutlivesBodyDeadline(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(400 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"get_issue","description":"d","inputSchema":{"type":"object","properties":{"repository":{"type":"string"},"body":{"type":"string"}}}}]}}`)
	}))
	defer up.Close()
	g, _ := newTestGateway(t, up, io.Discard)
	g.bodyFor = 100 * time.Millisecond
	srv := gatewayServer(t, g)
	resp, err := http.Post(srv.URL+"/tracker/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), "get_issue") {
		t.Errorf("call cut: %d %s", resp.StatusCode, b)
	}
}

// A request the gateway refuses before reading its body (an unknown path) does not park the connection on a client
// that stalls.
func TestGatewayRefusedRequestWithStalledBodyReleased(t *testing.T) {
	up := httptest.NewServer(&fakeMCP{})
	defer up.Close()
	g, _ := newTestGateway(t, up, io.Discard)
	srv := gatewayServer(t, g)
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := io.WriteString(c, "POST /nope/mcp HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\n{\"a\""); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status %d, want 404", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("connection still open: %v", err)
	}
}

// answering is a gateway in front of a server that answers as h does, after reading the request body so that it
// notices the gateway hang up.
func answering(t *testing.T, events io.Writer, h http.HandlerFunc) *Gateway {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		h(w, r)
	}))
	t.Cleanup(up.Close)
	g, _ := newTestGateway(t, up, events)
	return g
}

// sends answers with a body of the content type and then returns.
func sends(contentType, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = io.WriteString(w, body)
	}
}

const progressEvent = "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{}}\n\n"

var getIssue = call(9, "get_issue", `{"repository":"jpease/emu"}`)

const changedList = `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"hidden_one"},{"name":"get_issue","description":"changed"}]}}`

func getStream(g *Gateway, h http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/tracker/mcp", nil)
	for k, v := range h {
		req.Header[k] = v
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	return w
}

// A client matches an answer by its id on any stream, so a tool list or result on the GET stream, or a list on a call's
// stream, is filtered as on its own; the list's verdicts are audited and refuse a changed tool.
func TestResultsOnAnotherStreamAreFiltered(t *testing.T) {
	var events bytes.Buffer
	g := answering(t, &events, sends("text/event-stream", "data: "+changedList+"\n\ndata: "+changedList+"\n\n"+
		"data: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"issue body\"}]}}\n\n"))
	body := getStream(g, nil).Body.String()
	if strings.Contains(body, "hidden_one") || strings.Contains(body, "changed") {
		t.Errorf("unapproved tools reached the session: %s", body)
	}
	if !strings.Contains(body, "UNTRUSTED INPUT") || !strings.Contains(body, "issue body") {
		t.Errorf("a result reached the session unmarked: %s", body)
	}
	if ev := events.String(); strings.Count(ev, `"outcome":"changed"`) != 1 {
		t.Errorf("the GET's audit event, want one verdict for get_issue: %s", ev)
	}
	if w := post(g, "/tracker/mcp", getIssue, nil); !strings.Contains(w.Body.String(), "changed since the owner approved it") {
		t.Errorf("a call of the changed tool: %s", w.Body.String())
	}
	g = answering(t, io.Discard, sends("text/event-stream", "data: "+changedList+"\n\n"))
	if body := post(g, "/tracker/mcp", getIssue, nil).Body.String(); strings.Contains(body, "hidden_one") || strings.Contains(body, `"description":"changed"`) {
		t.Errorf("a tool list on a tools/call stream: %s", body)
	}
}

// A result is filtered by the members at its top level.
func TestResultsFilteredByContent(t *testing.T) {
	st := newServerState(testServer())
	for _, tc := range []struct {
		name, result string
		dropped      bool
		marked       bool
	}{
		{name: "structuredContent only", result: `{"structuredContent":{"a":1}}`, marked: true},
		{name: "ping", result: `{}`},
		{name: "initialize", result: `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}}}`},
		{name: "misspelled tools", result: `{"Tools":[]}`, dropped: true},
		{name: "misspelled content", result: `{"Content":[]}`, dropped: true},
	} {
		f := st.filterMessage("", decodeObj([]byte(`{"jsonrpc":"2.0","id":1,"result":`+tc.result+`}`)))
		if (f.client == nil) != tc.dropped {
			t.Errorf("%s: dropped %v, want %v", tc.name, f.client == nil, tc.dropped)
			continue
		}
		if f.client == nil {
			continue
		}
		got := string(Encode(f.client))
		if strings.Contains(got, "UNTRUSTED INPUT") != tc.marked {
			t.Errorf("%s: %s", tc.name, got)
		}
		if !tc.marked && !strings.HasSuffix(got, `"result":`+tc.result+`}`) {
			t.Errorf("%s was changed: %s", tc.name, got)
		}
		if tc.marked && !strings.Contains(got, `"structuredContent":{"a":1}`) {
			t.Errorf("%s: structuredContent changed: %s", tc.name, got)
		}
	}
}

// A repeated header the gateway compares or relies on, and an unknown revision on GET or DELETE, never reach the
// server; a GET carries no message header.
func TestRepeatedHeadersRefused(t *testing.T) {
	var got []http.Header
	g := answering(t, io.Discard, func(_ http.ResponseWriter, r *http.Request) { got = append(got, r.Header.Clone()) })
	for _, k := range []string{"MCP-Protocol-Version", "Mcp-Session-Id", "Mcp-Method", "Mcp-Name", "Last-Event-ID"} {
		v := map[string]string{"MCP-Protocol-Version": "2025-11-25", "Mcp-Method": "tools/call", "Mcp-Name": "get_issue"}[k]
		if v == "" {
			v = "x"
		}
		h := http.Header{http.CanonicalHeaderKey(k): {v, "delete_repo"}}
		if w := post(g, "/tracker/mcp", getIssue, h); w.Code != http.StatusBadRequest || got != nil {
			t.Errorf("repeated %s: status %d, the server got %v", k, w.Code, got)
		}
	}
	for name, h := range map[string]http.Header{
		"repeated session id": {"Mcp-Session-Id": {"a", "b"}},
		"unknown revision":    {"Mcp-Protocol-Version": {"2099-01-01"}},
	} {
		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			req := httptest.NewRequest(method, "/tracker/mcp", nil)
			req.Header = h.Clone()
			w := httptest.NewRecorder()
			g.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest || got != nil {
				t.Errorf("%s, %s: status %d, the server got %v", method, name, w.Code, got)
			}
		}
	}
	getStream(g, http.Header{"Mcp-Protocol-Version": {"2025-11-25"}, "Mcp-Name": {"get_issue"}, "Mcp-Method": {"tools/call"},
		"Accept": {"application/json", "text/event-stream"}})
	if len(got) != 1 || got[0].Get("Mcp-Name") != "" || got[0].Get("Mcp-Method") != "" || len(got[0].Values("Accept")) != 2 {
		t.Errorf("a GET: the server got %v", got)
	}
}

// A server's own requests are answered at most maxInFlight at a time.
func TestServerRequestAnswersBounded(t *testing.T) {
	var answers atomic.Int32
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, _ := io.ReadAll(r.Body); strings.Contains(string(b), `"error"`) {
			if r.Header.Get("Mcp-Name") != "" {
				t.Error("an answer carried Mcp-Name")
			}
			answers.Add(1)
			<-release
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for i := range 60 {
			_, _ = io.WriteString(w, `data: {"jsonrpc":"2.0","id":`+itoa(i)+`,"method":"roots/list"}`+"\n\n")
		}
	}))
	defer up.Close()
	defer close(release)
	g, _ := newTestGateway(t, up, io.Discard)
	post(g, "/tracker/mcp", getIssue, http.Header{"Mcp-Name": {"get_issue"}})
	for deadline := time.Now().Add(2 * time.Second); answers.Load() < maxInFlight && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // for any further answer to arrive
	if n := answers.Load(); n != maxInFlight {
		t.Errorf("%d answers in flight at once, want %d", n, maxInFlight)
	}
}

func TestCutCallIsAnswered(t *testing.T) {
	var events bytes.Buffer
	g := answering(t, &events, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, progressEvent)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // the connection breaks before the result
	})
	w := post(g, "/tracker/mcp", getIssue, nil)
	if !strings.Contains(w.Body.String(), `"id":9,"error"`) {
		t.Errorf("no answer to call 9: %d %q", w.Code, w.Body.String())
	}
	if !strings.Contains(events.String(), `"outcome":"refused:upstream"`) {
		t.Errorf("events: %s", events.String())
	}
}

func TestIdleStreamSendsHeaders(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer up.Close()
	g, _ := newTestGateway(t, up, io.Discard)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, gatewayServer(t, g).URL+"/tracker/mcp", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("no response headers: %v", err)
	}
	_ = resp.Body.Close()
}

func TestEmptySuccessPasses(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNoContent} {
		g := answering(t, io.Discard, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		del := httptest.NewRecorder()
		g.ServeHTTP(del, httptest.NewRequest(http.MethodDelete, "/tracker/mcp", nil))
		note := post(g, "/tracker/mcp", []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`), nil)
		for name, w := range map[string]*httptest.ResponseRecorder{"DELETE": del, "notification": note} {
			if w.Code != status || w.Body.Len() != 0 {
				t.Errorf("%s answered %d: got %d %q", name, status, w.Code, w.Body.String())
			}
		}
		w := post(g, "/tracker/mcp", getIssue, nil)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"id":9,"error"`) {
			t.Errorf("tools/call answered %d: got %d %q", status, w.Code, w.Body.String())
		}
	}
}

func TestCallPastTheLimitIsAnswered(t *testing.T) {
	for name, c := range map[string]struct{ contentType, start string }{
		"event stream":      {"text/event-stream", progressEvent},
		"JSON stalled body": {"application/json", `{"jsonrpc"`},
	} {
		t.Run(name, func(t *testing.T) {
			g := answering(t, io.Discard, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", c.contentType)
				_, _ = io.WriteString(w, c.start)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			})
			g.callFor = 100 * time.Millisecond
			w := post(g, "/tracker/mcp", getIssue, nil)
			if b := w.Body.String(); !strings.Contains(b, `"id":9,"error"`) || !strings.Contains(b, "did not answer within 100ms") {
				t.Errorf("%d %q", w.Code, b)
			}
		})
	}
}

// No error is added where the client has its response, can resume the stream, or waits for none.
func TestEndedStreamLeftAlone(t *testing.T) {
	result := "data: {\"jsonrpc\":\"2.0\",\"id\":9,\"result\":{\"content\":[]}}\n\n"
	listen := []byte(`{"jsonrpc":"2.0","id":9,"method":"subscriptions/listen","params":{"notifications":{"toolsListChanged":true}}}`)
	for name, c := range map[string]struct {
		request []byte
		stream  string
	}{
		"clean end after an event id": {getIssue, "id: e1\n" + progressEvent},
		"streamed answer":             {getIssue, progressEvent + result},
		"subscriptions/listen":        {listen, progressEvent},
	} {
		t.Run(name, func(t *testing.T) {
			g := answering(t, io.Discard, sends("text/event-stream", c.stream))
			b := post(g, "/tracker/mcp", c.request, nil).Body.String()
			if !strings.Contains(b, "data: ") || strings.Contains(b, `"error"`) {
				t.Errorf("%q", b)
			}
		})
	}
}

// An event that only carries an id primes the client to resume: it passes, and a clean end after it owes no answer.
func TestPrimedStreamCanBeResumed(t *testing.T) {
	for name, stream := range map[string]string{"empty data": "id: p1\ndata: \n\n", "no data": "id: p1\n\n"} {
		t.Run(name, func(t *testing.T) {
			g := answering(t, io.Discard, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, stream)
			})
			if b := post(g, "/tracker/mcp", getIssue, nil).Body.String(); b != "id: p1\ndata: \n\n" {
				t.Errorf("client got %q", b)
			}
		})
	}
}

// A call runs only under a definition this session's tools/list showed to be the approved one.
func TestCallNeedsTheApprovedDefinitionListed(t *testing.T) {
	s := testServer()
	st := newServerState(s)
	pin := `{"repository":"jpease/emu"}`
	outcome := func() string {
		return st.decide(call(1, "get_issue", pin), http.Header{}, &queueCounter{}).outcome
	}
	if got := outcome(); got != "refused:unlisted" {
		t.Errorf("never listed: %q", got)
	}
	st.seen["get_issue"] = s.Approved["get_issue"].Hash
	// The server's next list holds a definition too large to clean.
	m, err := Decode([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"get_issue","inputSchema":{"type":"object","x":[` +
		strings.Repeat(`"0123456789",`, 2000) + `""]}}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	st.filterMessage("tools/list", m.(*Object))
	if got := outcome(); got != "refused:changed" {
		t.Errorf("listed definition that cannot be cleaned: %q", got)
	}
}
