package driver

import (
	"testing"

	"github.com/jpease/emu/internal/sys"
)

func TestParseKiB(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want sys.Size
	}{{"0\n", 0}, {"1536\n", 1536 * 1024}, {" 7 ", 7 * 1024}} {
		if got, err := ParseKiB(tc.in); err != nil || got != tc.want {
			t.Errorf("parseKiB(%q) = %d, %v; want %d", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "x", "-1", "1 2", "99999999999999999999"} {
		if got, err := ParseKiB(bad); err == nil {
			t.Errorf("parseKiB(%q) = %d, want an error", bad, got)
		}
	}
}
