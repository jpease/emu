package sys

import "testing"

func TestNearest(t *testing.T) {
	names := []string{"claude", "codex", "gemini", "omp", "shell"}
	for _, tc := range []struct{ in, want string }{
		{"claud", "claude"}, {"cdoex", "codex"}, {"om", "omp"}, {"xyzzy", ""}, {"ab", ""},
	} {
		if got := Nearest(tc.in, names); got != tc.want {
			t.Errorf("Nearest(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
