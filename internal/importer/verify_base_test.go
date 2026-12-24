package importer

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// A branch and its base that both fail are both reported as failing, the branch stays flagged, and the base's run is
// the same command in the same image on the merge base, fetched through the branch's ref.
func TestVerifyBaseAndBranchBothFail(t *testing.T) {
	host, _, bundle, sha := agentWork(t)
	base := gitT(t, host, "rev-parse", "HEAD")
	f := &fakeVerifier{exit: 1}
	v := verification(t, f)
	v.Image = "web-test"
	out := importWith(t, host, bundle, v)

	bj := f.baseJobs()
	if len(bj) != 1 || bj[0].Commit != base || bj[0].Ref != "refs/agent/s/main" || bj[0].Command != "just check-repo" || bj[0].Image != "web-test" {
		t.Fatalf("base jobs = %+v, want one on %s through refs/agent/s/main", bj, base)
	}
	summary, _, _ := strings.Cut(out, "Imported branches")
	if !strings.Contains(summary, "VERIFY FAILED (`just check-repo` on "+sha[:12]) ||
		!strings.Contains(summary, "base "+base[:12]+": exit 1 too (") || !strings.Contains(summary, "the branch stays flagged") {
		t.Errorf("import summary does not show both failing, the branch flagged:\n%s", summary)
	}

	rs, err := loadVerifyResults(v.Store)
	if err != nil || !rs[sha].Flags() || rs[sha].Base == nil || !rs[sha].Base.Flags() || rs[sha].Base.Commit != base {
		t.Fatalf("stored = %+v, %v", rs[sha], err)
	}
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil {
		t.Fatal(err)
	}
	v.Verifier = nil
	heads = withVerify(heads, v)
	text, err := reviewText(host, heads[0], Acceptance{})
	if report, _, _ := strings.Cut(text, "\n== commits\n"); err != nil || !strings.Contains(report, "VERIFY FAILED") ||
		!strings.Contains(report, "base "+base[:12]+": exit 1 too") {
		t.Errorf("review --branch (%v):\n%s", err, report)
	}
	var js bytes.Buffer
	if err := reviewJSON(&js, host, "main", heads, Acceptance{}, nil, ownScope); err != nil {
		t.Fatal(err)
	}
	d := decodeReview(t, js.Bytes()).Branches[0].Verify
	if d.State != "failed" || d.Commit != sha || d.Base == nil || d.Base.State != "failed" || d.Base.Commit != base ||
		d.Base.Exit == nil || *d.Base.Exit != 1 {
		t.Errorf("json verify = %+v, base %+v", d, d.Base)
	}
}

// The base never decides the branch's flag: a branch that fails stays flagged when the base passes, and one that passes
// is not flagged when the base fails.
func TestVerifyBaseIsInformationOnly(t *testing.T) {
	for _, tc := range []struct {
		name         string
		branchExit   int
		baseExit     int
		flagged      bool
		wantBaseLine string
	}{
		{"branch fails, base passes", 2, 0, true, ": passed (exit 0, "},
		{"branch passes, base fails", 0, 2, false, ": exit 2 ("},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, _, bundle, sha := agentWork(t)
			base := gitT(t, host, "rev-parse", "HEAD")
			v := verification(t, &fakeVerifier{exits: map[string]int{sha: tc.branchExit, base: tc.baseExit}})
			out := importWith(t, host, bundle, v)
			rs, err := loadVerifyResults(v.Store)
			if r := rs[sha]; err != nil || r.Flags() != tc.flagged || r.Base == nil || !r.Base.Ran || r.Base.Commit != base {
				t.Errorf("result = %+v (base %+v), %v; want flagged %v", r, r.Base, err, tc.flagged)
			}
			if !strings.Contains(out, "base "+base[:12]+tc.wantBaseLine) || strings.Contains(out, "VERIFY FAILED") != tc.flagged {
				t.Errorf("summary, want base line %q (flagged %v):\n%s", tc.wantBaseLine, tc.flagged, out)
			}
		})
	}
}

// The same base, command and image run once: a second import (another tip on the same base), emu verify of a branch and a
// branch of another repo state all reuse the stored result; a changed command or image runs the base again.
func TestVerifyBaseRunsOncePerBaseCommandAndImage(t *testing.T) {
	host, agent, bundle, _ := agentWork(t)
	slug := repo.Slug{S: "s"}
	f := &fakeVerifier{exit: 1}
	v := verification(t, f)
	importWith(t, host, bundle, v)
	if len(f.baseJobs()) != 1 {
		t.Fatalf("first import ran the base %d times", len(f.baseJobs()))
	}

	commitFile(t, agent, "src/more.go", "package lib\n")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	importWith(t, host, bundle, v) // a moved tip on the same base
	b, _ := repo.ParseBranchName("main")
	var err error
	out := captureStdout(t, func() { err = VerifyManual(host, slug, nil, &b, ".", v) })
	var ee sys.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("manual run: %v\n%s", err, out)
	}
	if len(f.baseJobs()) != 1 || len(f.branchJobs()) != 3 {
		t.Errorf("base ran %d times, branch %d; want 1 and 3: %+v", len(f.baseJobs()), len(f.branchJobs()), f.jobs)
	}
	if !strings.Contains(out, "base ") || !strings.Contains(out, ": exit 1 too") {
		t.Errorf("manual run does not show the cached base:\n%s", out)
	}

	v.Command = "make check"
	importWith(t, host, bundle, v)
	if len(f.baseJobs()) != 2 || f.baseJobs()[1].Command != "make check" {
		t.Errorf("a changed command did not run the base again: %+v", f.baseJobs())
	}
	v.Image = "web-test"
	captureStdout(t, func() { _ = VerifyManual(host, slug, nil, &b, ".", v) })
	if len(f.baseJobs()) != 3 || f.baseJobs()[2].Image != "web-test" {
		t.Errorf("a changed image did not run the base again: %+v", f.baseJobs())
	}
	captureStdout(t, func() { _ = VerifyManual(host, slug, nil, &b, ".", v) })
	importWith(t, host, bundle, v)
	if len(f.baseJobs()) != 3 {
		t.Errorf("an unchanged base ran again: %+v", f.baseJobs())
	}
}

// emu verify on HEAD takes the base from the policy base branch: the merge base of HEAD and that branch. Without the
// branch, or on the branch itself, there is nothing to compare with and the base is reported as not run.
func TestManualVerifyHeadBase(t *testing.T) {
	host, _, _, _ := agentWork(t)
	trunk := gitT(t, host, "rev-parse", "HEAD")
	gitT(t, host, "checkout", "-q", "-b", "feature")
	commitFile(t, host, "feature.txt", "x\n")
	run := func(trunkName string) (*fakeVerifier, string) {
		f := &fakeVerifier{exit: 1}
		v := verification(t, f)
		v.Trunk = trunkName
		var err error
		out := captureStdout(t, func() { err = VerifyManual(host, repo.Slug{S: "s"}, nil, nil, ".", v) })
		var ee sys.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("err = %v\n%s", err, out)
		}
		return f, out
	}

	f, out := run("main")
	if bj := f.baseJobs(); len(bj) != 1 || bj[0].Commit != trunk || bj[0].Ref != "refs/heads/feature" {
		t.Errorf("base jobs = %+v, want one on %s", bj, trunk)
	}
	if !strings.Contains(out, "base "+trunk[:12]+": exit 1 too") {
		t.Errorf("output lacks the base:\n%s", out)
	}

	for name, want := range map[string]string{"": "no base branch to compare HEAD with", "gone": "the base branch gone from policy.toml does not exist"} {
		f, out = run(name)
		if len(f.baseJobs()) != 0 || !strings.Contains(out, "base: not run: "+want) {
			t.Errorf("base %q: jobs %+v, output:\n%s", name, f.baseJobs(), out)
		}
	}

	gitT(t, host, "checkout", "-q", "main")
	f, out = run("main")
	if len(f.baseJobs()) != 0 || !strings.Contains(out, "base: not run: this commit is already in main") {
		t.Errorf("HEAD on the base branch: jobs %+v, output:\n%s", f.baseJobs(), out)
	}
}

// A flagged branch's status and import report carry its base's state beside the flag and the last lines of its
// output, for emu task ls and task result; the flag stands whatever the base did.
func TestFlaggedStatusShowsTheBase(t *testing.T) {
	for _, tc := range []struct {
		baseExit int
		base     string
		label    string
	}{{1, "failed", "flagged (base fails too)"}, {0, "passed", "flagged (base passed)"}} {
		host, _, bundle, sha := agentWork(t)
		base := gitT(t, host, "rev-parse", "HEAD")
		v := verification(t, &fakeVerifier{exits: map[string]int{sha: 1, base: tc.baseExit}})
		importWith(t, host, bundle, v)
		v.Verifier = nil
		bs, err := BranchStates(host, repo.Slug{S: "s"}, nil, v)
		if err != nil || len(bs) != 1 {
			t.Fatalf("states = %+v, %v", bs, err)
		}
		s := bs[0]
		if s.Verify != VerifyFlagged || s.VerifyBase != tc.base || strings.Join(s.VerifyTail, "|") != "checking|lint: bad [31mred" {
			t.Errorf("base exit %d: status = %+v", tc.baseExit, s)
		}
		if got := VerifyLabel(s.Verify, s.VerifyBase); got != tc.label {
			t.Errorf("label = %q, want %q", got, tc.label)
		}
		heads, err := importedHeads(host, "refs/agent/s")
		if err != nil {
			t.Fatal(err)
		}
		var js bytes.Buffer
		if err := reviewJSON(&js, host, "main", withVerify(heads, v), Acceptance{}, nil, ownScope); err != nil {
			t.Fatal(err)
		}
		if b := decodeReview(t, js.Bytes()).Branches[0]; b.VerifyResult != VerifyFlagged || b.VerifyBase != tc.base || len(b.VerifyTail) != 2 {
			t.Errorf("review --json branch: verify_result %s, verify_base %q, verify_tail %q", b.VerifyResult, b.VerifyBase, b.VerifyTail)
		}
	}
}

// The tail beside a flag is the last five lines that are not blank, each on one line; a result that does not flag
// has neither tail nor base.
func TestFlagTailAndBase(t *testing.T) {
	t.Parallel()
	r := VerifyResult{Ran: true, Exit: 1, Output: "1\n2\n\n3\n4\n   \n5\r\n6\x1b[0m\n\n", Base: &VerifyResult{Ran: true, Exit: 1}}
	if got := strings.Join(flagTail(&r), "|"); got != "2|3|4|5|6[0m" {
		t.Errorf("tail = %q", got)
	}
	if flagBase(&r) != "failed" {
		t.Errorf("base = %q", flagBase(&r))
	}
	r.Base = nil
	if flagBase(&r) != VerifyNotRun || VerifyLabel(VerifyFlagged, flagBase(&r)) != "flagged (base not run)" {
		t.Errorf("no base: %q", flagBase(&r))
	}
	r.Exit = 0
	if flagTail(&r) != nil || flagBase(&r) != "" || VerifyLabel(verifyClass(&r), flagBase(&r)) != "passed" {
		t.Errorf("a passing result has a tail %q or base %q", flagTail(&r), flagBase(&r))
	}
	if flagTail(nil) != nil || flagBase(nil) != "" {
		t.Error("no result has a tail or base")
	}
}

// A branch the backend did not run has no base run either.
func TestVerifyBaseSkippedWhenBranchNotRun(t *testing.T) {
	host, _, bundle, _ := agentWork(t)
	f := &fakeVerifier{notRun: "no VM slot: both macOS VM slots are in use"}
	importWith(t, host, bundle, verification(t, f))
	if len(f.jobs) != 1 {
		t.Errorf("jobs = %+v", f.jobs)
	}
}
