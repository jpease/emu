package cli

import (
	"context"
	"encoding/json"
	"runtime/debug"
	"strings"
	"testing"
)

// sourceEnv is a healthy host whose emu was built from checkout at revision, with n commits behind it (err when git
// cannot count).
func sourceEnv(checkout, revision string, n int, err error) doctorEnv {
	env := healthy("darwin")
	env.Source = func() (string, string) { return checkout, revision }
	env.CommitsBehind = func(_ context.Context, c, r string) (int, error) {
		if c != checkout || r != revision {
			return 0, errGone
		}
		return n, err
	}
	return env
}

func sourceLine(checks []doctorCheck) (doctorCheck, bool) {
	for _, c := range checks {
		if c.Name == "source checkout" {
			return c, true
		}
	}
	return doctorCheck{}, false
}

func TestSourceBehindCheck(t *testing.T) {
	line, ok := sourceLine(runDoctor(context.Background(), sourceEnv("/src/emu", "abc123", 3, nil)))
	if !ok {
		t.Fatal("a binary behind its checkout gets no line")
	}
	if want := "emu is 3 commits behind /src/emu; run just install there"; line.Detail != want {
		t.Errorf("detail = %q, want %q", line.Detail, want)
	}
	if line.Required || line.State == checkMissing || line.Route != doctorReaper {
		t.Errorf("advice only, in the reaper group: %+v", line)
	}
	if one, _ := sourceLine(runDoctor(context.Background(), sourceEnv("/src/emu", "abc123", 1, nil))); !strings.Contains(one.Detail, "1 commit behind") {
		t.Errorf("one commit: %q", one.Detail)
	}
}

// The line is only for a binary that names its checkout and revision, whose checkout git can count against and which is
// ahead; every other case prints nothing and changes no status.
func TestSourceBehindCheckIsQuietOtherwise(t *testing.T) {
	for name, env := range map[string]doctorEnv{
		"no recorded checkout (a release)": sourceEnv("", "abc123", 3, nil),
		"no revision stamped":              sourceEnv("/src/emu", "", 3, nil),
		"checkout gone or revision lacked": sourceEnv("/src/emu", "abc123", 0, errGone),
		"up to date":                       sourceEnv("/src/emu", "abc123", 0, nil),
	} {
		for _, goos := range []string{"darwin", "linux"} {
			env.GOOS = goos
			checks := runDoctor(context.Background(), env)
			if c, ok := sourceLine(checks); ok {
				t.Errorf("%s (%s): unexpected line %+v", name, goos, c)
			}
			if failed := printDoctor(&strings.Builder{}, checks); failed != 0 {
				t.Errorf("%s (%s): %d failed", name, goos, failed)
			}
		}
	}
}

func TestSourceBehindIsInTheJSONAndTheTextReport(t *testing.T) {
	checks := runDoctor(context.Background(), sourceEnv("/src/emu", "abc123", 2, nil))
	var text strings.Builder
	if failed := printDoctor(&text, checks); failed != 0 {
		t.Errorf("%d failed", failed)
	}
	if !strings.Contains(text.String(), "emu is 2 commits behind /src/emu\n           try: just install\n") {
		t.Errorf("text report:\n%s", text.String())
	}
	var out strings.Builder
	if err := reportDoctor(&out, checks, true); err != nil {
		t.Fatal(err)
	}
	var doc doctorDoc
	if err := json.Unmarshal([]byte(out.String()), &doc); err != nil {
		t.Fatal(err)
	}
	if !doc.OK {
		t.Error("the advice failed the document")
	}
	found := false
	for _, c := range doc.Checks {
		if c.Name == "source checkout" {
			found = true
			if !strings.Contains(c.Detail, "2 commits behind /src/emu") || c.Required {
				t.Errorf("json check = %+v", c)
			}
		}
	}
	if !found {
		t.Errorf("--json lacks the check: %s", out.String())
	}
}

// commitsBehind counts against a real checkout: the commits made since the build's revision, and an error (so no line)
// for a checkout that is gone or does not hold the revision.
func TestCommitsBehind(t *testing.T) {
	ctx := context.Background()
	dir := hookRepo(t)
	built := gitIn(t, dir, "rev-parse", "HEAD")
	if n, err := commitsBehind(ctx, dir, built); err != nil || n != 0 {
		t.Fatalf("at the built revision = %d, %v; want 0", n, err)
	}
	for _, msg := range []string{"one", "two"} {
		gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", msg)
	}
	if n, err := commitsBehind(ctx, dir, built); err != nil || n != 2 {
		t.Errorf("two commits on = %d, %v; want 2", n, err)
	}
	if _, err := commitsBehind(ctx, dir, strings.Repeat("0", 40)); err == nil {
		t.Error("a revision the checkout lacks counted")
	}
	if _, err := commitsBehind(ctx, dir+"/gone", built); err == nil {
		t.Error("a missing checkout counted")
	}
}

func TestBuildRevision(t *testing.T) {
	bi := &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs", Value: "git"}, {Key: "vcs.revision", Value: "abc123"}, {Key: "vcs.modified", Value: "true"}}}
	if got := buildRevision(bi); got != "abc123" {
		t.Errorf("revision = %q", got)
	}
	if got := buildRevision(&debug.BuildInfo{}); got != "" {
		t.Errorf("no stamp = %q", got)
	}
}
