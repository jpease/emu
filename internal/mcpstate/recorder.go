package mcpstate

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/sys"
)

// maxEventLine bounds one line of the gateway's stdout: a queue event carries at most 64 KiB of arguments, which JSON
// escaping can grow sixfold.
const maxEventLine = 1 << 20

// Recorder is emu run's side of the gateway's stdout (design section 9): it writes audit entries to the repo's audit
// log, queued calls to the repo's queue, and passes token requests on. The gateway is not trusted with the host's
// disk: the audit log's byte cap (mcpgw.MaxEventBytes) covers everything the recorder appends, audit lines and queue
// files alike, whatever the gateway counts, and the recorder sets the session and route of every entry itself.
type Recorder struct {
	Audit    *AuditLog
	QueueDir string
	Session  string
	Route    string
	Servers  map[string]bool
	// Token is called for a token request naming one of Servers, with the generation of the refused token.
	Token func(server string, gen int)
	// Warn reports a line the recorder refused; it never holds the line.
	Warn func(msg string)
	Now  func() time.Time
}

// Consume reads r to its end. Once the cap is reached it writes one capped line, appends nothing more and keeps
// reading, so the gateway never blocks on a full pipe.
func (rec *Recorder) Consume(r io.Reader) error {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := readLine(br)
		if len(line) > 0 {
			rec.handle(line)
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil && !errors.Is(err, errLongLine) {
			return err
		}
		if errors.Is(err, errLongLine) {
			rec.warn("refused an over-long line from the MCP gateway")
		}
	}
}

var errLongLine = errors.New("line too long")

// readLine returns one line without its newline; a line over maxEventLine is discarded whole and reported.
func readLine(br *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(line)+len(chunk) > maxEventLine {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = br.ReadSlice('\n')
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			if errors.Is(err, io.EOF) {
				return nil, io.EOF
			}
			return nil, errLongLine
		}
		line = append(line, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if n := len(line); n > 0 && line[n-1] == '\n' {
			line = line[:n-1]
		}
		return line, err
	}
}

func (rec *Recorder) warn(msg string) {
	if rec.Warn != nil {
		rec.Warn(msg)
	}
}

// handle records one line.
func (rec *Recorder) handle(line []byte) {
	if rec.Audit.Capped() {
		return
	}
	var ev mcpgw.Event
	if err := json.Unmarshal(line, &ev); err != nil {
		rec.warn("refused a line from the MCP gateway that is not an event")
		return
	}
	ev.Session, ev.Route = rec.Session, rec.Route
	if ev.Server != "" && !rec.Servers[ev.Server] {
		rec.warn("refused an event for a server the session does not have")
		return
	}
	switch ev.Event {
	case "token":
		if rec.Token != nil && ev.Server != "" {
			rec.Token(ev.Server, ev.Gen)
		}
	case "queue":
		rec.queue(ev, len(line))
	case "audit", "capped":
		ev.Queued = nil
		ev.Tool = cleanField(ev.Tool)
		ev.Method = cleanField(ev.Method)
		ev.Outcome = cleanField(ev.Outcome)
		rec.append(ev)
	default:
		rec.warn("refused an event of an unknown kind from the MCP gateway")
	}
}

// cleanField keeps a field the gateway reports printable and short.
func cleanField(s string) string {
	s = sys.SanitizeLine(s)
	if len(s) > 128 {
		s = s[:128]
	}
	return s
}

// append writes an audit entry within the cap.
func (rec *Recorder) append(ev mcpgw.Event) {
	if _, err := rec.Audit.Append(ev); err != nil {
		rec.warn(fmt.Sprintf("could not write the MCP audit log: %v", err))
	}
}

// queue writes a queued call within the cap; its size counts against the cap like an audit line's.
func (rec *Recorder) queue(ev mcpgw.Event, size int) {
	c, err := FromEvent(ev.Queued, rec.Servers, rec.Session, rec.Now())
	if err != nil {
		rec.warn("refused " + err.Error())
		return
	}
	if ok, err := rec.Audit.Reserve(size, rec.Session, rec.Route); !ok {
		if err != nil {
			rec.warn(fmt.Sprintf("could not write the MCP audit log: %v", err))
		}
		return
	}
	if _, err := SaveQueued(rec.QueueDir, c); err != nil {
		rec.warn(fmt.Sprintf("could not write the MCP write queue: %v", err))
	}
}
