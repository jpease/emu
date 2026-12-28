package keyproxy

import (
	"bufio"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// gatedServer serves the Anthropic route through g on a real connection, answering upstream calls with rt.
func gatedServer(t *testing.T, g *bodyGate, rt http.RoundTripper) *httptest.Server {
	t.Helper()
	r := routes[Anthropic]
	up, err := url.Parse(r.upstream)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(newGatedHandler(r, up, heldKey, rt, log.New(io.Discard, "", 0), g))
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
	if _, err := io.WriteString(c, "POST /v1/messages HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{\"a\":\"bbbb"); err != nil {
		t.Fatal(err)
	}
	return c
}

// A body that stalls is released after the deadline: the client gets 408 and the connection closes.
func TestStalledBodyReleased(t *testing.T) {
	g := newBodyGate(1, 150*time.Millisecond, maxHeld)
	srv := gatedServer(t, g, &recorder{})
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
	if n := len(g.slots); n != 0 {
		t.Errorf("%d body slots still held", n)
	}
}

// With every slot held by a stalled body the next body gets 503, and a freed slot serves again.
func TestBodySlotsFull(t *testing.T) {
	g := newBodyGate(2, 10*time.Second, maxHeld)
	srv := gatedServer(t, g, &recorder{})
	held := []net.Conn{stalledPost(t, srv.Listener.Addr().String()), stalledPost(t, srv.Listener.Addr().String())}
	for deadline := time.Now().Add(time.Second); len(g.slots) < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the stalled bodies did not take their slots")
		}
	}
	send := func() int {
		resp, err := http.Post(srv.URL+"/v1/messages", "application/json", strings.NewReader("{}"))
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

// waitHeld waits until g holds n bytes.
func waitHeld(t *testing.T, g *bodyGate, n int64) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); g.held.Load() != n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d bytes held, want %d", g.held.Load(), n)
		}
	}
}

// Bodies count against the budget from before they are read: one that does not fit gets 503 and may be sent again, and
// a client that goes away frees its part. A body without a length counts for the most it can take.
func TestHeldBodiesAreBounded(t *testing.T) {
	g := newBodyGate(maxBodies, 10*time.Second, 1500)
	srv := gatedServer(t, g, &recorder{})
	c := stalledPost(t, srv.Listener.Addr().String()) // announces 1000 bytes
	waitHeld(t, g, 1000)
	send := func(body io.Reader) *http.Response {
		t.Helper()
		resp, err := http.Post(srv.URL+"/v1/messages", "application/json", body)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp
	}
	body := `{"x":"` + strings.Repeat("a", 600) + `"}`
	if resp := send(strings.NewReader(body)); resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Errorf("a body over the budget: status %d, headers %v", resp.StatusCode, resp.Header)
	}
	if resp := send(strings.NewReader("{}")); resp.StatusCode != http.StatusOK {
		t.Errorf("a body that fits beside the stalled one: status %d", resp.StatusCode)
	}
	_ = c.Close()
	waitHeld(t, g, 0)
	if resp := send(strings.NewReader(body)); resp.StatusCode != http.StatusOK {
		t.Errorf("after the stalled client left: status %d", resp.StatusCode)
	}
	if resp := send(io.MultiReader(strings.NewReader("{}"))); resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("a body without a length: status %d, want 503", resp.StatusCode)
	}
	waitHeld(t, g, 0)
}

// Whatever becomes of a request, its body is freed; one that was sent is freed while its response still streams.
func TestBodiesAreFreed(t *testing.T) {
	g := newBodyGate(maxBodies, 10*time.Second, maxHeld)
	inUpstream, answer := make(chan int64, 1), make(chan struct{})
	rt := roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("User-Agent") == "fail" {
			return nil, io.ErrUnexpectedEOF // the body unread and unclosed
		}
		inUpstream <- g.held.Load()
		if b, err := io.ReadAll(req.Body); err != nil || string(b) != `{"a":"bcd"}` {
			t.Errorf("upstream got %q, %v", b, err)
		}
		pr, pw := io.Pipe()
		go func() { <-answer; _ = pw.Close() }()
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: pr, Request: req}, nil
	})
	srv := gatedServer(t, g, rt)
	do := func(method, path, agent string, body io.Reader) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("User-Agent", agent)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	for _, body := range []io.Reader{strings.NewReader(`{"a":"bcd"}`), io.MultiReader(strings.NewReader(`{"a":"bcd"}`))} {
		resp := do("POST", "/v1/messages", "ok", body)
		if n := <-inUpstream; n < 11 {
			t.Errorf("%d bytes held before the body was sent, want at least its 11", n)
		}
		waitHeld(t, g, 0) // the response has not ended
		answer <- struct{}{}
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			t.Error(err)
		}
		_ = resp.Body.Close()
	}
	for _, c := range []struct {
		name, method, path, agent, body string
		code                            int
	}{
		{"upstream fails", "POST", "/v1/messages", "fail", "{}", http.StatusBadGateway},
		{"not JSON", "POST", "/v1/messages", "ok", "{", http.StatusBadRequest},
		{"refused by the check", "POST", "/v1/messages", "ok", `{"mcp_servers":[{}]}`, http.StatusForbidden},
		{"get with a body", "GET", "/v1/models", "ok", "{}", http.StatusBadRequest},
	} {
		resp := do(c.method, c.path, c.agent, strings.NewReader(c.body))
		_ = resp.Body.Close()
		if resp.StatusCode != c.code {
			t.Errorf("%s: status %d, want %d", c.name, resp.StatusCode, c.code)
		}
		waitHeld(t, g, 0)
	}
}

// A small body of very many values would take many times its size to check, so it is refused.
func TestBodyOfTooManyValuesRefused(t *testing.T) {
	list := func(n int) string { return `{"x":[` + strings.Repeat("0,", n-1) + `0]}` }
	h, rec, _ := forwarder(t, Anthropic)
	if w := serve(h, post("/v1/messages", list(maxValues-2))); w.Code != http.StatusOK || len(rec.reqs) != 1 {
		t.Errorf("a body at the limit: status %d", w.Code)
	}
	if w := serve(h, post("/v1/messages", list(maxValues-1))); w.Code != http.StatusRequestEntityTooLarge || len(rec.reqs) != 1 {
		t.Errorf("a body over the limit: status %d", w.Code)
	}
}

// Strings are cut to maxKept bytes wherever the cut falls in their JSON form, and an escaped lone surrogate, which
// JavaScript clients send, does not refuse a body.
func TestParsedStringsAreCut(t *testing.T) {
	for _, part := range []string{`a`, `\u0061`, `\n`, `é`, `\ud83d\ude00`, `😀`, `\\`, `\"`, `\ud800`} {
		for _, lead := range []string{"", "x", "xy", "xyz"} {
			raw := `"` + lead + strings.Repeat(part, 4000) + `"`
			var whole string
			if err := json.Unmarshal([]byte(raw), &whole); err != nil {
				t.Fatal(err)
			}
			o, err := parseBody([]byte(`{"s":` + raw + `}`))
			if err != nil {
				t.Errorf("%s after %q: %v", part, lead, err)
				continue
			}
			if got := o.vals[0]; got != whole[:maxKept] {
				t.Errorf("%s after %q: kept %q", part, lead, got)
			}
		}
	}
}

// slowStream answers with a server-sent-event style body whose second chunk comes after delay.
type slowStream struct{ delay time.Duration }

func (s slowStream) RoundTrip(req *http.Request) (*http.Response, error) {
	pr, pw := io.Pipe()
	go func() {
		_, _ = io.WriteString(pw, "data: one\n\n")
		time.Sleep(s.delay)
		_, _ = io.WriteString(pw, "data: two\n\n")
		_ = pw.Close()
	}()
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body: pr, Request: req}, nil
}

// The body deadline does not cut a response that streams for longer than it.
func TestStreamingResponseOutlivesBodyDeadline(t *testing.T) {
	g := newBodyGate(1, 100*time.Millisecond, maxHeld)
	srv := gatedServer(t, g, slowStream{delay: 400 * time.Millisecond})
	resp, err := http.Post(srv.URL+"/v1/messages", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil || string(b) != "data: one\n\ndata: two\n\n" {
		t.Errorf("stream cut: %q, %v", b, err)
	}
}

// A request the forwarder refuses before reading its body does not park the connection on a client that stalls.
func TestRefusedRequestWithStalledBodyReleased(t *testing.T) {
	srv := gatedServer(t, newBodyGate(1, 10*time.Second, maxHeld), &recorder{})
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := io.WriteString(c, "POST /v1/other HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\n{\"a\""); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status %d, want 403", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("connection still open: %v", err)
	}
}
