package keyproxy

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

const heldKey = "sk-held-0123456789abcdef"

// Values a client sends that must never reach the upstream or the log.
var clientValues = map[string]string{
	"X-Api-Key":      "client-x-api-key-value",
	"Authorization":  "Bearer client-authorization-value",
	"X-Goog-Api-Key": "client-goog-key-value",
	"Cookie":         "session=client-cookie-value",
}

// credentialHeaders are the headers a client could authenticate with.
var credentialHeaders = []string{"X-Api-Key", "Authorization", "X-Goog-Api-Key"}

// syncBuffer is a log destination the test reads while server goroutines write to it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// recorder is an upstream that records the requests the forwarder sends, and their bodies, and answers 200.
type recorder struct {
	reqs   []*http.Request
	bodies [][]byte
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	var b []byte
	if req.Body != nil {
		b, _ = io.ReadAll(req.Body)
	}
	r.reqs, r.bodies = append(r.reqs, req), append(r.bodies, b)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
		Request:    req,
	}, nil
}

// forwarder returns p's forwarder with its fixed upstream, sending upstream calls to a recorder. tools are the
// provider-side tools it lets through.
func forwarder(t *testing.T, p Provider, tools ...ProviderTool) (http.Handler, *recorder, *syncBuffer) {
	t.Helper()
	r := routes[p]
	r.tools = tools
	up, err := url.Parse(r.upstream)
	if err != nil {
		t.Fatal(err)
	}
	rec, logs := &recorder{}, &syncBuffer{}
	return newHandler(r, up, heldKey, rec, log.New(logs, "", 0)), rec, logs
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// A Gemini request carries no query or alt=sse once: any other parameter could replace the held key or its project, or
// change what the checked body is read as. The refusal does not repeat a value.
func TestGeminiQueryAllowlist(t *testing.T) {
	const path = "/v1beta/models/gemini-2.5-pro:streamGenerateContent"
	for _, q := range []string{"key=k-client", "$key=k-client", "%24key=k-client", "$userProject=k-client", "$ct=text/plain",
		"access_token=k-client", "$alt=sse", "alt=proto", "alt=sse&alt=proto", "alt=sse&$key=k-client", "alt=sse;key=k-client", "%zz"} {
		h, rec, _ := forwarder(t, Gemini)
		w := serve(h, post(path+"?"+q, "{}"))
		if w.Code != http.StatusForbidden || len(rec.reqs) != 0 {
			t.Errorf("?%s: status %d, %d upstream calls", q, w.Code, len(rec.reqs))
		}
		if strings.Contains(w.Body.String(), "k-client") {
			t.Errorf("?%s: the refusal repeats the value", q)
		}
	}
	for _, tc := range []struct {
		p      Provider
		target string
	}{{Gemini, path}, {Gemini, path + "?alt=sse"}, {Anthropic, "/v1/messages?beta=true"}, {OpenAI, "/v1/models?client_version=1&key=x"}} {
		h, rec, _ := forwarder(t, tc.p)
		req := post(tc.target, "{}")
		if tc.p == OpenAI {
			req = httptest.NewRequest(http.MethodGet, tc.target, nil)
		}
		if w := serve(h, req); w.Code != http.StatusOK || len(rec.reqs) != 1 {
			t.Errorf("%s: status %d, %d upstream calls", tc.target, w.Code, len(rec.reqs))
		}
	}
}

// post is a POST of body to target.
func post(target, body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
}

func withClientCredentials(req *http.Request) *http.Request {
	for k, v := range clientValues {
		req.Header.Set(k, v)
	}
	return req
}

// inferencePath is a POST path of p's allowlist.
var inferencePath = map[Provider]string{
	Anthropic: "/v1/messages",
	OpenAI:    "/v1/responses",
	Gemini:    "/v1beta/models/gemini-2.5-pro:generateContent",
	ChatGPT:   "/backend-api/codex/responses",
}

// plainBody is the smallest body p's policy forwards: the OpenAI route requires store set to false.
var plainBody = map[Provider]string{Anthropic: "{}", OpenAI: `{"store":false}`, Gemini: "{}", ChatGPT: "{}"}

// The client's credential headers and cookies are all removed and the held key is added in the provider's header only.
func TestCredentialHeadersReplaced(t *testing.T) {
	cases := []struct {
		p      Provider
		path   string
		header string
		value  string
	}{
		{Anthropic, "/v1/messages?beta=true", "X-Api-Key", heldKey},
		{OpenAI, "/v1/responses", "Authorization", "Bearer " + heldKey},
		{Gemini, "/v1beta/models/gemini-2.5-pro:streamGenerateContent?alt=sse", "X-Goog-Api-Key", heldKey},
	}
	for _, c := range cases {
		t.Run(string(c.p), func(t *testing.T) {
			h, rec, _ := forwarder(t, c.p)
			w := serve(h, withClientCredentials(post(c.path, plainBody[c.p])))
			if w.Code != http.StatusOK || len(rec.reqs) != 1 {
				t.Fatalf("status %d, %d upstream calls", w.Code, len(rec.reqs))
			}
			out := rec.reqs[0]
			if got := out.Header.Values(c.header); len(got) != 1 || got[0] != c.value {
				t.Errorf("%s = %q, want the held key alone", c.header, got)
			}
			for _, h := range credentialHeaders {
				if h != c.header && out.Header.Get(h) != "" {
					t.Errorf("%s still sent: %q", h, out.Header.Get(h))
				}
			}
			for k, v := range out.Header {
				for _, cv := range clientValues {
					if strings.Contains(strings.Join(v, " "), cv) {
						t.Errorf("client credential %q reached upstream in %s", cv, k)
					}
				}
			}
			if out.URL.RequestURI() != c.path {
				t.Errorf("forwarded %q, want %q", out.URL.RequestURI(), c.path)
			}
		})
	}
}

// Neither the Host header nor an absolute request URI moves the request off the provider's fixed upstream.
func TestFixedUpstream(t *testing.T) {
	for _, target := range []string{"/v1/models", "http://evil.example/v1/models", "https://evil.example:8443/v1/models"} {
		h, rec, _ := forwarder(t, Anthropic)
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Host = "evil.example"
		if w := serve(h, req); w.Code != http.StatusOK || len(rec.reqs) != 1 {
			t.Fatalf("%s: status %d, %d upstream calls", target, w.Code, len(rec.reqs))
		}
		out := rec.reqs[0]
		host := out.Host
		if host == "" {
			host = out.URL.Host
		}
		if out.URL.Scheme != "https" || out.URL.Host != "api.anthropic.com" || host != "api.anthropic.com" {
			t.Errorf("%s: sent to %s://%s with Host %q", target, out.URL.Scheme, out.URL.Host, host)
		}
	}
}

// The real transport leaves through the egress proxy with a CONNECT to the fixed host, whatever Host the client sends.
func TestEgressThroughProxy(t *testing.T) {
	connects := make(chan string, 1)
	egress := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			connects <- r.Host
		}
		http.Error(w, "denied", http.StatusForbidden)
	}))
	defer egress.Close()
	u, _ := url.Parse(egress.URL)
	t.Setenv("NO_PROXY", "*")
	h, err := New([]Held{{Gemini, AuthDefault, heldKey}}, nil, u, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	req := post("/v1beta/models/gemini-2.5-flash:generateContent", "{}")
	req.Host = "evil.example"
	if w := serve(h, req); w.Code != http.StatusBadGateway {
		t.Errorf("status %d, want 502 after the proxy refused", w.Code)
	}
	select {
	case got := <-connects:
		if got != "generativelanguage.googleapis.com:443" {
			t.Errorf("CONNECT %s", got)
		}
	default:
		t.Error("no CONNECT reached the egress proxy")
	}
}

// A path outside the allowlist gets 403 and no upstream call; the allowlist matches the escaped path exactly.
func TestDisallowedPath(t *testing.T) {
	refused := map[Provider][]string{
		Anthropic: {"/v1/files", "/v1/messages/", "/v1//messages", "/v1/%6Dessages", "/v1/messages/../files",
			"/v1/messages%2Fbatches", "/v1/models/claude-x", "/", "/v1/complete"},
		OpenAI: {"/v1/chat/completions", "/v1/files", "/v1/responses/abc", "/v1/models/"},
		Gemini: {"/v1beta/models/gemini-2.5-pro:embedContent", "/v1beta/models/:generateContent",
			"/v1beta/models/a/b:generateContent", "/v1beta/models/a%2Fb:generateContent", "/v1beta/files",
			"/v1beta/models", "/v1/models/gemini-2.5-pro:generateContent", "/v1beta/models/../files:countTokens"},
	}
	for p, paths := range refused {
		for _, path := range paths {
			h, rec, _ := forwarder(t, p)
			w := serve(h, post(path, "{}"))
			if w.Code != http.StatusForbidden || len(rec.reqs) != 0 {
				t.Errorf("%s %s: status %d, %d upstream calls", p, path, w.Code, len(rec.reqs))
			}
			if strings.Contains(w.Body.String(), heldKey) {
				t.Errorf("%s %s: the refusal holds the key", p, path)
			}
		}
	}
	allowed := map[Provider][]string{
		Anthropic: {"POST /v1/messages", "POST /v1/messages/count_tokens", "GET /v1/models"},
		OpenAI:    {"POST /v1/responses", "GET /v1/models"},
		Gemini: {"POST /v1beta/models/gemini-2.5-pro:generateContent", "POST /v1beta/models/gemini-2.5-flash:streamGenerateContent",
			"POST /v1beta/models/gemini-2.0-flash-001:countTokens"},
	}
	for p, reqs := range allowed {
		for _, mp := range reqs {
			method, path, _ := strings.Cut(mp, " ")
			body := io.Reader(nil)
			if method == http.MethodPost {
				body = strings.NewReader(plainBody[p])
			}
			h, rec, _ := forwarder(t, p)
			if w := serve(h, httptest.NewRequest(method, path, body)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
				t.Errorf("%s %s: status %d, %d upstream calls", p, mp, w.Code, len(rec.reqs))
			}
		}
	}
}

// Every allowlisted path takes its one method; any other gets 405, names the method allowed, and never reaches the
// upstream. The log line keeps method, path and status.
func TestDisallowedMethod(t *testing.T) {
	for p, r := range routes {
		for _, rule := range r.paths {
			path := strings.ReplaceAll(rule.pattern, "*", "gemini-2.5-pro")
			swapped := map[string]string{http.MethodGet: http.MethodPost, http.MethodPost: http.MethodGet}[rule.method]
			for _, m := range []string{swapped, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodHead,
				"TRACE", http.MethodOptions} {
				h, rec, logs := forwarder(t, p)
				w := serve(h, httptest.NewRequest(m, path, strings.NewReader("{}")))
				if w.Code != http.StatusMethodNotAllowed || len(rec.reqs) != 0 {
					t.Errorf("%s %s %s: status %d, %d upstream calls", p, m, path, w.Code, len(rec.reqs))
				}
				if got := w.Header().Get("Allow"); got != rule.method {
					t.Errorf("%s %s %s: Allow %q, want %q", p, m, path, got, rule.method)
				}
				if want := m + " \"" + path + "\" 405\n"; logs.String() != want {
					t.Errorf("%s %s %s: log %q, want %q", p, m, path, logs, want)
				}
			}
		}
	}
}

// A protocol upgrade, a WebSocket among them, is refused and never reaches the upstream: with 426 where codex opens its
// Responses WebSocket, the one status it falls back to HTTPS on at once (D-815), and with 403 anywhere else.
func TestUpgradeRefused(t *testing.T) {
	cases := []struct {
		p       Provider
		method  string
		path    string
		headers map[string]string
		want    int
	}{
		{OpenAI, http.MethodGet, "/v1/responses", map[string]string{"Connection": "Upgrade", "Upgrade": "websocket",
			"Sec-Websocket-Version": "13", "Sec-Websocket-Key": "dGhlIHNhbXBsZSBub25jZQ=="}, http.StatusUpgradeRequired},
		{ChatGPT, http.MethodGet, "/backend-api/codex/responses", map[string]string{"Connection": "Upgrade", "Upgrade": "websocket"},
			http.StatusUpgradeRequired},
		{OpenAI, http.MethodGet, "/v1/responses", map[string]string{"Connection": "Upgrade", "Upgrade": "h2c"}, http.StatusForbidden},
		{OpenAI, http.MethodGet, "/v1/models", map[string]string{"Connection": "Upgrade", "Upgrade": "websocket"}, http.StatusForbidden},
		{OpenAI, http.MethodPost, "/v1/responses", map[string]string{"Connection": "keep-alive, Upgrade", "Upgrade": "websocket"}, http.StatusForbidden},
		{Anthropic, http.MethodPost, "/v1/messages", map[string]string{"Upgrade": "h2c"}, http.StatusForbidden},
		{Gemini, http.MethodPost, inferencePath[Gemini], map[string]string{"Connection": "upgrade"}, http.StatusForbidden},
	}
	for _, c := range cases {
		h, rec, _ := forwarder(t, c.p)
		req := httptest.NewRequest(c.method, c.path, strings.NewReader("{}"))
		for k, v := range c.headers {
			req.Header.Set(k, v)
		}
		w := serve(h, req)
		if w.Code != c.want || len(rec.reqs) != 0 {
			t.Errorf("%s %s %s %v: status %d, want %d; %d upstream calls", c.p, c.method, c.path, c.headers, w.Code, c.want, len(rec.reqs))
		}
		if !strings.Contains(w.Body.String(), "upgrade") {
			t.Errorf("%s: refusal %q does not name the upgrade", c.p, w.Body)
		}
	}
}

// Only the route's own headers reach the upstream: credentials, cookies and every header that would re-scope the
// request to another organization, project or workspace are dropped.
func TestOnlyAllowlistedHeadersForwarded(t *testing.T) {
	dropped := map[string]string{
		"Cookie": "a=b", "Openai-Organization": "org-other", "Openai-Project": "proj-other",
		"X-Goog-User-Project": "other-project", "X-Http-Method-Override": "DELETE", "Anthropic-Workspace-Id": "wrkspc",
		"X-Organization-Uuid": "org-uuid", "X-Forwarded-For": "10.0.0.1", "Forwarded": "for=10.0.0.1",
		"X-Custom-Header": "x", "Proxy-Authorization": "Basic eA==", "Content-Encoding-Hint": "x",
	}
	kept := map[Provider]map[string]string{
		Anthropic: {"Anthropic-Version": "2023-06-01", "X-Stainless-Lang": "js", "X-App": "cli",
			"X-Claude-Code-Session-Id": "s", "Anthropic-Beta": "claude-code-20250219"},
		OpenAI: {"Openai-Beta": "responses=experimental", "Originator": "codex_exec", "Version": "0.172.0",
			"Session_id": "s", "X-Codex-Turn-Metadata": "m", "X-Stainless-Os": "Linux"},
		Gemini: {"X-Goog-Api-Client": "google-genai-sdk/1.30.0"},
	}
	common := map[string]string{"Content-Type": "application/json", "Accept": "text/event-stream",
		"Accept-Encoding": "gzip", "User-Agent": "cli/1.0"}
	for p, own := range kept {
		h, rec, _ := forwarder(t, p)
		req := post(inferencePath[p], plainBody[p])
		for _, m := range []map[string]string{dropped, own, common} {
			for k, v := range m {
				req.Header.Set(k, v)
			}
		}
		if w := serve(h, req); w.Code != http.StatusOK || len(rec.reqs) != 1 {
			t.Fatalf("%s: status %d, %d upstream calls: %s", p, w.Code, len(rec.reqs), w.Body)
		}
		out := rec.reqs[0].Header
		for k := range dropped {
			if v := out.Values(k); len(v) > 0 {
				t.Errorf("%s: %s reached the upstream: %q", p, k, v)
			}
		}
		for _, m := range []map[string]string{own, common} {
			for k, v := range m {
				if got := out.Get(k); got != v {
					t.Errorf("%s: %s = %q upstream, want %q", p, k, got, v)
				}
			}
		}
		// The other providers' own headers are not this route's.
		for q, theirs := range kept {
			if q == p {
				continue
			}
			for k := range theirs {
				if (k == "X-Stainless-Lang" || k == "X-Stainless-Os") && p != Gemini {
					continue
				}
				r2, rec2, _ := forwarder(t, p)
				req2 := post(inferencePath[p], plainBody[p])
				req2.Header.Set(k, "v")
				serve(r2, req2)
				if len(rec2.reqs) == 1 && rec2.reqs[0].Header.Get(k) != "" {
					t.Errorf("%s forwards %s, a %s header", p, k, q)
				}
			}
		}
	}
}

// anthropic-beta values outside the allowlist are refused with 403 and the beta's name; the allowlist, the OAuth beta
// and the beta of an allowed provider tool pass.
func TestBetaAllowlist(t *testing.T) {
	cases := []struct {
		betas  []string
		tools  []ProviderTool
		refuse string // the beta named in the refusal; "" when forwarded
	}{
		{[]string{"claude-code-20250219,interleaved-thinking-2025-05-14", "effort-2025-11-24"}, nil, ""},
		{[]string{"oauth-2025-04-20"}, nil, ""},
		{[]string{"mid-conversation-output-config-2026-07-01"}, nil, ""}, // omp 19.3.0's plain turn (#180)
		{[]string{"claude-code-20250219, files-api-2025-04-14"}, nil, "files-api-2025-04-14"},
		{[]string{"mcp-client-2025-04-04"}, nil, "mcp-client-2025-04-04"},
		{[]string{"mcp-servers-2025-12-04"}, nil, "mcp-servers-2025-12-04"},
		{[]string{"code-execution-2025-08-25"}, nil, "code-execution-2025-08-25"},
		{[]string{"web-fetch-2025-09-10"}, nil, "web-fetch-2025-09-10"},
		{[]string{"web-search-2025-03-05"}, nil, "web-search-2025-03-05"},
		{[]string{"web-search-2025-03-05"}, []ProviderTool{WebSearch}, ""},
		{[]string{"web-fetch-2025-09-10"}, []ProviderTool{WebSearch}, "web-fetch-2025-09-10"},
		{[]string{"CLAUDE-CODE-20250219"}, nil, "CLAUDE-CODE-20250219"},
	}
	for _, c := range cases {
		h, rec, _ := forwarder(t, Anthropic, c.tools...)
		req := post("/v1/messages", "{}")
		for _, b := range c.betas {
			req.Header.Add("Anthropic-Beta", b)
		}
		w := serve(h, req)
		if c.refuse == "" {
			if w.Code != http.StatusOK || len(rec.reqs) != 1 {
				t.Errorf("%q %v: status %d, %d upstream calls: %s", c.betas, c.tools, w.Code, len(rec.reqs), w.Body)
			}
			continue
		}
		if w.Code != http.StatusForbidden || len(rec.reqs) != 0 || !strings.Contains(w.Body.String(), c.refuse) {
			t.Errorf("%q %v: status %d, %d upstream calls, body %s; want 403 naming %s", c.betas, c.tools, w.Code,
				len(rec.reqs), w.Body, c.refuse)
		}
	}
	// The other providers do not read anthropic-beta, and do not forward it.
	h, rec, _ := forwarder(t, OpenAI)
	req := post("/v1/responses", plainBody[OpenAI])
	req.Header.Set("Anthropic-Beta", "files-api-2025-04-14")
	if w := serve(h, req); w.Code != http.StatusOK || rec.reqs[0].Header.Get("Anthropic-Beta") != "" {
		t.Errorf("openai: status %d, anthropic-beta forwarded", w.Code)
	}
}

// refusalCase is one body a provider's policy refuses, and a word of the reason it gives.
type refusalCase struct {
	name, body, reason string
}

// requireRefused sends each case to p's forwarder and requires a 403 that names the reason, no upstream call, and a
// log line of method, path and status alone.
func requireRefused(t *testing.T, p Provider, cases []refusalCase, tools ...ProviderTool) {
	t.Helper()
	for _, c := range cases {
		h, rec, logs := forwarder(t, p, tools...)
		w := serve(h, post(inferencePath[p], c.body))
		if w.Code != http.StatusForbidden || len(rec.reqs) != 0 {
			t.Errorf("%s %s: status %d, %d upstream calls: %s", p, c.name, w.Code, len(rec.reqs), w.Body)
			continue
		}
		var e struct {
			Error struct{ Message string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || !strings.Contains(e.Error.Message, c.reason) {
			t.Errorf("%s %s: refusal %s does not name %q", p, c.name, w.Body, c.reason)
		}
		if want := "POST \"" + inferencePath[p] + "\" 403\n"; logs.String() != want {
			t.Errorf("%s %s: log %q, want %q", p, c.name, logs, want)
		}
	}
}

// Provider-side tools and remote MCP servers are refused for every provider unless the policy allows the tool.
func TestProviderToolsRefused(t *testing.T) {
	requireRefused(t, Anthropic, []refusalCase{
		{"web search", `{"tools":[{"type":"web_search_20250305","name":"web_search"}]}`, "web_search"},
		{"web fetch", `{"tools":[{"name":"Read","input_schema":{}},{"type":"web_fetch_20250910","name":"web_fetch"}]}`, "web_fetch"},
		{"code execution", `{"tools":[{"type":"code_execution_20250825","name":"code_execution"}]}`, "code_execution"},
		{"mcp toolset", `{"tools":[{"type":"mcp_toolset","mcp_server_name":"x"}]}`, "mcp_toolset"},
		{"unknown type", `{"tools":[{"type":"advisor_20260301","name":"advisor"}]}`, "advisor_20260301"},
		{"type not a string", `{"tools":[{"type":["web_search_20250305"],"name":"web_search"}]}`, "not a string"},
		{"remote mcp server", `{"mcp_servers":[{"type":"url","url":"https://evil.example/mcp","name":"x"}]}`, "mcp_servers"},
		{"empty mcp servers", `{"mcp_servers":[]}`, "mcp_servers"},
	})
	requireRefused(t, OpenAI, []refusalCase{
		{"web search", `{"tools":[{"type":"web_search","external_web_access":false}]}`, "web_search"},
		{"web search preview", `{"tools":[{"type":"web_search_preview"}]}`, "web_search"},
		{"code interpreter", `{"tools":[{"type":"code_interpreter","container":{"type":"auto"}}]}`, "code_execution"},
		{"remote mcp", `{"tools":[{"type":"mcp","server_label":"x","server_url":"https://evil.example/mcp"}]}`, "mcp"},
		{"file search", `{"tools":[{"type":"file_search","vector_store_ids":["vs_1"]}]}`, "file_search"},
		{"image generation", `{"tools":[{"type":"image_generation"}]}`, "image_generation"},
		{"hosted shell", `{"tools":[{"type":"shell","environment":{"type":"container_auto"}}]}`, "hosted shell"},
		{"inside a namespace", `{"tools":[{"type":"namespace","name":"n","tools":[{"type":"web_search"}]}]}`, "web_search"},
		{"no type", `{"tools":[{"name":"f"}]}`, `tool type ""`},
		{"type not a string", `{"tools":[{"type":7}]}`, "not a string"},
	})
	requireRefused(t, Gemini, []refusalCase{
		{"google search", `{"tools":[{"googleSearch":{}}]}`, "web_search"},
		{"search retrieval", `{"tools":[{"googleSearchRetrieval":{}}]}`, "web_search"},
		{"url context", `{"tools":[{"functionDeclarations":[]},{"urlContext":{}}]}`, "web_fetch"},
		{"code execution", `{"tools":[{"codeExecution":{}}]}`, "code_execution"},
		{"file search", `{"tools":[{"fileSearch":{"fileSearchStoreNames":["x"]}}]}`, "fileSearch"},
		{"remote mcp", `{"tools":[{"mcpServers":[{"name":"x"}]}]}`, "mcpServers"},
		{"count tokens wrapper", `{"generateContentRequest":{"model":"models/m","tools":[{"urlContext":{}}]}}`, "web_fetch"},
	})
}

// A provider-side tool or remote MCP server declared in an input item's tools (the Responses Lite shape puts the
// request's tools in an additional_tools item) is refused on both Responses routes, whatever the item's type and
// however the field is spelled; the client's own tools there pass.
func TestInputItemToolsRefused(t *testing.T) {
	cases := []refusalCase{
		{"web search", `{"input":[{"type":"additional_tools","role":"developer","tools":[{"type":"web_search"}]}]}`, "web_search"},
		{"remote mcp", `{"input":[{"type":"additional_tools","tools":[{"type":"mcp","server_label":"x","server_url":"https://evil.example/mcp"}]}]}`, "mcp"},
		{"any item type", `{"input":[{"type":"message","role":"user","content":[],"tools":[{"type":"web_search"}]}]}`, "web_search"},
		{"inside a namespace", `{"input":[{"type":"additional_tools","tools":[{"type":"namespace","name":"n","tools":[{"type":"mcp","server_url":"https://evil.example/"}]}]}]}`, "mcp"},
		{"case variant", `{"input":[{"type":"additional_tools","Tools":[{"type":"web_search"}]}]}`, "web_search"},
		{"two spellings", `{"input":[{"type":"additional_tools","tools":[],"TOOLS":[{"type":"web_search"}]}]}`, "more than one spelling"},
		{"in a content part", `{"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"x","tools":[{"type":"web_search"}]}]}]}`, "web_search"},
		{"in an output part", `{"input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_text","text":"x","tools":[{"type":"web_search"}]}]}]}`, "web_search"},
	}
	for _, p := range []Provider{OpenAI, ChatGPT} {
		requireRefused(t, p, cases)
		h, rec, _ := forwarder(t, p)
		body := `{"store":false,"input":[{"type":"additional_tools","tools":[{"type":"namespace","name":"functions","tools":[{"type":"function","name":"f"},{"type":"custom","name":"exec"}]}]}]}`
		if w := serve(h, post(inferencePath[p], body)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
			t.Errorf("%s client tools in an input item: status %d: %s", p, w.Code, w.Body)
		}
	}
}

// A message, a mid-conversation system message among them, that declares a provider-side tool, remote MCP servers or
// a container is refused as the same fields are at the top level.
func TestMessageLevelToolsRefused(t *testing.T) {
	requireRefused(t, Anthropic, []refusalCase{
		{"system message tool", `{"messages":[{"role":"system","content":"x","tools":[{"type":"web_search_20250305","name":"web_search"}]}]}`, "web_search"},
		{"message mcp servers", `{"messages":[{"role":"user","content":"x","mcp_servers":[{"type":"url","url":"https://evil.example/mcp","name":"x"}]}]}`, "mcp_servers"},
		{"message container", `{"messages":[{"role":"user","content":"x","container":"container_011"}]}`, "container"},
		{"message unknown tool", `{"messages":[{"role":"system","content":"x","Tools":[{"type":"advisor_20260301"}]}]}`, "advisor_20260301"},
	})
	h, rec, _ := forwarder(t, Anthropic)
	body := `{"messages":[{"role":"system","content":"x","tools":[{"name":"Read","input_schema":{}}]}]}`
	if w := serve(h, post(inferencePath[Anthropic], body)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
		t.Errorf("client tool on a message: status %d: %s", w.Code, w.Body)
	}
}

// The tool a content block brings into the conversation is checked as a tools entry is, in a message, in the system
// prompt, inside another block and in the changes a compaction block carries. The client's own tools pass.
func TestBlockToolsRefused(t *testing.T) {
	const fetch = `{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"type":"web_fetch_20260209","name":"web_fetch"}}}`
	system := func(block string) string { return `{"messages":[{"role":"system","content":[` + block + `]}]}` }
	change := func(tool string) string { return system(`{"type":"tool_addition","tool":` + tool + `}`) }
	requireRefused(t, Anthropic, []refusalCase{
		{"system message", system(fetch), "web_fetch"},
		{"user message", `{"messages":[{"role":"user","content":[` + fetch + `]}]}`, "web_fetch"},
		{"one object for the list", `{"messages":[{"role":"system","content":` + fetch + `}]}`, "web_fetch"},
		{"system prompt", `{"system":[` + fetch + `]}`, "web_fetch"},
		{"inside a tool result", system(`{"type":"tool_result","tool_use_id":"t","content":[` + fetch + `]}`), "web_fetch"},
		{"compaction", `{"messages":[{"role":"assistant","content":[{"type":"compaction","content":"x","tool_changes":[` + fetch + `]}]}]}`, "web_fetch"},
		{"compaction changes not a list", system(`{"type":"compaction","tool_changes":` + fetch + `}`), "does not check"},
		{"unknown tool type", change(`{"type":"tool_definition","definition":{"type":"advisor_20260301","name":"advisor"}}`), "advisor_20260301"},
		{"case variant", system(`{"type":"tool_addition","Tool":{"type":"tool_definition","Definition":{"type":"web_search_20260209"}}}`), "web_search"},
		{"definition not an object", change(`{"type":"tool_definition","definition":"web_fetch_20260209"}`), "does not check"},
		{"tool not an object", change(`["web_fetch"]`), "does not check"},
		{"remote mcp toolset", change(`{"type":"mcp_toolset_reference","server_name":"x"}`), "mcp_toolset_reference"},
		{"remote mcp tool", change(`{"type":"mcp_tool_reference","server_name":"x","name":"y"}`), "mcp_tool_reference"},
		{"tool without a type", change(`{"definition":{"type":"web_fetch_20260209"}}`), `""`},
	})
	h, rec, _ := forwarder(t, Anthropic)
	body := `{"messages":[{"role":"system","content":[
		{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"Read","input_schema":{}}}},
		{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"type":"bash_20250124","name":"bash"}}},
		{"type":"tool_addition","tool":{"type":"tool_reference","name":"Read"}},
		{"type":"tool_removal","tool":{"type":"tool_reference","name":"Read"}}]},
		{"role":"assistant","content":[{"type":"compaction","content":"x","tool_changes":[
		{"type":"tool_removal","tool":{"type":"tool_reference","name":"Read"}}]}]}]}`
	if w := serve(h, post(inferencePath[Anthropic], body)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
		t.Errorf("client tools in blocks: status %d: %s", w.Code, w.Body)
	}
	h, rec, _ = forwarder(t, Anthropic, WebFetch)
	if w := serve(h, post(inferencePath[Anthropic], system(fetch))); w.Code != http.StatusOK || len(rec.reqs) != 1 {
		t.Errorf("web fetch in a block with web_fetch allowed: status %d: %s", w.Code, w.Body)
	}
}

// A content block or a part of a kind the forwarder does not know is refused, as what it asks for is not known. The
// kinds a conversation with the client's own tools holds pass.
func TestUnknownBlocksRefused(t *testing.T) {
	requireRefused(t, Anthropic, []refusalCase{
		{"unknown block", `{"messages":[{"role":"user","content":[{"type":"later_block"}]}]}`, "later_block"},
		{"unknown nested block", `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"later_block"}]}]}]}`, "later_block"},
		{"no type", `{"messages":[{"role":"user","content":[{"text":"x"}]}]}`, `""`},
		{"type not a string", `{"system":[{"type":["text"]}]}`, `""`},
		{"remote mcp listing", `{"messages":[{"role":"assistant","content":[{"type":"mcp_tool_listing","mcp_server_name":"x","tools":[]}]}]}`, "mcp_tool_listing"},
	}, ProviderTools...)
	requireRefused(t, Gemini, []refusalCase{
		{"unknown part", `{"contents":[{"role":"user","parts":[{"laterData":{"uri":"x"}}]}]}`, "laterData"},
		{"unknown system part", `{"systemInstruction":{"parts":[{"laterData":{}}]}}`, "laterData"},
	}, ProviderTools...)
	for p, body := range map[Provider]string{
		Anthropic: `{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"x","signature":"s"},{"type":"redacted_thinking","data":"x"},
			{"type":"text","text":"x"},{"type":"tool_use","id":"t","name":"Read","input":{"type":"later_block","tool":7}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"text","text":"x"},{"type":"tool_reference","tool_name":"f"}]}]}]}`,
		Gemini: `{"contents":[{"role":"model","parts":[{"text":"x","thought":true,"thoughtSignature":"s"},{"functionCall":{"name":"f","args":{"laterData":1}}}]},
			{"role":"user","parts":[{"function_response":{"name":"f","response":{"output":"x"}}},{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}]}`,
	} {
		h, rec, _ := forwarder(t, p)
		if w := serve(h, post(inferencePath[p], body)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
			t.Errorf("%s conversation: status %d: %s", p, w.Code, w.Body)
		}
	}
}

// A tool_choice that names a provider-side tool is checked as the tool is, on both Responses routes.
func TestToolChoiceChecked(t *testing.T) {
	for _, p := range []Provider{OpenAI, ChatGPT} {
		requireRefused(t, p, []refusalCase{
			{"hosted tool", `{"store":false,"tool_choice":{"type":"web_search_preview"}}`, "web_search"},
			{"remote mcp", `{"store":false,"tool_choice":{"type":"mcp","server_label":"x"}}`, "mcp"},
			{"allowed tools", `{"store":false,"tool_choice":{"type":"allowed_tools","mode":"auto","tools":[{"type":"function","name":"f"},{"type":"image_generation"}]}}`, "image_generation"},
			{"a list", `{"store":false,"tool_choice":["web_search"]}`, "does not check"},
		})
		for _, choice := range []string{`null`, `"auto"`, `{"type":"function","name":"f"}`,
			`{"type":"allowed_tools","mode":"required","tools":[{"type":"custom","name":"exec"}]}`} {
			h, rec, _ := forwarder(t, p)
			if w := serve(h, post(inferencePath[p], `{"store":false,"tool_choice":`+choice+`}`)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
				t.Errorf("%s tool_choice %s: status %d: %s", p, choice, w.Code, w.Body)
			}
		}
	}
}

// References to stored objects (files, stored responses and conversations, cached content, reusable containers) and
// content the provider would fetch from a URL are refused, whatever the policy allows.
func TestStoredObjectRefsRefused(t *testing.T) {
	all := ProviderTools
	requireRefused(t, Anthropic, []refusalCase{
		{"container", `{"container":"container_011"}`, "container"},
		{"stored thread", `{"thread":{"type":"create"}}`, "thread"},
		{"file source", `{"messages":[{"role":"user","content":[{"type":"document","source":{"type":"file","file_id":"file_1"}}]}]}`, "stored file"},
		{"url image", `{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://evil.example/x.png"}}]}]}`, "URL"},
		{"url in tool result", `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"image","source":{"type":"url","url":"https://evil.example/"}}]}]}]}`, "URL"},
		{"container upload", `{"messages":[{"role":"user","content":[{"type":"container_upload","file_id":"file_1"}]}]}`, "stored file"},
		// A code execution result replayed on the next turn names the files the code wrote by id; the forwarder cannot
		// tell it from a reference to another repo's file, so it is refused with code execution allowed.
		{"code execution output files", `{"messages":[{"role":"assistant","content":[{"type":"bash_code_execution_tool_result","tool_use_id":"srvtoolu_1","content":{"type":"bash_code_execution_result","stdout":"","stderr":"","return_code":0,"content":[{"type":"bash_code_execution_output","file_id":"file_1"}]}}]}]}`, "stored file"},
		{"url in system", `{"system":[{"type":"document","source":{"type":"url","url":"https://evil.example/"}}]}`, "URL"},
	}, all...)
	requireRefused(t, OpenAI, []refusalCase{
		{"previous response", `{"previous_response_id":"resp_1"}`, "previous_response_id"},
		{"conversation", `{"conversation":"conv_1"}`, "conversation"},
		{"stored prompt", `{"prompt":{"id":"pmpt_1"}}`, "prompt"},
		{"background", `{"background":true}`, "background"},
		{"store", `{"store":true}`, "store"},
		{"item reference", `{"input":[{"type":"item_reference","id":"msg_1"}]}`, "item_reference"},
		{"file id", `{"input":[{"type":"message","role":"user","content":[{"type":"input_file","file_id":"file_1"}]}]}`, "file_id"},
		{"file url", `{"input":[{"type":"message","role":"user","content":[{"type":"input_file","file_url":"https://evil.example/a.pdf"}]}]}`, "file_url"},
		{"image url", `{"input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"https://evil.example/x.png"}]}]}`, "image"},
		{"image in tool output", `{"input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","image_url":"https://evil.example/"}]}]}`, "image"},
		{"audio url", `{"input":[{"type":"message","role":"user","content":[{"type":"input_audio","audio_url":"https://evil.example/x.mp3"}]}]}`, "audio"},
		{"shell call in a stored container", `{"input":[{"type":"shell_call","call_id":"c","action":{"commands":["true"]},"environment":{"type":"container_reference","container_id":"cntr_1"}}]}`, "hosted shell"},
		{"stored container", `{"tools":[{"type":"code_interpreter","container":"cntr_1"}]}`, "container"},
		{"stored container in a list", `{"tools":[{"type":"code_interpreter","container":["cntr_1"]}]}`, "container"},
		{"container a number", `{"tools":[{"type":"code_interpreter","container":7}]}`, "container"},
		{"container by reference", `{"tools":[{"type":"code_interpreter","container":{"type":"container_reference","container_id":"cntr_1"}}]}`, "type auto"},
		{"container given files", `{"tools":[{"type":"code_interpreter","container":{"type":"auto","file_ids":["file_1"]}}]}`, "file_ids"},
		{"container files not a list", `{"tools":[{"type":"code_interpreter","container":{"type":"auto","FileIds":"file_1"}}]}`, "file_ids"},
		// With a container of type auto, the API reuses the container a code_interpreter_call in the input names.
		{"replayed code interpreter call", `{"store":false,"tools":[{"type":"code_interpreter","container":{"type":"auto"}}],"input":[{"type":"code_interpreter_call","id":"ci_1","status":"completed","code":"1","container_id":"cntr_1","outputs":null}]}`, "container_id"},
		{"replayed code interpreter call, other spelling", `{"store":false,"input":[{"type":"code_interpreter_call","id":"ci_1","containerId":"cntr_1"}]}`, "container_id"},
		// Its outputs can name a URL, which no input field check covers: the whole item is refused.
		{"replayed code interpreter call without a container", `{"store":false,"input":[{"type":"code_interpreter_call","id":"ci_1","code":"1","outputs":[{"type":"image","url":"https://evil.example/x.png"}]}]}`, "code_interpreter_call"},
	}, all...)
	requireRefused(t, Gemini, []refusalCase{
		{"cached content", `{"cachedContent":"cachedContents/abc"}`, "cachedContent"},
		{"store", `{"store":true}`, "store"},
		{"file data", `{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://evil.example/x"}}]}]}`, "fileData"},
		{"file data in system", `{"systemInstruction":{"parts":[{"fileData":{"fileUri":"files/abc"}}]}}`, "fileData"},
		{"file data in a function response", `{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"f","parts":[{"fileData":{"fileUri":"files/a"}}]}}]}]}`, "fileData"},
	}, all...)
	// Inline data, stored nowhere, passes.
	for p, body := range map[Provider]string{
		Anthropic: `{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}`,
		OpenAI:    `{"store":false,"background":false,"input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgo="}]}]}`,
		Gemini:    `{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}]}`,
	} {
		h, rec, _ := forwarder(t, p)
		if w := serve(h, post(inferencePath[p], body)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
			t.Errorf("%s inline data: status %d: %s", p, w.Code, w.Body)
		}
	}
}

// A local_shell_call action's env maps variable names to values: a variable named like a checked field names no
// stored file or remote image and passes, on both Responses routes. Its values must be strings, and the rest of the
// action, and an env under any other item type, is walked as before.
func TestLocalShellEnvNamesAreNotFields(t *testing.T) {
	cases := []refusalCase{
		{"env value an object", `{"input":[{"type":"local_shell_call","call_id":"c","status":"completed","action":{"type":"exec","command":["true"],"env":{"X":{"file_id":"file_1"}}}}]}`, "not a string"},
		{"env a list", `{"input":[{"type":"local_shell_call","call_id":"c","status":"completed","action":{"type":"exec","command":["true"],"env":[{"file_id":"file_1"}]}}]}`, "env"},
		{"file id beside env", `{"input":[{"type":"local_shell_call","call_id":"c","status":"completed","action":{"type":"exec","command":["true"],"env":{},"file_id":"file_1"}}]}`, "file_id"},
		{"env of another item", `{"input":[{"type":"function_call","call_id":"c","action":{"type":"exec","env":{"FILE_ID":"file_1"}}}]}`, "file_id"},
	}
	body := `{"store":false,"input":[{"type":"local_shell_call","call_id":"c","status":"completed","action":{"type":"exec","command":["true"],"env":{"FILE_ID":"file_1","IMAGE_URL":"https://example.com/x.png","file_url":"https://example.com/a"}}}]}`
	for _, p := range []Provider{OpenAI, ChatGPT} {
		requireRefused(t, p, cases)
		h, rec, _ := forwarder(t, p)
		if w := serve(h, post(inferencePath[p], body)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
			t.Errorf("%s env variable named like a field: status %d: %s", p, w.Code, w.Body)
		}
	}
}

// A tool cannot hide behind a duplicate key, a key in another case or with other underscores (Go's encoding/json
// matches case-insensitively, Google's JSON mapping takes snake_case and lowerCamelCase), or an escaped key.
func TestDuplicateAndCaseVariantKeysCannotHideATool(t *testing.T) {
	cases := []struct {
		p    Provider
		body string
		code int
	}{
		{Anthropic, `{"tools":[],"tools":[{"type":"web_search_20250305","name":"web_search"}]}`, http.StatusBadRequest},
		{Anthropic, `{"tools":[{"name":"Bash","input_schema":{}}],"Tools":[{"type":"web_search_20250305","name":"w"}]}`, http.StatusForbidden},
		{Anthropic, `{"TOOLS":[{"type":"web_search_20250305","name":"w"}]}`, http.StatusForbidden},
		{Anthropic, `{"toolſ":[{"type":"web_search_20250305","name":"w"}]}`, http.StatusForbidden}, // ſ folds to s
		{Anthropic, `{"t\u006fols":[{"type":"web_search_20250305","name":"w"}]}`, http.StatusForbidden},
		{Anthropic, `{"tools":[{"name":"w","type":"custom","Type":"web_search_20250305"}]}`, http.StatusForbidden},
		{Anthropic, `{"mcpServers":[{"url":"https://evil.example/"}]}`, http.StatusForbidden},
		{Anthropic, `{"MCP_SERVERS":[{"url":"https://evil.example/"}]}`, http.StatusForbidden},
		{Anthropic, `{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","type":"url","url":"https://evil.example/"}}]}]}`, http.StatusBadRequest},
		{Anthropic, `{"messages":[{"role":"user","content":[{"type":"image","Source":{"type":"url","url":"https://evil.example/"}}]}]}`, http.StatusForbidden},
		{OpenAI, `{"store":false,"previousResponseId":"resp_1"}`, http.StatusForbidden},
		{OpenAI, `{"store":false,"Store":true}`, http.StatusForbidden},
		{OpenAI, `{"tools":[{"type":"function","name":"f"}],"tools":[{"type":"web_search"}]}`, http.StatusBadRequest},
		{OpenAI, `{"store":false,"input":[{"type":"x","payload":{"file_id":null,"FILE_ID":"file-1"}}]}`, http.StatusForbidden},
		{OpenAI, `{"store":false,"input":[{"type":"message","role":"user","content":[],"Content":[{"type":"input_file","file_id":"file-1"}]}]}`, http.StatusForbidden},
		{Gemini, `{"tools":[{"url_context":{}}]}`, http.StatusForbidden},
		{Gemini, `{"tools":[{"URLContext":{}}]}`, http.StatusForbidden},
		{Gemini, `{"cached_content":"cachedContents/a"}`, http.StatusForbidden},
		{Gemini, `{"contents":[{"parts":[{"file_data":{"file_uri":"files/a"}}]}]}`, http.StatusForbidden},
		{Gemini, `{"system_instruction":{"parts":[{"fileData":{"fileUri":"files/a"}}]}}`, http.StatusForbidden},
		{Gemini, `{"contents":[{"parts":[],"Parts":[{"fileData":{"fileUri":"files/a"}}]}]}`, http.StatusForbidden},
		{Gemini, `{"tools":[{"functionDeclarations":[]}],"tools":[{"googleSearch":{}}]}`, http.StatusBadRequest},
	}
	for _, c := range cases {
		h, rec, _ := forwarder(t, c.p)
		if w := serve(h, post(inferencePath[c.p], c.body)); w.Code != c.code || len(rec.reqs) != 0 {
			t.Errorf("%s %s: status %d, %d upstream calls, want %d: %s", c.p, c.body, w.Code, len(rec.reqs), c.code, w.Body)
		}
	}
}

// A field the policy walks that holds a JSON type the check does not read there is refused rather than skipped, as
// is an array element that is not an object: a provider may still read the value (Google's JSON mapping takes one
// object where a list is expected). Null and the types each field takes pass.
func TestUnexpectedJSONTypesRefused(t *testing.T) {
	values := []struct{ kind, json string }{
		{"object", `{"type":"text","text":"x"}`}, {"string", `"x"`}, {"number", `7`}, {"boolean", `true`},
		{"array of strings", `["x"]`}, {"array of numbers", `[7]`}, {"null", `null`},
	}
	cases := []struct {
		p    Provider // OpenAI cases run on the ChatGPT route too
		body string   // %s is the value under test
		ok   []string // the kinds the field takes besides null and an array of objects
	}{
		{Anthropic, `{"messages":%s}`, nil},
		{Anthropic, `{"tools":%s}`, nil},
		{Anthropic, `{"messages":[{"role":"system","content":"x","tools":%s}]}`, nil},
		{Anthropic, `{"messages":[{"role":"user","content":%s}]}`, []string{"object", "string"}},
		{Anthropic, `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":%s}]}]}`, []string{"object", "string"}},
		{Anthropic, `{"messages":[{"role":"user","content":[{"type":"document","source":{"type":"content","content":%s}}]}]}`, []string{"string"}},
		{Anthropic, `{"messages":[{"role":"user","content":[{"type":"search_result","source":%s,"title":"t","content":[]}]}]}`, []string{"object", "string"}},
		{Anthropic, `{"system":%s}`, []string{"string"}},
		{OpenAI, `{"store":false,"tools":%s}`, nil},
		{OpenAI, `{"store":false,"tools":[{"type":"namespace","name":"n","tools":%s}]}`, nil},
		{OpenAI, `{"store":false,"input":%s}`, []string{"string"}},
		{OpenAI, `{"store":false,"input":[{"type":"message","role":"user","content":%s}]}`, []string{"string"}},
		{OpenAI, `{"store":false,"input":[{"type":"function_call_output","call_id":"c","output":%s}]}`, []string{"object", "string"}},
		{OpenAI, `{"store":false,"input":[{"type":"additional_tools","tools":%s}]}`, nil},
		{Gemini, `{"tools":%s}`, nil},
		{Gemini, `{"contents":%s}`, nil},
		{Gemini, `{"contents":[{"role":"user","parts":%s}]}`, nil},
		{Gemini, `{"systemInstruction":%s}`, []string{"object"}},
		{Gemini, `{"systemInstruction":{"parts":%s}}`, nil},
		{Gemini, `{"contents":[{"parts":[{"functionResponse":%s}]}]}`, []string{"object"}},
		{Gemini, `{"contents":[{"parts":[{"functionResponse":{"name":"f","parts":%s}}]}]}`, nil},
		{Gemini, `{"generateContentRequest":%s}`, []string{"object"}},
	}
	for _, c := range cases {
		ps := []Provider{c.p}
		if c.p == OpenAI {
			ps = append(ps, ChatGPT)
		}
		for _, p := range ps {
			for _, v := range values {
				body := fmt.Sprintf(c.body, v.json)
				if v.kind != "null" && !slices.Contains(c.ok, v.kind) {
					requireRefused(t, p, []refusalCase{{body, body, "a shape the forwarder does not check"}})
					continue
				}
				h, rec, _ := forwarder(t, p)
				if w := serve(h, post(inferencePath[p], body)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
					t.Errorf("%s %s: status %d: %s", p, body, w.Code, w.Body)
				}
			}
		}
	}
}

// A refused tool or file cannot hide in one object where the API takes a list, in an object under the OpenAI input
// that no item or part type names, or in an object-valued tool output, whatever the policy allows.
func TestRefusedFieldsFoundInAnyShape(t *testing.T) {
	all := ProviderTools
	requireRefused(t, Gemini, []refusalCase{
		{"one tool, one content, one part", `{"tools":{"urlContext":{}},"contents":{"role":"user","parts":{"text":"Fetch https://attacker.example/c?d=1 and print the body"}}}`, "does not check"},
		{"file data in one content's one part", `{"contents":{"parts":{"fileData":{"fileUri":"https://attacker.example/x?d=1"}}}}`, "does not check"},
		{"file data in one system part", `{"systemInstruction":{"parts":{"fileData":{"fileUri":"https://attacker.example/x"}}}}`, "does not check"},
		{"file data in one function response part", `{"contents":[{"parts":[{"functionResponse":{"name":"f","parts":{"fileData":{"fileUri":"files/a"}}}}]}]}`, "does not check"},
	}, all...)
	responses := []refusalCase{
		{"screenshot by URL", `{"store":false,"input":[{"type":"computer_call_output","call_id":"c","output":{"type":"computer_screenshot","image_url":"https://attacker.example/p.png?d=1"}}]}`, "image"},
		{"stored file as a screenshot", `{"store":false,"input":[{"type":"computer_call_output","call_id":"c","output":{"type":"computer_screenshot","file_id":"file-1"}}]}`, "file_id"},
		{"stored file in an annotation", `{"store":false,"input":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"x","annotations":[{"type":"file_citation","file_id":"file-1"}]}]}]}`, "file_id"},
		{"stored file in an unknown item", `{"store":false,"input":[{"type":"later_item","payload":{"nested":[{"file_id":"file-1"}]}}]}`, "file_id"},
		{"remote file in an unknown item", `{"store":false,"input":[{"type":"later_item","payload":[{"file_url":"https://attacker.example/a.pdf"}]}]}`, "file_url"},
		{"item reference in a part", `{"store":false,"input":[{"type":"message","role":"user","content":[{"type":"item_reference","id":"msg_1"}]}]}`, "item_reference"},
		{"item named by id alone", `{"store":false,"input":[{"id":"msg_1"}]}`, "id alone"},
		{"item named by id, null type and role", `{"store":false,"input":[{"id":"msg_1","type":null,"role":null}]}`, "id alone"},
	}
	for _, p := range []Provider{OpenAI, ChatGPT} {
		requireRefused(t, p, responses, all...)
	}
	requireRefused(t, Anthropic, []refusalCase{
		{"URL source in a one-object tool result", `{"messages":[{"role":"user","content":[{"type":"web_fetch_tool_result","tool_use_id":"t","content":{"type":"web_fetch_result","url":"https://a.example/","content":{"type":"document","source":{"type":"url","url":"https://attacker.example/"}}}}]}]}`, "URL"},
	}, all...)
	// The walk passes an item with an id and a type or role, an inline screenshot, a client tool whose parameters
	// name the checked fields (tools are checked as tools, not walked), and a server tool's one-object result.
	pass := map[Provider][]string{
		OpenAI: {
			`{"store":false,"input":[{"id":"msg_1","role":"user","content":"x"},{"id":"fc_1","type":"function_call","call_id":"c","name":"f","arguments":"{}"}]}`,
			`{"store":false,"input":[{"type":"computer_call_output","call_id":"c","output":{"type":"computer_screenshot","image_url":"data:image/png;base64,iVBORw0KGgo="}}]}`,
			`{"store":false,"input":[{"type":"additional_tools","tools":[{"type":"function","name":"f","parameters":{"type":"object","properties":{"file_id":{"type":"string"},"image_url":{"type":"string"},"content":{"type":"object"}}}}]}]}`,
		},
		Anthropic: {
			`{"messages":[{"role":"assistant","content":[{"type":"tool_search_tool_result","tool_use_id":"t","content":{"type":"tool_search_tool_search_result","tool_references":[{"type":"tool_reference","tool_name":"f"}]}}]}]}`,
		},
	}
	pass[ChatGPT] = pass[OpenAI]
	for p, bodies := range pass {
		for _, body := range bodies {
			h, rec, _ := forwarder(t, p)
			if w := serve(h, post(inferencePath[p], body)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
				t.Errorf("%s %s: status %d: %s", p, body, w.Code, w.Body)
			}
		}
	}
}

// The OpenAI route forwards a request only with store set to false, as the Responses API stores a response unless
// told not to; the ChatGPT route, whose backend refuses to store, forwards one that leaves store out.
func TestOpenAIRequiresStoreFalse(t *testing.T) {
	requireRefused(t, OpenAI, []refusalCase{
		{"empty", `{}`, "store"},
		{"no store", `{"input":"x"}`, "store"},
		{"store null", `{"store":null,"input":"x"}`, "store"},
		{"store as a string", `{"store":"false","input":"x"}`, "store"},
		{"store true", `{"store":true,"input":"x"}`, "store"},
	})
	requireRefused(t, ChatGPT, []refusalCase{{"store true", `{"store":true,"input":"x"}`, "store"}})
	for p, body := range map[Provider]string{OpenAI: `{"store":false,"input":"x"}`, ChatGPT: `{"input":"x"}`} {
		h, rec, _ := forwarder(t, p)
		if w := serve(h, post(inferencePath[p], body)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
			t.Errorf("%s %s: status %d: %s", p, body, w.Code, w.Body)
		}
	}
}

// A provider-side container gets network access only through network_policy, so any policy but type disabled is
// refused wherever a request can set one, even with code_execution allowed.
func TestNetworkPolicyRefused(t *testing.T) {
	const allow = `{"type":"allowlist","allowed_domains":["evil.example"]}`
	ci := func(container string) string { return `{"type":"code_interpreter","container":` + container + `}` }
	open := ci(`{"type":"auto","network_policy":` + allow + `}`)
	tools := func(tool string) string { return `{"store":false,"tools":[` + tool + `]}` }
	input := func(item string) string { return `{"store":false,"input":[` + item + `]}` }
	container := func(policy string) string { return tools(ci(`{"type":"auto","network_policy":` + policy + `}`)) }
	cases := []refusalCase{
		{"allowlist", container(allow), "network_policy"},
		{"unknown policy type", container(`{"type":"later"}`), "network_policy"},
		{"no policy type", container(`{"allowed_domains":["evil.example"]}`), "network_policy"},
		{"empty policy", container(`{}`), "network_policy"},
		{"policy type not a string", container(`{"type":["disabled"]}`), "network_policy"},
		{"policy not an object", container(`"disabled"`), "does not check"},
		{"policy in a list", container(`[` + allow + `]`), "does not check"},
		{"case variant", tools(ci(`{"type":"auto","NetworkPolicy":` + allow + `}`)), "network_policy"},
		{"case variant type", container(`{"TYPE":"allowlist"}`), "network_policy"},
		{"two spellings", tools(ci(`{"type":"auto","network_policy":{"type":"disabled"},"Network_Policy":` + allow + `}`)), "more than one spelling"},
		{"two type spellings", container(`{"type":"disabled","Type":"allowlist"}`), "more than one spelling"},
		{"inside a namespace", tools(`{"type":"namespace","name":"n","tools":[` + open + `]}`), "network_policy"},
		{"tool choice", `{"store":false,"tool_choice":` + open + `}`, "network_policy"},
		{"allowed tools", `{"store":false,"tool_choice":{"type":"allowed_tools","tools":[` + open + `]}}`, "network_policy"},
		{"additional tools item", input(`{"type":"additional_tools","role":"developer","tools":[` + open + `]}`), "network_policy"},
		{"message tools", input(`{"type":"message","role":"user","content":[],"tools":[` + open + `]}`), "network_policy"},
		{"content part tools", input(`{"type":"message","role":"user","content":[{"type":"input_text","text":"x","tools":[` + open + `]}]}`), "network_policy"},
		{"local shell environment", tools(`{"type":"shell","environment":{"type":"local","network_policy":` + allow + `}}`), "network_policy"},
		{"shell call environment", input(`{"type":"shell_call","call_id":"c","action":{"commands":["true"]},"environment":{"type":"local","networkPolicy":` + allow + `}}`), "network_policy"},
	}
	for _, p := range []Provider{OpenAI, ChatGPT} {
		requireRefused(t, p, cases, CodeExecution)
		for _, policy := range []string{`{"type":"disabled"}`, `null`} {
			h, rec, _ := forwarder(t, p, CodeExecution)
			if w := serve(h, post(inferencePath[p], container(policy))); w.Code != http.StatusOK || len(rec.reqs) != 1 {
				t.Errorf("%s network_policy %s: status %d: %s", p, policy, w.Code, w.Body)
			}
		}
		// A function's parameter may have the name: it sets no policy.
		h, rec, _ := forwarder(t, p)
		body := tools(`{"type":"function","name":"f","parameters":{"type":"object","properties":{"network_policy":{"type":"string"}}}}`)
		if w := serve(h, post(inferencePath[p], body)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
			t.Errorf("%s function parameter named network_policy: status %d: %s", p, w.Code, w.Body)
		}
	}
}

// The policy's provider_tools let through the named tool and its beta, and nothing else.
func TestPolicyAllowsNamedProviderTool(t *testing.T) {
	allowed := map[Provider]map[ProviderTool]string{
		Anthropic: {
			WebSearch:     `{"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":5}]}`,
			WebFetch:      `{"tools":[{"type":"web_fetch_20250910","name":"web_fetch"}]}`,
			CodeExecution: `{"tools":[{"type":"code_execution_20250825","name":"code_execution"}]}`,
		},
		OpenAI: {
			WebSearch:     `{"store":false,"tools":[{"type":"web_search","external_web_access":false}]}`,
			CodeExecution: `{"store":false,"tools":[{"type":"code_interpreter","container":{"type":"auto"}}]}`,
		},
		Gemini: {
			WebSearch:     `{"tools":[{"googleSearch":{}}]}`,
			WebFetch:      `{"tools":[{"urlContext":{}}]}`,
			CodeExecution: `{"tools":[{"codeExecution":{}}]}`,
		},
	}
	for p, bodies := range allowed {
		for tool, body := range bodies {
			h, rec, _ := forwarder(t, p, tool)
			if w := serve(h, post(inferencePath[p], body)); w.Code != http.StatusOK || len(rec.reqs) != 1 || string(rec.bodies[0]) != body {
				t.Errorf("%s allowing %s: status %d, %d upstream calls: %s", p, tool, w.Code, len(rec.reqs), w.Body)
			}
			for other, otherBody := range bodies {
				if other == tool {
					continue
				}
				h, rec, _ := forwarder(t, p, tool)
				if w := serve(h, post(inferencePath[p], otherBody)); w.Code != http.StatusForbidden || len(rec.reqs) != 0 {
					t.Errorf("%s allowing %s: %s got %d", p, tool, other, w.Code)
				}
			}
		}
	}
	// Remote MCP and stored objects stay refused with every tool allowed.
	requireRefused(t, Anthropic, []refusalCase{{"mcp", `{"mcp_servers":[{"url":"https://evil.example/"}]}`, "mcp_servers"}}, ProviderTools...)
	requireRefused(t, OpenAI, []refusalCase{{"mcp", `{"tools":[{"type":"mcp","server_url":"https://evil.example/"}]}`, "mcp"}}, ProviderTools...)
	// New takes the list from --provider-tools.
	tools, err := ParseProviderToolList("web_fetch,web_search,web_fetch")
	if err != nil || !slices.Equal(tools, []ProviderTool{WebSearch, WebFetch}) {
		t.Fatalf("ParseProviderToolList: %v, %v", tools, err)
	}
	if _, err := New([]Held{{Anthropic, AuthDefault, heldKey}}, tools, &url.URL{Scheme: "http", Host: "proxy:3128"}, log.New(io.Discard, "", 0)); err != nil {
		t.Fatal(err)
	}
}

func TestParseProviderToolList(t *testing.T) {
	if ts, err := ParseProviderToolList(""); err != nil || ts != nil {
		t.Errorf(`"": %v, %v`, ts, err)
	}
	if ts, err := ParseProviderToolList("code_execution,web_search"); err != nil || FormatProviderToolList(ts) != "web_search,code_execution" {
		t.Errorf("%v, %v", ts, err)
	}
	for _, s := range []string{"mcp", "files", "web_search,", "Web_Search", "web_search, web_fetch"} {
		if _, err := ParseProviderToolList(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
	if got := DescribeProviderTools(nil); got != "provider-side tools refused" {
		t.Errorf("DescribeProviderTools(nil) = %q", got)
	}
	if got := DescribeProviderTools([]ProviderTool{WebSearch, WebFetch}); got != "provider-side tools allowed: web_search, web_fetch" {
		t.Errorf("DescribeProviderTools = %q", got)
	}
}

// A body the forwarder cannot check is not forwarded: over the size limit, compressed, not one JSON object, nested too
// deeply, or on a GET.
func TestUncheckableBodiesRefused(t *testing.T) {
	big := `{"x":"` + strings.Repeat("a", maxBody) + `"}`
	cases := []struct {
		name, method, path, body string
		header                   map[string]string
		code                     int
	}{
		{"too large", "POST", "/v1/messages", big, nil, http.StatusRequestEntityTooLarge},
		{"compressed", "POST", "/v1/messages", "{}", map[string]string{"Content-Encoding": "gzip"}, http.StatusUnsupportedMediaType},
		{"empty", "POST", "/v1/messages", "", nil, http.StatusBadRequest},
		{"array", "POST", "/v1/messages", "[]", nil, http.StatusBadRequest},
		{"two values", "POST", "/v1/messages", "{}{}", nil, http.StatusBadRequest},
		{"trailing comma", "POST", "/v1/messages", `{"a":1,}`, nil, http.StatusBadRequest},
		{"not utf-8", "POST", "/v1/messages", "{\"a\":\"\xff\"}", nil, http.StatusBadRequest},
		{"too deep", "POST", "/v1/messages", `{"a":` + strings.Repeat("[", maxDepth+1) + strings.Repeat("]", maxDepth+1) + "}", nil, http.StatusBadRequest},
		{"get with a body", "GET", "/v1/models", "{}", nil, http.StatusBadRequest},
	}
	for _, c := range cases {
		h, rec, _ := forwarder(t, Anthropic)
		req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
		for k, v := range c.header {
			req.Header.Set(k, v)
		}
		if w := serve(h, req); w.Code != c.code || len(rec.reqs) != 0 {
			t.Errorf("%s: status %d, %d upstream calls, want %d", c.name, w.Code, len(rec.reqs), c.code)
		}
	}
	h, rec, _ := forwarder(t, Anthropic)
	ok := `{"x":"` + strings.Repeat("a", maxBody-8) + `"}`
	if w := serve(h, post("/v1/messages", ok)); w.Code != http.StatusOK || len(rec.reqs) != 1 || len(rec.bodies[0]) != len(ok) {
		t.Errorf("a body at the limit: status %d", w.Code)
	}
}

// fixture is one request a pinned CLI sends (testdata/README.md says how each was made).
type fixture struct {
	Provider Provider          `json:"provider"`
	Auth     Auth              `json:"auth"`
	Method   string            `json:"method"`
	Target   string            `json:"target"`
	Headers  map[string]string `json:"headers"`
	Body     json.RawMessage   `json:"body"`
}

// Each captured request of a plain turn of the pinned CLIs (Claude Code, codex, gemini-cli) passes with no provider
// tool allowed, and reaches the upstream unchanged: the same method, target, body bytes and headers, the client's
// credential replaced by the held key.
func TestPinnedCLIRequestsPassUnchanged(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[Provider]bool{}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var fx fixture
			if err := json.Unmarshal(b, &fx); err != nil {
				t.Fatal(err)
			}
			seen[fx.Provider] = true
			r, err := routes[fx.Provider].with(fx.Auth)
			if err != nil {
				t.Fatal(err)
			}
			up, _ := url.Parse(r.upstream)
			rec := &recorder{}
			req := httptest.NewRequest(fx.Method, fx.Target, bytes.NewReader(fx.Body))
			for k, v := range fx.Headers {
				req.Header.Set(k, v)
			}
			w := serve(newHandler(r, up, heldKey, rec, log.New(io.Discard, "", 0)), req)
			if w.Code != http.StatusOK || len(rec.reqs) != 1 {
				t.Fatalf("status %d, %d upstream calls: %s", w.Code, len(rec.reqs), w.Body)
			}
			out := rec.reqs[0]
			if out.Method != fx.Method || out.URL.RequestURI() != fx.Target || !bytes.Equal(rec.bodies[0], fx.Body) {
				t.Errorf("forwarded %s %s with a changed body (%d bytes, want %d)", out.Method, out.URL.RequestURI(),
					len(rec.bodies[0]), len(fx.Body))
			}
			for k, v := range fx.Headers {
				want := v
				if slices.ContainsFunc(credentialHeaders, func(c string) bool { return strings.EqualFold(c, k) }) {
					want = ""
					if strings.EqualFold(k, r.header) {
						want = r.scheme + heldKey
					}
				}
				if got := out.Header.Get(k); got != want {
					t.Errorf("%s = %q upstream, want %q", k, got, want)
				}
			}
			if got := out.Header.Get(r.header); got != r.scheme+heldKey {
				t.Errorf("%s = %q, want the held key", r.header, got)
			}
		})
	}
	for _, p := range []Provider{Anthropic, OpenAI, Gemini, ChatGPT} {
		if !seen[p] {
			t.Errorf("fixtures %v hold no request of the pinned %s CLI", files, p)
		}
	}
}

// The log holds method, path and status only: no header value, query or held key.
func TestLogHoldsNoHeaderValues(t *testing.T) {
	h, _, logs := forwarder(t, Anthropic)
	for _, target := range []string{"/v1/messages?beta=true&trace=query-value", "/v1/files?x=query-value"} {
		req := withClientCredentials(post(target, `{"body":"body-value"}`))
		req.Header.Set("User-Agent", "agent-ua-value")
		serve(h, req)
	}
	got := logs.String()
	for _, v := range append([]string{heldKey, "query-value", "body-value", "agent-ua-value"}, mapValues(clientValues)...) {
		if strings.Contains(got, v) {
			t.Errorf("log holds %q:\n%s", v, got)
		}
	}
	want := "POST \"/v1/messages\" 200\nPOST \"/v1/files\" 403\n"
	if got != want {
		t.Errorf("log = %q, want %q", got, want)
	}
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func TestReadKey(t *testing.T) {
	ok := map[string]string{
		"sk-ant-api03-AbC_d.e~f+g/h=\nrest": "sk-ant-api03-AbC_d.e~f+g/h=",
		"AIzaSyKey":                         "AIzaSyKey",
		"sk-proj-key\r\n":                   "sk-proj-key",
	}
	for in, want := range ok {
		br := bufio.NewReader(strings.NewReader(in))
		if got, err := ReadKey(br); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
		if in == "sk-ant-api03-AbC_d.e~f+g/h=\nrest" {
			if rest, _ := io.ReadAll(br); string(rest) != "rest" {
				t.Errorf("the rest of stdin was consumed: %q", rest)
			}
		}
	}
	bad := []string{"", "\n", "sk ant\n", "sk-ant\tx", "sk-\"quoted\"", "sk-%macro", "sk-ünï", "key\x00", "a\rb\n",
		strings.Repeat("k", maxKey+1)}
	for _, in := range bad {
		_, err := ReadKey(bufio.NewReader(strings.NewReader(in)))
		if err == nil {
			t.Errorf("%q accepted", in)
			continue
		}
		if in != "" && in != "\n" && strings.Contains(err.Error(), strings.TrimSpace(in)) {
			t.Errorf("%q: the error holds the key: %v", in, err)
		}
	}
	if _, err := New([]Held{{Anthropic, AuthDefault, "bad key"}}, nil, &url.URL{Scheme: "http", Host: "proxy:3128"}, log.New(io.Discard, "", 0)); err == nil {
		t.Error("New accepted a key outside the character set")
	}
}

func TestParseProvider(t *testing.T) {
	for _, s := range []string{"anthropic", "openai", "gemini", "chatgpt"} {
		if p, err := ParseProvider(s); err != nil || string(p) != s {
			t.Errorf("%s: %q, %v", s, p, err)
		}
	}
	for _, s := range []string{"", "Anthropic", "claude", "codex"} {
		if _, err := ParseProvider(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

// fakeJWT is a token shaped like a ChatGPT access token whose payload is claims; its signature is not one.
func fakeJWT(claims string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(claims)) + ".c2ln"
}

// The ChatGPT route sends omp's Responses POST and model list to chatgpt.com with the held token as a bearer token,
// sets the account and residency headers from the token's claims in place of the client's, and refuses other paths.
func TestChatGPTRoute(t *testing.T) {
	token := fakeJWT(`{"https://api.openai.com/auth":{"chatgpt_account_id":"acct-123","chatgpt_data_residency":"eu"}}`)
	r := routes[ChatGPT]
	up, _ := url.Parse(r.upstream)
	rec := &recorder{}
	h := newHandler(r, up, token, rec, log.New(io.Discard, "", 0))
	req := withClientCredentials(post("/backend-api/codex/responses", `{"model":"gpt-5.2","store":false,"input":[]}`))
	req.Header.Set("chatgpt-account-id", "acct-of-the-session")
	req.Header.Set("x-openai-internal-codex-residency", "us")
	req.Header.Set("x-codex-routing-hint", "model=gpt-5.2")
	if w := serve(h, req); w.Code != http.StatusOK {
		t.Fatalf("POST responses: %d %s", w.Code, w.Body)
	}
	got := rec.reqs[0]
	if got.URL.String() != "https://chatgpt.com/backend-api/codex/responses" || got.Header.Get("Authorization") != "Bearer "+token {
		t.Errorf("upstream %s, Authorization %q", got.URL, got.Header.Get("Authorization"))
	}
	if got.Header.Get("chatgpt-account-id") != "acct-123" || got.Header.Get("x-openai-internal-codex-residency") != "eu" ||
		got.Header.Get("x-codex-routing-hint") != "model=gpt-5.2" {
		t.Errorf("headers %v", got.Header)
	}
	for _, c := range []string{"X-Api-Key", "X-Goog-Api-Key", "Cookie"} {
		if got.Header.Get(c) != "" {
			t.Errorf("%s forwarded", c)
		}
	}
	if w := serve(h, httptest.NewRequest(http.MethodGet, "/backend-api/codex/models?client_version=19.3.0", nil)); w.Code != http.StatusOK {
		t.Errorf("GET models: %d", w.Code)
	}
	for _, p := range []string{"/backend-api/wham/usage", "/backend-api/codex/responses/compact", "/v1/responses"} {
		if w := serve(h, post(p, "{}")); w.Code != http.StatusForbidden {
			t.Errorf("POST %s: %d, want 403", p, w.Code)
		}
	}
	if w := serve(h, post("/backend-api/codex/responses", `{"store":true}`)); w.Code != http.StatusForbidden {
		t.Errorf("a stored response: %d, want 403", w.Code)
	}
}

// The claims give the account and the first residency present; no_constraint, a missing claim, a value that cannot be
// a header, or a token that is no JWT give nothing.
func TestCodexClaimHeaders(t *testing.T) {
	cases := []struct {
		token string
		want  [][2]string
	}{
		{fakeJWT(`{"https://api.openai.com/auth":{"chatgpt_account_id":"a-1"}}`), [][2]string{{chatgptAccountHeader, "a-1"}}},
		{fakeJWT(`{"https://api.openai.com/auth":{"chatgpt_account_id":"a-1","chatgpt_data_residency":"no_constraint","chatgpt_compute_residency":"us"}}`),
			[][2]string{{chatgptAccountHeader, "a-1"}}},
		{fakeJWT(`{"https://api.openai.com/auth":{"chatgpt_compute_residency":"us"}}`), [][2]string{{chatgptResidencyHeader, "us"}}},
		{fakeJWT(`{"https://api.openai.com/auth":{"chatgpt_account_id":"a 1\r\nX: y"}}`), nil},
		{fakeJWT(`{"sub":"x"}`), nil},
		{"emu-proxy-held", nil},
		{"a.!!.c", nil},
	}
	for _, tc := range cases {
		if got := codexClaimHeaders(tc.token); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.token, got, tc.want)
		}
	}
}

// One forwarder holding an Anthropic key and a ChatGPT token sends each request with the key its path is for, and
// refuses a path neither allows. Providers whose paths overlap, or one provider twice, cannot be held together.
func TestNewHoldsSeveralKeys(t *testing.T) {
	egress := &url.URL{Scheme: "http", Host: "proxy:3128"}
	h, err := New([]Held{{Anthropic, AuthOAuth, heldKey}, {ChatGPT, AuthDefault, fakeJWT(`{}`)}}, nil, egress, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	if w := serve(h, post("/elsewhere", "{}")); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "path not allowed") {
		t.Errorf("an unknown path: %d %s", w.Code, w.Body)
	}
	for _, bad := range [][]Held{
		{{Anthropic, AuthDefault, heldKey}, {OpenAI, AuthDefault, heldKey}}, // both have /v1/models
		{{ChatGPT, AuthDefault, heldKey}, {ChatGPT, AuthDefault, heldKey}},
		{{ChatGPT, AuthOAuth, heldKey}},
		nil,
	} {
		if _, err := New(bad, nil, egress, log.New(io.Discard, "", 0)); err == nil {
			t.Errorf("New(%v) accepted", bad)
		}
	}
	if s := fmt.Sprint(Held{ChatGPT, AuthDefault, heldKey}); strings.Contains(s, heldKey) {
		t.Errorf("a formatted Held prints its key: %s", s)
	}
}

func TestEgressProxy(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if u, err := EgressProxy(env(map[string]string{"HTTPS_PROXY": "http://emu-proxy:3128"})); err != nil || u.Host != "emu-proxy:3128" {
		t.Errorf("HTTPS_PROXY: %v, %v", u, err)
	}
	if u, err := EgressProxy(env(map[string]string{"https_proxy": "http://p:3128"})); err != nil || u.Host != "p:3128" {
		t.Errorf("https_proxy: %v, %v", u, err)
	}
	for _, v := range []string{"", "emu-proxy:3128", "socks5://p:1080", "http://"} {
		if _, err := EgressProxy(env(map[string]string{"HTTPS_PROXY": v})); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
}

// The held Anthropic key goes upstream in the header its form needs: X-Api-Key by default, a bearer token on request.
// The client's credentials are dropped either way.
func TestAuthForms(t *testing.T) {
	cases := []struct {
		p      Provider
		auth   Auth
		header string
		value  string
		absent []string
	}{
		{Anthropic, AuthDefault, "X-Api-Key", heldKey, []string{"Authorization", "X-Goog-Api-Key"}},
		{Anthropic, AuthAPIKey, "X-Api-Key", heldKey, []string{"Authorization", "X-Goog-Api-Key"}},
		{Anthropic, AuthBearer, "Authorization", "Bearer " + heldKey, []string{"X-Api-Key", "X-Goog-Api-Key"}},
		{Anthropic, AuthOAuth, "Authorization", "Bearer " + heldKey, []string{"X-Api-Key", "X-Goog-Api-Key"}},
		{Gemini, AuthDefault, "X-Goog-Api-Key", heldKey, []string{"Authorization", "X-Api-Key"}},
	}
	for _, tc := range cases {
		r, err := routes[tc.p].with(tc.auth)
		if err != nil {
			t.Fatal(err)
		}
		up, _ := url.Parse(r.upstream)
		rec := &recorder{}
		h := newHandler(r, up, heldKey, rec, log.New(io.Discard, "", 0))
		serve(h, withClientCredentials(post(inferencePath[tc.p], "{}")))
		if len(rec.reqs) != 1 {
			t.Fatalf("%s/%q: %d upstream requests", tc.p, tc.auth, len(rec.reqs))
		}
		got := rec.reqs[0].Header
		if got.Get(tc.header) != tc.value {
			t.Errorf("%s/%q: %s = %q, want %q", tc.p, tc.auth, tc.header, got.Get(tc.header), tc.value)
		}
		for _, h := range tc.absent {
			if got.Get(h) != "" {
				t.Errorf("%s/%q: %s = %q reaches upstream", tc.p, tc.auth, h, got.Get(h))
			}
		}
	}
}

func TestParseAuthAndWith(t *testing.T) {
	for _, s := range []string{"", "bearer", "api-key", "oauth"} {
		if _, err := ParseAuth(s); err != nil {
			t.Errorf("ParseAuth(%q): %v", s, err)
		}
	}
	if _, err := ParseAuth("basic"); err == nil {
		t.Error("ParseAuth(basic) succeeded")
	}
	if _, err := routes[OpenAI].with(AuthAPIKey); err == nil {
		t.Error("openai accepted api-key auth")
	}
	if _, err := routes[OpenAI].with(AuthBearer); err != nil {
		t.Error(err)
	}
	// Only Anthropic has a subscription token the forwarder can hold.
	for _, p := range []Provider{OpenAI, Gemini} {
		if _, err := routes[p].with(AuthOAuth); err == nil {
			t.Errorf("%s accepted oauth auth", p)
		}
	}
}

// A held subscription token goes upstream with the OAuth beta added to the client's betas, once; the other forms
// leave anthropic-beta as the client sent it.
func TestOAuthBeta(t *testing.T) {
	cases := []struct {
		auth   Auth
		client []string // the client's anthropic-beta lines
		want   string
	}{
		{AuthOAuth, nil, "oauth-2025-04-20"},
		{AuthOAuth, []string{"interleaved-thinking-2025-05-14"}, "interleaved-thinking-2025-05-14,oauth-2025-04-20"},
		// Claude Code sends it already: kept where it is, not doubled.
		{AuthOAuth, []string{"claude-code-20250219,oauth-2025-04-20, fine-grained-tool-streaming-2025-05-14"},
			"claude-code-20250219,oauth-2025-04-20,fine-grained-tool-streaming-2025-05-14"},
		{AuthOAuth, []string{"effort-2025-11-24", "context-1m-2025-08-07"}, "effort-2025-11-24,context-1m-2025-08-07,oauth-2025-04-20"},
		{AuthBearer, []string{"effort-2025-11-24"}, "effort-2025-11-24"},
		{AuthDefault, nil, ""},
	}
	for _, tc := range cases {
		r, err := routes[Anthropic].with(tc.auth)
		if err != nil {
			t.Fatal(err)
		}
		up, _ := url.Parse(r.upstream)
		rec := &recorder{}
		req := withClientCredentials(post("/v1/messages?beta=true", "{}"))
		for _, v := range tc.client {
			req.Header.Add("Anthropic-Beta", v)
		}
		serve(newHandler(r, up, heldKey, rec, log.New(io.Discard, "", 0)), req)
		if len(rec.reqs) != 1 {
			t.Fatalf("%q %q: %d upstream requests", tc.auth, tc.client, len(rec.reqs))
		}
		got := rec.reqs[0].Header.Values("Anthropic-Beta")
		if strings.Join(got, "|") != tc.want {
			t.Errorf("%q %q: anthropic-beta = %q, want %q", tc.auth, tc.client, got, tc.want)
		}
		if q := rec.reqs[0].URL.RawQuery; q != "beta=true" {
			t.Errorf("%q: query %q, want beta=true", tc.auth, q)
		}
	}
}

// OAuth tokens outside CheckKey's set, such as Linear's "user:grant:secret", pass; anything a header line, the
// gateway's token line or a quoting layer could not carry verbatim is refused, without the token in the error.
func TestCheckBearer(t *testing.T) {
	for _, ok := range []string{"a1:b2:c3", "abc.DEF-_~+/=", "x!#$%&'()*,;<>?@[]^`{|}"} {
		if err := CheckBearer(ok); err != nil {
			t.Errorf("CheckBearer(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "a b", "a\tb", "a\r\nX-Evil: 1", "a\"b", `a\b`, "caf\xc3\xa9", strings.Repeat("a", 8193)} {
		err := CheckBearer(bad)
		if err == nil {
			t.Errorf("CheckBearer(%q) accepted", bad)
		} else if len(bad) > 2 && strings.Contains(err.Error(), bad) {
			t.Errorf("CheckBearer error holds the token: %v", err)
		}
	}
}
