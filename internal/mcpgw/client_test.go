package mcpgw

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// hostFake answers initialize (unless stateless), tools/list in two pages and tools/call, as JSON or an event stream.
func hostFake(t *testing.T, stateless, sse bool) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		m := decodeObj(b)
		method := str(first(m.Get("method")))
		id := string(Encode(first(m.Get("id"))))
		var result string
		switch method {
		case "initialize":
			if stateless {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Mcp-Session-Id", "s1")
			result = `{"protocolVersion":"2025-11-25","capabilities":{}}`
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			if stateless && r.Header.Get("MCP-Protocol-Version") != "2026-07-28" || !stateless && r.Header.Get("Mcp-Session-Id") != "s1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if strings.Contains(string(b), `"cursor":"p2"`) {
				result = `{"tools":[{"name":"b","annotations":{"readOnlyHint":true}}]}`
			} else {
				result = `{"tools":[{"name":"a","description":"A\u001b[31m tool"}],"nextCursor":"p2"}`
			}
		case "tools/call":
			result = `{"content":[{"type":"text","text":"done"}]}`
		}
		msg := `{"jsonrpc":"2.0","id":` + id + `,"result":` + result + `}`
		if sse {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"id\":99,\"method\":\"roots/list\"}\n\ndata: "+msg+"\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, msg)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestClientListsToolsInBothRevisions(t *testing.T) {
	for _, c := range []struct{ stateless, sse bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		srv := hostFake(t, c.stateless, c.sse)
		cl := &Client{URL: srv.URL, Token: "tok", HTTP: srv.Client()}
		if err := cl.Connect(context.Background()); err != nil {
			t.Fatalf("%+v: connect: %v", c, err)
		}
		tools, err := cl.ListTools(context.Background())
		if err != nil || len(tools) != 2 {
			t.Fatalf("%+v: %d tools, %v", c, len(tools), err)
		}
		args, _ := Decode([]byte(`{"x":1}`))
		p := &Object{}
		p.Set("name", "a")
		p.Set("arguments", args)
		if _, err := cl.Call(context.Background(), "tools/call", p); err != nil {
			t.Errorf("%+v: call: %v", c, err)
		}
	}
}

func TestClientUnauthorized(t *testing.T) {
	srv := hostFake(t, false, false)
	cl := &Client{URL: srv.URL, Token: "wrong", HTTP: srv.Client()}
	if err := cl.Connect(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("err = %v", err)
	}
}

// A server that does not take initialize (HTTP 400, 404, 405 or a JSON-RPC error) speaks the stateless revision; a
// server that is down, fails with 5xx or 403, or answers with no JSON-RPC message fails Connect with that cause.
func TestConnectFallsBackOnlyOnRejection(t *testing.T) {
	status := func(code int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}
	}
	for _, c := range []struct {
		name     string
		h        http.HandlerFunc
		fallback bool
	}{
		{"400", status(400, ""), true},
		{"404", status(404, ""), true},
		{"405", status(405, ""), true},
		{"jsonrpc error", status(200, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"no initialize"}}`), true},
		{"500", status(500, ""), false},
		{"503", status(503, ""), false},
		{"403", status(403, ""), false},
		{"not json", status(200, "<html>"), false},
	} {
		srv := httptest.NewServer(c.h)
		cl := &Client{URL: srv.URL, Token: "tok", HTTP: srv.Client()}
		err := cl.Connect(context.Background())
		srv.Close()
		if c.fallback != (err == nil) {
			t.Errorf("%s: Connect = %v; want fallback %v", c.name, err, c.fallback)
		}
		if c.fallback && cl.version != versionStateless {
			t.Errorf("%s: version %q", c.name, cl.version)
		}
	}
	srv := httptest.NewServer(status(200, ""))
	url, hc := srv.URL, srv.Client()
	srv.Close()
	cl := &Client{URL: url, Token: "tok", HTTP: hc}
	if err := cl.Connect(context.Background()); err == nil || !strings.Contains(err.Error(), "could not reach the MCP server") {
		t.Errorf("dead server: Connect = %v", err)
	}
}

// A server may open its event stream with an id and empty data, to prime a client to resume it.
func TestClientSkipsPrimingEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "id: 1\ndata: \n\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":\""+versionHandshake+"\"}}\n\n")
	}))
	defer srv.Close()
	cl := &Client{URL: srv.URL, Token: "tok", HTTP: srv.Client()}
	if err := cl.Connect(context.Background()); err != nil || cl.version != versionHandshake {
		t.Errorf("Connect = %v, version %q", err, cl.version)
	}
}
