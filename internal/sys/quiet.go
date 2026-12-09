package sys

import (
	"regexp"
	"strconv"
	"time"
)

// QuietWindow is a daily span of the local clock, HH:MM-HH:MM: from the start, inclusive, to the end, exclusive. It
// wraps past midnight when the end is not after the start (22:00-07:00). The zero value is no window.
type QuietWindow struct{ start, end int } // minutes since midnight

var quietPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])-([01][0-9]|2[0-3]):([0-5][0-9])$`)

// ParseQuietWindow parses HH:MM-HH:MM on the 24-hour clock. Equal ends are refused: they would mean either no time
// or all of it.
func ParseQuietWindow(s string) (QuietWindow, error) {
	m := quietPattern.FindStringSubmatch(s)
	if m == nil {
		return QuietWindow{}, Errorf("bad quiet window %q (use HH:MM-HH:MM, 24-hour; it may wrap past midnight)", s)
	}
	n := func(h, min string) int {
		hh, _ := strconv.Atoi(h)
		mm, _ := strconv.Atoi(min)
		return hh*60 + mm
	}
	q := QuietWindow{start: n(m[1], m[2]), end: n(m[3], m[4])}
	if q.start == q.end {
		return QuietWindow{}, Errorf("bad quiet window %q: the start and the end are the same time", s)
	}
	return q, nil
}

// IsSet reports whether q is a window.
func (q QuietWindow) IsSet() bool { return q.start != q.end }

// Contains reports whether t's local clock time is inside q; an unset window contains nothing.
func (q QuietWindow) Contains(t time.Time) bool {
	if !q.IsSet() {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	if q.start < q.end {
		return m >= q.start && m < q.end
	}
	return m >= q.start || m < q.end
}

// String is q as HH:MM-HH:MM; "" when unset.
func (q QuietWindow) String() string {
	if !q.IsSet() {
		return ""
	}
	return clock(q.start) + "-" + clock(q.end)
}

func clock(m int) string {
	return string([]byte{byte('0' + m/60/10), byte('0' + m/60%10), ':', byte('0' + m%60/10), byte('0' + m%60%10)})
}
