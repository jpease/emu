package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// decode reads the one JSON document in b into v, refusing anything around it.
func decode(t *testing.T, b *bytes.Buffer, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("not a JSON document: %v\n%s", err, b.String())
	}
	if dec.More() {
		t.Fatalf("more than one document:\n%s", b.String())
	}
}

// emu verify --json: the command's own status is in verify.exit, the class in verify.state, and emu's exit is 1 for
// every flagged run (never the command's status, which could read as emu's own 1 or 2) and 0 for a passing one.
func TestVerifyManualJSON(t *testing.T) {
	for _, tc := range []struct {
		name     string
		f        *fakeVerifier
		state    string
		exit     int
		flagged  bool
		timedOut bool
	}{
		{"passed", &fakeVerifier{}, "passed", 0, false, false},
		{"failed with the command's status", &fakeVerifier{exit: 2}, "failed", 2, true, false},
		{"timed out", &fakeVerifier{exit: 137, timedOut: true}, "timed_out", 137, true, true},
		{"could not start", &fakeVerifier{exit: 125, notStarted: true}, "could_not_start", 125, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, _, bundle, sha := agentWork(t)
			slug, err := repo.SlugOf(repo.Path{Root: host}) // the repo's own slug: the branch's commands are offered for it
			if err != nil {
				t.Fatal(err)
			}
			v := verification(t, &fakeVerifier{})
			captureStdout(t, func() { err = ImportBundle(host, slug, bundle, Acceptance{}, v) })
			if err != nil {
				t.Fatal(err)
			}
			v.Verifier = tc.f
			b, _ := repo.ParseBranchName("main")
			var out bytes.Buffer
			if stdout := captureStdout(t, func() { err = VerifyManualTo(&out, true, host, slug, nil, &b, ".", v) }); stdout != "" {
				t.Errorf("--json wrote text to stdout: %q", stdout)
			}
			var ee sys.ExitError
			switch {
			case tc.flagged && (!errors.As(err, &ee) || ee.Code != 1):
				t.Errorf("err = %v, want exit 1", err)
			case !tc.flagged && err != nil:
				t.Errorf("err = %v, want none", err)
			}
			var doc VerifyRunDoc
			decode(t, &out, &doc)
			if doc.Verify.State != tc.state || doc.Verify.Exit == nil || *doc.Verify.Exit != tc.exit || doc.Verify.TimedOut != tc.timedOut ||
				doc.Flagged != tc.flagged || !doc.Verify.Manual || doc.Commit != sha || doc.Branch != "main" || !doc.Imported || !doc.Untrusted {
				t.Errorf("doc = %+v", doc)
			}
			if tc.state != "could_not_start" && !strings.Contains(doc.Verify.Output, "lint: bad") {
				t.Errorf("output = %q: the whole kept output is in the document", doc.Verify.Output)
			}
			if strings.Contains(doc.Verify.Output, "\x1b") {
				t.Errorf("output carries an escape character: %q", doc.Verify.Output)
			}
			if len(doc.AllowedActions) == 0 || doc.AllowedActions[0].Action != "review" && doc.AllowedActions[0].Action != "land" {
				t.Errorf("allowed_actions = %+v, want the branch's next steps", doc.AllowedActions)
			}
		})
	}
}

// HEAD is verified without an imported branch: no branch actions, and [] rather than null.
func TestVerifyManualJSONHead(t *testing.T) {
	host, _, _, _ := agentWork(t)
	var out bytes.Buffer
	var err error
	captureStdout(t, func() {
		err = VerifyManualTo(&out, true, host, repo.Slug{S: "s"}, nil, nil, ".", verification(t, &fakeVerifier{}))
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"allowed_actions": []`) {
		t.Errorf("allowed_actions is not []:\n%s", out.String())
	}
	var doc VerifyRunDoc
	decode(t, &out, &doc)
	if doc.Imported || doc.Branch != "main" || doc.Verify.State != "passed" {
		t.Errorf("doc = %+v", doc)
	}
}

// A run that never started has a reason that quotes docker's or git's text; it passes through SanitizeLine in the
// document, as it does in the text report.
type quotingVerifier struct{ reason string }

func (q quotingVerifier) Verify(_ context.Context, j VerifyJob) VerifyResult {
	return j.CouldNotStart(q.reason, 125)
}

func TestVerifyDocSanitizesReason(t *testing.T) {
	host, _, _, _ := agentWork(t)
	v := verification(t, nil)
	v.Verifier = quotingVerifier{"branch \x1b[31mred\nforged: line\tx"}
	var out bytes.Buffer
	captureStdout(t, func() { _ = VerifyManualTo(&out, true, host, repo.Slug{S: "s"}, nil, nil, ".", v) })
	var doc VerifyRunDoc
	decode(t, &out, &doc)
	if strings.ContainsAny(doc.Verify.Reason, "\x1b\n\t") || !strings.Contains(doc.Verify.Reason, `forged: line\tx`) {
		t.Errorf("reason = %q, want it free of control characters", doc.Verify.Reason)
	}
}

// importDocOf is the one document f's import gives, as emu import --json prints it.
func importDocOf(t *testing.T, f func(doc func(ImportDoc))) ImportDoc {
	t.Helper()
	var docs []ImportDoc
	f(func(d ImportDoc) { docs = append(docs, d) })
	if len(docs) != 1 {
		t.Fatalf("%d documents, want 1", len(docs))
	}
	var out bytes.Buffer
	if err := sys.WriteJSON(&out, docs[0]); err != nil {
		t.Fatal(err)
	}
	var doc ImportDoc
	decode(t, &out, &doc)
	return doc
}

// emu import --json writes the branches as emu review --json shows them, with their verify result, and nothing else on
// stdout.
func TestImportJSON(t *testing.T) {
	host, _, bundle, sha := agentWork(t)
	v := verification(t, &fakeVerifier{exit: 2})
	doc := importDocOf(t, func(doc func(ImportDoc)) {
		var err error
		if stdout := captureStdout(t, func() {
			err = ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{Doc: doc}, v)
		}); err != nil || stdout != "" {
			t.Fatalf("err = %v, stdout %q", err, stdout)
		}
	})
	if !doc.Imported || doc.Repo != host || doc.Current != "main" || len(doc.Branches) != 1 {
		t.Fatalf("doc = %+v", doc)
	}
	b := doc.Branches[0]
	if b.Branch != "main" || b.Commit != sha || b.State != StateImported || b.VerifyResult != VerifyFlagged || b.Verify.State != "failed" ||
		b.Verify.Exit == nil || *b.Verify.Exit != 2 || len(b.Commits) != 1 || len(b.Files) != 1 || b.Files[0].Path != "src/lib.go" || !b.Untrusted {
		t.Errorf("branch = %+v", b)
	}
	if len(doc.AllowedActions) != 1 || doc.AllowedActions[0].Action != "import" {
		t.Errorf("allowed_actions = %+v", doc.AllowedActions)
	}
	if refs := gitT(t, host, "for-each-ref", "refs/agent/"); !strings.Contains(refs, sha) {
		t.Errorf("refs = %q", refs)
	}
}

// A blocked import writes its document too, with imported false and the reason in the branch, and still returns the
// refusal (exit 1); no ref is written and the verify command did not run.
func TestImportJSONBlocked(t *testing.T) {
	host, agent := agentClone(t)
	useScanner(t, &fakeScanner{out: "[]"})
	commitFile(t, agent, ".githooks/pre-commit", "#!/bin/sh\n")
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	f := &fakeVerifier{}
	doc := importDocOf(t, func(doc func(ImportDoc)) {
		var err error
		if stdout := captureStdout(t, func() {
			err = ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{Doc: doc}, verification(t, f))
		}); stdout != "" {
			t.Errorf("stdout = %q", stdout)
		}
		var r sys.Refusal
		if !errors.As(err, &r) {
			t.Fatalf("err = %v, want a refusal", err)
		}
	})
	if doc.Imported || len(doc.Branches) != 1 {
		t.Fatalf("doc = %+v", doc)
	}
	b := doc.Branches[0]
	if len(b.Blocking) != 1 || b.Blocking[0].Path != ".githooks/pre-commit" || b.State != StateUnimported || b.Verify.State != "not_run" || b.AllowedActions == nil {
		t.Errorf("branch = %+v", b)
	}
	if refs := gitT(t, host, "for-each-ref", "refs/agent/"); refs != "" || len(f.jobs) != 0 {
		t.Errorf("refs %q, verify jobs %d", refs, len(f.jobs))
	}
}

// A verify run says every interval that it is still going, until it ends.
func TestProgressEvery(t *testing.T) {
	t.Parallel()
	var n atomic.Int32
	stop := progressEvery(5*time.Millisecond, func(time.Duration) { n.Add(1) })
	deadline := time.Now().Add(5 * time.Second)
	for n.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	stop()
	got := n.Load()
	time.Sleep(30 * time.Millisecond)
	if got < 2 || n.Load() != got {
		t.Errorf("ticks %d, then %d after stop; want at least 2 and none after", got, n.Load())
	}
}

// emu land --json: what landed, in order, with the merge's result (null for an apply); a series that stops says where.
func TestLandDoc(t *testing.T) {
	t.Parallel()
	t.Run("merge", func(t *testing.T) {
		f := newLandFixture(t)
		p := f.plan(t, false)
		var out bytes.Buffer
		doc, err := LandTo(&out, p, Confirmed{Commits: p.commits(), Method: workspace.ConfirmedTouchID, Target: TargetLocal}, f.journal, noCheck, func(LandJournal) {})
		if err != nil || out.Len() == 0 {
			t.Fatalf("err %v, text %q (the text goes to the writer given)", err, out.String())
		}
		head := gitT(t, f.host, "rev-parse", "HEAD")
		if len(doc.Landed) != 1 || doc.Into != "main" || doc.Repo != f.host || doc.Stopped != nil || doc.Recovery != nil {
			t.Fatalf("doc = %+v", doc)
		}
		if l := doc.Landed[0]; l.Branch != "feat" || l.Commit != f.tip || l.Mode != workspace.LandMerge || l.Result == nil || *l.Result != head || !l.Untrusted {
			t.Errorf("landed = %+v", l)
		}
		b, _ := json.Marshal(doc)
		if !strings.Contains(string(b), `"allowed_actions":[]`) || !strings.Contains(string(b), `"stopped":null`) {
			t.Errorf("json = %s", b)
		}
	})
	t.Run("apply", func(t *testing.T) {
		f := newLandFixture(t)
		p := f.plan(t, true)
		doc, err := LandTo(&bytes.Buffer{}, p, Confirmed{Commits: p.commits(), Method: workspace.ConfirmedPassword, Target: TargetLocal}, f.journal, noCheck, func(LandJournal) {})
		if err != nil || len(doc.Landed) != 1 || doc.Landed[0].Mode != workspace.LandApply || doc.Landed[0].Result != nil {
			t.Fatalf("doc = %+v, err %v", doc, err)
		}
	})
	t.Run("series stopped", func(t *testing.T) {
		s := newSeriesFixture(t, true)
		p := s.plan(t, "a", "b", "c")
		gitT(t, s.agent, "checkout", "-q", "b")
		writeFile(t, s.agent, "later.txt")
		s.agentCommit(t, "b")
		doc, err := LandTo(&bytes.Buffer{}, p, Confirmed{Commits: p.commits(), Method: workspace.ConfirmedTouchID, Target: TargetLocal}, s.journal, noCheck, func(LandJournal) {})
		if err == nil {
			t.Fatal("the series did not stop")
		}
		st := doc.Stopped
		if len(doc.Landed) != 1 || doc.Landed[0].Branch != "a" || st == nil || st.Branch != "b" || st.Position != 2 || st.Of != 3 ||
			len(st.NotAttempted) != 1 || st.NotAttempted[0].Branch != "c" || st.NotAttempted[0].Commit != s.tips[2] {
			t.Errorf("doc = %+v, stopped %+v", doc, st)
		}
	})
}

// What emu land does about a landing an earlier one left unfinished is in the document's recovery.
func TestResumeLandDoc(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		point   string
		abort   bool
		outcome string
	}{{landLanded, false, "recorded"}, {landStarted, true, "undone"}} {
		t.Run(tc.outcome, func(t *testing.T) {
			f := newLandFixture(t)
			p := f.plan(t, false)
			killAt(t, f, tc.point)
			if err := f.land(p); !errors.Is(err, errKilled) {
				t.Fatalf("err = %v", err)
			}
			var out bytes.Buffer
			done, rec, err := ResumeLandTo(&out, f.journal, f.host, tc.abort, func(LandJournal) {})
			if err != nil || !done || rec == nil || rec.Outcome != tc.outcome || rec.Commit != f.tip || rec.Branch != "feat" || !rec.Untrusted ||
				strings.ContainsAny(rec.Message, "\n") || out.Len() == 0 {
				t.Errorf("done %v, rec %+v, err %v, text %q", done, rec, err, out.String())
			}
		})
	}
	t.Run("no journal", func(t *testing.T) {
		done, rec, err := ResumeLandTo(&bytes.Buffer{}, filepath.Join(t.TempDir(), "none.json"), t.TempDir(), false, func(LandJournal) {})
		if done || rec != nil || err != nil {
			t.Errorf("done %v, rec %+v, err %v", done, rec, err)
		}
	})
	t.Run("journal that holds no landing", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "j.json")
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, rec, err := ResumeLandTo(&bytes.Buffer{}, path, t.TempDir(), false, func(LandJournal) {})
		if err != nil || rec == nil || rec.Outcome != "journal_removed" || rec.Branch != "" {
			t.Errorf("rec %+v, err %v", rec, err)
		}
	})
}
