package mcpgw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"

	"github.com/jpease/emu/internal/sys"
)

// ErrUnauthorized is a 401 from the server: the caller refreshes the token and tries once more.
var ErrUnauthorized = errors.New("the MCP server refused the access token (HTTP 401)")

// Client is the host's own MCP client, for emu mcp tools and emu mcp file: the same strict decoder, the same SSE
// parser and the same message limit as the gateway, sending through the egress proxy like the gateway does. It holds
// one access token for one call sequence and never prints it.
type Client struct {
	URL     string
	Token   string
	HTTP    *http.Client
	version string
	session string
	nextID  int
}

// rejection is a server's own answer that it does not take the message: an HTTP 400, 404 or 405, or a JSON-RPC error.
// A server on revision 2026-07-28 answers initialize that way, which is the only reason Connect falls back to it; an
// unreachable server, a 5xx, a refusal such as 403 and a body that is no JSON-RPC answer are not rejections.
type rejection struct{ error }

func (r rejection) Unwrap() error { return r.error }

// Connect settles the protocol revision: revision 2025-11-25's initialize handshake, else revision 2026-07-28,
// which has none and whose servers reject initialize. Any other failure is the connection's real error.
func (c *Client) Connect(ctx context.Context) error {
	params := &Object{}
	params.Set("protocolVersion", versionHandshake)
	params.Set("capabilities", &Object{})
	info := &Object{}
	info.Set("name", "emu")
	info.Set("version", "1")
	params.Set("clientInfo", info)
	res, h, err := c.roundTrip(ctx, "initialize", params, true)
	var rej rejection
	if err != nil && !errors.As(err, &rej) {
		return err
	}
	if err == nil {
		v := str(first(res.Get("protocolVersion")))
		if !slices.Contains(knownVersions, v) {
			return fmt.Errorf("the MCP server speaks protocol revision %s, which emu does not know", quote(v))
		}
		c.version, c.session = v, h.Get("Mcp-Session-Id")
		_, _, err = c.roundTrip(ctx, "notifications/initialized", nil, false)
		return err
	}
	c.version = versionStateless
	return nil
}

// Call sends one request and returns its result; a JSON-RPC error is an error with its code and cleaned message.
func (c *Client) Call(ctx context.Context, method string, params *Object) (*Object, error) {
	res, _, err := c.roundTrip(ctx, method, params, true)
	return res, err
}

// CallTool calls tool with args, JSON text that must decode strictly to an object, sent byte for byte: the bytes the
// owner confirmed are the bytes the server receives.
func (c *Client) CallTool(ctx context.Context, tool string, args []byte) (*Object, error) {
	v, err := Decode(args)
	if err != nil {
		return nil, fmt.Errorf("the arguments do not decode: %w", err)
	}
	if obj(v) == nil {
		return nil, errors.New("the arguments are not a JSON object")
	}
	params := &Object{}
	params.Set("name", tool)
	params.Set("arguments", Raw(args))
	return c.Call(ctx, "tools/call", params)
}

// ListTools returns every tool of tools/list, following pagination.
func (c *Client) ListTools(ctx context.Context) ([]*Object, error) {
	var out []*Object
	cursor := ""
	for range 100 {
		params := &Object{}
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		res, err := c.Call(ctx, "tools/list", params)
		if err != nil {
			return nil, err
		}
		v, _ := res.Get("tools")
		list, _ := v.([]any)
		for _, t := range list {
			if o := obj(t); o != nil {
				out = append(out, o)
			}
		}
		if cursor = str(first(res.Get("nextCursor"))); cursor == "" {
			return out, nil
		}
	}
	return nil, errors.New("tools/list did not end after 100 pages")
}

// roundTrip posts one message; with wantResult it is a request whose response it waits for, else a notification.
func (c *Client) roundTrip(ctx context.Context, method string, params *Object, wantResult bool) (*Object, http.Header, error) {
	id := 0
	if wantResult {
		c.nextID++
		id = c.nextID
	}
	req, err := c.request(ctx, method, params, id)
	if err != nil {
		return nil, nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("could not reach the MCP server: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, nil, ErrUnauthorized
	case !wantResult && resp.StatusCode/100 == 2:
		return nil, resp.Header, nil
	case resp.StatusCode != http.StatusOK:
		err := fmt.Errorf("%s: the MCP server answered HTTP %d", method, resp.StatusCode)
		if slices.Contains([]int{http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed}, resp.StatusCode) {
			err = rejection{err}
		}
		return nil, nil, err
	}
	reply, err := readReply(resp, id)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", method, err)
	}
	if e := obj(first(reply.Get("error"))); e != nil {
		code, _ := e.Get("code")
		return nil, nil, rejection{fmt.Errorf("%s: the MCP server answered error %v: %s", method, code, cut(sys.SanitizeLine(str(first(e.Get("message")))), 512))}
	}
	res := obj(first(reply.Get("result")))
	if res == nil {
		return nil, nil, fmt.Errorf("%s: the answer holds no result", method)
	}
	return res, resp.Header, nil
}

// request is the HTTP request for one message: a request with id when id is not 0, else a notification.
func (c *Client) request(ctx context.Context, method string, params *Object, id int) (*http.Request, error) {
	m := &Object{}
	m.Set("jsonrpc", "2.0")
	if id != 0 {
		m.Set("id", json.Number(strconv.Itoa(id)))
	}
	m.Set("method", method)
	if c.version == versionStateless {
		if params == nil {
			params = &Object{}
		}
		meta := &Object{}
		meta.Set(metaVersion, c.version)
		params.Set("_meta", meta)
	}
	if params != nil {
		m.Set("params", params)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(Encode(m)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if c.version != "" {
		req.Header.Set("MCP-Protocol-Version", c.version)
	}
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	if c.version == versionStateless {
		req.Header.Set("Mcp-Method", method)
		if n := str(first(params.Get("name"))); n != "" {
			req.Header.Set("Mcp-Name", n)
		}
	}
	return req, nil
}

// readReply finds the response to id in a JSON body or an event stream; server requests and notifications in the
// stream are skipped and never answered.
func readReply(resp *http.Response, id int) (*Object, error) {
	want := strconv.Itoa(id)
	match := func(b []byte) (*Object, error) {
		v, err := Decode(b)
		if err != nil {
			return nil, err
		}
		m := obj(v)
		if m == nil {
			return nil, errors.New("a message is not a JSON object")
		}
		if _, isReq := m.Get("method"); isReq {
			return nil, nil
		}
		if got, _ := m.Get("id"); fmt.Sprint(got) != want {
			return nil, nil
		}
		return m, nil
	}
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if ct == "text/event-stream" {
		var found *Object
		errFound := errors.New("found")
		err := parseSSE(resp.Body, func(ev sseEvent) error {
			if len(ev.data) == 0 {
				return nil // carries an id alone, to prime a client to resume
			}
			m, err := match(ev.data)
			if err != nil {
				return err
			}
			if m != nil {
				found = m
				return errFound
			}
			return nil
		})
		if found != nil {
			return found, nil
		}
		if err == nil {
			err = errors.New("the event stream ended without the answer")
		}
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxMessage+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxMessage {
		return nil, errors.New("the answer is larger than 4 MiB")
	}
	m, err := match(b)
	if err == nil && m == nil {
		err = errors.New("the answer is not the response to the request")
	}
	return m, err
}
