package tool

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jpease/emu/internal/sys"
)

// The bounds of a session's recent activity (Capture.Activity, DECISIONS D-564): the latest MaxEvents events, each
// with at most MaxEventText bytes of text and MaxEventTool of a tool's name, after sanitizing.
const (
	MaxEvents    = 20
	MaxEventText = 500
	MaxEventTool = 64
)

// The kinds of an Event.
const (
	EventMessage = "message" // text the agent wrote
	EventTool    = "tool"    // a tool call it started
)

// Event is one thing a session's agent did, as the tool's structured output reported it: a message it wrote or a tool
// call it started, with the call's arguments and never its output. Tool and Text are session text, sanitized for one
// line (sys.SanitizeLine) and cut to the bounds above. At is when emu read the event.
type Event struct {
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"`
	Tool      string    `json:"tool,omitempty"` // the tool called; "" for a message
	Text      string    `json:"text"`
	Truncated bool      `json:"truncated"` // Text was cut at MaxEventText

	id string // codex's item id, to tell the end of a call from another call
}

// Activity is the latest events of the output so far, oldest first, and how many were seen in all. Unlike ID and
// Failure it may be called while the output is still being written.
func (c *Capture) Activity() ([]Event, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.events), c.seen
}

// The markers a line must hold for parseActivity to decode it, as parseFailure's.
var (
	claudeAssistant = []byte(`"assistant"`)
	codexItems      = [][]byte{[]byte(`"item.started"`), []byte(`"item.completed"`)}
	ompActivity     = [][]byte{[]byte(`"tool_execution_start"`), ompMessageEnd}
)

// parseActivity reads one line of t's output for the messages and tool calls it reports:
//   - claude prints an `assistant` event for each content block: text, or tool_use with a name and input.
//   - codex prints `item.started` and `item.completed` for each item; a message (agent_message) has only the second,
//     and so may a tool call.
//   - omp prints `message_end` for each message and `tool_execution_start` for each call.
func (c *Capture) parseActivity(line []byte) {
	if line[0] != '{' {
		return
	}
	switch c.tool {
	case ToolClaude:
		c.claudeActivity(line)
	case ToolCodex:
		c.codexActivity(line)
	case ToolOmp:
		c.ompActivity(line)
	}
}

func (c *Capture) claudeActivity(line []byte) {
	if !bytes.Contains(line, claudeAssistant) {
		return
	}
	var ev struct {
		Type    string `json:"type"`
		Message struct {
			Content []struct {
				Type  string          `json:"type"`
				Text  string          `json:"text"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &ev) != nil || ev.Type != "assistant" {
		return
	}
	for _, b := range ev.Message.Content {
		switch b.Type {
		case "text":
			c.addMessage(b.Text)
		case "tool_use", "server_tool_use":
			c.addTool(b.Name, argText(b.Input), "")
		}
	}
}

func (c *Capture) codexActivity(line []byte) {
	if !containsAny(line, codexItems) {
		return
	}
	var ev struct {
		Type string `json:"type"`
		Item struct {
			ID        string          `json:"id"`
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			Server    string          `json:"server"`
			Tool      string          `json:"tool"`
			Command   json.RawMessage `json:"command"`
			Query     json.RawMessage `json:"query"`
			Arguments json.RawMessage `json:"arguments"`
			Changes   json.RawMessage `json:"changes"`
		} `json:"item"`
	}
	if json.Unmarshal(line, &ev) != nil || ev.Type != "item.started" && ev.Type != "item.completed" {
		return
	}
	it := ev.Item
	switch it.Type {
	case "agent_message":
		if ev.Type == "item.completed" {
			c.addMessage(it.Text)
		}
		return
	case "", "reasoning", "error", "todo_list":
		return
	case "tool_call":
		if it.Tool == "exec" {
			return // the wrapper of a command_execution or file_change, which has an item of its own
		}
	}
	name := it.Type
	switch {
	case it.Server != "":
		name = it.Server + "/" + it.Tool
	case it.Tool != "":
		name = it.Tool
	}
	text := ""
	for _, raw := range []json.RawMessage{it.Command, it.Query, it.Arguments, it.Changes} {
		if text = argText(raw); text != "" {
			break
		}
	}
	c.addTool(name, text, it.ID)
}

func (c *Capture) ompActivity(line []byte) {
	if !containsAny(line, ompActivity) {
		return
	}
	// The content of a message that is not the assistant's can have another shape, so it is decoded only for one.
	var ev struct {
		Type     string          `json:"type"`
		ToolName string          `json:"toolName"`
		Args     json.RawMessage `json:"args"`
		Message  struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	switch {
	case ev.Type == "tool_execution_start":
		c.addTool(ev.ToolName, argText(ev.Args), "")
	case ev.Type == "message_end" && ev.Message.Role == "assistant":
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(ev.Message.Content, &blocks) != nil {
			return
		}
		for _, b := range blocks {
			if b.Type == "text" {
				c.addMessage(b.Text)
			}
		}
	}
}

// argText is a tool call's argument as text: the string it is, or its JSON; "" for none.
func argText(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func (c *Capture) addMessage(text string) {
	if text = strings.TrimSpace(text); text != "" {
		c.add(Event{Kind: EventMessage}, text)
	}
}

// addTool adds a call of the tool name. id, when not "", is the call's own: a second event with the id of one still
// kept is that call's end and adds nothing.
func (c *Capture) addTool(name, text, id string) {
	id, _ = boundLine(id, MaxEventTool)
	if id != "" && slices.ContainsFunc(c.events, func(e Event) bool { return e.id == id }) {
		return
	}
	name, _ = boundLine(name, MaxEventTool)
	c.add(Event{Kind: EventTool, Tool: name, id: id}, text)
}

// add keeps e with text, dropping the oldest event past MaxEvents.
func (c *Capture) add(e Event, text string) {
	e.At = c.now().UTC().Truncate(time.Second)
	e.Text, e.Truncated = boundLine(text, MaxEventText)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.events) == MaxEvents {
		c.events = slices.Delete(c.events, 0, 1)
	}
	c.events = append(c.events, e)
	c.seen++
}

// boundLine is s sanitized for one line and at most n bytes, and whether it was cut. It is cut before it is sanitized,
// so a huge s costs nothing more, and again after, since an invisible character is written out longer (<U+200B>).
// The result is a copy: it does not hold s's memory.
func boundLine(s string, n int) (string, bool) {
	raw, cut := clip(s, n)
	line, again := clip(sys.SanitizeLine(raw), n)
	return line, cut || again
}

// clip cuts s to at most n bytes on a character boundary, and reports whether it did.
func clip(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], true
}
