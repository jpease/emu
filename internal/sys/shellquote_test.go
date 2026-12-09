package sys

import (
	"os/exec"
	"testing"
)

func TestShellQuote(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "''"},
		{"/Users/me/repo", "/Users/me/repo"},
		{"/work/example dir/repo", "'/work/example dir/repo'"},
		{"it's", `'it'\''s'`},
		{"$HOME/x", "'$HOME/x'"},
		{`a"b`, `'a"b'`},
		{"`cmd`", "'`cmd`'"},
		{"refs/agent/slug", "refs/agent/slug"},
		{"tab\there", "'tab\there'"},
	}
	for _, c := range cases {
		if got := ShellQuote(c.in); got != c.want {
			t.Errorf("shellQuote(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// The quoted form must reach a POSIX shell as a single argument, unchanged.
func TestShellQuoteRoundTrip(t *testing.T) {
	for _, in := range []string{"", "a b", "it's", "$x", `a"b\c`, "tab\tx", "`id`"} {
		out, err := exec.Command("sh", "-c", "printf %s "+ShellQuote(in)).Output()
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != in {
			t.Errorf("round trip of %q = %q", in, out)
		}
	}
}
