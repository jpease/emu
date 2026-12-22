package hostprofile

import (
	"strings"
	"testing"
)

// A launch and `emu host check` warn only about a tool newer than the version the docs record testing: not the tested
// one, not an older one, not output that names no version, and not a tool with no tested version.
func TestToolVersionWarning(t *testing.T) {
	for _, tc := range []struct {
		name string
		tool Tool
		out  string
		warn bool
	}{
		{"tested", OMP, "omp/19.8.9\n", false},
		{"older", OMP, "omp/19.4.1\n", false},
		{"newer patch", OMP, "omp/19.8.10\n", true},
		{"newer minor", OMP, "omp/19.9.0\n", true},
		{"newer major", OMP, "omp/20.0.0\n", true},
		{"older major", OMP, "omp/18.99.99\n", false},
		{"no version", OMP, "usage: omp\n", false},
		{"untested tool", Claude, "99.0.0\n", false},
	} {
		w := ToolVersionWarning(tc.tool, tc.out)
		if (w != "") != tc.warn {
			t.Errorf("%s: warning %q, want one: %v", tc.name, w, tc.warn)
		}
		if tc.warn && !strings.Contains(w, TestedVersion[tc.tool]) {
			t.Errorf("%s: warning does not name the tested version: %q", tc.name, w)
		}
	}
}
