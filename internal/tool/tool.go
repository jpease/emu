// Package tool is the table of supported tools: their names, provider keys and flags.
package tool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/login"
	"github.com/jpease/emu/internal/secretstore"
	"github.com/jpease/emu/internal/sys"
)

func ToolNames() []string {
	specs := ToolTable()
	names := make([]string, len(specs))
	for i, s := range specs {
		names[i] = string(s.Tool)
	}
	return names
}

// YoloFlag is each tool's "skip permission prompts" flag (the sandbox is the permission boundary).
func YoloFlag(tool Tool) string {
	switch tool {
	case ToolClaude:
		return "--dangerously-skip-permissions"
	case ToolCodex:
		return "--dangerously-bypass-approvals-and-sandbox"
	case ToolGemini:
		return "--yolo"
	case ToolOmp:
		return "--auto-approve"
	}
	return ""
}

// PromptArgs are the tool arguments that run t once, without a terminal, on prompt (a task's start prompt), with the
// structured output that carries the conversation's id (Capture) for the tools whose conversation a later
// emu task send resumes, and on model through the tool's own flag when model is not "" (ModelArgs). The prompt is one
// argument that must not start with "-", so no tool reads it as a flag, and for omp and codex it follows "--", which
// ends the tool's options: the text is never a file (omp's @PATH), a flag or a subcommand (codex exec review). The
// shell tool takes no prompt.
func PromptArgs(t Tool, prompt, model string) ([]string, error) {
	if err := checkArgText(prompt); err != nil {
		return nil, err
	}
	m, err := ModelArgs(t, model)
	if err != nil {
		return nil, err
	}
	switch t {
	case ToolClaude:
		// stream-json with -p needs --verbose (claude 2.1.352 refuses it otherwise).
		return append([]string{"-p", prompt, "--output-format", "stream-json", "--verbose"}, m...), nil
	case ToolGemini:
		return []string{"-p", prompt}, nil
	case ToolOmp:
		return append(append([]string{"-p", "--mode", "json"}, m...), "--", prompt), nil
	case ToolCodex:
		return append(append([]string{"exec", "--json"}, m...), "--", prompt), nil
	}
	return nil, sys.Errorf("the %s tool takes no prompt; a task runs claude, codex, gemini or omp", t)
}

// BuffersOutput reports whether t run with args prints nothing until its turn ends, so a silent run is its normal case
// and an idle limit would end a healthy one: claude without a terminal (-p, --print) answers in one JSON document unless
// asked to stream, and gemini with a prompt (-p, --prompt) and --output-format json (-o json) collects the reply and
// prints one document at the end (gemini-cli 0.71.1, runNonInteractive). gemini's default text and stream-json formats
// write the model's text and tool events as they arrive. Interactive claude and gemini, codex and omp write as they go,
// and so do the forms PromptArgs runs: claude -p --output-format stream-json prints one event per message and tool
// result (a claude task still gets no idle default, DECISIONS D-564), codex exec --json prints one JSONL event per server notification as the turn
// proceeds (codex 0.172.0, codex-rs/exec event_processor_with_jsonl_output.rs emit), and omp -p --mode json writes one
// JSON line per session event as it happens (omp 19.3.0, src/modes/print-mode.ts session.subscribe); neither buffers.
func BuffersOutput(t Tool, args []string) bool {
	switch t {
	case ToolClaude:
		printing := false
		for _, a := range args {
			switch a {
			case "-p", "--print":
				printing = true
			case "stream-json", "--output-format=stream-json":
				return false
			}
		}
		return printing
	case ToolGemini:
		return geminiBuffersJSON(args)
	}
	return false
}

// geminiBuffersJSON reports whether gemini args name a prompt and, last of any, the json output format.
func geminiBuffersJSON(args []string) bool {
	printing, json := false, false
	for i, a := range args {
		switch {
		case a == "-p" || a == "--prompt" || strings.HasPrefix(a, "--prompt="):
			printing = true
		case a == "-o" || a == "--output-format":
			json = i+1 < len(args) && args[i+1] == "json"
		case a == "-o=json" || a == "--output-format=json":
			json = true
		case strings.HasPrefix(a, "-o=") || strings.HasPrefix(a, "--output-format="):
			json = false
		}
	}
	return printing && json
}

// maxModelLen bounds a model name: provider-qualified names such as "openai/gpt-5.2" are the longest in use.
const maxModelLen = 64

// modelShape is a model name: letters, digits and . _ - / : only, starting with a letter or digit so no tool reads it
// as a flag, and no space, quote or other character a shell would treat specially.
var modelShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:-]*$`)

// ParseModel returns model when it is a short identifier a task may name: at most 64 characters of letters, digits and
// . _ - / :, starting with a letter or digit. It is only ever one argument after the tool's own model flag.
func ParseModel(model string) (string, error) {
	if len(model) > maxModelLen || !modelShape.MatchString(model) {
		return "", sys.UsageError{Msg: fmt.Sprintf("not a model name: %q (at most %d letters, digits and . _ - / :, starting with a letter or digit)", model, maxModelLen)}
	}
	return model, nil
}

// TakesModel reports whether emu passes a model to t: claude, codex and omp, whose model flag was read from the
// installed CLI's help. gemini's flag was never checked against an installed tool, and shell has no model.
func TakesModel(t Tool) bool {
	return t == ToolClaude || t == ToolCodex || t == ToolOmp
}

// ModelArgs are the arguments that make t run on model: its own flag and the name as a separate argument (claude
// `--model M`, codex `--model M`, omp `--model M`), never a string a shell reads. "" is no choice: no arguments.
func ModelArgs(t Tool, model string) ([]string, error) {
	if model == "" {
		return nil, nil
	}
	if _, err := ParseModel(model); err != nil {
		return nil, err
	}
	if !TakesModel(t) {
		return nil, sys.Errorf("emu passes no model to the %s tool; a task picks a model for claude, codex or omp", t)
	}
	return []string{"--model", model}, nil
}

// checkArgText refuses text that a tool would read as a flag when it is one argument.
func checkArgText(text string) error {
	if strings.HasPrefix(text, "-") {
		return sys.Errorf("the text starts with %q, which the tool would read as a flag", "-")
	}
	return nil
}

// Tool is one of the programs emu run starts. Only ParseTool constructs values from user input.
type Tool string

// The tools emu run starts.
const (
	ToolClaude Tool = "claude"
	ToolCodex  Tool = "codex"
	ToolGemini Tool = "gemini"
	ToolOmp    Tool = "omp"
	ToolShell  Tool = "shell"
)

// ToolSpec is one row of the tool table: a tool and the only env-file variables a session of it receives.
type ToolSpec struct {
	Tool Tool
	Keys []string
}

// ToolTable is the single table of tools. A session never sees another tool's credentials.
func ToolTable() []ToolSpec {
	return []ToolSpec{
		{ToolClaude, []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"}},
		{ToolCodex, []string{"OPENAI_API_KEY"}},
		// NO_BROWSER selects the manual-code login. The Google login requests the cloud-platform scope, so
		// GEMINI_API_KEY is the supported credential.
		{ToolGemini, []string{"GEMINI_API_KEY", "NO_BROWSER"}},
		// omp's Anthropic provider, through the key forwarder only; its ChatGPT provider is the shared omp login.
		{ToolOmp, []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY"}},
		{ToolShell, nil},
	}
}

// ParseTool accepts the tool names of the table.
func ParseTool(s string) (Tool, error) {
	for _, spec := range ToolTable() {
		if string(spec.Tool) == s {
			return spec.Tool, nil
		}
	}
	return "", sys.UsageError{Msg: "unknown tool: " + s}
}

// providerKeys are the only variables from the env file a session of t receives.
func (t Tool) providerKeys() []string {
	for _, spec := range ToolTable() {
		if spec.Tool == t {
			return spec.Keys
		}
	}
	return nil
}

// TrustWorkspaceEnv is the variable gemini-cli 0.71.1 reads, before any settings file, to trust the current folder.
const TrustWorkspaceEnv = "GEMINI_CLI_TRUST_WORKSPACE"

// OmpSettingsFile is omp's settings overlay in the image and the golden (image/omp-settings.yml): no update or plugin
// check, no model discovery for the providers emu does not configure, whose hosts the session cannot reach, and no
// first-run setup.
const OmpSettingsFile = "/etc/emu-omp-settings.yml"

// SandboxEnv is what the sandboxed routes (the container and the macOS VM) set in every session of t, whatever its login
// and whether or not the env file holds a key. gemini-cli's `-p` exits 55 in a folder it does not trust, and the
// sandbox is the boundary, so every Gemini session trusts its workspace. TrustWorkspaceEnv has the effect of
// folder trust off, outranks the user's own settings without writing to them, and needs nothing from the image. omp
// 19.3.0 reads PI_CONFIG_FILES as settings overlays on top of the repo's own settings, never written back.
func (t Tool) SandboxEnv() []string {
	switch t {
	case ToolGemini:
		return []string{TrustWorkspaceEnv + "=true"}
	case ToolOmp:
		return []string{"PI_CONFIG_FILES=" + OmpSettingsFile}
	}
	return nil
}

// PlaceholderKey is what a session sees in place of a provider key the key forwarder holds.
const PlaceholderKey = "emu-proxy-held"

// Forwarding is how a tool's sessions reach their provider through the key forwarder (cmd/emu-keyproxy) when the env
// file holds the tool's API key, or a shared login's access token is held for it: the forwarder holds the key, and the
// session gets the forwarder's URL and placeholders.
type Forwarding struct {
	Provider     keyproxy.Provider
	Keys         []string // the env-file variables that can hold the key, preferred first; none reaches the session
	BaseURL      string   // the variable the tool reads its API base URL from, set to the forwarder's URL
	Placeholders []string // variables set to PlaceholderKey, so the tool sends API requests at all
	SessionVars  []string // further KEY=VALUE variables the session gets
	// Forms are the Keys that go upstream in another form than the provider's default, by name.
	Forms map[string]KeyForm
	// ConfigKey names a tool config key that carries the base URL instead of BaseURL's variable: the session's tool
	// gets `-c ConfigKey="<url><URLPath>"` ahead of its own arguments. BaseURL is then empty.
	ConfigKey string
	URLPath   string // appended to the forwarder's URL in ConfigKey's value
	// NoWebSearch are arguments the tool gets ahead of its own when the host policy does not allow the provider's web
	// search (provider_tools), so a plain turn never asks for the tool the forwarder refuses.
	NoWebSearch []string
	// Files are the session's files that point the tool at the forwarder at url or hold its placeholder, for a tool that
	// takes either from a file only; the route stages them (login.Stage), and the link step places them.
	Files func(url string) []login.SessionFile
}

// KeyForm is how one of a Forwarding's Keys differs from the provider's default when it is the key held.
type KeyForm struct {
	Auth         keyproxy.Auth // how the forwarder presents it upstream
	Placeholders []string      // the session's placeholders in place of the Forwarding's, when not nil
	Placeholder  string        // the placeholders' value in place of PlaceholderKey, when not ""
}

// OmpOAuthPlaceholder is an omp session's placeholder for a held subscription token: omp 19.3.0 takes its Anthropic
// OAuth path (Bearer and the oauth beta) only for a token containing sk-ant-oat (pi-catalog utils.ts), and its
// API-key path, in its own identity, for anything else (docs/design/omp-and-shared-logins.md 2.3).
const OmpOAuthPlaceholder = "sk-ant-oat01-" + PlaceholderKey

// forwardings are the tools whose keys the forwarder holds; one tool's key per session. The others keep their keys in
// the session.
var forwardings = map[Tool]Forwarding{
	// A bearer token needs no approval prompt in Claude Code, unlike ANTHROPIC_API_KEY. A subscription token from
	// `claude setup-token` is preferred when the env file holds one, and the session gets the placeholder in
	// CLAUDE_CODE_OAUTH_TOKEN alone: Claude Code 2.1.331 then sends its OAuth requests (Authorization: Bearer and the
	// oauth-2025-04-20 beta) to ANTHROPIC_BASE_URL, checked with a fake token and a local listener. An
	// ANTHROPIC_AUTH_TOKEN beside it would take over as a plain bearer token.
	ToolClaude: {Provider: keyproxy.Anthropic,
		Keys:    []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"},
		BaseURL: "ANTHROPIC_BASE_URL", Placeholders: []string{"ANTHROPIC_AUTH_TOKEN"},
		Forms: map[string]KeyForm{
			"CLAUDE_CODE_OAUTH_TOKEN": {Auth: keyproxy.AuthOAuth, Placeholders: []string{"CLAUDE_CODE_OAUTH_TOKEN"}},
			"ANTHROPIC_AUTH_TOKEN":    {Auth: keyproxy.AuthBearer},
		}},
	// gemini-cli 0.71.1 (checked by running it, with a fake key):
	//   - Its docs require HTTPS for GOOGLE_GEMINI_BASE_URL outside localhost, but the code only checks that the URL
	//     parses, so the plain-HTTP sidecar URL works. A pin bump that starts enforcing the rule must fail loudly:
	//     the integration test has to catch it, not let sessions fall back silently.
	//   - A base URL selects its "gateway" auth type (GEMINI_API_KEY is not needed), but `-p` validates the type with a
	//     check that does not know "gateway" and exits 41 "Invalid auth method selected.", with or without a key.
	//     Selecting "gemini-api-key" in settings passes it, and that type needs a key, hence the placeholder (sent as
	//     x-goog-api-key, which the forwarder replaces). The setting reaches the CLI as a system settings file baked into
	//     the image, named by GEMINI_CLI_SYSTEM_SETTINGS_PATH only in a session with a held key; the user's own settings
	//     files are untouched. An image without the file leaves `-p` failing as above. The file selects the auth type
	//     only: folder trust is not tied to a held key (SandboxEnv).
	ToolGemini: {Provider: keyproxy.Gemini, Keys: []string{"GEMINI_API_KEY"}, BaseURL: "GOOGLE_GEMINI_BASE_URL",
		Placeholders: []string{"GEMINI_API_KEY"},
		SessionVars:  []string{"GEMINI_CLI_SYSTEM_SETTINGS_PATH=/etc/emu-gemini-held-key.json"}},
	// codex 0.172.0 (checked by running it, with a fake key) reads its base URL from the config key openai_base_url,
	// not from OPENAI_BASE_URL, and accepts the plain placeholder. The forwarder refuses its Responses WebSocket (a GET
	// upgrade of /v1/responses); codex then falls back to HTTPS and sends the turn as a POST of /v1/responses (seen in a
	// capture against a listener refusing the upgrade, after seven WebSocket attempts). Neither goes to
	// api.openai.com directly. Its top-level config key web_search takes live, indexed, cached or disabled (the
	// binary's own help text); the hosted search it turns on is a provider-side tool, so a session whose policy does
	// not allow web_search gets it disabled. codex 0.173.0 at a terminal opens its sign-in screen whatever
	// OPENAI_API_KEY holds, unless auth.json has a credential, so the session gets the shared login's auth.json too.
	ToolCodex: {Provider: keyproxy.OpenAI, Keys: []string{"OPENAI_API_KEY"}, Placeholders: []string{"OPENAI_API_KEY"},
		ConfigKey: codexBaseURL, URLPath: "/v1", NoWebSearch: codexNoWebSearch, Files: codexFiles},
	// omp 19.3.0 reads ANTHROPIC_BASE_URL for its first-party Anthropic provider, and ANTHROPIC_OAUTH_TOKEN before
	// ANTHROPIC_API_KEY (pi-ai providers/anthropic-state.ts, registry/hooks/env.ts). A held subscription token gives the
	// session ANTHROPIC_OAUTH_TOKEN=OmpOAuthPlaceholder; omp then sends Claude Code's OAuth headers, which the forwarder
	// completes (--auth oauth). A held API key gives ANTHROPIC_API_KEY=PlaceholderKey; omp sends it as X-Api-Key and as
	// a bearer token, both replaced. Captured with fake tokens against a local listener (design 2.3).
	ToolOmp: {Provider: keyproxy.Anthropic, Keys: []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY"},
		BaseURL: "ANTHROPIC_BASE_URL", Placeholders: []string{"ANTHROPIC_API_KEY"},
		Forms: map[string]KeyForm{
			"CLAUDE_CODE_OAUTH_TOKEN": {Auth: keyproxy.AuthOAuth, Placeholders: []string{"ANTHROPIC_OAUTH_TOKEN"},
				Placeholder: OmpOAuthPlaceholder},
		}},
}

// codexBaseURL is codex's config key for the base URL of its built-in openai provider, whatever its credential.
const codexBaseURL = "openai_base_url"

// codexNoWebSearch turns codex's hosted web search off.
var codexNoWebSearch = []string{"-c", `web_search="disabled"`}

// codexFiles are a held-key codex session's files, whether the forwarder holds a key or the shared login.
func codexFiles(string) []login.SessionFile { return []login.SessionFile{login.CodexAuth()} }

// loginForwardings are each tool's shared login (internal/login), which the forwarder holds: the session gets the
// forwarder's URL and no token.
//
// codex 0.173.0 sends its Responses requests to openai_base_url in each of its auth modes, and takes a base URL ending
// in /backend-api/codex for the Codex backend (codex-rs/model-provider-info ModelProviderInfo::to_api_provider,
// supports_codex_backend_routes). Its ChatGPT modes also ask chatgpt.com itself for the workspace's backend before each
// request and fail without it (model-provider provider.rs route_responses_api_provider), and compress the body, which
// the forwarder refuses. So the session's auth.json holds the placeholder as an API key (login.CodexAuth): codex then
// sends the same request without those two steps. Checked by running it against a local listener with every other host
// refused.
//
// omp 19.3.0's openai-codex provider takes its base URL from a
// models.yml provider override only (pi-coding-agent config/model-registry.ts), sends Responses over a WebSocket unless
// PI_CODEX_WEBSOCKET=0 (pi-ai providers/openai-codex-transport.ts), and puts no account header on a token that is not
// a JWT, which the forwarder adds from the held token.
var loginForwardings = map[Tool]Forwarding{
	ToolCodex: {Provider: keyproxy.ChatGPT, ConfigKey: codexBaseURL, URLPath: "/backend-api/codex", NoWebSearch: codexNoWebSearch,
		Files: codexFiles},
	ToolOmp: {Provider: keyproxy.ChatGPT, SessionVars: []string{"PI_CODEX_WEBSOCKET=0"},
		Files: func(url string) []login.SessionFile { return []login.SessionFile{login.OmpModels(url)} }},
}

// HomeLogin is the HOME-relative file t stores a login made inside a session in, refresh token included, on Linux and
// where it has no Keychain: "" for shell, and for omp, whose agent.db holds its settings too and so says nothing of a
// login. Read in the pinned CLIs: Claude Code 2.1.334 (its plaintext credential storage), codex 0.173.0
// (codex-rs/login auth/storage.rs) and gemini-cli 0.72.0 (Storage.getOAuthCredsPath).
func HomeLogin(t Tool) string {
	switch t {
	case ToolClaude:
		return ".claude/.credentials.json"
	case ToolCodex:
		return ".codex/auth.json"
	case ToolGemini:
		return ".gemini/oauth_creds.json"
	}
	return ""
}

// LoginRemedy is what keeps t's login on the host, as an instruction, with envFile the env file's path: the shared
// login where t has one, else the env-file variable HoldKey prefers.
func LoginRemedy(t Tool, envFile string) string {
	if _, ok := login.For(string(t)); ok {
		return "run emu login add " + string(t)
	}
	return "set " + forwardings[t].Keys[0] + " in " + envFile
}

// KeyDisplacesLogin reports whether a key the env file holds for t takes the place of t's shared login: both would set
// the tool's one base URL. omp's key and login are for two providers and serve side by side.
func KeyDisplacesLogin(t Tool) bool {
	k := forwardings[t].ConfigKey
	return k != "" && k == loginForwardings[t].ConfigKey
}

// LoginKey is the held key for token, the access token of t's shared login; false for a tool without one.
func LoginKey(t Tool, token string) (HeldKey, bool) {
	f, ok := loginForwardings[t]
	if !ok {
		return HeldKey{}, false
	}
	return HeldKey{Forwarding: f, Name: "the shared " + string(t) + " login", Value: token}, true
}

// HeldKey is the provider key the forwarder holds for one session, and the provider-side tools the host policy lets
// the session use through it.
type HeldKey struct {
	Forwarding
	Name  string // the env-file variable it came from
	Value string
	Tools []keyproxy.ProviderTool // the repo's provider_tools; set by the route from its run options
	Betas []string                // the repo's allow_betas, extra anthropic-beta values the forwarder lets through
}

// String names the key without its value, so a formatted HeldKey never prints it.
func (k HeldKey) String() string { return k.Name + " (held by the key forwarder)" }

// ForwardedProvider is the provider whose key the forwarder holds for t, and false for a tool it holds none for.
func ForwardedProvider(t Tool) (keyproxy.Provider, bool) {
	f, ok := forwardings[t]
	return f.Provider, ok
}

// ForwardedProviders are the providers a forwarder can hold a credential of t for: its env-file key's, then its shared
// login's.
func ForwardedProviders(t Tool) []keyproxy.Provider {
	var out []keyproxy.Provider
	for _, fs := range []map[Tool]Forwarding{forwardings, loginForwardings} {
		if f, ok := fs[t]; ok {
			out = append(out, f.Provider)
		}
	}
	return out
}

// ForwarderVar reports whether name is a variable a key forwarding involves for any tool: an env-file key, or one the
// session receives in its place (base URL, placeholders, session variables). A host credential's session variables
// may not be one.
func ForwarderVar(name string) bool {
	for _, fs := range []map[Tool]Forwarding{forwardings, loginForwardings} {
		for _, f := range fs {
			names := append(slices.Clone(f.Keys), f.BaseURL)
			names = append(names, f.Placeholders...)
			for _, kv := range f.SessionVars {
				n, _, _ := strings.Cut(kv, "=")
				names = append(names, n)
			}
			for _, form := range f.Forms {
				names = append(names, form.Placeholders...)
			}
			if slices.Contains(names, name) {
				return true
			}
		}
	}
	return false
}

// HoldKey splits env, ProviderEnv's output for t, into the key the forwarder holds and what the session receives:
// env without any of the forwarded variables. ok is false when t is not forwarded or env sets none of its keys to a
// non-empty value; the session then receives env unchanged.
func HoldKey(t Tool, env []string) (k HeldKey, rest []string, ok bool) {
	f, forwarded := forwardings[t]
	if !forwarded {
		return HeldKey{}, env, false
	}
	values := map[string]string{}
	for _, kv := range env {
		name, v, _ := strings.Cut(kv, "=")
		if slices.Contains(f.Keys, name) {
			values[name] = v
			continue
		}
		rest = append(rest, kv)
	}
	for _, name := range f.Keys {
		if v := values[name]; v != "" {
			return HeldKey{Forwarding: f, Name: name, Value: v}, rest, true
		}
	}
	return HeldKey{}, env, false
}

// Auth is how the forwarder presents the held key upstream: the provider's default unless its form says otherwise.
func (k HeldKey) Auth() keyproxy.Auth { return k.Forms[k.Name].Auth }

// SessionEnv is what a session receives in place of the key: the base URL set to url, and the placeholders of the
// key's form, or the Forwarding's.
func (k HeldKey) SessionEnv(url string) []string {
	var env []string
	if k.BaseURL != "" {
		env = append(env, k.BaseURL+"="+url)
	}
	placeholders := k.Placeholders
	if p := k.Forms[k.Name].Placeholders; p != nil {
		placeholders = p
	}
	value := PlaceholderKey
	if v := k.Forms[k.Name].Placeholder; v != "" {
		value = v
	}
	for _, p := range placeholders {
		env = append(env, p+"="+value)
	}
	return append(env, k.SessionVars...)
}

// SessionArgs are the arguments the session's tool gets ahead of its own: pointing it at the forwarder at url when it
// takes its base URL from a config key rather than a variable, and turning off the provider's web search unless the
// key's Tools allow it.
func (k HeldKey) SessionArgs(url string) []string {
	var a []string
	if k.ConfigKey != "" {
		a = append(a, "-c", k.ConfigKey+`="`+url+k.URLPath+`"`)
	}
	if !slices.Contains(k.Tools, keyproxy.WebSearch) {
		a = append(a, k.NoWebSearch...)
	}
	return a
}

// SessionFiles are the files the session gets for the key at url; none for most tools.
func (k HeldKey) SessionFiles(url string) []login.SessionFile {
	if k.Files == nil {
		return nil
	}
	return k.Files(url)
}

// HeldKeys are the keys one forwarder holds for a session: the env file's key and a shared login's access token, at
// most one per provider.
type HeldKeys []HeldKey

// HoldKeys is what the forwarder holds for a session of t: env's key (HoldKey), then the login's (LoginKey) when
// loginKey is not nil, and what the session receives of env.
func HoldKeys(t Tool, env []string, loginKey *HeldKey) (HeldKeys, []string) {
	var ks HeldKeys
	k, rest, ok := HoldKey(t, env)
	if ok {
		ks = append(ks, k)
	}
	if loginKey != nil {
		ks = append(ks, *loginKey)
	}
	return ks, rest
}

// WithTools is ks with the provider-side tools the host policy allows on each.
func (ks HeldKeys) WithTools(tools []keyproxy.ProviderTool) HeldKeys {
	out := slices.Clone(ks)
	for i := range out {
		out[i].Tools = tools
	}
	return out
}

// WithBetas is ks with the extra anthropic-beta values the host policy allows on each.
func (ks HeldKeys) WithBetas(betas []string) HeldKeys {
	out := slices.Clone(ks)
	for i := range out {
		out[i].Betas = betas
	}
	return out
}

// Providers are the providers whose keys ks holds, in order.
func (ks HeldKeys) Providers() []keyproxy.Provider {
	out := make([]keyproxy.Provider, len(ks))
	for i, k := range ks {
		out[i] = k.Provider
	}
	return out
}

// SkipsClaudeWelcome reports whether a session of t gets Claude Code's welcome screens marked as done
// (wsscript.ClaudeWelcomeScript). With a subscription token, those of 2.1.334 ask api.anthropic.com for an answer,
// whatever ANTHROPIC_BASE_URL says, and exit without one. A session whose key is held does not reach that host.
func (ks HeldKeys) SkipsClaudeWelcome(t Tool) bool { return t == ToolClaude && len(ks) > 0 }

// Names names the held keys without their values, for a banner.
func (ks HeldKeys) Names() string {
	n := make([]string, len(ks))
	for i, k := range ks {
		n[i] = k.Name
	}
	return strings.Join(n, " and ")
}

// SessionEnv is every key's SessionEnv at url.
func (ks HeldKeys) SessionEnv(url string) []string {
	var env []string
	for _, k := range ks {
		env = append(env, k.SessionEnv(url)...)
	}
	return env
}

// SessionArgs is every key's SessionArgs at url.
func (ks HeldKeys) SessionArgs(url string) []string {
	var a []string
	for _, k := range ks {
		a = append(a, k.SessionArgs(url)...)
	}
	return a
}

// SessionFiles is every key's SessionFiles at url.
func (ks HeldKeys) SessionFiles(url string) []login.SessionFile {
	var fs []login.SessionFile
	for _, k := range ks {
		fs = append(fs, k.SessionFiles(url)...)
	}
	return fs
}

// ForwarderArgs are emu-keyproxy's --provider and --auth flags for ks, in the order their keys go on its stdin.
func (ks HeldKeys) ForwarderArgs() []string {
	var a []string
	for _, k := range ks {
		a = append(a, "--provider", string(k.Provider))
		if auth := k.Auth(); auth != keyproxy.AuthDefault {
			a = append(a, "--auth", string(auth))
		}
	}
	return a
}

// Stdin is what the forwarder reads its keys from: one line per key, in ks's order.
func (ks HeldKeys) Stdin() string {
	var b strings.Builder
	for _, k := range ks {
		b.WriteString(k.Value + "\n")
	}
	return b.String()
}

// envLines selects the NAME=VALUE lines of an env file whose names allowed holds. Blank lines, comments, malformed
// lines and other names are dropped; the value is everything after the first '=', as docker --env-file reads it.
func envLines(content string, allowed []string) []string {
	var out []string
	for _, line := range strings.Split(content, "\n") {
		name, _, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		if !ok {
			continue
		}
		for _, k := range allowed {
			if name == k {
				out = append(out, strings.TrimSuffix(line, "\r"))
				break
			}
		}
	}
	return out
}

// CommandSuffix marks a command-sourced key in the env file: `NAME!=COMMAND` runs COMMAND on the host at session
// start and uses its trimmed output as NAME's value. "NAME!" is not a variable name, so the line can never be
// read as a literal value, and a reader that predates the syntax ignores it.
const CommandSuffix = "!"

// commandTimeout bounds one key command, so a hung password manager cannot hang the session start.
const commandTimeout = 30 * time.Second

// KeyRunner runs a key command on the host and returns its standard output.
type KeyRunner func(command string) ([]byte, error)

// keyCommandGrace is how long a key command's children may hold its output open once the shell is gone.
const keyCommandGrace = 5 * time.Second

// runKeyCommand runs command with the host shell. Its standard error goes to the terminal (a password manager's
// prompt or error); its output is the value and is never printed. trace is the parent of its span, which is not
// a deadline: the command is bounded by commandTimeout, and what it leaves behind by keyCommandGrace.
func runKeyCommand(trace context.Context, command string) ([]byte, error) {
	return runKeyCommandFor(trace, command, commandTimeout, keyCommandGrace)
}

// runKeyCommandFor is runKeyCommand with the shell stopped after limit and its output closed grace after that or after
// the shell ended. The children are not killed: a process group of their own would leave the terminal's foreground
// group, and a password manager that asks at the terminal would be stopped instead of answered.
func runKeyCommandFor(trace context.Context, command string, limit, grace time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.Dir = os.TempDir() // never the repo the user is standing in
	cmd.Stderr = os.Stderr
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.WaitDelay = grace
	err := sys.RunCmd(trace, cmd)
	switch {
	case err == nil:
		return out.Bytes(), nil
	case errors.Is(err, exec.ErrWaitDelay): // the output may be cut short, so none of it is used
		return nil, errors.New("it ended but left a process holding its output open")
	case ctx.Err() != nil:
		return nil, errors.New("timed out after " + limit.String())
	}
	return nil, err
}

// commandEnv resolves the command-sourced lines of an env file whose names allowed holds. A failing or empty command,
// an output of several lines, or a name given both literally and by command aborts with the name; the output is never
// part of an error.
func commandEnv(content string, allowed []string, run KeyRunner) ([]string, error) {
	literal := map[string]bool{}
	for _, l := range envLines(content, allowed) {
		name, _, _ := strings.Cut(l, "=")
		literal[name] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(content, "\n") {
		name, command, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		key, isCmd := strings.CutSuffix(name, CommandSuffix)
		if !ok || !isCmd || !slices.Contains(allowed, key) {
			continue
		}
		if literal[key] || seen[key] {
			return nil, sys.Errorf("env file: %s is set more than once; give it a literal value or one command, not both", key)
		}
		seen[key] = true
		if strings.TrimSpace(command) == "" {
			return nil, sys.Errorf("env file: %s%s= has no command", key, CommandSuffix)
		}
		b, err := run(command)
		if err != nil {
			return nil, sys.Errorf("env file: the command for %s failed: %v", key, err)
		}
		v := strings.TrimSpace(string(b))
		switch {
		case v == "":
			return nil, sys.Errorf("env file: the command for %s printed nothing", key)
		case strings.ContainsAny(v, "\r\n"):
			return nil, sys.Errorf("env file: the command for %s printed more than one line", key)
		}
		out = append(out, key+"="+v)
	}
	return out, nil
}

// openStore opens the encrypted env file at path; tests replace it with a store over a fake dotenvx and Keychain.
var openStore = func(path string) *secretstore.Store { return secretstore.New(path, secretstore.EnvAccount) }

// decryptedContent is an encrypted env file as the plain lines the readers above take: the command-sourced lines
// as written (dotenvx leaves them alone) and one NAME=VALUE line per decrypted secret. A value with a line break
// cannot be an env-file line and is left out; no provider key has one.
func decryptedContent(st *secretstore.Store, raw string) (string, error) {
	all, err := st.All()
	if err != nil {
		return "", sys.Errorf("env file: %v", err)
	}
	var lines []string
	for _, l := range strings.Split(raw, "\n") {
		if name, _, ok := strings.Cut(l, "="); ok && strings.HasSuffix(name, CommandSuffix) {
			lines = append(lines, l)
		}
	}
	for name, v := range all {
		if !strings.ContainsAny(v, "\r\n") {
			lines = append(lines, name+"="+v)
		}
	}
	return strings.Join(lines, "\n"), nil
}

var plaintextWarned sync.Once

// warnPlaintext tells, once per process, that the env file still holds its secrets in plaintext.
func warnPlaintext(path string) {
	plaintextWarned.Do(func() {
		sys.Warn("%s holds its secrets in plaintext\n%s", path, sys.TryLine("emu secrets encrypt"))
	})
}

// ProviderEnv reads the env file under ConfigDir, which must be owner-only, and returns what t may receive:
// literal KEY=VALUE lines and the output of KEY!=COMMAND lines, run on the host now. A missing file is not an error.
func ProviderEnv(ctx context.Context, c *config.Config, t Tool) ([]string, error) {
	return providerEnv(c, t, func(cmd string) ([]byte, error) { return runKeyCommand(ctx, cmd) })
}

// SecretEnv reads the env file as ProviderEnv does and returns the values of the variables names lists that it sets,
// literally or by command, by name: the host credentials' sources. The values are never printed.
func SecretEnv(ctx context.Context, c *config.Config, names []string) (map[string]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	env, err := readEnv(c, names, func(cmd string) ([]byte, error) { return runKeyCommand(ctx, cmd) })
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(env))
	for _, kv := range env {
		name, v, _ := strings.Cut(kv, "=")
		if v != "" {
			out[name] = v
		}
	}
	return out, nil
}

// WouldHoldKey reports whether the env file holds a key the forwarder would hold for t's session, without running any
// key command: a command-sourced key counts as set.
func WouldHoldKey(c *config.Config, t Tool) (bool, error) {
	env, err := providerEnv(c, t, func(string) ([]byte, error) { return []byte("set"), nil })
	if err != nil {
		return false, err
	}
	_, _, ok := HoldKey(t, env)
	return ok, nil
}

func providerEnv(c *config.Config, t Tool, run KeyRunner) ([]string, error) {
	return readEnv(c, t.providerKeys(), run)
}

// readEnv is the lines of the env file whose names allowed holds, literal and command-sourced.
func readEnv(c *config.Config, allowed []string, run KeyRunner) ([]string, error) {
	path := c.ConfigDir + "/env"
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	file, err := config.ParseOwnerOnly(path, st.Mode().Perm())
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(string(file))
	if err != nil {
		return nil, err
	}
	content := string(b)
	if secretstore.IsEncrypted(b) {
		if content, err = decryptedContent(openStore(string(file)), content); err != nil {
			return nil, err
		}
	} else if secretstore.HasLiterals(b) {
		warnPlaintext(string(file))
	}
	env := envLines(content, allowed)
	cmds, err := commandEnv(content, allowed, run)
	if err != nil {
		return nil, err
	}
	return append(env, cmds...), nil
}
