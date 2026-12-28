package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

func TestParseOutboxCommand(t *testing.T) {
	cmd, err := ParseCommand([]string{"outbox", "--file", "--yes", "/r"})
	if err != nil || !reflect.DeepEqual(cmd, outboxCommand{repo: "/r", file: true, yes: true}) {
		t.Errorf("= %#v, %v", cmd, err)
	}
	sum, digest := strings.Repeat("b", 64), strings.Repeat("c", 64)
	cmd, err = ParseCommand([]string{"outbox", "--file", "--yes", "--sum", "a.md=" + sum, "--reviewed", digest})
	if err != nil || !reflect.DeepEqual(cmd, outboxCommand{file: true, yes: true, sums: map[string]string{"a.md": sum}, digest: digest}) {
		t.Errorf("= %#v, %v", cmd, err)
	}
	for _, args := range [][]string{
		{"outbox", "--yes"},
		{"outbox", "--show", "a.md", "--file"},
		{"outbox", "a", "b"},
	} {
		var ue sys.UsageError
		if _, err := ParseCommand(args); !errors.As(err, &ue) {
			t.Errorf("%q: %v, want a usage error", args, err)
		}
	}
}

// Filing never proceeds on a guess: without a terminal and without --yes there is no confirmer (the Filer then
// refuses), and only an explicit y or yes files a draft.
func TestOutboxConfirmation(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	target := ghctx.Repo{Owner: "acme", Name: "tracker"}
	d := ghctx.Draft{File: "a.md", Op: ghctx.Create, Title: "t", Body: "b"}
	if ok, _ := confirmer(false, sys.Console{In: r, Out: &bytes.Buffer{}}, target, "")(d, nil); ok {
		t.Error("a confirmer without a terminal filed a draft")
	}
	if ok, _ := confirmer(true, sys.Console{In: r, Out: &bytes.Buffer{}}, target, "")(d, nil); !ok {
		t.Error("--yes did not file")
	}
	for in, want := range map[string]bool{"y\n": true, "YES\n": true, "\n": false, "n\n": false, "": false, "sure\n": false} {
		var shown bytes.Buffer
		got, err := askFile(bufio.NewReader(strings.NewReader(in)), &shown, d, nil, target, "")
		if err != nil || got != want {
			t.Errorf("answer %q: %v %v, want %v", in, got, err, want)
		}
		if !strings.Contains(shown.String(), "\"t\"\n\nFile a.md as a new issue (1 lines)? [y/N]") || !strings.Contains(shown.String(), "title:  t") {
			t.Errorf("draft not shown before asking: %q", shown.String())
		}
	}
}

// An op on an existing issue is confirmed with the issue as gh reports it now, and the question names the op.
func TestOutboxConfirmationNamesTheOp(t *testing.T) {
	target := ghctx.Repo{Owner: "acme", Name: "tracker"}
	cur := &ghctx.Issue{Number: 12, Title: "Export check", State: "OPEN"}
	for _, tc := range []struct {
		d    ghctx.Draft
		want string
	}{
		{ghctx.Draft{File: "c.md", Op: ghctx.Comment, Issue: 12, Body: "on it"}, "File c.md as a comment (1 lines)? [y/N]"},
		{ghctx.Draft{File: "a.md", Op: ghctx.AddLabel, Issue: 12, Labels: []string{"x"}}, "File a.md adding label(s) x? [y/N]"},
		{ghctx.Draft{File: "r.md", Op: ghctx.RemoveLabel, Issue: 12, Labels: []string{"x", "y"}}, "File r.md removing label(s) x, y? [y/N]"},
		{ghctx.Draft{File: "k.md", Op: ghctx.Close, Issue: 12, Body: "done"}, "File k.md closing the issue with a comment (1 lines)? [y/N]"},
		{ghctx.Draft{File: "q.md", Op: ghctx.Close, Issue: 12}, "File q.md closing the issue? [y/N]"},
	} {
		var shown bytes.Buffer
		if ok, err := askFile(bufio.NewReader(strings.NewReader("n\n")), &shown, tc.d, cur, target, ""); ok || err != nil {
			t.Errorf("%s: %v %v", tc.d.File, ok, err)
		}
		for _, s := range []string{"op:     " + string(tc.d.Op), "issue:  #12 Export check", "now:    state: OPEN",
			"# Issue\nacme/tracker#12\n\"Export check\"\n\n" + tc.want} {
			if !strings.Contains(shown.String(), s) {
				t.Errorf("%s: lacks %q:\n%s", tc.d.File, s, shown.String())
			}
		}
	}
}

func TestOutboxListShowsOpAndTarget(t *testing.T) {
	ob := outbox{root: repo.Path{Root: "/r"}, target: ghctx.Repo{Owner: "acme", Name: "tracker"}, drafts: []ghctx.Draft{
		{File: "new.md", Op: ghctx.Create, Title: "Task: x", Labels: []string{"a"}, Body: "b", Sum: "1"},
		{File: "close.md", Op: ghctx.Close, Issue: 7, Sum: "2"},
	}, filed: ghctx.Filed{"2": "https://github.com/acme/tracker/issues/7"}}
	var out bytes.Buffer
	ob.list(&out)
	for _, s := range []string{
		`ready    new.md                       create       "Task: x"  labels: a`,
		`filed    close.md                     close        #7  https://github.com/acme/tracker/issues/7`,
	} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("list lacks %q:\n%s", s, out.String())
		}
	}
	out.Reset()
	if err := ob.show(&out, "close.md"); err != nil || !strings.Contains(out.String(), "op:     close\nrepo:   acme/tracker\nissue:  #7 ") {
		t.Errorf("show: %v\n%s", err, out.String())
	}
}

// file refuses before reading an answer or touching gh when it cannot ask: --no-input, or no terminal.
func TestOutboxFileRefusesWithoutAsking(t *testing.T) {
	ob := outbox{root: repo.Path{Root: "/r"}, target: ghctx.Repo{Owner: "acme", Name: "tracker"}}
	for name, con := range map[string]sys.Console{
		"no terminal": {In: strings.NewReader("y\n"), Out: &bytes.Buffer{}},
		"no-input":    {In: strings.NewReader("y\n"), Out: &bytes.Buffer{}, TTY: true, NoInput: true},
	} {
		var r sys.Refusal
		if err := ob.file(false, reviewedSet{}, con); !errors.As(err, &r) || r.Try != "emu outbox /r" {
			t.Errorf("%s: err = %v, want a refusal naming emu outbox /r", name, err)
		}
	}
}

// fakeRoute is a backend that lists the given workspaces and nothing else.
type fakeRoute struct {
	driver.Driver
	kind workspace.Kind
	ws   []workspace.Info
	err  error
}

func (f *fakeRoute) Kind() workspace.Kind { return f.kind }
func (f *fakeRoute) Inventory(context.Context, bool) ([]workspace.Info, []string, error) {
	return f.ws, nil, f.err
}

// An Apple repo with state on both routes has its drafts read from both, each labelled; a backend that cannot be
// listed is skipped, and with no state anywhere the repo's own route is read.
func TestRoutesOfReadsEveryRouteHoldingState(t *testing.T) {
	root := repo.Path{Root: "/r"}
	slug := repo.SlugFor("/r")
	mine := []workspace.Info{{Slug: slug}}
	other := []workspace.Info{{Slug: repo.SlugFor("/other")}}
	container := &fakeRoute{kind: workspace.KindContainer, ws: mine}
	macos := &fakeRoute{kind: workspace.KindMacOS, ws: mine}
	reg := driver.Registry{Container: container, MacOS: macos}

	got, _ := emu.HomeRoutes(context.Background(), reg, root, slug)
	if len(got) != 2 || got[0] != driver.Driver(container) || got[1] != driver.Driver(macos) {
		t.Errorf("routes = %v, want container then macOS", got)
	}
	if routeName(got[0]) != "docker" || routeName(got[1]) != "macOS VM" {
		t.Errorf("labels %q, %q", routeName(got[0]), routeName(got[1]))
	}

	reg.MacOS = &fakeRoute{kind: workspace.KindMacOS, err: errors.New("not set up")}
	if got, _ := emu.HomeRoutes(context.Background(), reg, root, slug); len(got) != 1 || got[0] != driver.Driver(container) {
		t.Errorf("with the VM route unlistable: %v", got)
	}

	reg.Container = &fakeRoute{kind: workspace.KindContainer, ws: other}
	own, _ := reg.For(context.Background(), root, false)
	if got, _ := emu.HomeRoutes(context.Background(), reg, root, slug); len(got) != 1 || got[0] != own {
		t.Errorf("with no state anywhere: %v, want the repo's own route", got)
	}
}

func TestOutboxListLabelsItsRoute(t *testing.T) {
	var b bytes.Buffer
	outbox{root: repo.Path{Root: "/r"}, route: "macOS VM"}.list(&b)
	if !strings.Contains(b.String(), ", macOS VM route)") {
		t.Errorf("header %q lacks the route", b.String())
	}
}

func TestOutboxQuestionStatesTitleAndSize(t *testing.T) {
	target := ghctx.Repo{Owner: "acme", Name: "tracker"}
	d := ghctx.Draft{File: "a.md", Op: ghctx.Create, Title: "Fix\x1b[2J it", Body: "one\n\n\n\n\ntwo"}
	got := question(d, nil, target, "")
	if want := "\n# New issue\nacme/tracker\n\"Fix[2J it\"\n\nFile a.md as a new issue (6 lines)? [y/N] "; got != want {
		t.Errorf("question %q, want %q", got, want)
	}
}

func TestOutboxRefusedRowQuotesALongKey(t *testing.T) {
	key := strings.Repeat("k", 5000)
	_, err := ghctx.ParseDraft("a.md", []byte("---\n"+key+": x\n---\nb"))
	if err == nil || len(err.Error()) > 200 || !strings.Contains(err.Error(), `"`+strings.Repeat("k", 40)+`..."`) {
		t.Errorf("error %v", err)
	}
	_, err = ghctx.ParseDraft("a.md", []byte("---\nop: comment\ntitle: x\nissue: 1\n---\nb"))
	if err == nil || !strings.Contains(err.Error(), `does not take "title"`) {
		t.Errorf("error %v", err)
	}
}

// someReviewed is a reviewed set that names nothing: enough for --yes to get past its own refusal.
var someReviewed = reviewedSet{digest: strings.Repeat("a", 64)}

// recordingGH answers every gh call and records the ones that create issues.
type recordingGH struct{ created []string }

func (g *recordingGH) Run(_ context.Context, stdin []byte, args ...string) ([]byte, error) {
	switch strings.Join(args[:2], " ") {
	case "label list":
		return []byte("[]"), nil
	case "issue create":
		g.created = append(g.created, string(stdin))
		return []byte("https://github.com/acme/tracker/issues/1"), nil
	}
	return nil, nil
}

func yesOutbox(t *testing.T, gh *recordingGH, drafts ...ghctx.Draft) outbox {
	t.Helper()
	return outbox{root: repo.Path{Root: "/r"}, target: ghctx.Repo{Owner: "acme", Name: "tracker"}, drafts: drafts,
		filed: ghctx.Filed{}, unattended: true, gh: gh, record: t.TempDir() + "/filed.json",
		scan: func(string) ghctx.ScanResult { return ghctx.ScanResult{} }}
}

func newDraft(file, body string) ghctx.Draft {
	sum := sha256.Sum256([]byte(body))
	return ghctx.Draft{File: file, Op: ghctx.Create, Title: "t " + file, Body: body, Sum: hex.EncodeToString(sum[:])}
}

// --yes sends a draft only when the reviewed set holds its name and its current checksum; a draft edited or added
// since the list was printed is skipped, and the command fails.
func TestOutboxYesSendsOnlyReviewedChecksums(t *testing.T) {
	read := []ghctx.Draft{newDraft("a.md", "one"), newDraft("b.md", "two")}
	// b.md was edited and c.md added after the owner read the list.
	now := []ghctx.Draft{newDraft("a.md", "one"), newDraft("b.md", "two, changed"), newDraft("c.md", "new")}
	con := sys.Console{In: strings.NewReader(""), Out: &bytes.Buffer{}}

	gh := &recordingGH{}
	rv := reviewedSet{sums: map[string]string{read[0].File: read[0].Sum, read[1].File: read[1].Sum}}
	err := yesOutbox(t, gh, now...).file(true, rv, con)
	if err == nil || !strings.Contains(err.Error(), "changed since review") {
		t.Errorf("err = %v, want the changed-since-review failure", err)
	}
	if len(gh.created) != 1 || gh.created[0] != "one\n" {
		t.Errorf("sent %q, want only a.md's body", gh.created)
	}

	// The digest of the printed list approves the whole set it was computed over, and nothing else.
	gh = &recordingGH{}
	rv = reviewedSet{digest: ghctx.ReviewDigest(read)}
	if err := yesOutbox(t, gh, read...).file(true, rv, con); err != nil || len(gh.created) != 2 {
		t.Errorf("digest of the listed set: sent %d, err %v; want both sent", len(gh.created), err)
	}
	gh = &recordingGH{}
	if err := yesOutbox(t, gh, now...).file(true, rv, con); err == nil || len(gh.created) != 0 {
		t.Errorf("stale digest: sent %d, err %v; want nothing sent and an error", len(gh.created), err)
	}
}

func TestOutboxYesRefusesWithoutAReviewedSet(t *testing.T) {
	gh := &recordingGH{}
	ob := yesOutbox(t, gh, newDraft("a.md", "one"))
	var r sys.Refusal
	err := ob.file(true, reviewedSet{}, sys.Console{In: strings.NewReader(""), Out: &bytes.Buffer{}})
	if !errors.As(err, &r) || r.Try != "emu outbox --show a.md /r" || len(gh.created) != 0 {
		t.Errorf("err = %v, sent %d; want a refusal naming emu outbox --show, nothing sent", err, len(gh.created))
	}
	if _, err := ParseCommand([]string{"outbox", "--file", "--yes", "--sum", "a.md=short"}); err == nil {
		t.Error("a short --sum was accepted")
	}
	if _, err := ParseCommand([]string{"outbox", "--sum", "a.md=" + strings.Repeat("a", 64)}); err == nil {
		t.Error("--sum without --file --yes was accepted")
	}
}

func TestShowPrintsEveryRouteHoldingTheName(t *testing.T) {
	d := newDraft("a.md", "one")
	obs := []outbox{
		{root: repo.Path{Root: "/r"}, route: "docker", drafts: []ghctx.Draft{d}},
		{root: repo.Path{Root: "/r"}, route: "macOS VM", drafts: []ghctx.Draft{newDraft("a.md", "other")}},
	}
	var b bytes.Buffer
	if err := showOutboxes(&b, obs, "a.md"); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"# docker route", "# macOS VM route", "sha256: " + d.Sum} {
		if !strings.Contains(b.String(), s) {
			t.Errorf("show lacks %q:\n%s", s, b.String())
		}
	}
	if err := showOutboxes(&b, obs, "none.md"); err == nil {
		t.Error("a name no route holds did not fail")
	}
}

// A route that refuses the draft is reported, whichever side of it a route without the draft is on.
func TestShowReportsARefusalOverNoDraft(t *testing.T) {
	refusing := outbox{route: "docker", refused: []ghctx.Refused{{Name: `"x.md"`, Reason: "no title"}}}
	empty := outbox{route: "macOS VM"}
	for _, obs := range [][]outbox{{refusing, empty}, {empty, refusing}} {
		err := showOutboxes(io.Discard, obs, "x.md")
		if err == nil || err.Error() != "draft x.md is refused: no title" {
			t.Errorf("%s first: %v", obs[0].route, err)
		}
	}
}

// --accept-secret overrides the secret scan, so it needs a person at a terminal even when policy allows --yes unattended.
func TestOutboxAcceptSecretNeedsATerminal(t *testing.T) {
	gh := &recordingGH{}
	ob := yesOutbox(t, gh, newDraft("a.md", "one")).withAccept(map[string]bool{"a.md": true})
	var r sys.Refusal
	con := sys.Console{In: strings.NewReader(""), Out: &bytes.Buffer{}}
	err := ob.file(true, reviewedSet{sums: map[string]string{"a.md": ob.drafts[0].Sum}}, con)
	if !errors.As(err, &r) || !strings.Contains(r.What, "--accept-secret") || len(gh.created) != 0 {
		t.Errorf("err %v, created %d, want a refusal naming --accept-secret", err, len(gh.created))
	}
}

func TestOutboxScanRefusalIsNotSent(t *testing.T) {
	gh := &recordingGH{}
	ob := yesOutbox(t, gh, newDraft("a.md", "one"))
	ob.scan = func(string) ghctx.ScanResult {
		return ghctx.ScanResult{Findings: []ghctx.ScanFinding{{Rule: "github-pat", Line: 2}}}
	}
	con := sys.Console{In: strings.NewReader(""), Out: &bytes.Buffer{}}
	err := ob.file(true, reviewedSet{sums: map[string]string{"a.md": ob.drafts[0].Sum}}, con)
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("err = %v, want the refusal", err)
	}
	if len(gh.created) != 0 {
		t.Errorf("a flagged draft was sent: %v", gh.created)
	}
}

// visGH answers gh repo view with a visibility and counts the calls.
type visGH struct{ views int }

func (g *visGH) Run(_ context.Context, _ []byte, args ...string) ([]byte, error) {
	if strings.Join(args[:2], " ") == "repo view" {
		g.views++
		return []byte(`{"visibility":"PUBLIC"}`), nil
	}
	return nil, nil
}

// --show and --json run the secret scan and the visibility fetch --file does, and show the result.
func TestOutboxShowAndJSONFlagSecretsAndVisibility(t *testing.T) {
	leaky := newDraft("leak.md", "token ghp_FAKEFAKEFAKEFAKEFAKEFAKEFAKEFAKEFAKE")
	clean := newDraft("ok.md", "nothing here")
	gh := &visGH{}
	ob := yesOutbox(t, nil, leaky, clean)
	ob.gh = gh
	ob.scan = func(text string) ghctx.ScanResult {
		if strings.Contains(text, "ghp_") {
			return ghctx.ScanResult{Findings: []ghctx.ScanFinding{{Rule: "github-pat", Line: 2}}}
		}
		return ghctx.ScanResult{}
	}
	ob = ob.assess(context.Background())
	if gh.views != 1 {
		t.Errorf("%d visibility fetches, want 1", gh.views)
	}
	var out bytes.Buffer
	if err := ob.show(&out, "leak.md"); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"repo:   acme/tracker (PUBLIC)", "secrets: flagged: secret scan found github-pat at body line 1 (values not shown)", "--file refuses this draft"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("show lacks %q:\n%s", s, out.String())
		}
	}
	out.Reset()
	if err := ob.show(&out, "ok.md"); err != nil || !strings.Contains(out.String(), "secrets: none found") {
		t.Errorf("clean show: %v\n%s", err, out.String())
	}
	d := ob.doc()
	if d.Visibility != "PUBLIC" || d.Drafts[0].SecretScan != "flagged" || !strings.Contains(d.Drafts[0].SecretDetail, "github-pat") || d.Drafts[1].SecretScan != "clean" {
		t.Errorf("doc = %+v", d)
	}
}
