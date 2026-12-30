package mcpgw

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jpease/emu/internal/keyproxy"
)

// Gateway limits (design 6.1, 6.2).
const (
	MaxRequest     = 1 << 20
	callTimeout    = 120 * time.Second
	maxInFlight    = 8
	maxStreams     = 4
	maxBodies      = 16               // request bodies read at once; the next POST gets 503
	bodyTimeout    = 30 * time.Second // time a whole request body may take to arrive
	tokenWait      = 30 * time.Second
	streamProtocol = "text/event-stream"
)

// forwardedHeaders are the client headers the gateway passes on (design 6.1); everything else is dropped.
// Mcp-Method and Mcp-Name pass only on a client's POST, after decide found them equal to the message.
var forwardedHeaders = []string{
	"Content-Type", "Accept", "MCP-Protocol-Version", "Mcp-Session-Id", "Mcp-Method", "Mcp-Name", "Last-Event-ID",
}

// Gateway serves one session's MCP servers at /NAME/mcp.
type Gateway struct {
	cfg     Config
	servers map[string]*serverState
	tokens  *Tokens
	events  *Emitter
	limit   *Limiter
	queue   queueCounter
	client  *http.Client
	slots   map[string]chan struct{}
	streams map[string]chan struct{}

	answers map[string]chan struct{} // answers to a server's own requests in flight

	bodies  chan struct{} // one slot per request body being read
	bodyFor time.Duration // read deadline of a request body
	callFor time.Duration // limit of a call that is not a stream
	logTo   *log.Logger
	now     func() time.Time
	wait    time.Duration

	stopMu  sync.Mutex
	stopped bool           // Drain has begun: no request starts
	running sync.WaitGroup // requests being handled; Add only under stopMu while stopped is false
}

// New is a gateway for cfg that sends through rt, takes tokens from tokens and writes events to events. logTo gets
// one line per request: method, path and status only.
func New(cfg Config, tokens *Tokens, events *Emitter, rt http.RoundTripper, logTo *log.Logger) (*Gateway, error) {
	if err := cfg.Check(); err != nil {
		return nil, err
	}
	g := &Gateway{
		cfg: cfg, servers: map[string]*serverState{}, tokens: tokens, events: events,
		limit:  NewLimiter(RatePerSecond, RateBurst, time.Now),
		client: &http.Client{Transport: rt, CheckRedirect: noRedirect},
		slots:  map[string]chan struct{}{}, streams: map[string]chan struct{}{}, answers: map[string]chan struct{}{},
		bodies: make(chan struct{}, maxBodies), bodyFor: bodyTimeout, callFor: callTimeout,
		logTo: logTo, now: time.Now, wait: tokenWait,
	}
	for i := range cfg.Servers {
		s := &cfg.Servers[i]
		g.servers[s.Name] = newServerState(s)
		g.slots[s.Name] = make(chan struct{}, maxInFlight)
		g.streams[s.Name] = make(chan struct{}, maxStreams)
		g.answers[s.Name] = make(chan struct{}, maxInFlight)
	}
	return g, nil
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// egressTransport is the gateway's upstream transport: every request through the egress proxy, TLS verified against
// the system roots.
func egressTransport(egress *url.URL) *http.Transport {
	return &http.Transport{
		Proxy:               http.ProxyURL(egress),
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 15 * time.Second,
		MaxIdleConns:        16,
		IdleConnTimeout:     90 * time.Second,
	}
}

// Drain refuses every request from now on and waits up to d for the ones being handled, each of which writes its audit
// line before it ends. It reports whether all ended.
func (g *Gateway) Drain(d time.Duration) bool {
	g.stopMu.Lock()
	g.stopped = true
	g.stopMu.Unlock()
	done := make(chan struct{})
	go func() {
		g.running.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// begin counts a request that Drain waits for, unless Drain has begun.
func (g *Gateway) begin() bool {
	g.stopMu.Lock()
	defer g.stopMu.Unlock()
	if g.stopped {
		return false
	}
	g.running.Add(1)
	return true
}

// ServeHTTP routes /NAME/mcp; every other path, /.well-known/ included, is 404.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sw := &statusWriter{ResponseWriter: w}
	defer func() { g.logTo.Printf("%s %s %d", sanitizeLog(r.Method), sanitizeLog(r.URL.Path), sw.code()) }()
	if !g.begin() {
		abandonBody(w)
		http.Error(sw, "emu: the gateway is stopping", http.StatusServiceUnavailable)
		return
	}
	defer g.running.Done()
	name, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/mcp")
	st := g.servers[name]
	if !ok || st == nil || strings.Contains(name, "/") {
		abandonBody(w)
		http.NotFound(sw, r)
		return
	}
	if g.events.Capped() {
		abandonBody(w)
		http.Error(sw, "emu: the gateway reached its log cap for this session and refuses every request", http.StatusServiceUnavailable)
		return
	}
	if !g.limit.Allow() {
		abandonBody(w)
		g.audit(st, Event{Method: r.Method, Outcome: "refused:rate", Status: http.StatusTooManyRequests})
		http.Error(sw, "emu: too many MCP requests; slow down", http.StatusTooManyRequests)
		return
	}
	switch r.Method {
	case http.MethodPost:
		g.post(sw, r, st)
	case http.MethodGet, http.MethodDelete:
		g.passThrough(sw, r, st)
	default:
		abandonBody(w)
		http.NotFound(sw, r)
	}
}

// post handles one JSON-RPC message from the client.
func (g *Gateway) post(w http.ResponseWriter, r *http.Request, st *serverState) {
	start := g.now()
	body, err := g.readBody(w, r)
	switch {
	case errors.Is(err, errBodiesBusy):
		abandonBody(w)
		g.audit(st, Event{Method: "POST", Outcome: "refused:busy", Status: http.StatusServiceUnavailable})
		http.Error(w, "emu: too many MCP request bodies in flight", http.StatusServiceUnavailable)
		return
	case errors.Is(err, os.ErrDeadlineExceeded):
		abandonBody(w)
		g.audit(st, Event{Method: "POST", Outcome: "refused:timeout", Status: http.StatusRequestTimeout})
		http.Error(w, "emu: the request body did not arrive in time", http.StatusRequestTimeout)
		return
	}
	if err != nil || len(body) > MaxRequest {
		abandonBody(w)
		g.audit(st, Event{Method: "POST", Outcome: "refused:size", Status: http.StatusRequestEntityTooLarge})
		http.Error(w, "emu: the request is larger than 1 MiB or unreadable", http.StatusRequestEntityTooLarge)
		return
	}
	d := st.decide(body, r.Header, &g.queue)
	ev := Event{Method: d.method, Tool: d.tool, Class: d.class, Outcome: d.outcome, ArgsSHA: d.argsSHA, ReqBytes: len(body)}
	if d.queued != nil {
		if !g.events.Emit(Event{Event: "queue", Session: g.cfg.Session, Server: st.srv.Name, Queued: d.queued}) {
			id, _ := decodeObj(body).Get("id")
			d.reply, d.outcome = errorReply(id, codeRefused, "emu: NOT RUN. The gateway could not record the call."), "refused:capped"
		}
		ev.QueueID, ev.Outcome = d.queued.ID, d.outcome
	}
	switch {
	case d.status != 0:
		http.Error(w, "emu: "+d.why, d.status)
		ev.Status = d.status
	case d.reply != nil:
		ev.Status, ev.Code = http.StatusOK, replyCode(d.reply)
		ev.RespBytes = writeJSON(w, d.reply)
	default:
		g.forward(w, r, st, d, &ev)
	}
	ev.Ms = g.now().Sub(start).Milliseconds()
	g.audit(st, ev)
}

var errBodiesBusy = errors.New("too many request bodies in flight")

// readBody reads the request body up to MaxRequest+1 bytes, holding one body slot and a read deadline so a client
// that stalls mid-body cannot pin the slot. After a good read the deadline is cleared: the response may stream long after.
func (g *Gateway) readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	select {
	case g.bodies <- struct{}{}:
	default:
		return nil, errBodiesBusy
	}
	defer func() { <-g.bodies }()
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(g.bodyFor)) // unsupported on a recorder; a real connection supports it
	b, err := io.ReadAll(io.LimitReader(r.Body, MaxRequest+1))
	if err == nil {
		_ = rc.SetReadDeadline(time.Time{})
	}
	return b, err
}

// abandonBody ends the connection after the response to a request whose body is left unread: it asks the client to
// close and expires the read deadline, so the server's drain of the rest of the body (which it does before it
// closes) fails at once instead of waiting for a client that stalls.
func abandonBody(w http.ResponseWriter) {
	w.Header().Set("Connection", "close")
	_ = http.NewResponseController(w).SetReadDeadline(time.Now())
}

// exchange is what an answer of the server is being relayed for.
type exchange struct {
	method   string
	id       any  // the request's id
	answer   bool // a request whose response the client waits for
	bodyless bool // a DELETE or a notification: the server may answer with nothing
}

// answeredBy reports whether m is the response to the request.
func (x exchange) answeredBy(m *Object) bool {
	if m == nil {
		return false
	}
	if _, ok := m.Get("method"); ok {
		return false
	}
	id, ok := m.Get("id")
	return ok && bytes.Equal(Encode(id), Encode(x.id))
}

// relayed is what went to the client: its size, the tool verdicts, and the outcome when an error of the gateway's
// took the place of the server's response.
type relayed struct {
	bytes   int
	tools   []toolVerdict
	outcome string
}

// forward sends a decided request upstream and filters the answer back to the client. An auto call, a write no one
// confirms, is recorded first and not sent when it cannot be.
func (g *Gateway) forward(w http.ResponseWriter, r *http.Request, st *serverState, d decision, ev *Event) {
	stream := d.method == "subscriptions/listen"
	release, ok := g.acquire(st.srv.Name, stream)
	if !ok {
		ev.Outcome, ev.Status = "refused:busy", http.StatusServiceUnavailable
		http.Error(w, "emu: too many MCP calls in flight to this server", http.StatusServiceUnavailable)
		return
	}
	defer release()
	ctx, cancel := g.callContext(r.Context(), stream)
	defer cancel()
	id, hasID := decodeObj(d.forward).Get("id")
	if d.class == ClassAuto {
		sending := *ev
		sending.Outcome = "sending"
		if !g.audit(st, sending) {
			ev.Outcome, ev.Status = "refused:capped", http.StatusOK
			ev.RespBytes = writeJSON(w, errorReply(id, codeRefused, "emu: NOT RUN. The gateway could not record the call."))
			return
		}
	}
	resp, err := g.send(ctx, st, http.MethodPost, d.forward, r.Header)
	if err != nil {
		ev.Outcome, ev.Status = "refused:upstream", http.StatusBadGateway
		ev.RespBytes = writeJSON(w, errorReply(id, codeRefused, "emu: "+err.Error()))
		return
	}
	defer func() { _ = resp.Body.Close() }()
	ev.Status = resp.StatusCode
	res := g.relay(w, resp, st, exchange{method: d.method, id: id, answer: hasID && !stream, bodyless: !hasID})
	ev.RespBytes, ev.Tools = res.bytes, res.tools
	if res.outcome != "" {
		ev.Outcome, ev.Status = res.outcome, http.StatusBadGateway
	}
}

// passThrough handles GET (the 2025-11-25 server stream) and DELETE (session end), which carry no body.
func (g *Gateway) passThrough(w http.ResponseWriter, r *http.Request, st *serverState) {
	ev := Event{Method: r.Method, Outcome: "forwarded"}
	why, outcome := headerRefusal(r.Header), "refused:header"
	if why == "" {
		why, outcome = versionRefusal(r.Header), "refused:version"
	}
	if why != "" {
		ev.Outcome, ev.Status = outcome, http.StatusBadRequest
		g.audit(st, ev)
		http.Error(w, "emu: "+strings.TrimPrefix(why, "emu: "), http.StatusBadRequest)
		return
	}
	stream := r.Method == http.MethodGet
	release, ok := g.acquire(st.srv.Name, stream)
	if !ok {
		ev.Outcome, ev.Status = "refused:busy", http.StatusServiceUnavailable
		g.audit(st, ev)
		http.Error(w, "emu: too many MCP calls in flight to this server", http.StatusServiceUnavailable)
		return
	}
	defer release()
	ctx, cancel := g.callContext(r.Context(), stream)
	defer cancel()
	resp, err := g.send(ctx, st, r.Method, nil, r.Header)
	if err != nil {
		ev.Outcome, ev.Status = "refused:upstream", http.StatusBadGateway
		g.audit(st, ev)
		http.Error(w, "emu: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	ev.Status = resp.StatusCode
	res := g.relay(w, resp, st, exchange{bodyless: r.Method == http.MethodDelete})
	ev.RespBytes, ev.Tools = res.bytes, res.tools
	g.audit(st, ev)
}

func (g *Gateway) acquire(server string, stream bool) (func(), bool) {
	ch := g.slots[server]
	if stream {
		ch = g.streams[server]
	}
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, true
	default:
		return nil, false
	}
}

func (g *Gateway) callContext(ctx context.Context, stream bool) (context.Context, context.CancelFunc) {
	if stream {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, g.callFor)
}

// send makes one upstream request with the server's token, and on a 401 asks emu run for a fresh token and tries
// once more. Its errors never hold the token.
func (g *Gateway) send(ctx context.Context, st *serverState, method string, body []byte, h http.Header) (*http.Response, error) {
	name := st.srv.Name
	tok, gen := g.tokens.Get(name)
	for attempt := 0; ; attempt++ {
		if tok == "" {
			return nil, fmt.Errorf("no valid login for %s; the owner runs emu mcp login %s on the host", name, name)
		}
		resp, err := g.client.Do(g.upstreamRequest(ctx, st, method, body, h, tok))
		if err != nil {
			return nil, fmt.Errorf("could not reach the MCP server %s", name)
		}
		if resp.StatusCode != http.StatusUnauthorized {
			return resp, nil
		}
		_ = resp.Body.Close()
		if attempt > 0 {
			return nil, fmt.Errorf("the MCP server %s refused the login; the owner runs emu mcp login %s on the host", name, name)
		}
		g.events.Emit(Event{Event: "token", Session: g.cfg.Session, Server: name, Gen: gen})
		tok, gen = g.tokens.Wait(ctx, name, gen, g.wait)
	}
}

func (g *Gateway) upstreamRequest(ctx context.Context, st *serverState, method string, body []byte, h http.Header, tok string) *http.Request {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, _ := http.NewRequestWithContext(ctx, method, st.srv.URL, rd) // the URL passed Config.Check
	for _, k := range forwardedHeaders {
		// A GET or DELETE carries no message to compare the message headers with.
		if method != http.MethodPost && (k == "Mcp-Method" || k == "Mcp-Name") {
			continue
		}
		if v := h.Values(k); len(v) > 0 {
			req.Header[http.CanonicalHeaderKey(k)] = append([]string(nil), v...)
		}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	return req
}

// relay copies a server response to the client: JSON or an event stream, every message filtered; any other status
// passes with no body but the Mcp-Session-Id header.
func (g *Gateway) relay(w http.ResponseWriter, resp *http.Response, st *serverState, x exchange) relayed {
	if sid := resp.Header.Get("Mcp-Session-Id"); safeEventID(sid) {
		w.Header().Set("Mcp-Session-Id", sid)
	}
	if resp.StatusCode/100 != 2 || (resp.StatusCode == http.StatusAccepted && !x.answer) {
		w.WriteHeader(resp.StatusCode)
		return relayed{}
	}
	if ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); ct == streamProtocol {
		return g.relayStream(w, resp, st, x)
	}
	return g.relayJSON(w, resp, st, x)
}

func (g *Gateway) relayJSON(w http.ResponseWriter, resp *http.Response, st *serverState, x exchange) relayed {
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxMessage+1))
	why := "emu: the server's answer is not one JSON-RPC message"
	var m *Object
	if err != nil || len(b) > MaxMessage {
		why = "emu: the server's answer is unreadable or larger than 4 MiB"
	} else {
		m = decodeObj(b)
	}
	if m == nil {
		switch {
		case x.bodyless:
			w.WriteHeader(resp.StatusCode)
		case x.answer:
			return g.substitute(w, resp.Request.Context(), st, x, why)
		default:
			http.Error(w, why, http.StatusBadGateway)
		}
		return relayed{}
	}
	f := st.filterMessage(x.method, m)
	if f.upstream != nil {
		g.answerServer(st, resp.Request.Header, f.upstream)
	}
	if x.answer && !x.answeredBy(f.client) {
		res := g.substitute(w, resp.Request.Context(), st, x, why)
		res.tools = f.tools
		return res
	}
	if f.client == nil {
		w.WriteHeader(http.StatusAccepted)
		return relayed{tools: f.tools}
	}
	return relayed{bytes: writeJSON(w, f.client), tools: f.tools}
}

// substitute answers a request with an error of the gateway's own. A client that has gone gets nothing.
func (g *Gateway) substitute(w http.ResponseWriter, ctx context.Context, st *serverState, x exchange, why string) relayed {
	if errors.Is(ctx.Err(), context.Canceled) {
		return relayed{}
	}
	return relayed{bytes: writeJSON(w, g.unansweredReply(ctx, st, x, why)), outcome: "refused:upstream"}
}

// unansweredReply is the error for a request the server left without a response: why, unless the call ran out of time.
func (g *Gateway) unansweredReply(ctx context.Context, st *serverState, x exchange, why string) *Object {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		why = fmt.Sprintf("emu: the MCP server %s did not answer within %s", st.srv.Name, g.callFor)
	}
	return errorReply(x.id, codeRefused, why)
}

// streamSent is what of a server's event stream reached the client.
type streamSent struct {
	answered bool // the response to the request
	eventID  bool // an id the client can resume from
	failed   bool // a write to the client failed
}

// owesAnswer reports whether a stream that ended with end leaves the client waiting: the response was not sent, the
// client is still there, and it cannot resume the stream, which takes a clean end after an event id.
func owesAnswer(x exchange, s streamSent, end, ctxErr error) bool {
	return x.answer && !s.answered && !s.failed && !errors.Is(ctxErr, context.Canceled) && (end != nil || !s.eventID)
}

func (g *Gateway) relayStream(w http.ResponseWriter, resp *http.Response, st *serverState, x exchange) relayed {
	w.Header().Set("Content-Type", streamProtocol)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	flush(w) // the server may send its first event much later, or never
	var out relayed
	var sent streamSent
	end := parseSSE(resp.Body, func(e sseEvent) error {
		id := e.id
		if !safeEventID(id) {
			id = ""
		}
		var msg *Object // nil for an event that carries an id alone, to prime the client to resume
		if len(e.data) > 0 {
			m := decodeObj(e.data)
			if m == nil {
				return nil // not one JSON-RPC message: dropped
			}
			f := st.filterMessage(x.method, m)
			out.tools = mergeVerdicts(out.tools, f.tools...)
			if f.upstream != nil {
				g.answerServer(st, resp.Request.Header, f.upstream)
			}
			if msg = f.client; msg == nil {
				return nil
			}
		} else if id == "" {
			return nil
		}
		n, err := writeEvent(w, id, msg)
		out.bytes += n
		if err != nil {
			sent.failed = true
			return err
		}
		sent.answered = sent.answered || msg != nil && x.answeredBy(msg)
		sent.eventID = sent.eventID || id != ""
		return nil
	})
	ctx := resp.Request.Context()
	if owesAnswer(x, sent, end, ctx.Err()) {
		why := "emu: the MCP server " + st.srv.Name + " ended the call without an answer"
		n, _ := writeEvent(w, "", g.unansweredReply(ctx, st, x, why))
		out.bytes += n
		out.outcome = "refused:upstream"
	}
	return out
}

// writeEvent writes m as one server-sent event, with id when it has one, and flushes it. A nil m is empty data.
func writeEvent(w http.ResponseWriter, id string, m *Object) (int, error) {
	var b bytes.Buffer
	if id != "" {
		b.WriteString("id: " + id + "\n")
	}
	b.WriteString("data: ")
	if m != nil {
		b.Write(Encode(m))
	}
	b.WriteString("\n\n")
	n, err := w.Write(b.Bytes())
	flush(w)
	return n, err
}

func flush(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// answerServer sends the server the gateway's error response to a request of its own, in the background. At most
// maxInFlight answers to one server are under way, apart from the session's own calls: with none free the request goes
// unanswered, since the stream it came on must not wait.
func (g *Gateway) answerServer(st *serverState, h http.Header, m *Object) {
	slot := g.answers[st.srv.Name]
	select {
	case slot <- struct{}{}:
	default:
		return
	}
	h = h.Clone() // of the request the server's came on: its message headers do not describe a response
	for _, k := range []string{"Mcp-Method", "Mcp-Name", "Last-Event-ID"} {
		h.Del(k)
	}
	go func() {
		defer func() { <-slot }()
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		defer cancel()
		resp, err := g.send(ctx, st, http.MethodPost, Encode(m), h)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxMessage))
			_ = resp.Body.Close()
		}
	}()
}

// audit writes ev as an audit event of st, and reports whether it was written.
func (g *Gateway) audit(st *serverState, ev Event) bool {
	ev.Event, ev.Session, ev.Route, ev.Server = "audit", g.cfg.Session, g.cfg.Route, st.srv.Name
	ev.Method, ev.Tool = LogName(ev.Method), LogName(ev.Tool)
	return g.events.Emit(ev)
}

func writeJSON(w http.ResponseWriter, m *Object) int {
	w.Header().Set("Content-Type", "application/json")
	b := Encode(m)
	n, _ := w.Write(b)
	return n
}

func replyCode(m *Object) int {
	e, _ := m.Get("error")
	c, _ := obj(e).Get("code")
	n, _ := c.(json.Number)
	i, _ := strconv.Atoi(string(n))
	return i
}

// sanitizeLog is p, a request's method or path or a server's name, for the gateway's stderr: cut, and only printable
// ASCII.
func sanitizeLog(p string) string {
	if len(p) > 128 {
		p = p[:128]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x21 || r > 0x7e {
			return '?'
		}
		return r
	}, p)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the connection's read deadline.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) code() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// Tokens holds each server's current access token in memory; emu run replaces one with a line on stdin.
type Tokens struct {
	mu  sync.Mutex
	tok map[string]string
	gen map[string]int
	ch  chan struct{}
}

// NewTokens is an empty token set.
func NewTokens() *Tokens {
	return &Tokens{tok: map[string]string{}, gen: map[string]int{}, ch: make(chan struct{})}
}

// Set replaces name's token and wakes every waiter.
func (t *Tokens) Set(name, tok string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.tok[name] = tok
	t.gen[name]++
	close(t.ch)
	t.ch = make(chan struct{})
}

// Get is name's token and its generation.
func (t *Tokens) Get(name string) (string, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.tok[name], t.gen[name]
}

// Wait waits up to d for a token of name newer than generation gen, and returns the latest token and generation.
func (t *Tokens) Wait(ctx context.Context, name string, gen int, d time.Duration) (string, int) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		t.mu.Lock()
		tok, g, ch := t.tok[name], t.gen[name], t.ch
		t.mu.Unlock()
		if g != gen {
			return tok, g
		}
		select {
		case <-ch:
		case <-timer.C:
			return "", g
		case <-ctx.Done():
			return "", g
		}
	}
}

// ReadConfig reads the configuration from the first line of r.
func ReadConfig(r *bufio.Reader) (Config, error) {
	line, err := r.ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("reading the configuration from stdin: %w", err)
	}
	var c Config
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("the configuration line is not valid: %w", err)
	}
	return c, c.Check()
}

// ReadTokens reads token lines, NAME TOKEN, from r until its end and stores each in t. A line naming a server cfg
// lacks, or a token keyproxy.CheckBearer refuses, is an error that never holds the token.
func ReadTokens(r *bufio.Reader, cfg Config, t *Tokens) error {
	for {
		line, err := r.ReadString('\n')
		if line = strings.TrimRight(line, "\r\n"); line != "" {
			name, tok, _ := strings.Cut(line, " ")
			if !slices.ContainsFunc(cfg.Servers, func(s Server) bool { return s.Name == name }) {
				return fmt.Errorf("a token line names %q, which the configuration lacks", sanitizeLog(name))
			}
			if err := keyproxy.CheckBearer(tok); err != nil {
				return fmt.Errorf("the token for %s: %w", name, err)
			}
			t.Set(name, tok)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}
