package importer

import (
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/workspace"
)

// combinedSetup gives s's branches a verify command whose stored result for each of tips passed, and the verification
// a series' combined tree runs with through f: the same command and key, its own base and combined caches.
func combinedSetup(t *testing.T, s *seriesFixture, f *fakeVerifier, tips ...string) Verification {
	t.Helper()
	s.v.Command = "just test"
	var rs []VerifyResult
	for _, tip := range tips {
		rs = append(rs, VerifyResult{Commit: tip, Tree: treeOf(s.host, tip), Command: s.v.Command, Key: s.v.Key(), Ran: true})
	}
	if err := saveVerifyResults(s.v.Store, rs); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	v := s.v
	v.Verifier, v.BaseStore, v.Combined = f, filepath.Join(dir, "base.json"), filepath.Join(dir, "combined.json")
	return v
}

// Two branches that pass verify alone but fail together: the window shows each passed and the combined verify flagged,
// with the checked-out tip's result beside it, and emu land --json carries it. The run is import's (same command and
// key) on the stand-in for the whole series, which a ref names while the run reads it and no longer afterwards; the
// base is the checked-out tip.
func TestVerifyCombinedFlagsWhatFailsTogether(t *testing.T) {
	s := newSeriesFixture(t, true)
	f := &fakeVerifier{}
	v := combinedSetup(t, s, f, s.tips[0], s.tips[1])
	p := s.plan(t, "a", "b")
	f.exits = map[string]int{p.Combined: 1}
	ref := combinedRefs + p.Combined
	f.onRun = func(j VerifyJob) {
		if got := resolve(s.host, ref); j.Branch == combinedBranch && got != p.Combined {
			t.Errorf("during the run %s names %q, want the stand-in %s", ref, got, p.Combined)
		}
	}
	VerifyCombined(&p, s.slug, v)

	c := p.Confirmation
	for i, l := range c.Landings {
		if l.Untrusted.Verify.Result != VerifyPassed {
			t.Errorf("landing %d verify = %+v, want passed alone", i, l.Untrusted.Verify)
		}
	}
	cv := c.Untrusted.Verify
	if cv == nil || cv.Result != VerifyFlagged || cv.State != "failed" || cv.Base != "passed" || !strings.Contains(cv.Detail, "lint: bad") {
		t.Fatalf("combined verify = %+v", cv)
	}
	jobs := f.branchJobs()
	if len(jobs) != 1 || jobs[0].Commit != p.Combined || jobs[0].Ref != ref || jobs[0].Tree != c.Tree || jobs[0].Key != s.v.Key() ||
		jobs[0].Command != "just test" {
		t.Fatalf("combined jobs = %+v", jobs)
	}
	if bj := f.baseJobs(); len(bj) != 1 || bj[0].Commit != s.head {
		t.Errorf("base jobs = %+v, want one on the checked-out tip %s", bj, s.head)
	}
	if got := resolve(s.host, ref); got != "" {
		t.Errorf("%s is left, naming %s", ref, got)
	}

	doc, err := LandTo(io.Discard, p, Confirmed{Commits: p.commits(), Method: workspace.ConfirmedTouchID, Target: TargetLocal}, s.journal, noCheck,
		func(LandJournal) {})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		CombinedVerify *struct {
			Tree, Result string
			Verify       struct {
				State     string
				Untrusted bool
				Base      *struct{ State, Commit string }
			}
		} `json:"combined_verify"`
	}
	b, _ := json.Marshal(doc)
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if cv := got.CombinedVerify; cv == nil || cv.Tree != c.Tree || cv.Result != VerifyFlagged || cv.Verify.State != "failed" || !cv.Verify.Untrusted ||
		cv.Verify.Base == nil || cv.Verify.Base.State != "passed" || cv.Verify.Base.Commit != s.head {
		t.Errorf("emu land --json combined_verify = %+v in %s", cv, b)
	}
}

// A series whose combined tree was verified before keeps that result without running verify again, from another
// stand-in with the same tree; the checked-out tip, the base of every combined tree, runs once whatever the series.
func TestVerifyCombinedReusesTheTreeAndTheBase(t *testing.T) {
	s := newSeriesFixture(t, true)
	f := &fakeVerifier{}
	v := combinedSetup(t, s, f)
	first := s.plan(t, "a", "b")
	VerifyCombined(&first, s.slug, v)

	t.Setenv("GIT_COMMITTER_DATE", "2026-01-02T03:04:05Z")
	again := s.plan(t, "a", "b")
	if again.Combined == first.Combined || again.Confirmation.Tree != first.Confirmation.Tree {
		t.Fatalf("stand-ins %s and %s, trees %s and %s: want two stand-ins of one tree", first.Combined, again.Combined,
			first.Confirmation.Tree, again.Confirmation.Tree)
	}
	VerifyCombined(&again, s.slug, v)
	if len(f.branchJobs()) != 1 || len(f.baseJobs()) != 1 {
		t.Fatalf("jobs = %+v, want the first series' run and base alone", f.jobs)
	}
	if r := again.CombinedVerify; r == nil || !r.Ran || r.Commit != again.Combined || r.From != first.Combined || again.Confirmation.Untrusted.Verify.Result != VerifyPassed {
		t.Errorf("kept result = %+v", r)
	}

	other := s.plan(t, "b", "c")
	VerifyCombined(&other, s.slug, v)
	if len(f.branchJobs()) != 2 || len(f.baseJobs()) != 1 {
		t.Errorf("another tree: jobs = %+v, want a second run and the cached base", f.jobs)
	}
}

// With no verify command the combined verify is not run, says why and runs nothing; a single landing has none.
func TestVerifyCombinedNotRun(t *testing.T) {
	s := newSeriesFixture(t, true)
	f := &fakeVerifier{}
	v := combinedSetup(t, s, f)
	v.Command = ""
	p := s.plan(t, "a", "b")
	VerifyCombined(&p, s.slug, v)
	if cv := p.Confirmation.Untrusted.Verify; cv == nil || cv.State != VerifyNotRun || cv.Result != VerifyNotRun || cv.Base != "" ||
		!strings.Contains(cv.Detail, "no verify command") || len(f.jobs) != 0 {
		t.Errorf("combined verify = %+v, jobs %+v", cv, f.jobs)
	}
	if d := combinedDoc(p); d == nil || d.Result != VerifyNotRun {
		t.Errorf("emu land --json combined_verify = %+v", d)
	}

	one := s.plan(t, "a")
	VerifyCombined(&one, s.slug, combinedSetup(t, s, f))
	if one.Confirmation.Untrusted.Verify != nil || one.CombinedVerify != nil || one.Combined != "" || len(f.jobs) != 0 {
		t.Errorf("a single landing has a combined verify: %+v, jobs %+v", one.Confirmation.Untrusted, f.jobs)
	}
}
