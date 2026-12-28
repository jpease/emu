package importer

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// emu verify gives the backend the job emu import gives it for the same commit, with the same command, image and caps:
// the docker driver's argv is a function of the job alone, so the two run the same `docker run`.
func TestManualVerifyJobMatchesImport(t *testing.T) {
	host, _, bundle, sha := agentWork(t)
	slug := repo.Slug{S: "s"}
	imp := &fakeVerifier{}
	v := verification(t, imp)
	v.Image = "web-test"
	importWith(t, host, bundle, v)

	man := &fakeVerifier{}
	v.Verifier = man
	b, _ := repo.ParseBranchName("main")
	var err error
	out := captureStdout(t, func() { err = VerifyManual(host, slug, nil, &b, ".", v) })
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// The import ran the branch and its base; the manual run reuses the stored base.
	// Each run has a seed of its own, in its own directory, of the same history.
	same := len(imp.jobs) == 2 && len(man.jobs) == 1 && imp.jobs[0].Seed.Dir != "" && man.jobs[0].Seed.Dir != ""
	if same {
		imp.jobs[0].Seed.Dir, man.jobs[0].Seed.Dir = "", ""
		same = reflect.DeepEqual(imp.jobs[0], man.jobs[0])
	}
	if !same {
		t.Fatalf("import jobs %+v, manual jobs %+v", imp.jobs, man.jobs)
	}
	if man.jobs[0].Commit != sha || man.jobs[0].Image != "web-test" {
		t.Errorf("job = %+v", man.jobs[0])
	}
}

// Without --branch it verifies the commit HEAD points at, as a job a backend can fetch by ref.
func TestManualVerifyHead(t *testing.T) {
	host, _, _, _ := agentWork(t)
	f := &fakeVerifier{}
	var err error
	out := captureStdout(t, func() { err = VerifyManual(host, repo.Slug{S: "s"}, nil, nil, ".", verification(t, f)) })
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	head := gitT(t, host, "rev-parse", "HEAD")
	if len(f.jobs) != 1 || f.jobs[0].Commit != head || f.jobs[0].Ref != "refs/heads/main" || f.jobs[0].Branch != "main" {
		t.Errorf("jobs = %+v, want HEAD %s on main", f.jobs, head)
	}
	if !strings.Contains(out, "verify (manual run): passed") {
		t.Errorf("output lacks the manual marker:\n%s", out)
	}
}

// A failing command prints all its output and its status, and exits 1; the result is stored as a manual run next to the
// import's, which an import does not reuse.
func TestManualVerifyFailureRecordsManualRun(t *testing.T) {
	host, _, bundle, sha := agentWork(t)
	slug := repo.Slug{S: "s"}
	v := verification(t, &fakeVerifier{})
	importWith(t, host, bundle, v)

	b, _ := repo.ParseBranchName("main")
	v.Verifier = &fakeVerifier{exit: 3}
	var err error
	out := captureStdout(t, func() { err = VerifyManual(host, slug, nil, &b, ".", v) })
	var ee sys.ExitError
	if !errors.As(err, &ee) || ee.Code != 1 {
		t.Fatalf("err = %v, want exit 1 whatever the command's status was", err)
	}
	if !strings.Contains(out, "exit 3") {
		t.Errorf("the result does not show the command's own status:\n%s", out)
	}
	if !strings.Contains(out, "VERIFY (manual run) FAILED") && !strings.Contains(out, "VERIFY FAILED (manual run") {
		t.Errorf("output lacks the failure header:\n%s", out)
	}
	if !strings.Contains(out, "| checking") || !strings.Contains(out, "| lint: bad ") {
		t.Errorf("output lacks the command's output:\n%s", out)
	}
	rs, err := loadVerifyResults(v.Store)
	if err != nil || !rs[sha].Manual || rs[sha].Exit != 3 {
		t.Fatalf("stored = %+v, %v", rs, err)
	}

	again := &fakeVerifier{}
	v.Verifier = again
	importWith(t, host, bundle, v)
	if len(again.branchJobs()) != 1 {
		t.Errorf("an import reused a manual run: %d jobs", len(again.branchJobs()))
	}
}

func TestManualVerifyRefusals(t *testing.T) {
	t.Parallel()
	host, _, _, _ := agentBundle(t)
	slug := repo.Slug{S: "s"}
	t.Run("no verify key", func(t *testing.T) {
		f := &fakeVerifier{}
		v := verification(t, f)
		v.Command = ""
		err := VerifyManual(host, slug, nil, nil, ".", v)
		var r sys.Refusal
		if !errors.As(err, &r) || r.Try != "emu verify --suggest" || !strings.Contains(r.What, "no verify command") || len(f.jobs) != 0 {
			t.Errorf("err = %v (jobs %d)", err, len(f.jobs))
		}
	})
	t.Run("no macOS VM slot", func(t *testing.T) {
		v := verification(t, &fakeVerifier{notRun: "no VM slot: both macOS VM slots are in use (a session, pid 1; b session, pid 2); a verify run does not wait for one\n  try: emu verify"})
		err := VerifyManual(host, slug, nil, nil, ".", v)
		var r sys.Refusal
		if !errors.As(err, &r) || r.Try != "emu verify" || !strings.Contains(r.What, "verify not run: no VM slot") || !strings.Contains(r.What, "a session, pid 1") {
			t.Errorf("err = %v", err)
		}
		if _, statErr := loadVerifyResults(v.Store); statErr != nil {
			t.Fatal(statErr)
		}
	})
	t.Run("image not built", func(t *testing.T) {
		v := verification(t, &fakeVerifier{notRun: "image emu-web is not built\n  try: emu build web"})
		err := VerifyManual(host, slug, nil, nil, ".", v)
		var r sys.Refusal
		if !errors.As(err, &r) || r.Try != "emu build web" || !strings.HasPrefix(r.What, "verify not run: ") {
			t.Errorf("err = %#v", err)
		}
	})
	t.Run("branch not imported", func(t *testing.T) {
		b, _ := repo.ParseBranchName("nope")
		err := VerifyManual(host, slug, nil, &b, ".", verification(t, &fakeVerifier{}))
		var r sys.Refusal
		if !errors.As(err, &r) || r.Try == "" {
			t.Errorf("err = %v", err)
		}
	})
}

// A run that could not start prints its class and exits 1, not docker's or git's status, which a command can also
// produce; the commit's base is not run for it.
func TestManualVerifyCouldNotStartExitsOne(t *testing.T) {
	host, _, _, _ := agentWork(t)
	f := &fakeVerifier{exit: 125, notStarted: true}
	var err error
	out := captureStdout(t, func() { err = VerifyManual(host, repo.Slug{S: "s"}, nil, nil, ".", verification(t, f)) })
	var ee sys.ExitError
	if !errors.As(err, &ee) || ee.Code != 1 || !strings.Contains(out, "VERIFY (manual run) COULD NOT START") || len(f.baseJobs()) != 0 {
		t.Errorf("err %v, base jobs %d:\n%s", err, len(f.baseJobs()), out)
	}
}

// A task's imported branch is verified by hand from the task's refs and recorded under the task's slug, which is what
// the branch states (emu task result, emu review --task) read: the verify action goes away once the tip has a result
// that ran, and a branch of the repo's own workspace is not found under the task's refs.
func TestManualVerifyTaskBranch(t *testing.T) {
	host, agent, _, sha := agentWork(t)
	taskSlug := repo.Slug{S: "fix-login-123456"}
	gitT(t, host, "fetch", "-q", agent, "+HEAD:refs/agent/"+taskSlug.String()+"/feat")
	task, _ := repo.ParseTaskName("fix-login")
	b, _ := repo.ParseBranchName("feat")

	f := &fakeVerifier{}
	v := verification(t, f)
	v.Reviewed = filepath.Join(t.TempDir(), "reviewed.json")
	st, err := BranchStateOf(host, taskSlug, &task, "feat", v)
	if err != nil || actionNames(st) != "review,verify,land" || st.AllowedActions[1].Command != "emu verify --task fix-login --branch feat "+host {
		t.Fatalf("before = %+v, %v", st, err)
	}

	var verr error
	out := captureStdout(t, func() { verr = VerifyManual(host, taskSlug, &task, &b, ".", v) })
	if verr != nil {
		t.Fatalf("%v\n%s", verr, out)
	}
	if jobs := f.branchJobs(); len(jobs) != 1 || jobs[0].Commit != sha || jobs[0].Ref != "refs/agent/"+taskSlug.String()+"/feat" {
		t.Errorf("jobs = %+v, want %s from the task's refs", jobs, sha)
	}
	st, err = BranchStateOf(host, taskSlug, &task, "feat", v)
	if err != nil || st.Verify != VerifyPassed || actionNames(st) != "review,land" {
		t.Errorf("after = %+v, %v", st, err)
	}

	// Not an imported branch of the task: the repo's own refs are never searched, and the hint names the task.
	other, _ := repo.ParseBranchName("main")
	err = VerifyManual(host, taskSlug, &task, &other, ".", v)
	var r sys.Refusal
	if !errors.As(err, &r) || r.Try != "emu review --task fix-login" {
		t.Errorf("err = %#v", err)
	}
}

func TestParseVerifyTask(t *testing.T) {
	t.Parallel()
	o, err := ParseVerify([]string{"--task", "fix-login", "--branch", "feat", "/r"})
	if err != nil || o.Task == nil || o.Task.String() != "fix-login" || o.Branch.String() != "feat" || o.RepoArg != "/r" {
		t.Errorf("ParseVerify = %+v, %v", o, err)
	}
	for _, args := range [][]string{{"--task", "fix-login"}, {"--task"}, {"--task", "a", "--task", "b", "--branch", "x"}} {
		var ue sys.UsageError
		if _, err := ParseVerify(args); !errors.As(err, &ue) {
			t.Errorf("ParseVerify(%v) err = %v, want a usage error", args, err)
		}
	}
}
