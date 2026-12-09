package driver

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/sys"
)

func TestParseIdleTimeout(t *testing.T) {
	for in, want := range map[string]sys.Timeout{"off": 0, "20m": sys.Timeout(20 * time.Minute), "90": sys.Timeout(90 * time.Second)} {
		got, err := ParseIdleTimeout(in)
		if err != nil || got != want {
			t.Errorf("%q: %v, %v; want %v", in, got, err, want)
		}
		if back, _ := ParseIdleTimeout(IdleTimeoutString(got)); back != got {
			t.Errorf("%q: %q does not read back", in, IdleTimeoutString(got))
		}
	}
	for _, in := range []string{"0", "", "-5m", "never"} {
		_, err := ParseIdleTimeout(in)
		if err == nil {
			t.Errorf("%q: accepted", in)
		} else if !strings.Contains(err.Error(), "off") {
			t.Errorf("%q: error %q does not say off is accepted", in, err)
		}
	}
}

// No limit, or a terminal, means no watchdog: the output is relayed as it was, and nothing ever expires.
func TestIdleWatchOff(t *testing.T) {
	for _, tc := range []struct {
		limit sys.Timeout
		tty   bool
	}{{0, false}, {sys.Timeout(time.Minute), true}} {
		w := NewIdleWatch(tc.limit, tc.tty, time.Now)
		if w != nil || w.Writer(os.Stdout) != os.Stdout || w.Expired(time.After, nil) != nil || IdleBanner(tc.limit, tc.tty) != "" {
			t.Errorf("%+v: a watchdog", tc)
		}
	}
}

// Every write counts as output, so the limit runs from the last one; the writes reach the relayed stream unchanged.
func TestIdleWatchRunsFromTheLastWrite(t *testing.T) {
	now := time.Unix(1795000000, 0)
	clk := func() time.Time { return now }
	w := NewIdleWatch(sys.Timeout(time.Minute), false, clk)
	var out bytes.Buffer
	relay := w.Writer(&out)
	var waits []time.Duration
	after := func(d time.Duration) <-chan time.Time {
		waits = append(waits, d)
		now = now.Add(d)
		if len(waits) == 1 {
			now = now.Add(-20 * time.Second)
			_, _ = relay.Write([]byte("hi")) // 40 s in
			now = now.Add(20 * time.Second)
		}
		ch := make(chan time.Time, 1)
		ch <- now
		return ch
	}
	<-w.Expired(after, nil)
	if len(waits) != 2 || waits[0] != time.Minute || waits[1] != 40*time.Second || out.String() != "hi" {
		t.Errorf("waits %v, relayed %q; want 1m then the 40s left after the write", waits, out.String())
	}
}
