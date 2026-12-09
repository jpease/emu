package proxy

import (
	"testing"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// FuzzParseLog: ParseLog never returns nil or more than count entries, marks every entry untrusted, and the URL
// part of an entry's printed text carries no control or hidden character, whatever the log line held.
func FuzzParseLog(f *testing.F) {
	for _, s := range []string{
		"1700000000.123 45 172.18.0.5 TCP_DENIED/403 3900 CONNECT evil.example:443 - HIER_NONE/- text/html\n",
		"1700000000.000 1 10.0.0.2 TCP_TUNNEL/200 10 GET http://a/b - HIER_DIRECT/1.2.3.4 -\n",
		"1700000000.0 1 c TCP_DENIED/403 0 GET http://a/\x1b[2J\u202e - - -\nshort line\n", "", "\n\n",
	} {
		f.Add(s, int8(3))
	}
	f.Fuzz(func(t *testing.T, out string, count int8) {
		es := ParseLog(out, int(count))
		if es == nil || len(es) > max(int(count), 0) {
			t.Fatalf("ParseLog returned %d entries (nil %v) for count %d", len(es), es == nil, count)
		}
		for _, e := range es {
			if !e.Untrusted {
				t.Errorf("entry %+v is not marked untrusted", e)
			}
			text := e.Text(time.Now())
			if text != sys.SanitizeLine(text) {
				t.Errorf("Text %q carries a control or hidden character", text)
			}
		}
	})
}
