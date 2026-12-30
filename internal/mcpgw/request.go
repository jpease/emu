package mcpgw

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync"
)

// Protocol revisions the gateway knows; a request or result naming another is refused (design 6.1). 2025-06-18 (codex
// 0.172's revision) is handled like 2025-11-25: the same initialize handshake and transport, and its server-initiated
// mechanisms (sampling, elicitation, roots) are a subset of 2025-11-25's, which the gateway already refuses.
const (
	versionHandshake = "2025-11-25" // the newest revision with an initialize handshake; emu's own client asks for it
	versionStateless = "2026-07-28" // no handshake; requests carry the revision in _meta and the method in a header
)

var knownVersions = []string{"2025-06-18", versionHandshake, versionStateless}

// Keys of a 2026-07-28 request's _meta the gateway checks.
const (
	metaVersion      = "io.modelcontextprotocol/protocolVersion"
	metaCapabilities = "io.modelcontextprotocol/clientCapabilities"
)

// refusedCapabilities are the client capabilities that would let a server ask the session for something: sampling
// runs prompts on the session's model, elicitation asks questions with no one to judge them, roots names paths.
var refusedCapabilities = []string{"sampling", "elicitation", "roots"}

// refusedSubscriptions are the subscriptions/listen opt-ins the gateway removes: it forwards no prompts or resources.
var refusedSubscriptions = []string{"promptsListChanged", "resourcesListChanged", "resourceSubscriptions"}

// methods are the client methods the gateway forwards; every other one is answered -32601.
var methods = map[string]bool{
	"initialize": true, "notifications/initialized": true, "server/discover": true, "ping": true,
	"tools/list": true, "tools/call": true, "notifications/cancelled": true, "subscriptions/listen": true,
}

// JSON-RPC error codes the gateway answers with.
const (
	codeInvalidRequest = -32600
	codeNoMethod       = -32601
	codeInvalidParams  = -32602
	codeRefused        = -32000
	codeVersion        = -32022
)

// Queue limits, the ones emu outbox applies to drafts (design 8.2).
const (
	MaxQueued    = 200
	MaxQueueArgs = 64 << 10
)

// Queued is a write call the gateway queued: the event emu run turns into a queue file.
type Queued struct {
	ID      string          `json:"id"`
	Server  string          `json:"server"`
	Tool    string          `json:"tool"`
	Args    json.RawMessage `json:"args"` // the re-encoded arguments, exactly as classified
	DefHash string          `json:"def_hash"`
}

// decision is what the gateway does with one request.
type decision struct {
	forward []byte  // the re-encoded message to send upstream; nil when the gateway answers itself
	reply   *Object // the JSON-RPC message the gateway answers with
	status  int     // an HTTP status for a request that is not a JSON-RPC request at all
	why     string  // the refusal, for status

	method, tool string
	class        Class
	outcome      string
	argsSHA      string
	queued       *Queued
}

// serverState is what the gateway remembers about one server during a session.
type serverState struct {
	srv *Server

	mu       sync.Mutex
	autoUsed int
	seen     map[string]string // tool -> hash of its latest listed definition, "" if unreadable
	queued   map[string]bool
}

func newServerState(s *Server) *serverState {
	return &serverState{srv: s, seen: map[string]string{}, queued: map[string]bool{}}
}

// queueCounter bounds the calls one session queues across its servers.
type queueCounter struct {
	mu sync.Mutex
	n  int
}

func (q *queueCounter) take() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.n >= MaxQueued {
		return false
	}
	q.n++
	return true
}

// parseMessage decodes a request body that must be one JSON-RPC request or notification object.
func parseMessage(b []byte) (*Object, error) {
	v, err := Decode(b)
	if err != nil {
		return nil, err
	}
	if _, ok := v.([]any); ok {
		return nil, errors.New("a JSON-RPC batch is refused")
	}
	m := obj(v)
	if m == nil {
		return nil, errors.New("the message is not a JSON object")
	}
	if j, ok, err := m.field("jsonrpc"); err != nil || !ok || j != "2.0" {
		return nil, errors.New(`the message is not JSON-RPC 2.0 ("jsonrpc": "2.0")`)
	}
	meth, ok, err := m.field("method")
	if err != nil {
		return nil, err
	}
	if _, isStr := meth.(string); !ok || !isStr {
		return nil, errors.New("the message is not a request: the gateway passes no response to the server")
	}
	if _, _, err := m.field("id"); err != nil {
		return nil, err
	}
	if _, _, err := m.field("params"); err != nil {
		return nil, err
	}
	return m, nil
}

// singleValued are the request headers the gateway checks or relies on: it compares one value, so a second one would
// reach the server unchecked.
var singleValued = []string{"MCP-Protocol-Version", "Mcp-Session-Id", "Mcp-Method", "Mcp-Name", "Last-Event-ID"}

// headerRefusal is why a request with the client headers h is refused: one of singleValued repeated; "" for none.
func headerRefusal(h http.Header) string {
	for _, k := range singleValued {
		if len(h.Values(k)) > 1 {
			return "the header " + k + " is given more than once"
		}
	}
	return ""
}

// versionRefusal is why a request whose MCP-Protocol-Version header names an unknown revision is refused; "" for none.
func versionRefusal(h http.Header) string {
	if v := h.Get("MCP-Protocol-Version"); v != "" && !slices.Contains(knownVersions, v) {
		return "emu: MCP protocol revision " + quote(v) + " is not supported"
	}
	return ""
}

// decide classifies one request body for server st. h holds the client's request headers.
func (st *serverState) decide(body []byte, h http.Header, queue *queueCounter) decision {
	if why := headerRefusal(h); why != "" {
		return decision{status: http.StatusBadRequest, why: why, outcome: "refused:header"}
	}
	m, err := parseMessage(body)
	if err != nil {
		return decision{status: http.StatusBadRequest, why: err.Error(), outcome: "refused:parse"}
	}
	meth, _ := m.Get("method")
	d := decision{method: str(meth)}
	id, _ := m.Get("id")
	if !methods[d.method] {
		return d.refuse(id, codeNoMethod, "refused:method", "emu: the gateway does not forward "+quote(d.method))
	}
	if why := versionRefusal(h); why != "" {
		return d.refuse(id, codeVersion, "refused:version", why)
	}
	if v := h.Get("Mcp-Method"); v != "" && v != d.method {
		return decision{status: http.StatusBadRequest, why: "Mcp-Method differs from the message's method",
			method: d.method, outcome: "refused:header"}
	}
	p, _ := m.Get("params")
	params := obj(p)
	if p != nil && params == nil {
		return d.refuse(id, codeInvalidParams, "refused:params", "emu: params is not an object")
	}
	if why := stripParams(d.method, params); why != "" {
		return d.refuse(id, codeVersion, "refused:version", why)
	}
	if d.method != "tools/call" {
		d.forward, d.outcome = Encode(m), "forwarded"
		return d
	}
	return st.decideCall(d, m, params, id, h, queue)
}

// stripParams removes the capabilities and opt-ins a server must not get, and refuses an unknown revision in _meta.
func stripParams(method string, params *Object) string {
	if params == nil {
		return ""
	}
	if method == "initialize" {
		caps, _ := params.Get("capabilities")
		for _, c := range refusedCapabilities {
			obj(caps).Delete(c)
		}
	}
	if method == "subscriptions/listen" {
		deleteKeys(params, refusedSubscriptions, 0)
	}
	meta := obj(first(params.Get("_meta")))
	for _, c := range refusedCapabilities {
		obj(first(meta.Get(metaCapabilities))).Delete(c)
	}
	if v, ok := meta.Get(metaVersion); ok && !slices.Contains(knownVersions, str(v)) {
		return "emu: MCP protocol revision " + quote(fmt.Sprint(v)) + " is not supported"
	}
	return ""
}

func first(v any, _ bool) any { return v }

// deleteKeys removes names from o and every object below it.
func deleteKeys(v any, names []string, depth int) {
	if depth > maxDepth {
		return
	}
	switch t := v.(type) {
	case *Object:
		for _, n := range names {
			t.Delete(n)
		}
		for _, x := range t.Vals {
			deleteKeys(x, names, depth+1)
		}
	case []any:
		for _, x := range t {
			deleteKeys(x, names, depth+1)
		}
	}
}

func (d decision) refuse(id any, code int, outcome, msg string) decision {
	d.reply, d.outcome = errorReply(id, code, msg), outcome
	return d
}

// decideCall classifies a tools/call (design section 7): the tool's class, its approval, the argument pins, then
// forward, queue or refuse.
func (st *serverState) decideCall(d decision, m, params *Object, id any, h http.Header, q *queueCounter) decision {
	name, _, err := params.field("name")
	if err != nil {
		return d.refuse(id, codeInvalidParams, "refused:params", "emu: "+err.Error())
	}
	d.tool = str(name)
	if d.tool == "" {
		return d.refuse(id, codeInvalidParams, "refused:params", "emu: tools/call has no tool name")
	}
	if v := h.Get("Mcp-Name"); v != "" && v != d.tool {
		return decision{status: http.StatusBadRequest, why: "Mcp-Name differs from params.name", method: d.method,
			tool: d.tool, outcome: "refused:header"}
	}
	a, hasArgs, err := params.field("arguments")
	if err != nil {
		return d.refuse(id, codeInvalidParams, "refused:params", "emu: "+err.Error())
	}
	args := obj(a)
	if hasArgs && args == nil {
		return d.refuse(id, codeInvalidParams, "refused:params", "emu: arguments is not an object")
	}
	if args == nil {
		args = &Object{}
	}
	sum := sha256.Sum256(Canonical(args))
	d.argsSHA = hex.EncodeToString(sum[:])
	d.class = st.srv.Class(d.tool)
	if d.class == ClassHidden {
		return d.refuse(id, codeInvalidParams, "refused:hidden", "emu: the tool "+quote(d.tool)+" is not enabled")
	}
	if outcome, msg := st.approvalRefusal(d.tool); outcome != "" {
		return d.refuse(id, codeInvalidParams, outcome, msg)
	}
	if msg := st.pinRefusal(d.tool, args); msg != "" {
		return d.refuse(id, codeInvalidParams, "refused:pin", msg)
	}
	if d.class == ClassRead || (d.class == ClassAuto && st.takeAuto()) {
		d.forward, d.outcome = Encode(m), "forwarded"
		return d
	}
	return st.queue(d, id, args, q)
}

// approvalRefusal refuses a tool the owner has not approved, and one whose definition this session's tools/list has not
// shown to be the approved one.
func (st *serverState) approvalRefusal(tool string) (string, string) {
	a, ok := st.srv.Approved[tool]
	if !ok {
		return "refused:unapproved", "emu: the tool " + quote(tool) + " is not approved; the owner runs emu mcp tools " +
			st.srv.Name + " --approve on the host"
	}
	st.mu.Lock()
	seen, listed := st.seen[tool]
	st.mu.Unlock()
	if !listed {
		return "refused:unlisted", "emu: the tool " + quote(tool) + " was not in a tools/list of this session; list the tools first"
	}
	if seen != a.Hash {
		return "refused:changed", "emu: the tool " + quote(tool) + " changed since the owner approved it"
	}
	return "", ""
}

// pinRefusal checks the argument pins: a pinned argument the call carries must be one of the listed strings, and one
// the tool's approved schema declares must be present.
func (st *serverState) pinRefusal(tool string, args *Object) string {
	props := st.srv.Approved[tool].Props
	for _, k := range slices.Sorted(maps.Keys(st.srv.Pins)) {
		allowed := st.srv.Pins[k]
		v, ok, err := args.field(k)
		if err != nil {
			return "emu: " + err.Error()
		}
		if !ok {
			if slices.Contains(props, k) {
				return "emu: the argument " + quote(k) + " is pinned for this repo and must be given"
			}
			continue
		}
		s, isStr := v.(string)
		if !isStr || !slices.Contains(allowed, s) {
			return "emu: the argument " + quote(k) + " is pinned for this repo to " + fmt.Sprint(allowed)
		}
	}
	return ""
}

// takeAuto spends one of the server's auto calls, and reports whether one was left.
func (st *serverState) takeAuto() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.autoUsed >= st.srv.budget() {
		return false
	}
	st.autoUsed++
	return true
}

// queue records a write call (design 8.2): an identical call returns the same ID and adds nothing.
func (st *serverState) queue(d decision, id any, args *Object, q *queueCounter) decision {
	enc := Encode(args)
	if len(enc) > MaxQueueArgs {
		return d.refuse(id, codeRefused, "refused:size", "emu: NOT RUN. The arguments are larger than 64 KiB, the limit for a queued call.")
	}
	qid := QueueID(st.srv.Name, d.tool, args)
	st.mu.Lock()
	dup := st.queued[qid]
	defHash := st.seen[d.tool]
	st.mu.Unlock()
	d.class = ClassWrite
	if !dup {
		if !q.take() {
			return d.refuse(id, codeRefused, "refused:queue-full", "emu: NOT RUN. The session's write queue is full (200 calls).")
		}
		st.mu.Lock()
		st.queued[qid] = true
		st.mu.Unlock()
		d.queued = &Queued{ID: qid, Server: st.srv.Name, Tool: d.tool, Args: enc, DefHash: defHash}
	}
	d.reply, d.outcome = QueuedReply(id, st.srv.Name, d.tool, qid), "queued"
	return d
}

// QueueID is a call's identity: mcp- and 8 hex digits of the SHA-256 of the server, the tool and the arguments
// serialized with sorted keys.
func QueueID(server, tool string, args *Object) string {
	h := sha256.New()
	h.Write([]byte(server))
	h.Write([]byte{0})
	h.Write([]byte(tool))
	h.Write([]byte{0})
	h.Write(Canonical(args))
	return "mcp-" + hex.EncodeToString(h.Sum(nil))[:8]
}

// QueuedReply is the result the agent gets for a queued call (design 8.2): an error result, so neither the agent nor
// an outputSchema check takes the write as done.
func QueuedReply(id any, server, tool, qid string) *Object {
	text := "emu: NOT RUN. " + tool + " on " + server + " is a write tool. emu queued this call as " + qid +
		" for the owner to confirm on the host after the session. Do not retry: an identical call is already queued." +
		" Continue without its result, and mention " + qid + " in your summary."
	item := &Object{Keys: []string{"type", "text"}, Vals: []any{"text", text}}
	result := &Object{Keys: []string{"isError", "content"}, Vals: []any{true, []any{item}}}
	return &Object{Keys: []string{"jsonrpc", "id", "result"}, Vals: []any{"2.0", id, result}}
}

// errorReply is a JSON-RPC error response.
func errorReply(id any, code int, msg string) *Object {
	e := &Object{Keys: []string{"code", "message"}, Vals: []any{json.Number(fmt.Sprint(code)), msg}}
	return &Object{Keys: []string{"jsonrpc", "id", "error"}, Vals: []any{"2.0", id, e}}
}
