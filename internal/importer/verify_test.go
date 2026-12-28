package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// fakeVerifier stands in for a driver: it records each job and returns a canned result.
type fakeVerifier struct {
	exit     int
	timedOut bool
	notRun   string
	// notStarted is a run that never reached the command (docker did not start it, or a step of emu's own failed).
	notStarted bool
	exits      map[string]int    // exit by commit, overriding exit
	fetchErrs  int               // the registry proxy's 5xx answers to the run (VerifyResult.FetchErrors)
	reports    map[string]string // the JUnit file the command left, by commit; a job with a report spec and no entry left none
	onRun      func(VerifyJob)   // called with each job as it runs, when set
	jobs       []VerifyJob
}

// branchJobs are the jobs that ran a branch or HEAD, baseJobs those that ran a base commit.
func (f *fakeVerifier) branchJobs() []VerifyJob {
	return f.jobsWhere(func(j VerifyJob) bool { return j.Branch != baseBranch })
}
func (f *fakeVerifier) baseJobs() []VerifyJob {
	return f.jobsWhere(func(j VerifyJob) bool { return j.Branch == baseBranch })
}

func (f *fakeVerifier) jobsWhere(keep func(VerifyJob) bool) []VerifyJob {
	var out []VerifyJob
	for _, j := range f.jobs {
		if keep(j) {
			out = append(out, j)
		}
	}
	return out
}

func (f *fakeVerifier) Verify(_ context.Context, j VerifyJob) VerifyResult {
	f.jobs = append(f.jobs, j)
	if f.onRun != nil {
		f.onRun(j)
	}
	if f.notRun != "" {
		return j.NotRun(f.notRun)
	}
	j.Starting("a fake container")
	exit, ok := f.exits[j.Commit]
	if !ok {
		exit = f.exit
	}
	r := VerifyResult{Commit: j.Commit, Command: j.Command, Image: "emu:latest", Ran: true, Exit: exit, TimedOut: f.timedOut,
		Duration: 3 * time.Second, Output: "checking\nlint: bad \x1b[31mred\n", FetchErrors: f.fetchErrs}
	if f.notStarted {
		r.NotStarted, r.Reason = true, "docker run exited with status 125 before the verify command started"
	}
	if !j.Report.IsZero() {
		xml, found := f.reports[j.Commit]
		r.Report = ReadReport(j.Report, []byte(xml), found)
	}
	return r
}

// agentWork gives a host repo, an agent clone with one commit on main, and a bundle of the clone's branches.
func agentWork(t *testing.T) (host, agent, bundle, sha string) {
	t.Helper()
	useScanner(t, &fakeScanner{out: "[]"})
	return agentBundle(t)
}

// agentBundle is agentWork for a test that imports nothing, and so needs no scanner.
func agentBundle(t *testing.T) (host, agent, bundle, sha string) {
	t.Helper()
	host, agent = agentClone(t)
	commitFile(t, agent, "src/lib.go", "package lib\n")
	bundle = filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	return host, agent, bundle, gitT(t, agent, "rev-parse", "HEAD")
}

func verification(t *testing.T, f *fakeVerifier) Verification {
	t.Helper()
	dir := t.TempDir()
	return Verification{Command: "just check-repo", Store: filepath.Join(dir, "verify", "s.json"),
		BaseStore: filepath.Join(dir, "verify", "base", "s.json"), Verifier: f, CPUs: "2", Mem: sys.Mem(4 * sys.GiB)}
}

func importWith(t *testing.T, host, bundle string, v Verification) string {
	t.Helper()
	var err error
	out := captureStdout(t, func() { err = ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, v) })
	if err != nil {
		t.Fatalf("import: %v\n%s", err, out)
	}
	return out
}

// A failing or timed-out verify command flags the branch in the import summary, emu review and --json without
// blocking the import or changing the refs; a passing one reports passed; a backend that does not run it says so.
func TestImportBundleVerify(t *testing.T) {
	for _, tc := range []struct {
		name, want, state string
		f                 *fakeVerifier
	}{
		{"passing", "verify: passed (`just check-repo` on ", "passed", &fakeVerifier{}},
		{"failing", "VERIFY FAILED (`just check-repo` on ", "failed", &fakeVerifier{exit: 2}},
		{"timed out", "VERIFY TIMED OUT after 3s", "timed_out", &fakeVerifier{exit: 137, timedOut: true}},
		{"command not found", "     hint: exit 127 usually means a program the command calls is missing or not executable; `emu verify` runs it again to check\n", "failed", &fakeVerifier{exit: 127}},
		{"could not start", "VERIFY COULD NOT START (`just check-repo` on ", "could_not_start", &fakeVerifier{exit: 125, notStarted: true}},
		{"no VM slot", "verify not run: no VM slot", "not_run", &fakeVerifier{notRun: "no VM slot: both macOS VM slots are in use (a session, pid 1; b session, pid 2)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, _, bundle, sha := agentWork(t)
			v := verification(t, tc.f)
			out := importWith(t, host, bundle, v)
			if got := gitT(t, host, "rev-parse", "refs/agent/s/main"); got != sha {
				t.Errorf("refs/agent/s/main = %s, want %s", got, sha)
			}
			if bj := tc.f.branchJobs(); len(bj) != 1 || len(tc.f.baseJobs()) != map[bool]int{true: 1, false: 0}[tc.state != "not_run" && tc.state != "could_not_start"] {
				t.Fatalf("jobs = %+v", tc.f.jobs)
			}
			want := VerifyJob{Repo: host, Slug: repo.Slug{S: "s"}, Ref: "refs/agent/s/main", Branch: "main", Commit: sha,
				Tree: gitT(t, host, "rev-parse", sha+"^{tree}"), Command: "just check-repo", CPUs: "2", Mem: sys.Mem(4 * sys.GiB)}
			want.Key, want.Seed = v.Key(), tc.f.jobs[0].Seed
			if !reflect.DeepEqual(tc.f.jobs[0], want) {
				t.Errorf("job = %+v, want %+v", tc.f.jobs[0], want)
			}
			summary, _, _ := strings.Cut(out, "Imported branches")
			if !strings.Contains(summary, "== main\n"+"   ") || !strings.Contains(summary, tc.want) {
				t.Errorf("import summary lacks %q:\n%s", tc.want, out)
			}
			if flagged := tc.state != "passed" && tc.state != "not_run"; flagged != strings.Contains(summary, "| lint: bad [31mred") {
				t.Errorf("output tail shown = %v, want %v (sanitized):\n%s", !flagged, flagged, summary)
			}

			heads, err := importedHeads(host, "refs/agent/s")
			if err != nil {
				t.Fatal(err)
			}
			v.Verifier = nil // review runs nothing
			heads = withVerify(heads, v)
			r, err := readBranch(host, heads[0], "main", Acceptance{}) // what emu review lists
			if err != nil {
				t.Fatal(err)
			}
			if got := r.String(); !strings.Contains(got, tc.want) {
				t.Errorf("review lacks %q:\n%s", tc.want, got)
			}
			text, err := reviewText(host, heads[0], Acceptance{}) // emu review --branch
			if report, _, _ := strings.Cut(text, "\n== commits\n"); err != nil || !strings.Contains(report, tc.want) {
				t.Errorf("review --branch lacks %q (%v):\n%s", tc.want, err, report)
			}
			var js bytes.Buffer
			if err := reviewJSON(&js, host, "main", heads, Acceptance{}, nil, ownScope); err != nil {
				t.Fatal(err)
			}
			d := decodeReview(t, js.Bytes()).Branches[0].Verify
			if d.State != tc.state || d.Commit != sha || d.Command != "just check-repo" {
				t.Errorf("json verify = %+v, want %s on %s", d, tc.state, sha)
			}
			if (tc.name == "command not found") != (d.Hint != "") || (tc.name == "command not found" && d.State != "failed") {
				t.Errorf("json hint = %q for %s", d.Hint, tc.name)
			}
			if ran := tc.state != "not_run"; ran != (d.Exit != nil && d.DurationMS != nil && *d.DurationMS == 3000) ||
				ran != (d.Output == "checking\nlint: bad [31mred\n") || (!ran && d.Reason == "") {
				t.Errorf("json verify = %+v", d)
			}
		})
	}
}

// A failed gate on the repo's own workspace names the command that resumes the agent with the failure. One that passed,
// that could not start or whose dependency fetches failed, and a workspace with no conversation, name none.
func TestImportNamesTheResumeCommand(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		f          *fakeVerifier
		none       bool
	}{
		{"failing", "`just check-repo` exited 2. Run $EMU_CONTEXT/emu-verify", &fakeVerifier{exit: 2}, false},
		{"timed out", "`just check-repo` ran into its time limit. ", &fakeVerifier{exit: 137, timedOut: true}, false},
		{"passing", "", &fakeVerifier{}, false},
		{"could not start", "", &fakeVerifier{exit: 125, notStarted: true}, false},
		{"registry failure", "", &fakeVerifier{exit: 1, fetchErrs: 1}, false},
		{"no conversation", "", &fakeVerifier{exit: 2}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, _, bundle, _ := agentWork(t)
			v := verification(t, tc.f)
			v.Resume = func(text string) string {
				if tc.none {
					return ""
				}
				return "emu run claude -- " + text
			}
			out := importWith(t, host, bundle, v)
			if _, line, ok := strings.Cut(out, "  try: emu run claude -- The import gate failed on your branch main: "); ok != (tc.want != "") || !strings.HasPrefix(line, tc.want) {
				t.Errorf("resume command shown %v, want %q:\n%s", ok, tc.want, out)
			}
		})
	}
}

// A flagged snapshot of uncommitted or stashed changes names no resume command, and does not stand in for the flagged
// branch beside it: the export makes the snapshot again from what the session leaves.
func TestImportNamesNoResumeCommandForASnapshot(t *testing.T) {
	for _, snapshot := range []string{"emu-stash/0", "emu-wip-export", "emu-wip-worktree/w"} {
		for _, mainFails := range []bool{false, true} {
			host, agent, bundle, sha := agentWork(t)
			gitT(t, agent, "checkout", "-q", "-b", snapshot)
			commitFile(t, agent, "src/draft.go", "package lib\n")
			gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
			f := &fakeVerifier{exit: 2, exits: map[string]int{}}
			if !mainFails {
				f.exits[sha] = 0
			}
			v := verification(t, f)
			v.Resume = func(text string) string { return "emu run claude -- " + text }
			out := importWith(t, host, bundle, v)
			if !strings.Contains(out, "VERIFY FAILED") {
				t.Fatalf("%s is not flagged:\n%s", snapshot, out)
			}
			_, resume, _ := strings.Cut(out, "to send the failure back to the agent:\n")
			resume, _, _ = strings.Cut(resume, "\n")
			if strings.Contains(resume, snapshot) || strings.Contains(resume, "on your branch main: ") != mainFails {
				t.Errorf("%s, main flagged %v: resume command %q", snapshot, mainFails, resume)
			}
		}
	}
}

// emu import with no verify key says once that nothing was verified, and emu review says it per branch.
func TestImportBundleVerifyNotConfigured(t *testing.T) {
	host, _, bundle, _ := agentWork(t)
	if out := importWith(t, host, bundle, Verification{}); !strings.Contains(out, "verify not run on any branch: no verify key") ||
		!strings.Contains(out, "\n  try: emu verify --suggest\n") {
		t.Errorf("import does not say verify did not run:\n%s", out)
	}
	heads, _ := importedHeads(host, "refs/agent/s")
	heads = withVerify(heads, Verification{Store: filepath.Join(t.TempDir(), "s.json")})
	r, err := readBranch(host, heads[0], "main", Acceptance{})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.String(); !strings.Contains(got, "verify not run: no verify command") {
		t.Errorf("review does not say verify did not run:\n%s", got)
	}
}

// Import announces a verify run only when the backend starts one: a route that does not run the command says so in
// the summary without first claiming it is running it, and the summary's header names no particular boundary.
func TestImportBundleVerifyAnnouncesOnlyARun(t *testing.T) {
	for _, tc := range []struct {
		f   *fakeVerifier
		ran bool
	}{{&fakeVerifier{}, true}, {&fakeVerifier{notRun: "no VM slot: both macOS VM slots are in use"}, false}} {
		host, _, bundle, sha := agentWork(t)
		var out string
		log := captureStderr(t, func() { out = importWith(t, host, bundle, verification(t, tc.f)) })
		running := "verify main: running on " + sha[:12] + " in a fake container\n"
		if strings.Contains(log, running) != tc.ran || !tc.ran && strings.Contains(log, "verify main: running") {
			t.Errorf("ran %v, stderr:\n%s", tc.ran, log)
		}
		_, header, _ := strings.Cut(out, "Verify `")
		if header, _, _ = strings.Cut(header, "\n"); header == "" || strings.Contains(header, "container") {
			t.Errorf("verify header %q", header)
		}
	}
}

// A result is kept for the commit and command it ran: importing the same commit again reuses it, a changed command
// or a moved branch runs again, and the store then holds only the branch tips' results.
func TestImportBundleVerifyRerun(t *testing.T) {
	host, agent, bundle, first := agentWork(t)
	f := &fakeVerifier{exit: 1}
	v := verification(t, f)
	importWith(t, host, bundle, v)
	out := importWith(t, host, bundle, v)
	if len(f.branchJobs()) != 1 || !strings.Contains(out, "VERIFY FAILED") || !strings.Contains(out, "kept from an earlier import") {
		t.Errorf("an unchanged branch ran again (%d runs) or lost its result:\n%s", len(f.branchJobs()), out)
	}
	v.Command = "make check"
	importWith(t, host, bundle, v)
	if bj := f.branchJobs(); len(bj) != 2 || bj[1].Command != "make check" {
		t.Errorf("a changed command did not run again: %+v", f.jobs)
	}

	commitFile(t, agent, "src/more.go", "package lib\n")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	moved := gitT(t, agent, "rev-parse", "HEAD")
	importWith(t, host, bundle, v)
	if bj := f.branchJobs(); len(bj) != 3 || bj[2].Commit != moved {
		t.Errorf("a moved branch did not run again: %+v", f.jobs)
	}
	stored, err := loadVerifyResults(v.Store)
	if _, old := stored[first]; err != nil || old || len(stored) != 1 || stored[moved].Commit != moved {
		t.Errorf("store = %+v, %v; want only %s", stored, err, moved)
	}
}

// Review shows a result only for the commit the branch points at and the command the policy names now: a result
// recorded for another commit (the branch moved after it) or another command is not shown.
func TestReviewNeverShowsAStaleVerifyResult(t *testing.T) {
	t.Parallel()
	host, sha := importedBranch(t)
	store := filepath.Join(t.TempDir(), "s.json")
	other := strings.Repeat("e", 40)
	if err := saveVerifyResults(store, []VerifyResult{
		{Commit: other, Command: "just check-repo", Ran: true, Exit: 0, Output: "all good"},
		{Commit: sha, Command: "make old-check", Ran: true, Exit: 0, Output: "old command"},
	}); err != nil {
		t.Fatal(err)
	}
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil || len(heads) != 1 {
		t.Fatalf("importedHeads = %+v, %v", heads, err)
	}
	heads = withVerify(heads, Verification{Command: "just check-repo", Store: store})
	r, err := readBranch(host, heads[0], "main", noScan)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.String(); !strings.Contains(got, "verify not run: no result for "+sha[:12]) || strings.Contains(got, "passed") {
		t.Errorf("review shows a stale result:\n%s", got)
	}
	var js bytes.Buffer
	if err := reviewJSON(&js, host, "main", heads, noScan, nil, ownScope); err != nil {
		t.Fatal(err)
	}
	d := decodeReview(t, js.Bytes()).Branches[0].Verify
	if d.State != "not_run" || d.Exit != nil || d.Commit != sha || d.Output != "" {
		t.Errorf("json shows a stale result: %+v", d)
	}
	if err := os.WriteFile(store, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := withVerify(heads, Verification{Command: "just check-repo", Store: store})[0].verify; got.Ran ||
		!strings.Contains(got.Reason, "cannot read the verify results") {
		t.Errorf("an unreadable store = %+v", got)
	}
}

// A stored result, branch and base alike, is reused only while every input of the run is unchanged: the command, the
// image and each policy input (include, env, siblings, base, shm, verify_timeout, verify_allow) run it again when
// changed, and review shows no result for a key it was not run with.
func TestVerifyKeyCoversEveryInput(t *testing.T) {
	host, _, bundle, sha := agentWork(t)
	f := &fakeVerifier{}
	v := verification(t, f)
	importWith(t, host, bundle, v)
	runs := func() (int, int) { return len(f.branchJobs()), len(f.baseJobs()) }
	if b, base := runs(); b != 1 || base != 1 {
		t.Fatalf("first import: %d branch, %d base runs", b, base)
	}
	importWith(t, host, bundle, v)
	if b, base := runs(); b != 1 || base != 1 {
		t.Fatalf("an unchanged import ran again: %d branch, %d base runs", b, base)
	}
	for _, tc := range []struct {
		name   string
		change func(*Verification)
	}{
		{"image", func(v *Verification) { v.Image = "web-test" }},
		{"include", func(v *Verification) { v.IncludeRels = []string{"vendor"} }},
		{"env", func(v *Verification) { v.Env = []string{"FLAG=1"} }},
		{"env value", func(v *Verification) { v.Env = []string{"FLAG=2"} }},
		{"siblings", func(v *Verification) { v.SiblingRels = []string{"../../shared"} }},
		{"base", func(v *Verification) { v.Trunk = "trunk" }},
		{"shm", func(v *Verification) { v.Shm = sys.Mem(2 * sys.GiB) }},
		{"verify_timeout", func(v *Verification) { v.Timeout = 2 * time.Hour }},
		{"verify_allow", func(v *Verification) { v.Hosts = []string{"cdn.example.com"} }},
	} {
		before, beforeBase := runs()
		tc.change(&v)
		heads, err := importedHeads(host, "refs/agent/s")
		if err != nil {
			t.Fatal(err)
		}
		w := v
		w.Verifier = nil
		if got := withVerify(heads, w)[0].verify; got.Ran || got.Commit != sha || !strings.Contains(got.Reason, "no result for") {
			t.Errorf("%s: review shows a result run without it: %+v", tc.name, got)
		}
		importWith(t, host, bundle, v)
		if b, base := runs(); b != before+1 || base != beforeBase+1 {
			t.Errorf("%s: branch runs %d -> %d, base runs %d -> %d; a changed input must run both again", tc.name, before, b, beforeBase, base)
		}
		importWith(t, host, bundle, v)
		if b, base := runs(); b != before+1 || base != beforeBase+1 {
			t.Errorf("%s: the same inputs ran again", tc.name)
		}
	}
	last := f.branchJobs()[len(f.branchJobs())-1]
	if last.Key != v.Key() || last.Shm != v.Shm || last.Base != "trunk" || !reflect.DeepEqual(last.Env, v.Env) ||
		last.Timeout != 2*time.Hour || !slices.Equal(last.Hosts, []string{"cdn.example.com"}) {
		t.Errorf("the job lacks the policy inputs: %+v", last)
	}
}

// A repo that sets neither verify_timeout nor verify_allow keeps the run key it had before them (D-191), so its stored
// results are still reused.
func TestVerifyKeyWithoutTimeoutOrHostsIsUnchanged(t *testing.T) {
	t.Parallel()
	v := Verification{Command: "just test", Image: "web-test", Trunk: "main", IncludeRels: []string{"vendor"}, Env: []string{"A=1"},
		SiblingRels: []string{"../x"}, Shm: sys.Mem(sys.GiB)}
	b, err := json.Marshal(struct {
		Command, Image, Base   string
		Include, Env, Siblings []string
		Shm                    sys.Mem
		Report                 string `json:",omitempty"`
		Net                    string
	}{v.Command, string(v.Image), v.Trunk, v.IncludeRels, v.Env, v.SiblingRels, v.Shm, "", verifyNet})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	if got, want := v.Key(), hex.EncodeToString(sum[:]); got != want {
		t.Errorf("key without verify_timeout and verify_allow = %s, want the earlier %s", got, want)
	}
}

// A run with verify_allow hosts names them (D-191): the import summary's header and the branch's line, and the
// result emu review --json shows.
func TestImportBundleVerifyNamesItsHosts(t *testing.T) {
	host, _, bundle, _ := agentWork(t)
	f := &fakeVerifier{}
	v := verification(t, f)
	v.Hosts, v.Timeout = []string{"cdn.example.com", "assets.example.com"}, 2*time.Hour
	out := importWith(t, host, bundle, v)
	for _, want := range []string{"network: emu's registry proxy and cdn.example.com assets.example.com", "timeout 2h",
		"verify: passed (`just check-repo` on ", ", also reaching cdn.example.com assets.example.com, exit 0"} {
		if !strings.Contains(out, want) {
			t.Errorf("import summary lacks %q:\n%s", want, out)
		}
	}
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil {
		t.Fatal(err)
	}
	v.Verifier = nil
	var js bytes.Buffer
	if err := reviewJSON(&js, host, "main", withVerify(heads, v), Acceptance{}, nil, ownScope); err != nil {
		t.Fatal(err)
	}
	if d := decodeReview(t, js.Bytes()).Branches[0].Verify; !slices.Equal(d.Hosts, v.Hosts) {
		t.Errorf("json verify hosts = %q, want %q", d.Hosts, v.Hosts)
	}
}

// Policy inputs the host refuses (Unready) are a run that did not happen, with the reason, and flag nothing.
func TestVerifyUnreadyInputsDoNotRun(t *testing.T) {
	host, _, bundle, _ := agentWork(t)
	f := &fakeVerifier{}
	v := verification(t, f)
	v.Unready = "policy siblings ../x: no such directory"
	out := importWith(t, host, bundle, v)
	if len(f.jobs) != 0 || !strings.Contains(out, "verify not run: policy siblings ../x: no such directory") {
		t.Errorf("jobs %+v\n%s", f.jobs, out)
	}
}

// A run that could not start flags the branch like a failure and says so, but it says nothing about the commit: the
// next import runs it again instead of keeping it, and no base is run beside it.
func TestImportBundleVerifyCouldNotStartRunsAgain(t *testing.T) {
	host, _, bundle, _ := agentWork(t)
	f := &fakeVerifier{exit: 125, notStarted: true}
	v := verification(t, f)
	out := importWith(t, host, bundle, v)
	if !strings.Contains(out, "VERIFY COULD NOT START") || !strings.Contains(out, "not a test failure") || strings.Contains(out, "base") {
		t.Errorf("summary:\n%s", out)
	}
	f.notStarted, f.exit = false, 0
	out = importWith(t, host, bundle, v)
	if len(f.branchJobs()) != 2 || strings.Contains(out, "kept from an earlier import") || !strings.Contains(out, "verify: passed") {
		t.Errorf("a could-not-start result was kept (%d runs):\n%s", len(f.branchJobs()), out)
	}
}

// A run that did not happen replaces no result that ran for the same commit and key: a flagged manual result, or one
// with failed dependency fetches, stays stored, flagged and reported, with why this import could not run verify.
func TestImportBundleVerifyNotRunKeepsTheEarlierResult(t *testing.T) {
	for name, tc := range map[string]struct {
		manual    bool
		fetchErrs int
	}{"manual": {manual: true}, "failed fetch": {fetchErrs: 3}} {
		t.Run(name, func(t *testing.T) {
			host, _, bundle, sha := agentWork(t)
			f := &fakeVerifier{exit: 1, fetchErrs: tc.fetchErrs}
			v := verification(t, f)
			importWith(t, host, bundle, v)
			if tc.manual {
				branch, err := repo.ParseBranchName("main")
				if err != nil {
					t.Fatal(err)
				}
				var exit sys.ExitError
				if err := VerifyManualTo(io.Discard, false, host, repo.Slug{S: "s"}, nil, &branch, ".", v); !errors.As(err, &exit) {
					t.Fatalf("manual verify = %v, want exit 1", err)
				}
			}
			f.notRun = "no VM slot: both are in use"
			out := importWith(t, host, bundle, v)
			for _, want := range []string{"VERIFY", "FAILED (`just check-repo` on ", "this import could not run verify: no VM slot: both are in use"} {
				if !strings.Contains(out, want) {
					t.Errorf("summary lacks %q:\n%s", want, out)
				}
			}
			stored, err := loadVerifyResults(v.Store)
			if r := stored[sha]; err != nil || !r.Flags() || r.Manual != tc.manual || r.Output == "" || r.Base == nil || !r.Base.Ran {
				t.Errorf("stored = %+v, %v; want the earlier flagged result and its base", r, err)
			}
		})
	}
}

// A run that failed while the registry proxy answered it with upstream errors still flags the branch, and the report
// and --json name the failed fetch apart from a test failure; the next import runs it again rather than keep it. A run
// that passed despite such errors says nothing of them and is kept (D-181).
func TestImportBundleVerifyFetchFailureRunsAgain(t *testing.T) {
	host, _, bundle, _ := agentWork(t)
	f := &fakeVerifier{exit: 1, fetchErrs: 3}
	v := verification(t, f)
	out := importWith(t, host, bundle, v)
	if !strings.Contains(out, "VERIFY FAILED") || !strings.Contains(out, "dependency fetch failed (3 upstream errors)") {
		t.Errorf("summary:\n%s", out)
	}
	stored, err := loadVerifyResults(v.Store)
	if err != nil || len(stored) != 1 {
		t.Fatalf("stored %v, %v", stored, err)
	}
	for _, r := range stored {
		if d := verifyDoc(&r); d.State != "failed" || d.FetchErrors != 3 || !r.Flags() {
			t.Errorf("--json verify = %+v", d)
		}
	}
	f.exit, f.fetchErrs = 0, 0
	out = importWith(t, host, bundle, v)
	if len(f.branchJobs()) != 2 || strings.Contains(out, "kept from an earlier import") || !strings.Contains(out, "verify: passed") {
		t.Errorf("a result whose fetches failed was kept (%d runs):\n%s", len(f.branchJobs()), out)
	}

	passed := VerifyResult{Commit: strings.Repeat("a", 40), Command: "x", Ran: true, FetchErrors: 2}
	if passed.fetchLine() != "" || strings.Contains(passed.String(), "fetch") || !passed.reusable() {
		t.Errorf("a passing run with fetch errors: %q, reusable %v", passed.String(), passed.reusable())
	}
	cns := VerifyResult{Commit: passed.Commit, Ran: true, NotStarted: true, Exit: 125, FetchErrors: 2}
	if cns.fetchLine() != "" {
		t.Errorf("a run that could not start names a fetch failure: %q", cns.String())
	}
	timedOut := VerifyResult{Commit: passed.Commit, Ran: true, TimedOut: true, Exit: 137, FetchErrors: 1}
	if !strings.Contains(timedOut.String(), "dependency fetch failed (1 upstream errors)") || timedOut.reusable() {
		t.Errorf("timed out with a failed fetch: %q, reusable %v", timedOut.String(), timedOut.reusable())
	}
}

// Only the classes change what is shown: could not start and failed both flag, a base that could not start is
// information and never unflags the branch, and 126 and 127 get the hint only on a result that failed.
func TestVerifyResultClasses(t *testing.T) {
	t.Parallel()
	cns := VerifyResult{Commit: strings.Repeat("a", 40), Command: "x", Ran: true, NotStarted: true, Exit: 125, Reason: "docker run exited with status 125"}
	failed := VerifyResult{Commit: cns.Commit, Command: "x", Ran: true, Exit: 127}
	for _, tc := range []struct {
		name  string
		r     VerifyResult
		state string
		flags bool
		hint  bool
	}{
		{"could not start", cns, "could_not_start", true, false},
		{"not started wins over a timeout", VerifyResult{Ran: true, NotStarted: true, TimedOut: true}, "could_not_start", true, false},
		{"127", failed, "failed", true, true},
		{"manual 127 is the reproduction", VerifyResult{Ran: true, Exit: 127, Manual: true}, "failed", true, false},
		{"timed out with 127", VerifyResult{Ran: true, Exit: 127, TimedOut: true}, "timed_out", true, false},
		{"128", VerifyResult{Ran: true, Exit: 128}, "failed", true, false},
		{"passed", VerifyResult{Ran: true}, "passed", false, false},
		{"not run", VerifyResult{}, "not_run", false, false},
	} {
		if tc.r.state() != tc.state || tc.r.Flags() != tc.flags || (tc.r.hint() != "") != tc.hint {
			t.Errorf("%s: state %s flags %v hint %q", tc.name, tc.r.state(), tc.r.Flags(), tc.r.hint())
		}
	}
	for _, base := range []*VerifyResult{&cns, {Commit: cns.Commit, Ran: true}} {
		r := failed
		r.Base = base
		if !r.Flags() {
			t.Errorf("a base %s unflagged the branch", base.state())
		}
	}
	r := failed
	r.Base = &cns
	if got := r.baseLine(); !strings.Contains(got, "could not start (docker run exited with status 125; information only)") {
		t.Errorf("base line = %q", got)
	}
}

// An import keeps the result of a commit with the same tree as the new tip, the same change signed or committed again,
// and says so; the result is stored for the new tip.
func TestImportBundleVerifyKeepsTheResultOfTheSameTree(t *testing.T) {
	host, agent, bundle, first := agentWork(t)
	f := &fakeVerifier{}
	v := verification(t, f)
	importWith(t, host, bundle, v)
	gitT(t, agent, "commit", "-q", "--amend", "-m", "the same tree, signed again")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	again := gitT(t, agent, "rev-parse", "HEAD")
	out := importWith(t, host, bundle, v)
	if len(f.branchJobs()) != 1 || !strings.Contains(out, "kept from an earlier import of a commit with the same tree") {
		t.Errorf("a commit with an unchanged tree ran again (%d runs):\n%s", len(f.branchJobs()), out)
	}
	stored, err := loadVerifyResults(v.Store)
	if r := stored[again]; err != nil || r.From != first || r.Tree == "" {
		t.Errorf("store = %+v, %v", stored, err)
	}
}

// signalEnv names the case a child process of the signal tests runs.
const signalEnv = "EMU_TEST_IMPORT_SIGNAL"

// signalSelf sends this process sig.
func signalSelf(sig syscall.Signal) { _ = syscall.Kill(os.Getpid(), sig) }

// signalledVerifier is a fakeVerifier whose branch run number at (from 1) signals its own process, waits for its
// context to end and returns as a killed client does.
type signalledVerifier struct {
	fakeVerifier
	sig      syscall.Signal
	at, runs int
}

func (f *signalledVerifier) Verify(ctx context.Context, j VerifyJob) VerifyResult {
	if j.Branch != baseBranch {
		f.runs++
	}
	if j.Branch == baseBranch || f.runs != f.at {
		return f.fakeVerifier.Verify(ctx, j)
	}
	signalSelf(f.sig)
	select {
	case <-ctx.Done():
	case <-time.After(time.Second): // the assertions fail on what follows
	}
	return VerifyResult{Commit: j.Commit, Command: j.Command, Ran: true, Exit: 143}
}

// signalledImports are the imports a signal reaches after the refs are written: in branch run number at, or with at 0
// in the LFS copy.
var signalledImports = map[string]struct {
	sig syscall.Signal
	at  int
}{
	"SIGTERM":                 {syscall.SIGTERM, 1},
	"SIGINT":                  {syscall.SIGINT, 1},
	"SIGHUP":                  {syscall.SIGHUP, 1},
	"after a finished branch": {syscall.SIGTERM, 2},
	"during the LFS copy":     {syscall.SIGINT, 0},
}

// TestImportSignalledDuringVerifyHelper is the child of TestImportFinishesWhenSignalledDuringVerify.
func TestImportSignalledDuringVerifyHelper(t *testing.T) {
	tc, ok := signalledImports[os.Getenv(signalEnv)]
	if !ok {
		t.Skip("run by TestImportFinishesWhenSignalledDuringVerify")
	}
	host, agent := agentClone(t)
	useScanner(t, &fakeScanner{out: "[]"})
	_, pointer := lfsPointer("model weights")
	commitFile(t, agent, "model.bin", pointer)
	first := gitT(t, agent, "rev-parse", "HEAD")
	gitT(t, agent, "checkout", "-qb", "second")
	commitFile(t, agent, "src/lib.go", "package lib\n")
	second := gitT(t, agent, "rev-parse", "HEAD")
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")

	f := &signalledVerifier{sig: tc.sig, at: tc.at}
	v := verification(t, &f.fakeVerifier)
	v.Verifier = f
	var recorded bool
	a := Acceptance{Record: func(_ []BranchRecord, imported bool) { recorded = imported }}
	if tc.at == 0 {
		a.LFS = func(ctx context.Context, _ []string, _ io.Writer) error {
			signalSelf(tc.sig)
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
				t.Error("the signal did not cancel the LFS copy")
			}
			return ctx.Err()
		}
	}
	if err := ImportBundle(host, repo.Slug{S: "s"}, bundle, a, v); err != nil {
		t.Fatalf("import: %v", err)
	}
	if !recorded {
		t.Error("the import was not recorded as imported")
	}
	stored, err := loadVerifyResults(v.Store)
	if err != nil {
		t.Fatal(err)
	}
	for i, sha := range []string{first, second} {
		r := stored[sha]
		if i+1 < tc.at {
			if !r.Ran || r.Exit != 0 {
				t.Errorf("the run finished before the signal is stored as %+v", r)
			}
		} else if r.state() != "not_run" || r.Reason != verifyInterrupted {
			t.Errorf("branch %d is %s (%q), want not_run with the interruption", i+1, r.state(), r.Reason)
		}
	}
	for ref, sha := range map[string]string{"refs/agent/s/main": first, "refs/agent/s/second": second} {
		if got := gitT(t, host, "rev-parse", ref); got != sha {
			t.Errorf("%s is %s, want %s", ref, got, sha)
		}
	}
}

// signalChild runs the test helper in a process of its own as the case name, with its temp files under dir.
func signalChild(helper, name, dir string) ([]byte, error) {
	cmd := exec.Command(os.Args[0], "-test.run=^"+helper+"$")
	cmd.Env = append(os.Environ(), signalEnv+"="+name, "TMPDIR="+dir)
	return cmd.CombinedOutput()
}

// Once the refs are written a signal cuts short what is running and never ends the import.
func TestImportFinishesWhenSignalledDuringVerify(t *testing.T) {
	t.Parallel()
	for name := range signalledImports {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if out, err := signalChild("TestImportSignalledDuringVerifyHelper", name, t.TempDir()); err != nil {
				t.Fatalf("the import did not finish: %v\n%s", err, out)
			}
		})
	}
}

// signallingScanner signals its own process in the middle of the secret scan, before the objects are kept.
type signallingScanner struct {
	fakeScanner
	sig syscall.Signal
}

func (s *signallingScanner) run([]string, []string) ([]byte, []byte, error) {
	signalSelf(s.sig)
	<-time.After(time.Second) // the signal's handler exits the process first
	return []byte("[]"), nil, nil
}

// TestImportSignalledBeforePromoteHelper is the child of TestImportSignalledBeforePromoteWritesNothing.
func TestImportSignalledBeforePromoteHelper(t *testing.T) {
	sig, err := strconv.Atoi(os.Getenv(signalEnv))
	if err != nil {
		t.Skip("run by TestImportSignalledBeforePromoteWritesNothing")
	}
	host, _, bundle, _ := agentWork(t)
	useScanner(t, &signallingScanner{sig: syscall.Signal(sig)})
	fmt.Printf("HOST %s\n", host)
	err = ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{})
	t.Fatalf("the signal did not end the process: %v", err)
}

func TestImportSignalledBeforePromoteWritesNothing(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			out, err := signalChild("TestImportSignalledBeforePromoteHelper", strconv.Itoa(int(sig)), t.TempDir())
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.ExitCode() != 128+int(sig) {
				t.Fatalf("the import ended with %v, want exit status %d\n%s", err, 128+int(sig), out)
			}
			_, rest, ok := strings.Cut(string(out), "HOST ")
			if !ok {
				t.Fatalf("the helper named no host repo:\n%s", out)
			}
			host, _, _ := strings.Cut(rest, "\n")
			if refs := gitT(t, host, "for-each-ref", "refs/agent/"); refs != "" {
				t.Errorf("refs were written: %q", refs)
			}
			if left, err := filepath.Glob(filepath.Join(host, ".git", "objects", "emu-quarantine-*")); err != nil || len(left) != 0 {
				t.Errorf("quarantine left behind: %v %v", left, err)
			}
		})
	}
}
