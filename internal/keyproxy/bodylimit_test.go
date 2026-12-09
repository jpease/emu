package keyproxy

import (
	"bufio"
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
	g := newBodyGate(1, 150*time.Millisecond)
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
	g := newBodyGate(2, 10*time.Second)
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
	g := newBodyGate(1, 100*time.Millisecond)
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
	srv := gatedServer(t, newBodyGate(1, 10*time.Second), &recorder{})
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
