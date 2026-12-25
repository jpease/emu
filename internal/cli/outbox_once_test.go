package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/sys"
)

func quietConsole() sys.Console {
	return sys.Console{In: strings.NewReader(""), Out: &bytes.Buffer{}}
}

// Drafts with identical bytes share a checksum, so the digest of the list covers all of them and --yes would send each
// unless the run rechecks the record before every send.
func TestOutboxFileSendsByteIdenticalDraftsOnce(t *testing.T) {
	gh := &recordingGH{}
	a, b := newDraft("a.md", "same"), newDraft("b.md", "same")
	ob := yesOutbox(t, gh, a, b)
	rv := reviewedSet{digest: ghctx.ReviewDigest([]ghctx.Draft{a, b})}
	if err := ob.file(true, rv, quietConsole()); err != nil || len(gh.created) != 1 {
		t.Errorf("err %v, %d issues created; want no error and one issue for the two drafts", err, len(gh.created))
	}
}

// failingGH is recordingGH whose issue create fails while fail is set.
type failingGH struct {
	recordingGH
	fail bool
}

func (g *failingGH) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if g.fail && args[0] == "issue" && args[1] == "create" {
		return nil, errors.New("gh: HTTP 502")
	}
	return g.recordingGH.Run(ctx, stdin, args...)
}

// A failed send records nothing and the draft stays fileable. Once it is sent, a command that read the record before
// that (its map is empty) reads it again under the lock and sends nothing.
func TestOutboxFileFailureLeavesDraftFileableAndLaterRunsSkipTheSentOne(t *testing.T) {
	gh := &failingGH{fail: true}
	d := newDraft("a.md", "one")
	rv := reviewedSet{sums: map[string]string{d.File: d.Sum}}
	// ob and its copies are what three emu processes read before any of them filed: the same record, an empty map each.
	ob := yesOutbox(t, nil, d)
	ob.gh = gh
	if err := ob.file(true, rv, quietConsole()); err == nil || len(gh.created) != 0 {
		t.Fatalf("failed send: err %v, %d created; want an error and nothing created", err, len(gh.created))
	}
	gh.fail = false
	retry, stale := ob, ob
	retry.filed, stale.filed = ghctx.Filed{}, ghctx.Filed{}
	if err := retry.file(true, rv, quietConsole()); err != nil || len(gh.created) != 1 {
		t.Fatalf("retry: err %v, %d created; want the draft sent once", err, len(gh.created))
	}
	if err := stale.file(true, rv, quietConsole()); err != nil || len(gh.created) != 1 {
		t.Errorf("stale read: err %v, %d created; want the draft sent once in all", err, len(gh.created))
	}
}

// gatedGH is a gh that holds its first call until released, so a test can start a second filer while the first is
// mid-send, and notes a call that arrives meanwhile.
type gatedGH struct {
	mu       sync.Mutex
	created  int
	started  bool
	released bool
	entered  chan struct{} // closed when the first call is held
	release  chan struct{}
	intruded chan struct{} // receives when a call arrives while the first is held
}

func newGatedGH() *gatedGH {
	return &gatedGH{entered: make(chan struct{}), release: make(chan struct{}), intruded: make(chan struct{}, 1)}
}

func (g *gatedGH) unblock() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.released = true
	close(g.release)
}

func (g *gatedGH) Run(_ context.Context, _ []byte, args ...string) ([]byte, error) {
	g.mu.Lock()
	first, held := !g.started, g.started && !g.released
	g.started = true
	g.mu.Unlock()
	switch {
	case first:
		close(g.entered)
		<-g.release
	case held:
		select {
		case g.intruded <- struct{}{}:
		default:
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	switch strings.Join(args[:2], " ") {
	case "label list":
		return []byte("[]"), nil
	case "issue create":
		g.created++
		return []byte("https://github.com/acme/tracker/issues/1"), nil
	}
	return nil, nil
}

// A second --file started while the first is mid-send (in life: waiting at a prompt) waits for it, then finds what
// it sent and sends nothing.
func TestSecondOutboxFileWaitsForTheFirstAndSendsNothingTwice(t *testing.T) {
	c := &config.Config{TmpDir: t.TempDir()}
	gh := newGatedGH()
	d := newDraft("a.md", "one")
	rv := reviewedSet{sums: map[string]string{d.File: d.Sum}}

	first := yesOutbox(t, nil, d)
	first.gh = gh
	first.lock = func() (func(), error) { return c.LockFile("outbox-test") }
	second := first // read the record before the first filed anything: same record, its own empty map
	second.filed = ghctx.Filed{}
	atLock := make(chan struct{})
	second.lock = func() (func(), error) {
		close(atLock)
		return c.LockFile("outbox-test")
	}

	await := func(ch <-chan struct{}, what string) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			gh.unblock()
			t.Fatalf("timed out waiting for %s", what)
		}
	}
	errs := make(chan error, 2)
	go func() { errs <- first.file(true, rv, quietConsole()) }()
	await(gh.entered, "the first --file to reach gh")
	go func() { errs <- second.file(true, rv, quietConsole()) }()
	await(atLock, "the second --file to ask for the lock")
	select {
	case <-gh.intruded:
		t.Error("the second --file reached gh while the first held the record")
	case <-time.After(200 * time.Millisecond):
	}
	gh.unblock()
	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("file: %v", err)
		}
	}
	gh.mu.Lock()
	defer gh.mu.Unlock()
	if gh.created != 1 {
		t.Errorf("%d issues created by two --file runs of one draft, want 1", gh.created)
	}
}

// A record holding a sending mark: an earlier --file was killed after gh created the issue.
func interruptedOutbox(t *testing.T, d ghctx.Draft) outbox {
	t.Helper()
	ob := yesOutbox(t, nil, d)
	ob.filed = ghctx.Filed{ghctx.SendingKey(d.Sum): "2026-12-08T10:00:00Z"}
	if err := ob.filed.Save(ob.record); err != nil {
		t.Fatal(err)
	}
	return ob
}

func TestOutboxFileHoldsAnInterruptedDraftWithoutATerminal(t *testing.T) {
	gh := &recordingGH{}
	d := newDraft("a.md", "one")
	ob := interruptedOutbox(t, d)
	ob.gh = gh
	err := ob.file(true, reviewedSet{sums: map[string]string{d.File: d.Sum}}, quietConsole())
	if err == nil || !strings.Contains(err.Error(), "earlier send may have reached GitHub") || len(gh.created) != 0 {
		t.Errorf("err %v, %d created; want a refusal naming the interrupted send and nothing created", err, len(gh.created))
	}
}

func TestOutboxFileAsksAboutAnInterruptedDraftAndDefaultsToNotSending(t *testing.T) {
	d := newDraft("a.md", "one")
	for answers, want := range map[string]int{"y\n\n": 0, "y\ns\n": 1, "y\nm\n": 0} {
		gh := &recordingGH{}
		ob := interruptedOutbox(t, d)
		ob.gh = gh
		out := &bytes.Buffer{}
		con := sys.Console{In: strings.NewReader(answers), Out: out, TTY: true}
		if err := ob.file(false, reviewedSet{}, con); err != nil || len(gh.created) != want {
			t.Errorf("answers %q: err %v, %d created; want %d", answers, err, len(gh.created), want)
		}
		if !strings.Contains(out.String(), "may have created an issue in acme/tracker") {
			t.Errorf("answers %q: no warning in %q", answers, out.String())
		}
		after, _ := ghctx.LoadFiled(ob.record)
		if (want == 1 || answers == "y\nm\n") && after[d.Sum] == "" || answers == "y\n\n" && after.Sending(d.Sum) == "" {
			t.Errorf("answers %q: record %v", answers, after)
		}
	}
}

// The refusal names the first draft not yet filed as the record stands under the lock, not as the command first read it.
func TestOutboxRefusalReadsTheRecordUnderTheLock(t *testing.T) {
	a, b := newDraft("a.md", "one"), newDraft("b.md", "two")
	ob := yesOutbox(t, nil, a, b)
	if err := (ghctx.Filed{a.Sum: "https://github.com/acme/tracker/issues/1"}).Save(ob.record); err != nil {
		t.Fatal(err)
	}
	ob.filed = ghctx.Filed{} // read before another --file filed a.md
	err := ob.file(true, reviewedSet{}, quietConsole())
	var ref sys.Refusal
	if !errors.As(err, &ref) || !strings.Contains(ref.Try, "b.md") {
		t.Errorf("refusal %v; want its try to name b.md, the first draft not filed", err)
	}
}

// syncBuf is a buffer one goroutine writes and another reads.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestLockOutboxSaysItWaitsBehindAnotherFile(t *testing.T) {
	c := &config.Config{TmpDir: t.TempDir()}
	var free syncBuf
	unlock, err := lockVisibly(c, "outbox-x", "emu outbox --file", &free)
	if err != nil || free.String() != "" {
		t.Fatalf("free lock: %v %q; want no message", err, free.String())
	}
	var msg syncBuf
	done := make(chan struct{})
	go func() {
		defer close(done)
		u, err := lockVisibly(c, "outbox-x", "emu outbox --file", &msg)
		if err != nil {
			t.Error(err)
			return
		}
		u()
	}()
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(msg.String(), "waiting for it to finish") && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case <-done:
		t.Error("the second lock did not wait")
	default:
	}
	if !strings.Contains(msg.String(), "waiting for it to finish") {
		t.Error("no message that the lock is waited for")
	}
	unlock()
	<-done
}

// emu mcp file and emu mcp drop share the outbox's visible wait: behind another holder they say what they wait for.
func TestMCPLockerSaysItWaits(t *testing.T) {
	c := &config.Config{TmpDir: t.TempDir()}
	hold, err := c.LockFile("mcp-x")
	if err != nil {
		t.Fatal(err)
	}
	var msg syncBuf
	done := make(chan struct{})
	go func() {
		defer close(done)
		u, err := mcpLocker(c, &msg)("mcp-x")
		if err != nil {
			t.Error(err)
			return
		}
		u()
	}()
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(msg.String(), "emu mcp file or drop") && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(msg.String(), "waiting for it to finish") {
		t.Errorf("message %q does not say it waits", msg.String())
	}
	hold()
	<-done
}

// offlineGH cannot read an issue.
type offlineGH struct{ recordingGH }

func (g *offlineGH) Run(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	if args[0] == "issue" && args[1] == "view" {
		return nil, errors.New("error connecting to api.github.com")
	}
	return g.recordingGH.Run(ctx, in, args...)
}

func TestOutboxFileFailsWhenAReviewedDraftIsRefused(t *testing.T) {
	d := ghctx.Draft{File: "c.md", Op: ghctx.Comment, Issue: 12, Body: "b", Sum: strings.Repeat("c", 64)}
	ready := newDraft("d.md", "create")
	ob := yesOutbox(t, nil, d, ready)
	gh := &offlineGH{}
	ob.gh = gh
	err := ob.file(true, reviewedSet{sums: map[string]string{d.File: d.Sum, ready.File: ready.Sum}}, quietConsole())
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("c.md was refused and not sent, and file returned %v", err)
	}
	if len(gh.created) != 1 {
		t.Errorf("%d issues created, want d.md's", len(gh.created))
	}
}

func TestOutboxFileIgnoresDraftsItWasNotAskedToSend(t *testing.T) {
	good, foreign := newDraft("a.md", "one"), newDraft("b.md", "two")
	foreign.Repo = &ghctx.Repo{Owner: "other", Name: "tracker"}
	run := func(named ...ghctx.Draft) (int, error) {
		gh := &recordingGH{}
		ob := yesOutbox(t, gh, good, foreign)
		ob.refused = []ghctx.Refused{{Name: `"c.md"`, Reason: "no title"}}
		rv := reviewedSet{sums: map[string]string{}}
		for _, d := range named {
			rv.sums[d.File] = d.Sum
		}
		err := ob.file(true, rv, quietConsole())
		return len(gh.created), err
	}
	if n, err := run(good); n != 1 || err != nil {
		t.Errorf("%d sent, err %v; want one and no error", n, err)
	}
	if n, err := run(good, foreign); n != 1 || err == nil {
		t.Errorf("%d sent, err %v; want one and the refusal of the named foreign draft", n, err)
	}
}

func TestFileOutboxesGoesOnToTheNextRoute(t *testing.T) {
	a, b := newDraft("a.md", "one"), newDraft("b.md", "two")
	gh := &recordingGH{}
	obs := []outbox{yesOutbox(t, gh, a), yesOutbox(t, gh, b)}
	rv := reviewedSet{sums: map[string]string{b.File: b.Sum}}
	err := fileOutboxes(obs, func(ob outbox) error { return ob.file(true, rv, quietConsole()) })
	if err == nil || !strings.Contains(err.Error(), "changed since review") || len(gh.created) != 1 || gh.created[0] != "two\n" {
		t.Errorf("sent %q, err %v", gh.created, err)
	}
	calls, broken := 0, errors.New("gh is broken")
	err = fileOutboxes(obs, func(outbox) error { calls++; return broken })
	if !errors.Is(err, broken) || calls != 1 {
		t.Errorf("err %v after %d routes, want the first to stop it", err, calls)
	}
}
