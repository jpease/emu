package tool

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"sync"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// A task's conversation is the tool's own: emu starts the tool once with structured output (PromptArgs), reads the
// conversation's id from it (Capture), keeps it in the task's record, and resumes that conversation by id for each
// message sent later (ResumeArgs), as measured per tool (docs/design/host-tasks.md section 13). The id is
// text the tool printed, so it is checked for its shape before it is stored and again before it is used as an
// argument: it is never a command, a path or a flag.

// sessionIDShape is the id every supported tool prints for a conversation: a lowercase UUID (claude's session_id,
// codex's thread_id, omp's session id). Nothing else is kept, so an id never starts with "-" or holds a space.
var sessionIDShape = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ParseSessionID returns id when it has the shape of a tool's conversation id, and an error otherwise.
func ParseSessionID(id string) (string, error) {
	if !sessionIDShape.MatchString(id) {
		return "", sys.Errorf("not a conversation id: a lowercase UUID is expected")
	}
	return id, nil
}

// CanResume reports whether a task on t can be sent text by resuming its conversation: claude, codex and omp, which
// were run. gemini's resume flags are known from its help only (not run, for lack of a key), and shell has no
// conversation (docs/design/host-tasks.md section 13.3).
func CanResume(t Tool) bool {
	return t == ToolClaude || t == ToolCodex || t == ToolOmp
}

// ResumeArgs are the tool arguments that resume conversation id of t once, without a terminal, on text, with the
// structured output Capture reads, as PromptArgs are for a first run. Each is the form that was run: claude
// `-p --resume ID TEXT --output-format stream-json --verbose`, codex `exec resume ID --json TEXT`, omp `-p --mode json -r ID -- TEXT`, where "--"
// ends omp's options, so the text is never a file or a flag; codex takes no subcommand after the id.
// The text is one argument that must not start with "-", and id must have the shape of ParseSessionID. A model that is
// not "" is passed as ModelArgs does, before the text (codex takes it after `exec resume`, as its help lists it).
func ResumeArgs(t Tool, id, text, model string) ([]string, error) {
	if err := checkArgText(text); err != nil {
		return nil, err
	}
	if _, err := ParseSessionID(id); err != nil {
		return nil, err
	}
	m, err := ModelArgs(t, model)
	if err != nil {
		return nil, err
	}
	switch t {
	case ToolClaude:
		return append([]string{"-p", "--resume", id, text, "--output-format", "stream-json", "--verbose"}, m...), nil
	case ToolCodex:
		return append(append([]string{"exec", "resume", id, "--json"}, m...), text), nil
	case ToolOmp:
		return append(append([]string{"-p", "--mode", "json", "-r", id}, m...), "--", text), nil
	}
	return nil, NoResume(t)
}

// NoResume is the refusal for a tool whose conversation emu does not resume.
func NoResume(t Tool) error {
	if t == ToolGemini {
		return sys.Errorf("emu does not resume a gemini conversation: its resume flags are known from its help only and "+
			"were never run (docs/design/host-tasks.md section 13.3); the %s tool takes no follow-up", t)
	}
	return sys.Errorf("the %s tool has no conversation to resume; a task runs claude, codex or omp for follow-ups", t)
}

// maxCaptureLine caps one line of the tool's output the capture keeps to parse: a claude result is one JSON line
// holding the whole answer. A longer line is skipped: nothing is read from it.
const maxCaptureLine = 4 << 20

// Capture relays the tool's standard output to a writer and reads three things from it: the conversation id, the
// model provider's error the session ended on (Failure, failure.go) and the agent's latest messages and tool calls
// (Activity, activity.go). It reads what the tool prints as structured output. The id is in the first event of each:
// claude's `--output-format stream-json` events all carry session_id, codex prints thread.started (thread_id) and omp
// type session (id). The first id of the right shape wins; a line that is not the tool's own event, or an id of
// another shape, finds none. Capture is not safe for concurrent use but for Activity; exec copies a command's output
// from one goroutine, and ID and Failure are read after the command has ended.
type Capture struct {
	// OnID, when set before the first Write, is called once with the conversation id as soon as it is read, from the
	// goroutine that writes the output.
	OnID func(id string)

	tool    Tool
	dst     io.Writer
	line    []byte
	over    bool // the current line is past maxCaptureLine
	id      string
	failure Failure
	now     func() time.Time // the clock a retry-after wait counts from, and the time of an Event

	mu     sync.Mutex // guards events and seen, which only Write changes
	events []Event    // the latest MaxEvents
	seen   int
}

// NewCapture is a capture of t's output that relays everything to dst (io.Discard when nil).
func NewCapture(t Tool, dst io.Writer) *Capture {
	if dst == nil {
		dst = io.Discard
	}
	return &Capture{tool: t, dst: dst, now: time.Now}
}

// ID is the conversation id found so far, "" when the output held none.
func (c *Capture) ID() string {
	c.flush()
	return c.id
}

// Failure is the model provider's error the output ended on so far; the zero Failure when it ended on none.
func (c *Capture) Failure() Failure {
	c.flush()
	return c.failure
}

// flush parses a last line that has no newline.
func (c *Capture) flush() {
	if len(c.line) > 0 && !c.over {
		c.parse(c.line)
	}
	c.line, c.over = c.line[:0], false
}

// Write relays p to the destination, then reads the lines p completes.
func (c *Capture) Write(p []byte) (int, error) {
	n, err := c.dst.Write(p)
	for rest := p[:n]; len(rest) > 0; {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			c.keep(rest)
			break
		}
		c.keep(rest[:i])
		if !c.over {
			c.parse(c.line)
		}
		c.line, c.over, rest = c.line[:0], false, rest[i+1:]
	}
	return n, err
}

func (c *Capture) keep(b []byte) {
	if c.over {
		return
	}
	if len(c.line)+len(b) > maxCaptureLine {
		c.line, c.over = c.line[:0], true
		return
	}
	c.line = append(c.line, b...)
}

// parse reads one line of t's output: the conversation id until one is found, the provider's error and the activity.
func (c *Capture) parse(line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' && line[0] != '[' {
		return
	}
	if c.id == "" {
		c.parseID(line)
	}
	c.parseFailure(line)
	c.parseActivity(line)
}

// parseID takes the conversation id from one line of t's output, when it is the line that carries it.
func (c *Capture) parseID(line []byte) {
	var id string
	switch c.tool {
	case ToolClaude:
		id = claudeID(line)
	case ToolCodex:
		var ev struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread_id"`
		}
		if json.Unmarshal(line, &ev) == nil && ev.Type == "thread.started" {
			id = ev.ThreadID
		}
	case ToolOmp:
		var ev struct {
			Type string `json:"type"`
			ID   string `json:"id"`
		}
		if json.Unmarshal(line, &ev) == nil && ev.Type == "session" {
			id = ev.ID
		}
	}
	if id, err := ParseSessionID(id); err == nil {
		c.id = id
		if c.OnID != nil {
			c.OnID(id)
		}
	}
}

// claudeID is the session_id of one of claude's events, or of the result in an array of events.
func claudeID(line []byte) string {
	type event struct {
		Type      string `json:"type"`
		SessionID string `json:"session_id"`
	}
	if line[0] == '{' {
		var ev event
		if json.Unmarshal(line, &ev) != nil {
			return ""
		}
		return ev.SessionID
	}
	var evs []event
	if json.Unmarshal(line, &evs) != nil {
		return ""
	}
	for _, ev := range evs {
		if ev.Type == "result" {
			return ev.SessionID
		}
	}
	return ""
}
