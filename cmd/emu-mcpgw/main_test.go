package main

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/mcpgw"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A request in flight when stdin ends is cancelled, and its audit line is written before serve returns.
func TestServeRecordsARequestInFlightAtTheEnd(t *testing.T) {
	var events bytes.Buffer
	tokens := mcpgw.NewTokens()
	tokens.Set("tracker", "tok")
	inFlight := make(chan struct{})
	upstream := roundTrip(func(r *http.Request) (*http.Response, error) {
		close(inFlight)
		<-r.Context().Done()
		time.Sleep(100 * time.Millisecond) // the handler ends after the listener has closed
		return nil, r.Context().Err()
	})
	g, err := mcpgw.New(mcpgw.Config{Servers: []mcpgw.Server{{Name: "tracker", URL: "https://mcp.example.com/mcp"}}}, tokens,
		mcpgw.NewEmitter(&events, mcpgw.MaxEventBytes, time.Now), upstream, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stdinEnds, served := make(chan struct{}), make(chan error, 1)
	go func() { served <- serve(g, ln, func() error { <-stdinEnds; return nil }) }()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	// The byte after the body starts another request: with it unread, the server does not notice a closed connection.
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if _, err := fmt.Fprintf(c, "POST /tracker/mcp HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n%sP", len(body), body); err != nil {
		t.Fatal(err)
	}
	select {
	case <-inFlight:
	case <-time.After(5 * time.Second):
		t.Fatal("the request did not reach the server")
	}
	close(stdinEnds)
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not return")
	}
	if ev := events.String(); !strings.Contains(ev, `"method":"ping"`) {
		t.Errorf("events: %q, want the ping's audit line", ev)
	}
}
