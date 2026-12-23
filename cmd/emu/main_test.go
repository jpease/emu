package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunHelpAndUnknownCommand(t *testing.T) {
	for _, tc := range []struct {
		args           []string
		code           int
		stdout, stderr func(string) bool
	}{
		{nil, 2, func(s string) bool { return s == "" }, func(s string) bool { return strings.Count(s, "\n") <= 20 && strings.Contains(s, "emu help all") }},
		{[]string{"--help"}, 0, func(s string) bool { return strings.Count(s, "\n") <= 20 }, func(s string) bool { return s == "" }},
		{[]string{"help", "all"}, 0, func(s string) bool { return strings.Count(s, "\n") > 60 }, func(s string) bool { return s == "" }},
		{[]string{"rnu"}, 2, func(s string) bool { return s == "" }, func(s string) bool {
			return strings.HasSuffix(s, "did you mean: run?\n") && strings.Count(s, "\n") <= 4
		}},
	} {
		var out, errb bytes.Buffer
		if code := run(tc.args, &out, &errb); code != tc.code || !tc.stdout(out.String()) || !tc.stderr(errb.String()) {
			t.Errorf("emu %v: exit %d, stdout %q, stderr %q", tc.args, code, out.String(), errb.String())
		}
	}
	var a, b, c bytes.Buffer
	run([]string{"help", "run"}, &a, &c)
	run([]string{"run", "--help"}, &b, &c)
	if a.String() == "" || a.String() != b.String() {
		t.Errorf("emu help run differs from emu run --help")
	}
}

// The exit codes of the commands that take --json (docs/reference/running.md, Exit codes): 1 for a refusal or a failure
// and 2 for a usage error, with nothing on stdout in either case: no --json command prints an error as JSON (D-109).
func TestRunJSONCommandsExitCodes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	missing := filepath.Join(t.TempDir(), "no", "such", "repo")
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"import", "--json", missing}, 1},
		{[]string{"verify", "--json", missing}, 1},
		{[]string{"land", "--json", "--branch", "a", missing}, 1},
		{[]string{"import", "--json", "a", "b"}, 2},
		{[]string{"verify", "--json", "--task", "t"}, 2},
		{[]string{"land", "--json", "--push"}, 2},
		{[]string{"doctor", "--json", "extra"}, 2},
		{[]string{"policy", "check", "--json"}, 2},
		{[]string{"policy", "check", "--json", "not a host"}, 2},
		{[]string{"gc", "--json"}, 2},
	} {
		var out, errb bytes.Buffer
		if code := run(tc.args, &out, &errb); code != tc.code || out.Len() != 0 || errb.Len() == 0 {
			t.Errorf("emu %v: exit %d (want %d), stdout %q, stderr %q", tc.args, code, tc.code, out.String(), errb.String())
		}
	}
}

// A GIT_DIR inherited from a git alias or hook is gone before any command runs.
func TestRunIgnoresAnInheritedGitDir(t *testing.T) {
	t.Setenv("GIT_DIR", t.TempDir())
	var out, errb bytes.Buffer
	if code := run([]string{"version"}, &out, &errb); code != 0 {
		t.Fatalf("version: exit %d, stderr %q", code, errb.String())
	}
	if v, ok := os.LookupEnv("GIT_DIR"); ok {
		t.Errorf("GIT_DIR = %q after run", v)
	}
}
