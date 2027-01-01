package importer

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// stateFixture is a host repo on main with a bare upstream, and an agent clone whose work is imported as
// refs/agent/<slug>/feat.
type stateFixture struct {
	host, agent, remote string
	slug                repopkg.Slug
	v                   Verification
}

func newStateFixture(t *testing.T) *stateFixture {
	t.Helper()
	host, agent := agentClone(t)
	remote := t.TempDir()
	gitT(t, remote, "init", "-q", "--bare")
	gitT(t, host, "remote", "add", "origin", remote)
	gitT(t, host, "push", "-q", "-u", "origin", "main")
	slug, err := repopkg.SlugOf(repopkg.Path{Root: host})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	return &stateFixture{host: host, agent: agent, remote: remote, slug: slug,
		v: Verification{Store: filepath.Join(dir, "verify.json"), Reviewed: filepath.Join(dir, "reviewed.json")}}
}

// commit makes an agent commit and imports the agent's HEAD as the feat branch, as emu import writes it.
func (f *stateFixture) commit(t *testing.T, file string) string {
	t.Helper()
	writeFile(t, f.agent, file)
	gitT(t, f.agent, "add", "-A")
	gitT(t, f.agent, "commit", "-qm", "agent "+file)
	sha := gitT(t, f.agent, "rev-parse", "HEAD")
	gitT(t, f.host, "fetch", "-q", f.agent, "+HEAD:refs/agent/"+f.slug.String()+"/feat")
	return sha
}

func (f *stateFixture) state(t *testing.T) BranchStatus {
	t.Helper()
	s, err := BranchStateOf(f.host, f.slug, nil, "feat", f.v)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func actionNames(s BranchStatus) string {
	var n []string
	for _, a := range s.AllowedActions {
		n = append(n, a.Action)
	}
	return strings.Join(n, ",")
}

func TestBranchStateWalk(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	if s := f.state(t); s.State != StateUnimported || actionNames(s) != "import" {
		t.Fatalf("no imported ref: %+v", s)
	}

	tip := f.commit(t, "a.txt")
	if s := f.state(t); s.State != StateImported || s.Commit != tip || actionNames(s) != "review,land" {
		t.Fatalf("imported: %+v", s)
	}

	saveReviewed(f.v.Reviewed, "feat", tip, time.Now())
	if s := f.state(t); s.State != StateReviewed || actionNames(s) != "land" || s.AllowedActions[0].Command != "emu land --branch feat "+f.host {
		t.Fatalf("reviewed at the tip: %+v", s)
	}

	// The branch moves after the review: back to imported.
	tip = f.commit(t, "b.txt")
	if s := f.state(t); s.State != StateImported || s.Commit != tip {
		t.Fatalf("moved tip: %+v", s)
	}

	saveReviewed(f.v.Reviewed, "feat", tip, time.Now())
	gitT(t, f.host, "merge", "-q", "--ff-only", "refs/agent/"+f.slug.String()+"/feat")
	if s := f.state(t); s.State != StateLanded || len(s.AllowedActions) != 0 {
		t.Fatalf("landed: %+v", s)
	}

	gitT(t, f.host, "push", "-q")
	if s := f.state(t); s.State != StatePushed || len(s.AllowedActions) != 0 {
		t.Fatalf("pushed: %+v", s)
	}

	all, err := BranchStates(f.host, f.slug, nil, f.v)
	if err != nil || len(all) != 1 || all[0].State != StatePushed {
		t.Fatalf("BranchStates = %+v, %v", all, err)
	}
}

func TestBranchStateLandedWithoutUpstream(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	f.commit(t, "a.txt")
	gitT(t, f.host, "merge", "-q", "--ff-only", "refs/agent/"+f.slug.String()+"/feat")
	// Landed locally but not pushed: the upstream does not contain the tip.
	if s := f.state(t); s.State != StateLanded {
		t.Fatalf("state = %+v", s)
	}
	gitT(t, f.host, "branch", "-q", "--unset-upstream")
	gitT(t, f.host, "push", "-q", "origin", "main")
	if s := f.state(t); s.State != StateLanded {
		t.Fatalf("no upstream configured is never pushed: %+v", s)
	}
}

func TestBranchStateVerifyNotRunIsNeverPassed(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	tip := f.commit(t, "a.txt")
	verify := func() BranchStatus { return f.state(t) }

	// No verify command: not run.
	if s := verify(); s.Verify != VerifyNotRun || s.VerifyState != "not_run" || actionNames(s) != "review,land" {
		t.Fatalf("no command: %+v", s)
	}
	f.v.Command = "make test"
	// A command, no stored result: not run, and the next step includes running it.
	if s := verify(); s.Verify != VerifyNotRun || actionNames(s) != "review,verify,land" {
		t.Fatalf("no result: %+v", s)
	}
	save := func(r VerifyResult) {
		t.Helper()
		r.Commit, r.Command, r.Key = tip, "make test", f.v.Key()
		if err := saveVerifyResults(f.v.Store, []VerifyResult{r}); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		r    VerifyResult
		want string
	}{
		"not run by the backend": {VerifyResult{Reason: "no docker"}, VerifyNotRun},
		"passed":                 {VerifyResult{Ran: true}, VerifyPassed},
		"failed":                 {VerifyResult{Ran: true, Exit: 1}, VerifyFlagged},
		"timed out":              {VerifyResult{Ran: true, Exit: -1, TimedOut: true}, VerifyFlagged},
		"could not start":        {VerifyResult{Ran: true, NotStarted: true, Exit: -1}, VerifyFlagged},
	} {
		save(tc.r)
		if s := verify(); s.Verify != tc.want {
			t.Errorf("%s: verify = %q, want %q", name, s.Verify, tc.want)
		}
	}
	// A result for another commit never counts for the new tip.
	save(VerifyResult{Ran: true})
	f.commit(t, "b.txt")
	if s := verify(); s.Verify != VerifyNotRun {
		t.Errorf("result of the old tip shown for the moved one: %+v", s)
	}
	// The moved tip still has no result, so running it is the next step.
	if s := verify(); actionNames(s) != "review,verify,land" {
		t.Errorf("moved tip actions = %q", actionNames(s))
	}
}

func TestBranchStateActionsNeverOverride(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	f.commit(t, "a.txt")
	f.v.Command = "make test"
	for _, a := range f.state(t).AllowedActions {
		for _, bad := range []string{"--accept-risky", "--accept-secrets", "--yes", "--force", "--allow"} {
			if strings.Contains(a.Command, bad) {
				t.Errorf("action %+v carries %s", a, bad)
			}
		}
	}
}

// A workspace emu has no command for lists no action; a task's branches list review (the task's own record of what
// was shown) and, unimported, import of the task's workspace: a verify run of the tip, and never an override.
func TestBranchStatesOfTaskAddressTheTask(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	f.commit(t, "a.txt")
	slug := repopkg.Slug{S: "other-123456"}
	gitT(t, f.host, "fetch", "-q", f.agent, "+HEAD:refs/agent/"+slug.String()+"/feat")

	all, err := BranchStates(f.host, slug, nil, f.v)
	if err != nil || len(all) != 1 || all[0].State != StateImported || len(all[0].AllowedActions) != 0 {
		t.Fatalf("a workspace with no command: %+v, %v", all, err)
	}

	task, err := repopkg.ParseTaskName("fix-login")
	if err != nil {
		t.Fatal(err)
	}
	f.v.Command = "make test"
	all, err = BranchStates(f.host, slug, &task, f.v)
	if err != nil || len(all) != 1 || all[0].State != StateImported {
		t.Fatalf("task branches = %+v, %v", all, err)
	}
	if got, want := all[0].AllowedActions, []sys.Action{sys.NewAction("review", "emu", "review", "--task", "fix-login", "--branch", "feat", f.host),
		sys.NewOwnerAction("verify", "emu", "verify", "--task", "fix-login", "--branch", "feat", f.host),
		sys.NewOwnerAction("land", "emu", "land", "--task", "fix-login", "--branch", "feat", f.host)}; !reflect.DeepEqual(got, want) {
		t.Errorf("task branch actions = %+v, want %+v", got, want)
	}

	s, err := BranchStateOf(f.host, slug, &task, "nope", f.v)
	if err != nil || s.State != StateUnimported || actionNames(s) != "import" || !strings.Contains(s.AllowedActions[0].Command, "--task fix-login") {
		t.Errorf("unimported task branch = %+v, %v", s, err)
	}
	// The owner's step is every action no tool of the lead agent runs: import, verify and land, never review.
	for _, a := range append(append([]sys.Action{}, all[0].AllowedActions...), s.AllowedActions...) {
		if want := a.Action != "review"; a.OwnerStep != want {
			t.Errorf("%s: owner_step = %v, want %v", a.Action, a.OwnerStep, want)
		}
	}
	for _, a := range append(all[0].AllowedActions, s.AllowedActions...) {
		for _, bad := range []string{"--accept-risky", "--accept-secrets", "--yes", "--force", "--allow"} {
			if strings.Contains(a.Command, bad) {
				t.Errorf("action %+v carries %s", a, bad)
			}
		}
	}
}

func TestTaskReportNamesTheTaskInItsActions(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	f.commit(t, "a.txt")
	slug := repopkg.Slug{S: "other-123456"}
	gitT(t, f.host, "fetch", "-q", f.agent, "+HEAD:refs/agent/"+slug.String()+"/feat")
	task, _ := repopkg.ParseTaskName("fix-login")

	doc, err := TaskReport(f.host, slug, task, noScan, f.v)
	if err != nil || len(doc.Branches) != 1 || doc.Branches[0].Branch != "feat" || len(doc.Branches[0].Commits) == 0 {
		t.Fatalf("TaskReport = %+v, %v", doc, err)
	}
	if got, want := doc.AllowedActions[0].Command, "emu import --task fix-login "+f.host; got != want {
		t.Errorf("repo action = %q, want %q", got, want)
	}
	if got, want := doc.Branches[0].AllowedActions[0].Command, "emu review --task fix-login --branch feat "+f.host; got != want {
		t.Errorf("branch action = %q, want %q", got, want)
	}

	none, err := TaskReport(f.host, repopkg.Slug{S: "empty-654321"}, task, noScan, f.v)
	if err != nil || len(none.Branches) != 0 || none.Branches == nil {
		t.Errorf("a task with nothing imported = %+v, %v; want an empty list", none, err)
	}
}

// WriteTaskBranch shows one task's branch and only that task's: a branch imported under another workspace's slug is
// not found.
func TestWriteTaskBranchReadsOnlyItsTasksRefs(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	writeFile(t, f.agent, "login.go")
	gitT(t, f.agent, "add", "-A")
	gitT(t, f.agent, "commit", "-qm", "agent login")
	mine, theirs := repopkg.Slug{S: "app-123456.fix-a1b2c3"}, repopkg.Slug{S: "app-123456.other-d4e5f6"}
	gitT(t, f.host, "fetch", "-q", f.agent, "+HEAD:refs/agent/"+mine.String()+"/feat")
	gitT(t, f.host, "fetch", "-q", f.agent, "+HEAD:refs/agent/"+theirs.String()+"/secret")
	feat, _ := repopkg.ParseBranchName("feat")
	fix, _ := repopkg.ParseTaskName("fix")
	var b strings.Builder
	if err := WriteTaskBranch(&b, f.host, mine, fix, feat, ReviewPath{}, noScan, f.v); err != nil || !strings.Contains(b.String(), "login.go") {
		t.Fatalf("WriteTaskBranch = %v:\n%s", err, b.String())
	}
	if want := "Land:    emu land --task fix --branch feat " + sys.ShellQuote(f.host); landAvailable && !strings.Contains(b.String(), want) {
		t.Errorf("no task land line %q:\n%s", want, b.String())
	}
	secret, _ := repopkg.ParseBranchName("secret")
	if err := WriteTaskBranch(io.Discard, f.host, mine, fix, secret, ReviewPath{}, noScan, f.v); err == nil {
		t.Error("another workspace's branch was shown")
	}
}

// The task branch text has the land line emu review prints, and none for a branch emu review offers no landing. Its
// state line and verify result, which decide that, stay out.
func TestWriteTaskBranchLandLineFollowsStatus(t *testing.T) {
	t.Parallel()
	const output = "verify-output-marker"
	for name, tc := range map[string]struct {
		exit          int
		landed, offer bool
	}{
		"open":    {offer: true},
		"flagged": {exit: 1},
		"landed":  {landed: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newStateFixture(t)
			tip := f.commit(t, "a.txt")
			f.v.Command, f.v.Push = "make test", true
			r := VerifyResult{Commit: tip, Command: "make test", Key: f.v.Key(), Ran: true, Exit: tc.exit, Output: output}
			if err := saveVerifyResults(f.v.Store, []VerifyResult{r}); err != nil {
				t.Fatal(err)
			}
			if tc.landed {
				gitT(t, f.host, "merge", "-q", "--ff-only", tip)
			}
			task, _ := repopkg.ParseTaskName("fix")
			feat, _ := repopkg.ParseBranchName("feat")
			var b strings.Builder
			if err := WriteTaskBranch(&b, f.host, f.slug, task, feat, ReviewPath{}, noScan, f.v); err != nil {
				t.Fatal(err)
			}
			text := b.String()
			want := ""
			if tc.offer {
				sc := scopeOf("", repopkg.Slug{}, &task)
				sc.records(f.v)
				want = reviewLandLine(sc, f.host, head{branch: "feat"})
			}
			if !strings.Contains(text, "\n"+want+"Merge:   ") || (want == "" && strings.Contains(text, "\nLand:")) {
				t.Errorf("want land line %q:\n%s", want, text)
			}
			report, _, _ := strings.Cut(text, "\n== commits\n")
			report = strings.ToLower(report)
			if strings.Contains(report, "state:") || strings.Contains(report, "verify") || strings.Contains(text, output) {
				t.Errorf("text shows the state or the verify result:\n%s", text)
			}
		})
	}
}

// With a path the task branch text is the diff of that file or directory alone: a name with a glob or pathspec magic
// means itself, a deleted file shows, and a path the diff does not touch is refused.
func TestWriteTaskBranchNarrowsToPath(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	for _, name := range []string{"src/a.go", "src/b.go", "*.txt", "z.txt"} {
		writeFile(t, f.agent, name)
	}
	gitT(t, f.agent, "rm", "-q", "f.txt")
	f.commit(t, "other.go")
	task, _ := repopkg.ParseTaskName("fix")
	feat, _ := repopkg.ParseBranchName("feat")
	all := []string{"a/src/a.go", "a/src/b.go", "a/*.txt", "a/z.txt", "a/f.txt", "a/other.go"}
	for path, want := range map[string][]string{
		"src":      {"a/src/a.go", "a/src/b.go"},
		"src/":     {"a/src/a.go", "a/src/b.go"},
		"src/a.go": {"a/src/a.go"},
		"*.txt":    {"a/*.txt"},
		"f.txt":    {"a/f.txt"},
		"nope":     nil,
		"src/*.go": nil,
		":(glob)*": nil,
	} {
		p, err := ParseReviewPath(path)
		if err != nil {
			t.Fatalf("ParseReviewPath(%q) = %v", path, err)
		}
		var b strings.Builder
		err = WriteTaskBranch(&b, f.host, f.slug, task, feat, p, noScan, f.v)
		if (err != nil) != (want == nil) {
			t.Errorf("path %q: error %v; want one: %v", path, err, want == nil)
		}
		text := b.String()
		for _, file := range all {
			if got := strings.Contains(text, "diff --git "+file+" "); got != slices.Contains(want, file) {
				t.Errorf("path %q: shows %s = %v:\n%s", path, file, got, text)
			}
		}
		if strings.Contains(text, "== commits") || strings.Contains(text, "Merge:") {
			t.Errorf("path %q: the text holds more than the diff:\n%s", path, text)
		}
	}
}

func TestParseReviewPathRefusesWhatLeavesTheRepo(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"", "/etc/passwd", "..", "../x", "a/../b", "a\x00b", "a\nb", strings.Repeat("a", maxReviewPath+1)} {
		if _, err := ParseReviewPath(s); err == nil {
			t.Errorf("ParseReviewPath(%.20q) passed", s)
		}
	}
	if _, err := ParseReviewPath("a..b/...c"); err != nil {
		t.Errorf("a name with dots was refused: %v", err)
	}
}

func TestParseReviewTask(t *testing.T) {
	t.Parallel()
	o, err := ParseReview([]string{"--task", "fix-login", "--branch", "feat", "--json", "/r"})
	if err != nil || o.Task == nil || o.Task.String() != "fix-login" || o.Branch == nil || !o.JSON || o.RepoArg != "/r" {
		t.Errorf("ParseReview = %+v, %v", o, err)
	}
	for _, bad := range [][]string{{"--task"}, {"--task", "Bad Name"}, {"--task", "a", "--task", "b"}} {
		if _, err := ParseReview(bad); err == nil {
			t.Errorf("ParseReview(%v) accepted", bad)
		}
	}
	if i, err := ParseImport([]string{"--task", "fix-login", "/r"}); err != nil || i.Task == nil || i.RepoArg != "/r" {
		t.Errorf("ParseImport = %+v, %v", i, err)
	}
}

func TestReviewShowsState(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	tip := f.commit(t, "a.txt")
	saveReviewed(f.v.Reviewed, "feat", tip, time.Now())
	heads, err := importedHeads(f.host, "refs/agent/"+f.slug.String())
	if err != nil {
		t.Fatal(err)
	}
	heads = withStatus(f.host, withVerify(heads, f.v), loadReviewed(f.v.Reviewed), ownScope)
	var out strings.Builder
	if err := reviewJSON(&out, f.host, "main", heads, noScan, loadReviewed(f.v.Reviewed), ownScope); err != nil {
		t.Fatal(err)
	}
	b := decodeReview(t, []byte(out.String())).Branches[0]
	if b.State != StateReviewed || b.VerifyResult != VerifyNotRun || len(b.AllowedActions) != 1 || b.AllowedActions[0].Action != "land" {
		t.Errorf("json branch = state %q verify %q actions %+v", b.State, b.VerifyResult, b.AllowedActions)
	}
	r, err := readBranch(f.host, heads[0], "main", noScan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.String(), "   state: reviewed; verify not run\n") {
		t.Errorf("text report lacks the state line:\n%s", r.String())
	}
}

// A reviewed branch is offered for landing unless its verify result flags it; a configured command that has not run
// is offered first.
func TestBranchStateLandFollowsVerify(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	tip := f.commit(t, "a.txt")
	saveReviewed(f.v.Reviewed, "feat", tip, time.Now())
	f.v.Command = "make test"
	if got := actionNames(f.state(t)); got != "verify,land" {
		t.Errorf("not run: actions %q", got)
	}
	for exit, want := range map[int]string{0: "land", 1: ""} {
		r := VerifyResult{Commit: tip, Command: "make test", Key: f.v.Key(), Ran: true, Exit: exit}
		if err := saveVerifyResults(f.v.Store, []VerifyResult{r}); err != nil {
			t.Fatal(err)
		}
		if got := actionNames(f.state(t)); got != want {
			t.Errorf("exit %d: actions %q, want %q", exit, got, want)
		}
	}
}

// A verify result follows the tree: a commit with the tree of one that ran (the same change committed again, as after
// emu land --apply, or signed again) shows that result, naming where it ran; a commit with another tree shows none.
func TestVerifyResultFollowsTheTree(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	first := f.commit(t, "a.txt")
	f.v.Command = "make test"
	r := VerifyResult{Commit: first, Tree: gitT(t, f.host, "rev-parse", first+"^{tree}"), Command: "make test", Key: f.v.Key(), Ran: true}
	if err := saveVerifyResults(f.v.Store, []VerifyResult{r}); err != nil {
		t.Fatal(err)
	}
	gitT(t, f.agent, "commit", "-q", "--amend", "-m", "the same tree, signed again")
	again := gitT(t, f.agent, "rev-parse", "HEAD")
	gitT(t, f.host, "fetch", "-q", f.agent, "+HEAD:refs/agent/"+f.slug.String()+"/feat")
	s := f.state(t)
	if again == first || s.Commit != again || s.Verify != VerifyPassed {
		t.Fatalf("same tree: %+v", s)
	}
	heads, err := importedHeads(f.host, "refs/agent/"+f.slug.String())
	if err != nil {
		t.Fatal(err)
	}
	if got := withVerify(heads, f.v)[0].verify; got.Commit != again || got.From != first || !strings.Contains(got.String(), "(same tree)") {
		t.Errorf("result = %+v", got)
	}
	f.commit(t, "b.txt")
	if s := f.state(t); s.Verify != VerifyNotRun {
		t.Errorf("another tree shows the result: %+v", s)
	}
}

// A result whose flag comes from comparing its test report with its own commit's base is never taken for another
// commit with the same tree, whose base may differ; one without a report is.
func TestResultForTreeSkipsReportComparisons(t *testing.T) {
	t.Parallel()
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	plain := VerifyResult{Commit: a, Tree: "t", Key: "k", Ran: true}
	if r, ok := resultFor(map[string]VerifyResult{a: plain}, b, "t", "k"); !ok || r.Commit != b || r.From != a {
		t.Errorf("plain result = %+v, %v", r, ok)
	}
	withReport := plain
	withReport.Report = &TestReport{}
	if r, ok := resultFor(map[string]VerifyResult{a: withReport}, b, "t", "k"); ok {
		t.Errorf("a report comparison was taken for another commit: %+v", r)
	}
	if _, ok := resultFor(map[string]VerifyResult{a: withReport}, a, "t", "k"); !ok {
		t.Error("its own commit lost its result")
	}
}

// The landed check is kept per (branch tip, checked-out tip and the branch's name for the closing-reference rule): a
// kept answer decides without git, a tip that moves is asked again, and a run keeps only the pairs it asked about
// (D-158, D-440).
func TestBranchStateLandedCache(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	f.v.Landed = filepath.Join(t.TempDir(), "landed", "x.json")
	tip := f.commit(t, "a.txt")
	cur := landedKey(gitT(t, f.host, "rev-parse", "HEAD"), "feat")
	if s := f.state(t); s.State != StateImported {
		t.Fatalf("not landed: %+v", s)
	}
	c := loadLanded(f.v.Landed)
	if held, ok := c.get(tip, cur); !ok || held {
		t.Fatalf("the answer for (tip, HEAD) is kept as false: held=%v ok=%v", held, ok)
	}

	// A kept answer is used as is: only a changed pair is computed again.
	c.put(tip, cur, true)
	c.save()
	// (HEAD is the upstream tip here, so the same pair answers the pushed check first.)
	if s := f.state(t); s.State != StatePushed {
		t.Fatalf("kept answer not used: %+v", s)
	}

	// The tip moves: the new pair has no answer, so git decides, and the old pair is dropped.
	tip2 := f.commit(t, "b.txt")
	if s := f.state(t); s.State != StateImported || s.Commit != tip2 {
		t.Fatalf("moved tip answered from the old pair: %+v", s)
	}
	c = loadLanded(f.v.Landed)
	if _, ok := c.get(tip, cur); ok {
		t.Fatal("old pair kept")
	}
	if held, ok := c.get(tip2, cur); !ok || held {
		t.Fatalf("new pair: held=%v ok=%v", held, ok)
	}
}

// A file of the landed cache that another version wrote (the bare answers, kept before merge drivers were turned off)
// is an empty cache: its answers are asked again, and the file is replaced by the current layout.
func TestLandedCacheDiscardsOtherVersion(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "landed.json")
	if err := os.WriteFile(path, []byte(`{"aaa bbb":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := loadLanded(path)
	if _, ok := c.get("aaa", "bbb"); ok {
		t.Fatal("an answer of the old layout was used")
	}
	c.put("ccc", "ddd", true)
	c.save()
	c = loadLanded(path)
	if held, ok := c.get("ccc", "ddd"); !ok || !held {
		t.Errorf("the current layout did not round-trip: held=%v ok=%v", held, ok)
	}
	if _, ok := c.get("aaa", "bbb"); ok {
		t.Error("the old answer came back")
	}
}

// A flagged branch's state line words the base's result as every other view does.
func TestStateLineShowsFlagBase(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ verify, base, want string }{
		{VerifyFlagged, "failed", "   state: imported; verify flagged (base fails too)\n"},
		{VerifyFlagged, "passed", "   state: imported; verify flagged (base passed)\n"},
		{VerifyNotRun, "", "   state: imported; verify not run\n"},
	} {
		if got := (BranchStatus{State: StateImported, Verify: tc.verify, VerifyBase: tc.base}).stateLine(); got != tc.want {
			t.Errorf("%s/%s: %q, want %q", tc.verify, tc.base, got, tc.want)
		}
	}
}
