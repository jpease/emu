package keyproxy

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

// commonHeaders are the request headers every route forwards, lower case. A route adds its own (route.headers); every
// other header is dropped, the client's credentials, cookies and re-scoping headers (OpenAI-Organization,
// OpenAI-Project, X-Goog-User-Project, Anthropic-Workspace-Id, X-HTTP-Method-Override) among them. An entry ending
// in `*` names a prefix.
var commonHeaders = []string{"content-type", "accept", "accept-encoding", "user-agent"}

// The routes' own headers: what the provider's SDK and the pinned CLI send for plain inference, as captured from one
// plain turn of each pinned CLI (testdata/README.md), plus names read from the CLIs' binaries for requests a plain turn
// did not make (x-claude-code-* beyond the session id, x-client-request-id on Anthropic, codex's conversation id and
// Responses timing opt-in); omp's ChatGPT ones (session and thread ids, x-codex-* among them the routing hint and turn
// state, the sub-agent and Responses Lite markers) from its 19.3.0 sources (pi-ai providers/openai-codex-responses.ts
// createCodexHeaders), which cover codex's on that route. The ChatGPT account and residency headers are not forwarded: the forwarder sets them from the
// held token. None of the captured additions re-scopes the key, makes the provider act for the session or carries a
// host value (DECISIONS D-026): anthropic-dangerous-direct-browser-access only asks the API for CORS response headers,
// which nothing in a session reads; x-openai-internal-codex-responses-lite selects the Responses request shape codex
// 0.172.0 sends (its tools in an additional_tools input item, which the body policy checks like the top-level tools);
// x-gemini-api-privileged-user-id is gemini-cli's installation id, a random UUID kept in the session's own HOME, and
// names no project or account; accept-language (`*`) and sec-fetch-mode (`cors`) are gemini-cli's fetch defaults.
var (
	anthropicHeaders = []string{"anthropic-version", strings.ToLower(betaHeader), "x-stainless-*", "x-app",
		"x-claude-code-*", "x-client-request-id", "anthropic-dangerous-direct-browser-access"}
	openAIHeaders = []string{"openai-beta", "x-stainless-*", "originator", "version", "session_id", "session-id",
		"thread-id", "conversation_id", "x-client-request-id", "x-codex-*", "x-responsesapi-include-timing-metrics",
		"x-openai-internal-codex-responses-lite"}
	geminiHeaders  = []string{"x-goog-api-client", "x-gemini-api-privileged-user-id", "accept-language", "sec-fetch-mode"}
	chatgptHeaders = []string{"originator", "version", "session-id", "thread-id", "x-client-request-id", "x-codex-*",
		"x-openai-subagent", "x-openai-internal-codex-responses-lite"}
)

// forwards reports whether the forwarder passes a client's header name on route r.
func (r route) forwards(name string) bool {
	l := strings.ToLower(name)
	match := func(e string) bool {
		if p, ok := strings.CutSuffix(e, "*"); ok {
			return strings.HasPrefix(l, p)
		}
		return l == e
	}
	return slices.ContainsFunc(commonHeaders, match) || slices.ContainsFunc(r.headers, match)
}

// filterHeaders drops every header of h that r does not forward.
func (r route) filterHeaders(h http.Header) {
	for name := range h {
		if !r.forwards(name) {
			h.Del(name)
		}
	}
}

// claudeBetas are the anthropic-beta values a request may carry: Claude Code's beta registry (read from the pinned
// 2.1.331 binary), less every beta that turns on a provider-side tool (advisor-tool, web-search-results-only), a
// remote MCP server, stored files, server-held threads or memory, or a remote environment, and less resumption and
// subagent-review, whose effect the binary does not show; plus tool-provenance, which lets a tool definition say who
// owns it (D-571; newer Claude Code and omp send it on a plain turn);
// mid-conversation-system (a system message inside messages), token-counting (the SDK's count_tokens beta, on an
// allowlisted path), fine-grained-tool-streaming, which older Claude Code versions sent, and
// mid-conversation-output-config, which omp 19.3.0 sends on a plain turn (#180). The route's oauthBeta, the betas of
// allowed provider tools (toolBetas) and the repo's allow_betas (route.allowing) come on top. A request naming any
// other beta is refused, so a new beta after a pin bump fails visibly until it is reviewed here.
var claudeBetas = []string{
	"claude-code-20250219", "interleaved-thinking-2025-05-14", "fine-grained-tool-streaming-2025-05-14",
	"context-1m-2025-08-07", "context-management-2025-06-27", "structured-outputs-2025-12-15",
	"advanced-tool-use-2025-11-20", "tool-search-tool-2025-10-19", "effort-2025-11-24", "task-budgets-2026-03-13",
	"prompt-caching-scope-2026-01-05", "prompt-caching-evict-2026-05-12", "cache-keepalive-2026-09-03",
	"extended-cache-ttl-2025-04-11", "fast-mode-2026-02-01", "redact-thinking-2026-02-12",
	"thinking-resumption-2026-07-17", "thinking-token-count-2026-05-13", "afk-mode-2026-01-31",
	"cache-diagnosis-2026-04-07", "context-hint-2026-04-09", "per-turn-control-2026-07-01", "timing-2026-09-09",
	"mid-conversation-tool-changes-2026-07-01", "mid-conversation-system-2026-04-07",
	"mid-conversation-system-clear-at-2026-08-21", "inline-tools-2026-09-15", "server-side-fallback-2026-06-01",
	"server-side-fallback-2026-07-01", "program-use-case-ids-2026-09-17", "fallback-credit-2026-06-01",
	"auto-mode-classifier-2026-07-16", "claude-code-side-query-2026-09-29", "dangerous-tool-use-2026-09-03",
	"thinking-display-updates-2026-08-18", "thinking-binding-controls-2026-08-01",
	"mid-conversation-output-config-2026-07-01", "token-counting-2024-11-01", "tool-provenance-2026-10-26",
}

// toolBetas are the beta prefixes that turn on a provider-side tool; a request may name one only when its tool is
// allowed.
var toolBetas = map[string]ProviderTool{"web-search-": WebSearch, "web-fetch-": WebFetch, "code-execution-": CodeExecution}

// splitBetas is the betas of anthropic-beta header lines, in order, trimmed, without empty entries.
func splitBetas(values []string) []string {
	var betas []string
	for _, v := range values {
		for b := range strings.SplitSeq(v, ",") {
			if b = strings.TrimSpace(b); b != "" {
				betas = append(betas, b)
			}
		}
	}
	return betas
}

// betaRefusal is why the betas in values are not forwarded, or "". Only a route with a beta list checks them.
func (r route) betaRefusal(values []string, tools toolSet) string {
	if r.betas == nil {
		return ""
	}
	for _, b := range splitBetas(values) {
		if !r.betaAllowed(b, tools) {
			return "the anthropic-beta " + quote(b) + " is not forwarded"
		}
	}
	return ""
}

func (r route) betaAllowed(b string, tools toolSet) bool {
	if slices.Contains(r.betas, b) || (r.oauthBeta != "" && b == r.oauthBeta) {
		return true
	}
	for prefix, t := range toolBetas {
		if strings.HasPrefix(b, prefix) && tools.has(t) {
			return true
		}
	}
	return false
}

// betaName is the shape of every dated Anthropic beta: lowercase words, then a date (claude-code-20250219 is the one
// older, undated shape and is built in).
var betaName = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*-[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// ParseBeta checks one allow_betas value: a name-YYYY-MM-DD beta that does not turn on a provider-side tool, which
// provider_tools alone allows.
func ParseBeta(s string) (string, error) {
	if !betaName.MatchString(s) {
		return "", fmt.Errorf("allow_betas: %q is not a beta name of the form name-YYYY-MM-DD", s)
	}
	for prefix := range toolBetas {
		if strings.HasPrefix(s, prefix) {
			return "", fmt.Errorf("allow_betas: %q turns on a provider-side tool; allow it with provider_tools", s)
		}
	}
	return s, nil
}

// ParseBetaList parses the --allow-betas value: names separated by commas, "" for none.
func ParseBetaList(s string) ([]string, error) {
	var out []string
	if s == "" {
		return nil, nil
	}
	for v := range strings.SplitSeq(s, ",") {
		b, err := ParseBeta(v)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, b) {
			out = append(out, b)
		}
	}
	return out, nil
}

// FormatBetaList is betas as --allow-betas takes it.
func FormatBetaList(betas []string) string { return strings.Join(betas, ",") }

// allowing is r that also lets through betas; a route that does not check betas stays unchecked.
func (r route) allowing(betas []string) route {
	if r.betas != nil {
		r.betas = append(slices.Clone(r.betas), betas...)
	}
	return r
}
