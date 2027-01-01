package emu

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// withConsole makes the destructive commands ask on con for the test, as `emu <path> <rest>`.
func withConsole(t *testing.T, con sys.Console, path, rest []string) {
	t.Helper()
	old := console
	console = func() sys.Console { return con }
	sys.SetInvocation(path, rest)
	t.Cleanup(func() { console = old; sys.SetInvocation(nil, nil) })
}

var noTerminal = sys.Console{In: strings.NewReader("y\n"), Out: &bytes.Buffer{}}

func refusalTry(t *testing.T, err error) string {
	t.Helper()
	var r sys.Refusal
	if !errors.As(err, &r) {
		t.Fatalf("err = %v, want a sys.Refusal", err)
	}
	return r.Try
}

// Every destructive command refuses without a terminal and under --no-input unless --force is given, and the refusal
// names the same command with --force. Nothing is read: the input holds a "y" that must not count.
func TestDestructiveCommandsNeedForceWithoutTerminal(t *testing.T) {
	now := time.Now()
	ws := []workspace.Info{{Kind: workspace.KindContainer, Slug: repo.SlugFor("/r/a")}}
	for _, tc := range []struct {
		name       string
		path, rest []string
		run        func(force bool) error
		want       string
	}{
		{"rm", []string{"rm"}, []string{"/r"}, func(f bool) error { return confirmDestroy(f, "Delete?", "emu rm deletes x") }, "emu rm --force /r"},
		{"gc", []string{"gc"}, []string{"--older-than", "30d", "--delete"}, func(f bool) error {
			return confirmGC(ws, oldTranscripts{}, workspace.GCOptions{Delete: true, Force: f}, now)
		}, "emu gc --force --older-than 30d --delete"},
		{"clean", []string{"clean"}, []string{"--caches", "/r"}, func(f bool) error {
			return confirmClean(CleanOptions{caches: true, force: f}, ws)
		}, "emu clean --force --caches /r"},
		{"clean --home", []string{"clean"}, []string{"--home", "/r"}, func(f bool) error {
			return confirmClean(CleanOptions{home: true, force: f}, ws)
		}, "emu clean --force --home /r"},
		{"run --fresh", []string{"run"}, []string{"claude", "--fresh", "/r"}, func(f bool) error { return confirmDestroy(f, "Continue?", "emu run --fresh discards x") }, "emu run --force claude --fresh /r"},
	} {
		for label, con := range map[string]sys.Console{
			"no terminal": {In: strings.NewReader("y\n"), Out: &bytes.Buffer{}},
			"no-input":    {In: strings.NewReader("y\n"), Out: &bytes.Buffer{}, TTY: true, NoInput: true},
		} {
			withConsole(t, con, tc.path, tc.rest)
			if got := refusalTry(t, tc.run(false)); got != tc.want {
				t.Errorf("%s, %s: try %q, want %q", tc.name, label, got, tc.want)
			}
			if err := tc.run(true); err != nil {
				t.Errorf("%s, %s, --force: %v", tc.name, label, err)
			}
		}
	}
}

// On a terminal the owner is asked; only y or yes goes ahead.
func TestDestructiveCommandsAskOnATerminal(t *testing.T) {
	for in, ok := range map[string]bool{"y\n": true, "yes\n": true, "n\n": false, "": false} {
		var out bytes.Buffer
		withConsole(t, sys.Console{In: strings.NewReader(in), Out: &out, TTY: true}, []string{"rm"}, nil)
		err := confirmDestroy(false, "Delete x?", "emu rm deletes x")
		if (err == nil) != ok || !strings.Contains(out.String(), "Delete x? [y/N] ") {
			t.Errorf("answer %q: err %v, prompt %q, want proceed=%v", in, err, out.String(), ok)
		}
	}
}

// gc only reports without --delete, and asks nothing when no workspace matches.
func TestConfirmGCOnlyAsksBeforeDeleting(t *testing.T) {
	withConsole(t, noTerminal, []string{"gc"}, nil)
	now := time.Now()
	old := workspace.Info{Kind: workspace.KindContainer, Slug: repo.SlugFor("/r/a"), LastUsed: now.Add(-90 * 24 * time.Hour)}
	pol, err := workspace.ParseGC([]string{"--older-than", "30d"})
	if err != nil {
		t.Fatal(err)
	}
	if err := confirmGC([]workspace.Info{old}, oldTranscripts{}, pol, now); err != nil {
		t.Errorf("report only: %v", err)
	}
	pol.Delete = true
	if err := confirmGC(nil, oldTranscripts{}, pol, now); err != nil {
		t.Errorf("nothing matches: %v", err)
	}
	if err := confirmGC([]workspace.Info{old}, oldTranscripts{}, pol, now); err == nil {
		t.Error("--delete without a terminal went ahead")
	}
}

func TestParseForceFlags(t *testing.T) {
	t.Parallel()
	if o, err := ParseClean([]string{"--force", "/r"}); err != nil || !o.force {
		t.Errorf("clean --force = %+v, %v", o, err)
	}
	if o, err := workspace.ParseGC([]string{"--older-than", "1d", "--delete", "--force"}); err != nil || !o.Force {
		t.Errorf("gc --force = %+v, %v", o, err)
	}
}
