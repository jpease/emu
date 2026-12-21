package hostprofile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSRTVersionProblem(t *testing.T) {
	for _, tc := range []struct {
		out, want string // want is a substring of the problem; "" means none
		err       error
	}{
		{"0.0.79\n", "", nil},
		{"0.0.83", "", nil},
		{"srt v0.1.0\n", "", nil},
		{"1.0.0", "", nil},
		{"0.0.78\n", "older than the 0.0.79", nil},
		{"0.0.9", "older than the 0.0.79", nil}, // numeric, not textual: 9 < 79
		{"0.0.100", "", nil},                    // numeric: 100 > 79
		{"", "names no version", nil},
		{"usage: srt [options]", "names no version", nil},
		{"", "failed", errors.New("exit status 1")},
	} {
		got := SRTVersionProblem(tc.out, tc.err)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%q %v: problem %q, want one containing %q", tc.out, tc.err, got, tc.want)
		}
		if got != "" && !strings.Contains(got, "npm install -g @anthropic-ai/sandbox-runtime@latest") {
			t.Errorf("%q: problem %q names no fix", tc.out, got)
		}
	}
}

// CheckSRT reads the version from a real executable named srt, as it finds one on PATH.
func TestCheckSRTRunsTheBinary(t *testing.T) {
	dir := t.TempDir()
	srt := filepath.Join(dir, "srt")
	for out, want := range map[string]string{"0.0.83": "", "0.0.70": "older"} {
		if err := os.WriteFile(srt, []byte("#!/bin/sh\necho "+out+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := CheckSRT(context.Background(), srt); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("srt printing %s: %q, want %q", out, got, want)
		}
	}
	if got := CheckSRT(context.Background(), filepath.Join(dir, "none")); got == "" {
		t.Error("a missing binary passed")
	}
}

// The real `--version` formats of the four CLIs emu pins (gemini's assumed, unverified on a host), and a prerelease,
// which emu run compares with image/clis' pins.
func TestParseVersion(t *testing.T) {
	for out, want := range map[string]string{
		"2.1.352 (Claude Code)\n":         "2.1.352",
		"codex-cli 0.179.0\n":             "0.179.0",
		"omp/19.8.6\n":                    "19.8.6",
		"0.72.0\n":                        "0.72.0",
		"0.73.0-nightly.20261201.abc12\n": "0.73.0-nightly.20261201.abc12",
		"usage: tool\n":                   "",
	} {
		if got, _ := ParseVersion(out); got != want {
			t.Errorf("ParseVersion(%q) = %q, want %q", out, got, want)
		}
	}
}
