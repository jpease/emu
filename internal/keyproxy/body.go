package keyproxy

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"iter"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxBody bounds the request body the forwarder reads and checks; a larger one is refused with 413. 32 MiB is
// Anthropic's documented request limit, the smallest of the three providers'.
const maxBody = 32 << 20

// maxDepth bounds how deeply a body may nest; the CLIs' requests stay far below it.
const maxDepth = 256

// maxKept is how much of a string value the checks keep: they compare type names and look at URL prefixes, so a
// long string (an image's base64, a file's text) is cut, and a checked body holds little more than the bytes read.
const maxKept = 256

// object is a JSON object with its keys in order, so the checks see every key the client sent. Values are *object,
// []any, string (cut to maxKept bytes), json.Number, bool or nil.
type object struct {
	keys []string
	vals []any
}

// maxValues is how many JSON values a body may hold, object keys not counted. The checks keep a value of a few bytes as
// some tens of bytes of Go structures, so without it one body of 32 MiB of "{}," takes more than the container has. A
// CLI's longest conversations stay far below it.
const maxValues = 250_000

// errTooManyValues refuses a body of more than maxValues.
var errTooManyValues = fmt.Errorf("the body holds more than %d JSON values", maxValues)

// parseBody parses a request body that must be one JSON object in UTF-8. An object with the same key twice is
// refused: providers differ in which copy they read. It reads b in place, and what it returns does not refer to b.
func parseBody(b []byte) (*object, error) {
	if !utf8.Valid(b) {
		return nil, errors.New("the body is not UTF-8")
	}
	// An escaped lone surrogate, which JavaScript clients send, is not UTF-8 either once decoded; it is let through.
	// object compares the keys itself.
	p := &parser{dec: jsontext.NewDecoder(bytes.NewBuffer(b), jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true))}
	if k := p.dec.PeekKind(); k != '{' && k != jsontext.KindInvalid {
		return nil, errors.New("the body is not a JSON object")
	}
	v, err := p.value(0)
	if err != nil {
		return nil, err
	}
	if _, err := p.dec.ReadToken(); !errors.Is(err, io.EOF) {
		return nil, errors.New("the body holds more than one JSON value")
	}
	return v.(*object), nil
}

// parser reads one body; values counts what it has read, against maxValues.
type parser struct {
	dec    *jsontext.Decoder
	values int
}

func notJSON(err error) error { return fmt.Errorf("the body is not JSON: %w", err) }

// value reads the next value, which lies below depth arrays and objects.
func (p *parser) value(depth int) (any, error) {
	if p.values++; p.values > maxValues {
		return nil, errTooManyValues
	}
	k := p.dec.PeekKind()
	if k == '{' || k == '[' {
		if depth >= maxDepth {
			return nil, fmt.Errorf("the body nests deeper than %d levels", maxDepth)
		}
		if _, err := p.dec.ReadToken(); err != nil {
			return nil, notJSON(err)
		}
		if k == '{' {
			return p.object(depth + 1)
		}
		return p.array(depth + 1)
	}
	raw, err := p.dec.ReadValue() // a part of the body, not a copy
	if err != nil {
		return nil, notJSON(err)
	}
	switch k {
	case '"':
		return keptString(raw)
	case 't', 'f':
		return k == 't', nil
	case 'n':
		return nil, nil
	}
	return json.Number(raw[:min(len(raw), maxKept)]), nil
}

// linearKeys is how many keys an object has before a new key is looked up in a map instead of among them.
const linearKeys = 16

func (p *parser) object(depth int) (*object, error) {
	o := &object{}
	var seen map[string]bool
	for p.dec.PeekKind() != '}' {
		raw, err := p.dec.ReadValue()
		if err != nil {
			return nil, notJSON(err)
		}
		var k string
		if err := json.Unmarshal(raw, &k); err != nil {
			return nil, notJSON(err)
		}
		if seen[k] || seen == nil && slices.Contains(o.keys, k) {
			return nil, fmt.Errorf("the key %s appears twice in one object", quote(k))
		}
		v, err := p.value(depth)
		if err != nil {
			return nil, err
		}
		o.keys, o.vals = append(o.keys, k), append(o.vals, v)
		if seen != nil {
			seen[k] = true
		} else if len(o.keys) == linearKeys {
			seen = make(map[string]bool, 2*linearKeys)
			for _, k := range o.keys {
				seen[k] = true
			}
		}
	}
	if _, err := p.dec.ReadToken(); err != nil {
		return nil, notJSON(err)
	}
	return o, nil
}

func (p *parser) array(depth int) ([]any, error) {
	a := []any{}
	for p.dec.PeekKind() != ']' {
		v, err := p.value(depth)
		if err != nil {
			return nil, err
		}
		a = append(a, v)
	}
	if _, err := p.dec.ReadToken(); err != nil {
		return nil, notJSON(err)
	}
	return a, nil
}

// keptString is the first maxKept bytes of the string whose JSON form is raw. It decodes only as much of a long one as
// that takes: six bytes of JSON (a \u escape) make at least one of the string.
func keptString(raw []byte) (string, error) {
	const enough = 6 * maxKept
	if len(raw) > 2*enough {
		end := 1
		for end <= enough {
			switch {
			case raw[end] != '\\':
				end++
			case raw[end+1] == 'u':
				end += 6
			default:
				end += 2
			}
		}
		raw = append(slices.Clone(raw[:end]), '"')
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", notJSON(err)
	}
	if len(s) > maxKept {
		s = strings.Clone(s[:maxKept])
	}
	return s, nil
}

// quote is s for a refusal message: quoted, and cut to 64 bytes.
func quote(s string) string { return strconv.Quote(cut(s, 64)) }

// cut is s, or its first n bytes and "..." when it is longer.
func cut(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// sameName reports whether a provider could read key as the field name: Go's encoding/json matches names
// case-insensitively (with Unicode simple folding, so "ſ" is "s"), and Google's JSON mapping takes a field's
// snake_case and lowerCamelCase names alike. Ignoring case and underscores covers both.
func sameName(key, name string) bool {
	return strings.EqualFold(strings.ReplaceAll(key, "_", ""), strings.ReplaceAll(name, "_", ""))
}

// checker applies one provider's body policy and keeps the first refusal.
type checker struct {
	tools toolSet
	why   string
}

func (c *checker) refuse(format string, a ...any) {
	if c.why == "" {
		c.why = fmt.Sprintf(format, a...)
	}
}

// field is o's value under name, matched as sameName does, and whether o has it. Two keys that both match are
// refused: which one the provider reads is not known.
func (c *checker) field(o *object, name string) (any, bool) {
	if o == nil {
		return nil, false
	}
	var v any
	found := false
	for i, k := range o.keys {
		if !sameName(k, name) {
			continue
		}
		if found {
			c.refuse("the field %s is sent under more than one spelling", quote(name))
			return nil, true
		}
		v, found = o.vals[i], true
	}
	return v, found
}

// get is o's value under name, nil when absent.
func (c *checker) get(o *object, name string) any {
	v, _ := c.field(o, name)
	return v
}

// has reports whether o has name with a value other than null.
func (c *checker) has(o *object, name string) bool {
	v, ok := c.field(o, name)
	return ok && v != nil
}

// set reports whether o has name with a value other than null or false.
func (c *checker) set(o *object, name string) bool {
	v, ok := c.field(o, name)
	return ok && v != nil && v != false
}

func obj(v any) *object {
	o, _ := v.(*object)
	return o
}

// kind is the JSON type of a parsed value.
func kind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case *object:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case bool:
		return "boolean"
	}
	return "number"
}

// unexpected refuses a walked field that holds a JSON type the check does not read there. Skipping it would pass
// whatever it holds unchecked, and a provider may still read it (Google's JSON mapping may take one object where a
// list is expected), so the body is not forwarded.
func (c *checker) unexpected(name string, v any) {
	c.refuse("the field %s is a JSON %s, a shape the forwarder does not check there", quote(name), kind(v))
}

// shape is what a walked field may hold besides null and an array of objects.
type shape uint8

const (
	orText   shape = 1 << iota // a string, which names nothing the check looks for
	orObject                   // one object, checked as a list of one
)

// objects yields the objects a walked field holds: each element of its array, or the one object orObject admits.
// Null and the string orText admits yield none; any other value, or an array element that is not an object, is
// refused.
func (c *checker) objects(name string, v any, s shape) iter.Seq[*object] {
	return func(yield func(*object) bool) {
		switch v := v.(type) {
		case nil:
		case []any:
			for _, e := range v {
				o, ok := e.(*object)
				if !ok {
					c.refuse("an element of %s is a JSON %s, a shape the forwarder does not check there", quote(name), kind(e))
					return
				}
				if !yield(o) {
					return
				}
			}
		case string:
			if s&orText == 0 {
				c.unexpected(name, v)
			}
		case *object:
			if s&orObject == 0 {
				c.unexpected(name, v)
				return
			}
			yield(v)
		default:
			c.unexpected(name, v)
		}
	}
}

// object is the object a walked field holds; nil for null, and nil and refused for any other value.
func (c *checker) object(name string, v any) *object {
	o, ok := v.(*object)
	if !ok && v != nil {
		c.unexpected(name, v)
	}
	return o
}

// providerTool refuses a provider-side tool the forwarder's policy does not allow.
func (c *checker) providerTool(t ProviderTool, typ string) {
	if !c.tools.has(t) {
		c.refuse("the provider-side tool %s (%s) is not forwarded", t, quote(typ))
	}
}

// toolType is a tool entry's type: "" with ok when it has none, not ok (and refused) when it is not a string.
func (c *checker) toolType(o *object) (string, bool) {
	v, has := c.field(o, "type")
	if !has {
		return "", true
	}
	s, ok := v.(string)
	if !ok {
		c.refuse("a tool's type is not a string")
	}
	return s, ok
}

// Anthropic tool types: the client runs the custom tools and the Anthropic-defined client tools; tool search runs at
// Anthropic over the request's own tool definitions and reaches nothing else.
var (
	anthropicClientTools   = []string{"bash_", "text_editor_", "computer_", "memory_", "tool_search_tool_"}
	anthropicProviderTools = map[string]ProviderTool{"web_search_": WebSearch, "web_fetch_": WebFetch, "code_execution_": CodeExecution}
)

// checkAnthropic is the Messages API policy (messages and count_tokens).
func checkAnthropic(c *checker, req *object) {
	c.anthropicScope(req)
	for m := range c.objects("messages", c.get(req, "messages"), 0) {
		c.anthropicScope(m)
		c.anthropicBlocks("content", c.get(m, "content"), orText|orObject)
	}
	c.anthropicBlocks("system", c.get(req, "system"), orText)
	if c.has(req, "thread") {
		c.refuse("a conversation the provider stores (thread) is not forwarded")
	}
}

// anthropicScope checks the fields that declare tools, remote MCP servers or a container, on the request and, as a
// message (a mid-conversation system message among them) may carry them too, on each message.
func (c *checker) anthropicScope(o *object) {
	if v, ok := c.field(o, "mcp_servers"); ok && v != nil {
		c.refuse("remote MCP servers (mcp_servers) are not forwarded")
	}
	if v, ok := c.field(o, "container"); ok && v != nil {
		c.refuse("a provider-side container (container) is not forwarded")
	}
	for t := range c.objects("tools", c.get(o, "tools"), 0) {
		c.anthropicTool(t)
	}
}

func (c *checker) anthropicTool(o *object) {
	typ, ok := c.toolType(o)
	if !ok || typ == "" || typ == "custom" {
		return
	}
	for _, p := range anthropicClientTools {
		if strings.HasPrefix(typ, p) {
			return
		}
	}
	for p, t := range anthropicProviderTools {
		if strings.HasPrefix(typ, p) {
			c.providerTool(t, typ)
			return
		}
	}
	c.refuse("the tool type %s is not forwarded", quote(typ))
}

// anthropicBlockTypes are the content blocks the forwarder passes, and the entries a server tool's result holds, from
// the request types of Anthropic's SDK 1.25.0. A remote MCP server's and the advisor's are left out, as those tools are
// never forwarded.
var anthropicBlockTypes = []string{
	"text", "image", "document", "search_result", "thinking", "redacted_thinking", "compaction", "fallback",
	"tool_use", "tool_result", "tool_reference", "tool_addition", "tool_removal", "browser_state", "server_tool_use",
	"tool_search_tool_result", "tool_search_tool_search_result", "tool_search_tool_result_error",
	"web_search_tool_result", "web_search_result", "web_search_tool_result_error",
	"web_fetch_tool_result", "web_fetch_result", "web_fetch_tool_result_error",
	"code_execution_tool_result", "code_execution_result", "encrypted_code_execution_result", "code_execution_output",
	"code_execution_tool_result_error",
	"bash_code_execution_tool_result", "bash_code_execution_result", "bash_code_execution_output",
	"bash_code_execution_tool_result_error",
	"text_editor_code_execution_tool_result", "text_editor_code_execution_view_result",
	"text_editor_code_execution_create_result", "text_editor_code_execution_str_replace_result",
	"text_editor_code_execution_tool_result_error",
}

// anthropicBlocks checks content blocks, and the blocks nested in tool results and documents: their type
// (anthropicBlockTypes), a tool they bring into the conversation, a source the provider would fetch and a stored file.
// A block's content may be one object: a server tool's result (tool search's, web fetch's) holds one. A compaction
// block's tool_changes are blocks too.
func (c *checker) anthropicBlocks(name string, v any, s shape) {
	for o := range c.objects(name, v, s) {
		typ, _ := c.get(o, "type").(string)
		if typ == "container_upload" || c.set(o, "file_id") {
			c.refuse("content that names a stored file is not forwarded")
		}
		if !slices.Contains(anthropicBlockTypes, typ) {
			c.refuse("the content block type %s is not forwarded", quote(typ))
		}
		if t := c.object("tool", c.get(o, "tool")); t != nil {
			c.anthropicToolChange(t)
		}
		c.anthropicBlocks("tool_changes", c.get(o, "tool_changes"), 0)
		switch src := c.get(o, "source").(type) {
		case nil, string: // a search result's source is a string naming where its text came from
		case *object:
			styp, _ := c.get(src, "type").(string)
			if styp == "url" || styp == "file" || c.set(src, "url") || c.set(src, "file_id") {
				c.refuse("content whose source is a URL or a stored file is not forwarded")
			}
			c.anthropicBlocks("content", c.get(src, "content"), orText)
		default:
			c.unexpected("source", src)
		}
		c.anthropicBlocks("content", c.get(o, "content"), orText|orObject)
	}
}

// anthropicToolChange checks the tool of a tool_addition or tool_removal block: a tool defined there, checked as an
// entry of tools is, or the name of one the request defines elsewhere.
func (c *checker) anthropicToolChange(o *object) {
	switch typ, _ := c.get(o, "type").(string); typ {
	case "tool_reference":
	case "tool_definition":
		if d := c.object("definition", c.get(o, "definition")); d != nil {
			c.anthropicTool(d)
		}
	default:
		c.refuse("a tool change of type %s is not forwarded", quote(typ))
	}
}

// OpenAI tool types the client runs: function and custom tools, codex's shell and patch tools, and namespaces of them.
// tool_search runs at OpenAI over the request's own tool definitions and reaches nothing else.
var openAIClientTools = []string{"function", "custom", "local_shell", "apply_patch", "tool_search"}

// checkOpenAI is the Responses API policy on api.openai.com, which stores a response unless the request sets store to
// false; a request must set it.
func checkOpenAI(c *checker, req *object) {
	checkResponses(c, req)
	if v, _ := c.field(req, "store"); v != false {
		c.refuse("a response the provider stores is not forwarded: the request must set store to false")
	}
}

// checkChatGPT is the Responses API policy on the Codex backend of a ChatGPT login, which refuses to store a
// response itself; a request may leave store out.
func checkChatGPT(c *checker, req *object) {
	checkResponses(c, req)
	if c.set(req, "store") {
		c.refuse("a response the provider stores (store) is not forwarded")
	}
}

// checkResponses is the policy both Responses routes share.
func checkResponses(c *checker, req *object) {
	for _, name := range []string{"previous_response_id", "conversation", "prompt"} {
		if v, ok := c.field(req, name); ok && v != nil {
			c.refuse("a stored object (%s) is not forwarded", name)
		}
	}
	if c.set(req, "background") {
		c.refuse("a background response (background) is not forwarded")
	}
	c.openAITools(c.get(req, "tools"))
	c.openAIToolChoice(c.get(req, "tool_choice"))
	c.openAIInput(c.get(req, "input"))
}

func (c *checker) openAITools(v any) {
	for o := range c.objects("tools", v, 0) {
		typ, ok := c.toolType(o)
		switch {
		case !ok:
		case slices.Contains(openAIClientTools, typ):
		case typ == "namespace":
			c.openAITools(c.get(o, "tools"))
		case typ == "shell":
			c.shellEnvironment(o)
		case typ == "web_search" || strings.HasPrefix(typ, "web_search_"):
			c.providerTool(WebSearch, typ)
		case typ == "code_interpreter":
			c.providerTool(CodeExecution, typ)
			c.codeInterpreterContainer(c.get(o, "container"))
		default:
			c.refuse("the tool type %s is not forwarded", quote(typ))
		}
	}
}

// openAIToolChoice checks the tool the request tells the model to use, or the list it may use, as the tools are.
func (c *checker) openAIToolChoice(v any) {
	switch v := v.(type) {
	case nil, string: // auto, none or required
	case *object:
		if typ, _ := c.get(v, "type").(string); typ == "allowed_tools" {
			c.openAITools(c.get(v, "tools"))
		} else {
			c.openAITools([]any{v})
		}
	default:
		c.unexpected("tool_choice", v)
	}
}

// shellEnvironment checks the environment of o, a shell tool or a shell_call item: the shell runs on the client unless
// it names a provider-hosted one, and no network_policy may open its network.
func (c *checker) shellEnvironment(o *object) {
	if env := c.get(o, "environment"); env != nil {
		if typ, _ := c.get(obj(env), "type").(string); typ != "local" {
			c.refuse("a provider-hosted shell environment is not forwarded")
		}
		c.networkPolicy(obj(env))
	}
}

// networkPolicy refuses a network_policy of o, a provider-side container or shell environment, other than type
// disabled: it opens the network of a machine outside the session's allowlist.
func (c *checker) networkPolicy(o *object) {
	if p := c.object("network_policy", c.get(o, "network_policy")); p != nil {
		if typ, _ := c.get(p, "type").(string); typ != "disabled" {
			c.refuse("a network_policy other than type disabled is not forwarded")
		}
	}
}

// codeInterpreterContainer checks a code_interpreter tool's container: only a new one the provider makes for the
// request ({"type": "auto"}) given no stored files and no network passes. A string names a stored container; any other value is a
// shape the check does not read.
func (c *checker) codeInterpreterContainer(v any) {
	switch v := v.(type) {
	case nil:
	case string:
		c.refuse("a stored container (code_interpreter.container) is not forwarded")
	case *object:
		if typ, _ := c.get(v, "type").(string); typ != "auto" {
			c.refuse("a code_interpreter container other than a new one (type auto) is not forwarded")
		}
		c.networkPolicy(v)
		if ids, ok := c.field(v, "file_ids"); ok && ids != nil {
			if a, isList := ids.([]any); !isList || len(a) > 0 {
				c.refuse("a code_interpreter container given stored files (file_ids) is not forwarded")
			}
		}
	default:
		c.unexpected("container", v)
	}
}

// openAIInput checks the input items, and every object under them whatever its type, for references to stored items,
// stored files and remote URLs. Walking every object, rather than the fields of the item and part types known today,
// keeps a new shape (a computer_call_output's one-object output) from hiding them.
func (c *checker) openAIInput(v any) {
	for it := range c.objects("input", v, orText) {
		// An item with an id and nothing that makes it a message or another item may be read as a reference to the
		// stored item with that id.
		if c.has(it, "id") && !c.has(it, "type") && !c.has(it, "role") {
			c.refuse("an input item that names a stored item by its id alone is not forwarded")
		}
		c.openAIObject(it, false)
	}
}

func (c *checker) openAIValue(v any) {
	switch v := v.(type) {
	case *object:
		c.openAIObject(v, false)
	case []any:
		for _, e := range v {
			c.openAIValue(e)
		}
	}
}

// openAIObject checks one object under the input and walks its values. The tools it declares, whatever the item's
// type, are checked as the top-level tools are (the Responses Lite request shape, x-openai-internal-codex-responses-lite,
// carries the request's tools in an additional_tools item) and not walked: a function tool's parameter schema may name
// any property. shellAction is set when o is a local_shell_call's action, whose env is checked by shellEnv rather than
// walked.
func (c *checker) openAIObject(o *object, shellAction bool) {
	typ, _ := c.get(o, "type").(string)
	if typ == "item_reference" {
		c.refuse("a reference to a stored item (item_reference) is not forwarded")
	}
	c.openAITools(c.get(o, "tools"))
	if c.set(o, "file_id") {
		c.refuse("input that names a stored file (file_id) is not forwarded")
	}
	if c.set(o, "file_url") {
		c.refuse("input that names a remote file (file_url) is not forwarded")
	}
	// A replayed code_interpreter_call names its container, which a code_interpreter tool of type auto then reuses.
	if c.set(o, "container_id") {
		c.refuse("input that names a stored container (container_id) is not forwarded")
	}
	// The whole item, not a field of it: its outputs name URLs too. codex sends none back.
	if typ == "code_interpreter_call" {
		c.refuse("a code_interpreter_call item in the input is not forwarded")
	}
	if u, ok := c.field(o, "image_url"); ok && u != nil {
		if s, _ := u.(string); !strings.HasPrefix(s, "data:") {
			c.refuse("an image given by URL rather than inline data is not forwarded")
		}
	}
	if u, ok := c.field(o, "audio_url"); ok && u != nil {
		if s, _ := u.(string); !strings.HasPrefix(s, "data:") {
			c.refuse("audio given by URL rather than inline data is not forwarded")
		}
	}
	if typ == "shell_call" {
		c.shellEnvironment(o)
	}
	// A message's content is text or a list of parts; a tool's output is text, a list of parts, or one part. Only their
	// shape is checked here: the walk below checks the parts.
	for range c.objects("content", c.get(o, "content"), orText) {
	}
	for range c.objects("output", c.get(o, "output"), orText|orObject) {
	}
	c.openAIWalk(o, typ == "local_shell_call", shellAction)
}

// openAIWalk walks o's values other than its tools. A local_shell_call's action is checked as an object under the
// input with its env left to shellEnv.
func (c *checker) openAIWalk(o *object, shellCall, shellAction bool) {
	for i, k := range o.keys {
		switch {
		case sameName(k, "tools"):
		case shellAction && sameName(k, "env"):
			c.shellEnv(o.vals[i])
		case shellCall && sameName(k, "action"):
			if a, ok := o.vals[i].(*object); ok {
				c.openAIObject(a, true)
			} else {
				c.openAIValue(o.vals[i])
			}
		default:
			c.openAIValue(o.vals[i])
		}
	}
}

// shellEnv checks a local_shell_call action's env: a map from the names of the variables the client sets for the
// command to their values. Its keys are variable names, not fields, so one named FILE_ID or IMAGE_URL names no stored
// file or remote image; its values must be strings, so no object the walk would check can sit under it.
func (c *checker) shellEnv(v any) {
	switch v := v.(type) {
	case nil:
	case *object:
		for i, val := range v.vals {
			if _, ok := val.(string); !ok {
				c.refuse("the variable %s of a local_shell_call env is a JSON %s, not a string", quote(v.keys[i]), kind(val))
				return
			}
		}
	default:
		c.unexpected("env", v)
	}
}

// Gemini tools, by field: function declarations are the client's own; the rest run at Google.
var geminiProviderTools = map[string]ProviderTool{
	"googleSearch": WebSearch, "googleSearchRetrieval": WebSearch, "urlContext": WebFetch, "codeExecution": CodeExecution,
}

// checkGemini is the generateContent policy; a countTokens body may wrap a whole generateContent request.
func checkGemini(c *checker, req *object) {
	if v, ok := c.field(req, "cachedContent"); ok && v != nil {
		c.refuse("stored cached content (cachedContent) is not forwarded")
	}
	if c.set(req, "store") {
		c.refuse("a request the provider stores (store) is not forwarded")
	}
	for t := range c.objects("tools", c.get(req, "tools"), 0) {
		for _, k := range t.keys {
			c.geminiTool(k)
		}
	}
	for m := range c.objects("contents", c.get(req, "contents"), 0) {
		c.geminiParts(c.get(m, "parts"))
	}
	if s := c.object("systemInstruction", c.get(req, "systemInstruction")); s != nil {
		c.geminiParts(c.get(s, "parts"))
	}
	if g := c.object("generateContentRequest", c.get(req, "generateContentRequest")); g != nil {
		checkGemini(c, g)
	}
}

func (c *checker) geminiTool(k string) {
	if sameName(k, "functionDeclarations") {
		return
	}
	for name, t := range geminiProviderTools {
		if sameName(k, name) {
			c.providerTool(t, k)
			return
		}
	}
	c.refuse("the Gemini tool %s is not forwarded", quote(k))
}

// geminiPartFields are the fields of a part the forwarder passes: those of Google's SDK 3.12.0 but fileData.
var geminiPartFields = []string{
	"text", "thought", "thoughtSignature", "functionCall", "functionResponse", "inlineData", "executableCode",
	"codeExecutionResult", "toolCall", "toolResponse", "partMetadata", "mediaResolution", "mediaProcessing",
	"videoMetadata", "audioMetadata", "imageMetadata", "documentMetadata", "spreadsheetMetadata", "speechMetadata",
	"audioTranscription",
}

// geminiParts checks the parts of a content, its function responses' among them: a part with a field outside
// geminiPartFields is refused. The captured CLIs send every list as an array; one object in its place, which Google's
// JSON mapping may read as a list of one, is refused.
func (c *checker) geminiParts(v any) {
	for o := range c.objects("parts", v, 0) {
		if v, ok := c.field(o, "fileData"); ok && v != nil {
			c.refuse("a part that names a stored or remote file (fileData) is not forwarded")
		}
		for i, k := range o.keys {
			if o.vals[i] != nil && !slices.ContainsFunc(geminiPartFields, func(f string) bool { return sameName(k, f) }) {
				c.refuse("the part field %s is not forwarded", quote(k))
			}
		}
		if fr := c.object("functionResponse", c.get(o, "functionResponse")); fr != nil {
			c.geminiParts(c.get(fr, "parts"))
		}
	}
}
