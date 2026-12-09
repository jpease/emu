package sys

import (
	"testing"
	"time"
)

func TestParseQuietWindow(t *testing.T) {
	for _, s := range []string{"22:00-07:00", "09:00-17:30", "00:00-23:59"} {
		q, err := ParseQuietWindow(s)
		if err != nil || q.String() != s {
			t.Errorf("ParseQuietWindow(%q) = %v, %v", s, q, err)
		}
	}
	for _, s := range []string{"", "22:00", "7:00-8:00", "24:00-01:00", "10:60-11:00", "10:00-10:00", "10:00 - 11:00", "10:00-11:00x"} {
		if _, err := ParseQuietWindow(s); err == nil {
			t.Errorf("ParseQuietWindow(%q) accepted", s)
		}
	}
}

func TestQuietWindowContains(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.Local) }
	day, _ := ParseQuietWindow("09:00-17:00")
	night, _ := ParseQuietWindow("22:00-07:00")
	for _, tc := range []struct {
		w    QuietWindow
		t    time.Time
		want bool
	}{
		{day, at(9, 0), true}, {day, at(16, 59), true}, {day, at(17, 0), false}, {day, at(8, 59), false},
		{night, at(22, 0), true}, {night, at(23, 59), true}, {night, at(0, 0), true}, {night, at(6, 59), true},
		{night, at(7, 0), false}, {night, at(21, 59), false}, {QuietWindow{}, at(3, 0), false},
	} {
		if got := tc.w.Contains(tc.t); got != tc.want {
			t.Errorf("%v contains %v = %v", tc.w, tc.t.Format("15:04"), got)
		}
	}
}
