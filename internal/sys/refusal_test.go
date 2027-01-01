package sys

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// failReader fails the test when read: a refusal must never wait on stdin.
type failReader struct{ t *testing.T }

func (r failReader) Read([]byte) (int, error) {
	r.t.Helper()
	r.t.Error("read stdin while refusing")
	return 0, errors.New("read")
}

func TestRefusalFormat(t *testing.T) {
	err := Refuse("no thing", "emu fix")
	var r Refusal
	if !errors.As(err, &r) || r.What != "no thing" || r.Try != "emu fix" {
		t.Fatalf("Refuse = %#v", err)
	}
	if got, want := err.Error(), "no thing\n  try: emu fix"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

// A refusal no command gets past prints its reason alone, with no empty "try:" line.
func TestRefuseNoTryPrintsOnlyTheReason(t *testing.T) {
	err := RefuseNoTry("over the ceiling")
	var r Refusal
	if !errors.As(err, &r) || r.What != "over the ceiling" || r.Try != "" {
		t.Fatalf("RefuseNoTry = %#v", err)
	}
	if got := err.Error(); got != "over the ceiling" {
		t.Errorf("Error() = %q, want the reason alone", got)
	}
}

func TestConsoleRefusesWithoutAsking(t *testing.T) {
	for name, tc := range map[string]struct {
		con  Console
		want string
	}{
		"no terminal": {Console{TTY: false}, "no terminal"},
		"no-input":    {Console{TTY: true, NoInput: true}, "--no-input"},
		"both":        {Console{TTY: false, NoInput: true}, "--no-input"},
	} {
		tc.con.In, tc.con.Out = failReader{t}, &bytes.Buffer{}
		ok, err := tc.con.Confirm(false, "Delete?", "emu rm deletes x", "emu rm --force x")
		var r Refusal
		if ok || !errors.As(err, &r) || r.Try != "emu rm --force x" || !strings.Contains(r.What, tc.want) {
			t.Errorf("%s: = %v, %v; want a refusal naming emu rm --force x and %q", name, ok, err, tc.want)
		}
	}
}

func TestConsoleSkipAsksNothing(t *testing.T) {
	con := Console{In: failReader{t}, Out: &bytes.Buffer{}, NoInput: true}
	if ok, err := con.Confirm(true, "?", "w", "emu x"); !ok || err != nil {
		t.Errorf("skip = %v, %v; want accepted", ok, err)
	}
}

func TestConsoleAsk(t *testing.T) {
	for in, want := range map[string]bool{"y\n": true, "YES\n": true, "n\n": false, "\n": false, "": false, "sure\n": false} {
		var out bytes.Buffer
		con := Console{In: strings.NewReader(in), Out: &out, TTY: true}
		got, err := con.Confirm(false, "Go?", "w", "emu x")
		if err != nil || got != want || !strings.Contains(out.String(), "Go? [y/N] ") {
			t.Errorf("answer %q: %v, %v, prompt %q; want %v", in, got, err, out.String(), want)
		}
	}
}

func TestRerunPutsFlagsAfterTheCommandName(t *testing.T) {
	defer SetInvocation(nil, nil)
	SetInvocation([]string{"run"}, []string{"claude", "--fresh", "/my repo", "--", "ls", "--force"})
	if got, want := Rerun("--force"), "emu run --force claude --fresh '/my repo' -- ls --force"; got != want {
		t.Errorf("Rerun = %q, want %q", got, want)
	}
	SetInvocation([]string{"vm", "doctor"}, nil)
	if got := Rerun("--yes"); got != "emu vm doctor --yes" {
		t.Errorf("Rerun = %q", got)
	}
}

// A security override needs a person: stdin and stdout terminals and no --no-input, unless policy names it. The
// refusal's try is the review command it was given, and nothing is read.
func TestOverrideNeedsATerminal(t *testing.T) {
	for name, tc := range map[string]struct {
		con  Console
		want string // "" lets it through
	}{
		"no stdin terminal":  {Console{OutTTY: true}, "not a terminal"},
		"no stdout terminal": {Console{TTY: true}, "not a terminal"},
		"no-input":           {Console{TTY: true, OutTTY: true, NoInput: true}, "--no-input"},
		"terminal":           {Console{TTY: true, OutTTY: true}, ""},
	} {
		tc.con.In, tc.con.Out = failReader{t}, &bytes.Buffer{}
		err := tc.con.Override("emu x --yes", false, "emu show x")
		var r Refusal
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v, want it let through", name, err)
		case tc.want != "" && (!errors.As(err, &r) || r.Try != "emu show x" || !strings.Contains(r.What, tc.want)):
			t.Errorf("%s: %v, want a refusal naming emu show x and %q", name, err, tc.want)
		}
		if got := tc.con.OverrideAttended("emu x --yes", "no policy does", "emu show x"); (got == nil) != (tc.want == "") ||
			(got != nil && (!strings.Contains(got.Error(), "no policy does") || strings.Contains(got.Error(), "unattended_overrides"))) {
			t.Errorf("%s: OverrideAttended = %v", name, got)
		}
		if err := tc.con.Override("emu x --yes", true, "emu show x"); err != nil {
			t.Errorf("%s, unattended by policy: %v", name, err)
		}
	}
}

func TestFenceWrapsOnlyWhenActive(t *testing.T) {
	if got := (Fence{}).Wrap("DIFF", "x\n"); got != "x\n" {
		t.Errorf("inactive Wrap = %q", got)
	}
	want := "-----BEGIN SESSION-AUTHORED DIFF n-----\nx\n-----END SESSION-AUTHORED DIFF n-----\n"
	if got := (Fence{Nonce: "n"}).Wrap("DIFF", "x"); got != want {
		t.Errorf("Wrap = %q, want %q", got, want)
	}
	if a, b := NewFence(), NewFence(); a.Nonce == "" || a.Nonce == b.Nonce {
		t.Errorf("nonces %q, %q are not fresh", a.Nonce, b.Nonce)
	}
}
