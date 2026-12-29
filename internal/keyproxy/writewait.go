package keyproxy

import (
	"net/http"
	"time"
)

// WriteWait is how long a client may hold up one write of a response that holds a slot. It is shorter than the 30 s a
// request waits for a slot, so one that is waiting when a client stops reading still gets its turn.
const WriteWait = 20 * time.Second

// WithWriteWait is w with wait for each write to the client. A client that reads nothing for so long loses its response
// and its connection. The time between two writes does not count, so an upstream may be slower. The caller calls done
// after its last write: it lifts the bound for the connection's next request.
func WithWriteWait(w http.ResponseWriter, wait time.Duration) (bounded http.ResponseWriter, done func()) {
	b := &boundedWriter{ResponseWriter: w, rc: http.NewResponseController(w), wait: wait}
	return b, func() { _ = b.rc.SetWriteDeadline(time.Time{}) }
}

// boundedWriter sets the connection's write deadline before each write. A test's recorder has none, and its writes are
// not bounded.
type boundedWriter struct {
	http.ResponseWriter
	rc   *http.ResponseController
	wait time.Duration
}

func (b *boundedWriter) extend() { _ = b.rc.SetWriteDeadline(time.Now().Add(b.wait)) }

func (b *boundedWriter) WriteHeader(code int) {
	b.extend()
	b.ResponseWriter.WriteHeader(code)
}

func (b *boundedWriter) Write(p []byte) (int, error) {
	b.extend()
	return b.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the connection's flush and deadlines.
func (b *boundedWriter) Unwrap() http.ResponseWriter { return b.ResponseWriter }
