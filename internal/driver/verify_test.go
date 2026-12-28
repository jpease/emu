package driver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func verifyJob() importer.VerifyJob {
	return importer.VerifyJob{Repo: "/host/repo", Slug: repo.SlugFor("/host/repo"), Ref: "refs/agent/s/feat", Branch: "feat",
		Commit: strings.Repeat("c", 40), Command: "just check-repo", Image: "web-test", CPUs: "2", Mem: sys.Mem(4 * sys.GiB)}
}

// testExit is an exit status that is not an *exec.ExitError, as a backend's own runner reports one (the VM route's).
type testExit int

func (e testExit) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e testExit) ExitCode() int { return int(e) }

func TestVerifyScriptChecksOutTheCommit(t *testing.T) {
	if !strings.Contains(VerifyScript, `git checkout -q -B "$branch" "$commit"`) || !strings.Contains(VerifyScript, `exec bash -c "$4"`) {
		t.Errorf("the script does not check out exactly the commit before running the command:\n%s", VerifyScript)
	}
}

func TestTailBufferKeepsTheEnd(t *testing.T) {
	for _, tc := range []struct {
		name    string
		writes  []string
		text    string
		dropped int64
	}{
		{"under the cap", []string{"ok\n", "done\n"}, "ok\ndone\n", 0},
		{"over the cap, cut at a line", []string{"aaaa\n", "bbbb\n", "cc\n"}, "cc\n", 5},
		{"one big write", []string{"0123456789\nxyz\n"}, "xyz\n", 7},
		{"controls sanitized", []string{"\x1bfail\n"}, "fail\n", 0},
	} {
		b := &tailBuffer{limit: 8}
		for _, w := range tc.writes {
			if n, err := b.Write([]byte(w)); n != len(w) || err != nil {
				t.Fatalf("%s: Write = %d, %v", tc.name, n, err)
			}
		}
		if got := b.text(); got != tc.text || b.dropped != tc.dropped || len(b.buf) > 8 {
			t.Errorf("%s: text %q dropped %d (kept %d bytes), want %q dropped %d", tc.name, got, b.dropped, len(b.buf), tc.text, tc.dropped)
		}
	}
}

// The class comes from emu's status, the timer and the exit status: a non-zero exit of a started command is a failed
// run (125, 126 and 127 included), a stop at the timeout is timed out, and a run whose steps never finished is could
// not start, whatever the exit status was; both flag. A client that never ran is could not start too, with the reason.
func TestVerifyOutcome(t *testing.T) {
	job := verifyJob()
	exit := func(code string) error { return exec.Command("sh", "-c", "exit "+code).Run() }
	out := &tailBuffer{limit: 64}
	_, _ = out.Write([]byte("lint: 2 problems\n"))
	for _, tc := range []struct {
		name     string
		err      error
		started  bool
		timedOut bool
		want     func(importer.VerifyResult) bool
	}{
		{"passed", nil, true, false, func(r importer.VerifyResult) bool { return r.Executed() && r.Exit == 0 && !r.Flags() }},
		{"failed", exit("3"), true, false, func(r importer.VerifyResult) bool { return r.Executed() && r.Exit == 3 && r.Flags() }},
		{"docker's own status after the start is the command's", exit("125"), true, false, func(r importer.VerifyResult) bool { return r.Executed() && r.Exit == 125 && r.Flags() }},
		{"command not found after the start", exit("127"), true, false, func(r importer.VerifyResult) bool { return r.Executed() && r.Exit == 127 && r.Flags() }},
		{"timed out", exit("3"), true, true, func(r importer.VerifyResult) bool { return r.Executed() && r.TimedOut && r.Flags() }},
		{"steps failed with git's 128", exit("128"), false, false, func(r importer.VerifyResult) bool {
			return r.Ran && r.NotStarted && !r.Executed() && r.Exit == 128 && r.Flags() && strings.Contains(r.Reason, "before the verify command started")
		}},
		{"docker did not start the container", exit("125"), false, false, func(r importer.VerifyResult) bool { return r.NotStarted && r.Exit == 125 && r.Flags() }},
		{"a clean exit with no start is still not a pass", nil, false, false, func(r importer.VerifyResult) bool { return r.NotStarted && r.Flags() }},
		{"stopped before the start", exit("3"), false, true, func(r importer.VerifyResult) bool {
			return r.NotStarted && r.Flags() && strings.Contains(r.Reason, "time limit")
		}},
		{"an exit status that is not an exec.ExitError", testExit(255), false, false, func(r importer.VerifyResult) bool { return r.NotStarted && r.Exit == 255 && r.Flags() }},
		{"client missing", errors.New("exec: docker: not found"), false, false, func(r importer.VerifyResult) bool {
			return r.NotStarted && r.Exit == -1 && strings.Contains(r.Reason, "docker run failed") && r.Flags()
		}},
		{"client lost after the start", errors.New("read |0: file already closed"), true, false, func(r importer.VerifyResult) bool {
			return !r.Ran && strings.Contains(r.Reason, "after the command started") && !r.Flags()
		}},
	} {
		r := verifyOutcome(job, "emu-web-test:latest", "docker run", tc.err, tc.started, tc.timedOut, 2*time.Second, out)
		if !tc.want(r) || r.Commit != job.Commit || r.Command != job.Command {
			t.Errorf("%s: %+v", tc.name, r)
		}
		if r.Ran && (r.Image != "emu-web-test:latest" || r.Output != "lint: 2 problems\n" || r.Duration != 2*time.Second) {
			t.Errorf("%s: result lacks the image, output or duration: %+v", tc.name, r)
		}
	}
}

// RunVerify hands the client a bundle of exactly the job's ref on stdin and reports its exit and output tail; a
// client that cannot start is "could not start".
func TestRunVerify(t *testing.T) {
	host := t.TempDir()
	for _, a := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "x"},
		{"update-ref", "refs/agent/s/feat", "HEAD"}} {
		if out, err := exec.Command("git", append([]string{"-C", host}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", a, err, out)
		}
	}
	job := verifyJob()
	job.Repo = host
	// The client stands in for docker run: it checks it got a bundle of the ref, prints, and fails.
	run := exec.Command("sh", "-c", `f=$(mktemp); cat > "$f"; echo emu-verify-started; git bundle list-heads "$f" | grep -q ' refs/agent/s/feat$' && echo "got $1" >&2; rm -f "$f"; exit 4`, "emu", job.Ref)
	r := RunVerify(job, "emu:latest", "test client", run, func() error { return nil })
	if !r.Executed() || r.Exit != 4 || r.Output != "got refs/agent/s/feat\n" || r.TimedOut || r.Image != "emu:latest" {
		t.Errorf("result = %+v", r)
	}
	r = RunVerify(job, "emu:latest", "test client", exec.Command("/nonexistent/client"), func() error { return nil })
	if !r.NotStarted || !r.Flags() || r.Exit != -1 || !strings.Contains(r.Reason, "test client") {
		t.Errorf("a client that cannot start: %+v", r)
	}
}

// A git bundle that never ends is killed after repo.GitTimeout like the other host-side git commands, and the result
// says why the client got no bundle, instead of the run waiting for VerifyTimeout.
func TestRunVerifyBoundsTheBundle(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := repo.GitTimeout
	repo.GitTimeout = 200 * time.Millisecond
	t.Cleanup(func() { repo.GitTimeout = old })
	job := verifyJob()
	job.Repo = t.TempDir()
	// The client reads its stdin to the end and fails, as VerifyScript does on a bundle that stops short.
	run := exec.Command("sh", "-c", "cat >/dev/null; exit 4")
	start := time.Now()
	r := RunVerify(job, "emu:latest", "test client", run, func() error { return nil })
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("RunVerify took %s: the hung git bundle was not killed at the timeout", took)
	}
	if !r.NotStarted || r.Exit != 4 || !strings.Contains(r.Output, "git bundle timed out after 200ms") {
		t.Errorf("result = %+v; want the client's exit 4 and a git bundle timeout in its output", r)
	}
	repo.GitTimeout = time.Nanosecond // over before git starts (#412)
	r = RunVerify(job, "emu:latest", "test client", exec.Command("sh", "-c", "exit 4"), func() error { return nil })
	if !r.NotStarted || r.Exit != -1 || r.Reason != "git bundle timed out after 1ns" {
		t.Errorf("result = %+v; want a run that never started, for a git bundle timeout", r)
	}
}

func TestRetryUntil(t *testing.T) {
	done := make(chan struct{})
	calls := 0
	RetryUntil(done, time.Millisecond, func() error {
		calls++
		if calls < 3 {
			return errors.New("no such container")
		}
		return nil
	})
	if calls != 3 {
		t.Errorf("calls = %d, want 3", calls)
	}
	close(done)
	calls = 0
	RetryUntil(done, time.Hour, func() error { calls++; return errors.New("gone") })
	if calls != 1 {
		t.Errorf("a closed done channel must stop the retries; calls = %d", calls)
	}
}

// A repo whose check reads vendor/ (untracked on the host), a policy env variable and origin/<base> passes verify with
// those inputs and fails without them. The run is VerifyScript itself, with the container's /work and /in moved into a
// temporary directory and the client a local bash instead of docker run, so the bundle, the base fetch, the include
// tar and the environment all travel the way a container gets them.
func TestRunVerifyWithPolicyInputs(t *testing.T) {
	tmp := t.TempDir()
	host := filepath.Join(tmp, "host")
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(host, 0o755); err != nil {
		t.Fatal(err)
	}
	git(host, "init", "-q", "-b", "main")
	write(filepath.Join(host, ".gitignore"), "vendor/\n")
	git(host, "add", "-A")
	git(host, "commit", "-q", "-m", "base")
	git(host, "checkout", "-q", "-b", "feat")
	write(filepath.Join(host, "check.txt"), "work\n")
	git(host, "add", "-A")
	git(host, "commit", "-q", "-m", "work")
	git(host, "update-ref", "refs/agent/s/feat", "HEAD")
	write(filepath.Join(host, "vendor", "dep.txt"), "dep\n") // gitignored: only the include copy can bring it

	c := &config.Config{TmpDir: filepath.Join(tmp, "tmp")}
	root := repo.Path{Root: host}
	inc, err := repo.ParseIncludePaths(root, "policy include", []string{"vendor"})
	if err != nil {
		t.Fatal(err)
	}
	cmd := `test -f vendor/dep.txt && test "$DATABASE_URL" = postgres://t && git rev-parse --verify -q origin/main^{commit} && test -f check.txt`
	run := func(job importer.VerifyJob, env []string) importer.VerifyResult {
		t.Helper()
		work, in := filepath.Join(tmp, "work"), filepath.Join(tmp, "in")
		for _, d := range []string{work, in} {
			if err := os.RemoveAll(d); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if len(job.Include) > 0 {
			dir, err := TarPaths(c, context.Background(), root, config.TempInclude, VerifyIncludeTar, job.Include)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.RemoveAll(dir) }()
			in = dir
		}
		job, seed := seeded(t, job)
		script := strings.NewReplacer("/work", work, "/in/", in+"/", "/seed", seed).Replace(VerifyScript)
		cl := exec.Command("bash", append([]string{"-c", script}, VerifyScriptArgs(job)...)...)
		cl.Env = append(append(os.Environ(), "HOME="+tmp, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"), env...)
		return RunVerify(job, "local", "bash", cl, func() error { return nil })
	}
	base := importer.VerifyJob{Repo: host, Slug: repo.SlugFor(host), Ref: "refs/agent/s/feat", Branch: "feat", Commit: git(host, "rev-parse", "HEAD"), Command: cmd}

	if r := run(base, nil); !r.Ran || r.Exit == 0 {
		t.Errorf("without the policy inputs verify passed: %+v", r)
	}
	with := base
	with.Include, with.Env, with.Base = inc, []string{"DATABASE_URL=postgres://t"}, "main"
	if r := run(with, with.Env); !r.Ran || r.Exit != 0 {
		t.Errorf("with the policy inputs verify failed: %+v", r)
	}
	// Each input matters alone.
	for name, mod := range map[string]func(*importer.VerifyJob){
		"include": func(j *importer.VerifyJob) { j.Include = nil },
		"base":    func(j *importer.VerifyJob) { j.Base = "" },
	} {
		j := with
		mod(&j)
		if r := run(j, with.Env); !r.Ran || r.Exit == 0 {
			t.Errorf("without the %s verify passed: %+v", name, r)
		}
	}
	if r := run(with, nil); !r.Ran || r.Exit == 0 {
		t.Errorf("without the env verify passed: %+v", r)
	}
}

// localVerify runs job through VerifyScript itself, as TestRunVerifyWithPolicyInputs does: /work and /in moved into a
// temporary directory and the client a local bash standing in for docker run, so the status channel, the output and
// the exit status travel the way a container's do.
func localVerify(t *testing.T, job importer.VerifyJob) importer.VerifyResult {
	return localVerifyStop(t, job, func() error { return nil })
}

// localVerifyStop is localVerify with stop as the run's stop at its time limit.
func localVerifyStop(t *testing.T, job importer.VerifyJob, stop func() error) importer.VerifyResult {
	t.Helper()
	tmp := t.TempDir()
	work, in := filepath.Join(tmp, "work"), filepath.Join(tmp, "in")
	for _, d := range []string{work, in} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	job, seed := seeded(t, job)
	script := strings.NewReplacer("/work", work, "/in/", in+"/", "/seed", seed).Replace(VerifyScript)
	cl := exec.Command("bash", append([]string{"-c", script}, VerifyScriptArgs(job)...)...)
	cl.Env = append(os.Environ(), "HOME="+tmp, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	return RunVerify(job, "local", "bash", cl, stop)
}

// The policy's verify_timeout is the run's time limit (D-191), scaled down here: a command that sleeps past it is
// stopped there and timed out, and the same command passes once the limit is raised above its run time. Without the
// key the limit is VerifyTimeout.
func TestRunVerifyStopsAtThePolicyLimit(t *testing.T) {
	if got := VerifyLimit(importer.VerifyJob{}); got != VerifyTimeout {
		t.Errorf("the limit without verify_timeout is %s, want %s", got, VerifyTimeout)
	}
	for _, tc := range []struct {
		limit    time.Duration
		timedOut bool
	}{{time.Second, true}, {time.Minute, false}} {
		pidFile := filepath.Join(t.TempDir(), "pid")
		job := localVerifyJob(t, "echo $$ > "+pidFile+"; exec sleep 3")
		job.Timeout = tc.limit
		var stops atomic.Int32
		start := time.Now()
		r := localVerifyStop(t, job, func() error {
			stops.Add(1)
			b, err := os.ReadFile(pidFile)
			if err != nil {
				return err
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				return err
			}
			return syscall.Kill(pid, syscall.SIGTERM)
		})
		took := time.Since(start)
		switch {
		case tc.timedOut && (!r.Executed() || !r.TimedOut || !r.Flags() || stops.Load() == 0 || took >= 3*time.Second):
			t.Errorf("limit %s: %+v after %s with %d stops; want stopped at the limit and timed out", tc.limit, r, took, stops.Load())
		case !tc.timedOut && (!r.Executed() || r.TimedOut || r.Exit != 0 || r.Flags() || stops.Load() != 0):
			t.Errorf("limit %s: %+v with %d stops; want passed", tc.limit, r, stops.Load())
		}
	}
}

// localVerifyJob is a job for a host repo with one commit on refs/agent/s/feat running command.
func localVerifyJob(t *testing.T, command string) importer.VerifyJob {
	t.Helper()
	host := t.TempDir()
	for _, a := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"},
		{"update-ref", "refs/agent/s/feat", "HEAD"}} {
		if out, err := exec.Command("git", append([]string{"-C", host}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", a, err, out)
		}
	}
	sha, err := exec.Command("git", "-C", host, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return importer.VerifyJob{Repo: host, Slug: repo.SlugFor(host), Ref: "refs/agent/s/feat", Branch: "feat", Commit: strings.TrimSpace(string(sha)), Command: command}
}

// A commit that cannot be checked out stops VerifyScript before the command, so the run is "could not start" and the
// command never runs, even though the command would have exited 0 and printed what looks like a pass.
func TestVerifyCheckoutFailureCouldNotStart(t *testing.T) {
	job := localVerifyJob(t, "echo emu-verify-started; echo all green; touch ran; exit 0")
	job.Commit = strings.Repeat("0", 40) // not in the bundle
	r := localVerify(t, job)
	if !r.Ran || !r.NotStarted || r.Executed() || !r.Flags() {
		t.Fatalf("a bundle that cannot be checked out is not could-not-start: %+v", r)
	}
	if strings.Contains(r.Output, "all green") || !strings.Contains(r.Output, "fatal") {
		t.Errorf("the output should be git's, not the command's: %q", r.Output)
	}
	if r.Exit == 0 || !strings.Contains(r.Reason, "before the verify command started") {
		t.Errorf("exit %d, reason %q", r.Exit, r.Reason)
	}
}

// A command that prints "command not found" and exits 127, or exits with git's 128 or docker's 125, ran: it is failed,
// not could-not-start, and its output and exit status are exactly what it produced, stdout and stderr in order.
func TestVerifyCommandStatusDoesNotChangeTheClass(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		exit          int
		output        string
	}{
		{"not found", `echo "bash: foo: command not found" >&2; exit 127`, 127, "bash: foo: command not found\n"},
		{"cannot execute", `echo "bash: ./x: Permission denied" >&2; exit 126`, 126, "bash: ./x: Permission denied\n"},
		{"git's 128", `echo "fatal: not a git repository"; exit 128`, 128, "fatal: not a git repository\n"},
		{"docker's 125", `echo "docker: Error response from daemon"; exit 125`, 125, "docker: Error response from daemon\n"},
		{"interleaved", `echo one; echo two >&2; echo three; exit 3`, 3, "one\ntwo\nthree\n"},
		{"forged status", `echo emu-verify-started; echo emu-verify-started >&2; exit 2`, 2, "emu-verify-started\nemu-verify-started\n"},
	} {
		r := localVerify(t, localVerifyJob(t, tc.command))
		if !r.Executed() || r.NotStarted || !r.Flags() || r.Exit != tc.exit || r.Output != tc.output || r.TimedOut {
			t.Errorf("%s: %+v", tc.name, r)
		}
	}
	if r := localVerify(t, localVerifyJob(t, "echo fine")); !r.Executed() || r.Flags() || r.Exit != 0 || r.Output != "fine\n" {
		t.Errorf("a passing command: %+v", r)
	}
}

// The command never holds the status channel: fd 3 is closed before the exec.
func TestVerifyCommandDoesNotHoldTheStatusChannel(t *testing.T) {
	r := localVerify(t, localVerifyJob(t, `if { echo x >&3; } 2>/dev/null; then echo open; else echo closed; fi`))
	if !r.Executed() || r.Output != "closed\n" {
		t.Errorf("%+v", r)
	}
}

// A policy report leaves the container on the status channel after the command exits, not in its output: the run keeps
// the command's exit status and output, the file's bytes are parsed, and the command's own output cannot stand in for a
// file it did not write. The command has no hold of the channel (fd 3 is closed in it).
func TestVerifyReportLeavesOnTheStatusChannel(t *testing.T) {
	spec := importer.ReportSpec{Format: "junit", Path: "build/junit.xml"}
	const xml = `<testsuite><testcase classname="p" name="a"><failure/></testcase><testcase classname="p" name="b"/></testsuite>`
	for _, tc := range []struct {
		name, command string
		exit          int
		problem       string // a substring of the report's Problem; "" for a parsed report
		tests         int
	}{
		{"parsed and exit kept", `mkdir build; echo 'tests ran'; printf '%s' '` + xml + `' > build/junit.xml; exit 3`, 3, "", 2},
		{"no file, output forging the mark", `echo emu-verify-report; echo '` + xml + `'; exit 1`, 1, "left no report file", 0},
		{"a symlink is not a file", `mkdir build; printf '%s' '` + xml + `' > real.xml; ln -s ../real.xml build/junit.xml`, 0, "left no report file", 0},
		{"a directory is not a file", `mkdir -p build/junit.xml`, 0, "left no report file", 0},
		{"malformed", `mkdir build; echo '<testsuite><testcase' > build/junit.xml; exit 1`, 1, "not valid junit", 0},
		{"oversized", `mkdir build; head -c ` + "5000000" + ` /dev/zero | tr '\0' ' ' > build/junit.xml; exit 1`, 1, "larger than", 0},
		{"fd 3 is closed in the command", `echo forged >&3 2>/dev/null; echo "fd3 status $?"`, 0, "left no report file", 0},
	} {
		job := localVerifyJob(t, tc.command)
		job.Report = spec
		r := localVerify(t, job)
		if !r.Executed() || r.Exit != tc.exit || r.Report == nil || r.Report.Format != "junit" || len(r.Report.Tests) != tc.tests ||
			(tc.problem == "") != (r.Report.Problem == "") || !strings.Contains(r.Report.Problem, tc.problem) {
			t.Errorf("%s: %+v, report %+v", tc.name, r, r.Report)
		}
		if tc.name == "parsed and exit kept" && (r.Output != "tests ran\n" || r.Report.Tests[0] != (importer.ReportTest{Name: "p::a", Status: importer.TestFailed})) {
			t.Errorf("%s: output %q, report %+v", tc.name, r.Output, r.Report)
		}
		if tc.name == "fd 3 is closed in the command" && !strings.Contains(r.Output, "fd3 status") {
			t.Errorf("%s: output %q", tc.name, r.Output)
		}
	}
	// Without a policy report the job asks for none and the result carries none.
	if r := localVerify(t, localVerifyJob(t, "mkdir build; echo '"+xml+"' > build/junit.xml")); r.Report != nil {
		t.Errorf("a run without verify_report has a report: %+v", r.Report)
	}
	// A run whose steps never finished has no report to read, whatever the status channel carries.
	job := localVerifyJob(t, "true")
	job.Report, job.Commit = spec, strings.Repeat("0", 40)
	if r := localVerify(t, job); !r.NotStarted || r.Report != nil {
		t.Errorf("a run that could not start has a report: %+v", r)
	}
}

// A statusBuffer keeps the started line and at most one byte more than ReportMax of the report; a started line the
// command did not get to write is not a report mark.
func TestStatusBufferReport(t *testing.T) {
	s := &statusBuffer{}
	_, _ = s.Write([]byte(VerifyStarted + VerifyReportMark + "abc"))
	if data, ok := s.report(); !ok || string(data) != "abc" || !s.started() {
		t.Errorf("report = %q, %v", data, ok)
	}
	s = &statusBuffer{}
	_, _ = s.Write([]byte(VerifyReportMark + "forged"))
	if _, ok := s.report(); ok || s.started() {
		t.Error("a report mark with no started line before it counted")
	}
	s = &statusBuffer{}
	_, _ = s.Write([]byte(VerifyStarted + VerifyReportMark))
	for range 3 {
		_, _ = s.Write(make([]byte, importer.ReportMax))
	}
	if data, ok := s.report(); !ok || len(data) != importer.ReportMax+1 {
		t.Errorf("kept %d bytes of the report, want %d", len(data), importer.ReportMax+1)
	}
}

// A combined verify run's bundle is made in its throwaway repo (job.BundleRepo), which names the stand-in under the
// job's ref and borrows the host's objects through alternates, and nothing is written to the host repo. The run is
// VerifyScript itself: it fetches that bundle, checks out the stand-in and runs the command there (#234).
func TestRunVerifyBundlesFromTheThrowawayRepo(t *testing.T) {
	host := t.TempDir()
	gitIn(t, host, "init", "-q")
	commitBlob(t, host, "a.txt", 10)
	tip := gitIn(t, host, "rev-parse", "HEAD")
	tree := gitIn(t, host, "rev-parse", "HEAD^{tree}")
	// The stand-in is a commit no branch names: it exists only in the host's object store.
	stand := gitIn(t, host, "commit-tree", tree, "-p", tip, "-m", "stand-in")

	scratch := t.TempDir()
	gitIn(t, scratch, "init", "-q", "--bare")
	objects := gitIn(t, host, "rev-parse", "--git-path", "objects")
	if !filepath.IsAbs(objects) {
		objects = filepath.Join(host, objects)
	}
	if err := os.WriteFile(filepath.Join(scratch, "objects", "info", "alternates"), []byte(objects+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ref := "refs/emu/verify/" + stand
	gitIn(t, scratch, "update-ref", ref, stand)

	job := verifyJob()
	job.Repo, job.BundleRepo = host, scratch
	job.Ref, job.Branch, job.Commit = ref, "combined", stand
	job.Command = `test "$(git rev-parse HEAD)" = ` + stand + ` && echo checked-out-stand-in`
	r := localVerify(t, job)
	if !r.Executed() || r.NotStarted || r.Exit != 0 || !strings.Contains(r.Output, "checked-out-stand-in") {
		t.Errorf("result = %+v; want the stand-in bundled from the throwaway repo, checked out and run", r)
	}
	if refs := gitIn(t, host, "for-each-ref", "refs/emu"); refs != "" {
		t.Errorf("the host repo names %q after the run", refs)
	}
}

// The run has the submodules the host has at the commits its HEAD records, as a session's clone does. One that the
// verified commit points elsewhere is an empty directory.
func TestRunVerifyHasSubmodules(t *testing.T) {
	lib, host := t.TempDir(), t.TempDir()
	gitIn(t, lib, "init", "-q", "-b", "main")
	commitBlob(t, lib, "lib.txt", 10)
	gitIn(t, host, "init", "-q", "-b", "main")
	for _, name := range []string{"kept", "moved"} {
		gitIn(t, host, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", "--name", name, lib, "deps/"+name)
	}
	gitIn(t, host, "commit", "-q", "-m", "submodules")
	gitIn(t, host, "checkout", "-q", "-b", "work")
	gitIn(t, host, "update-index", "--cacheinfo", "160000,"+gitIn(t, host, "rev-parse", "HEAD~0^{tree}")+",deps/moved")
	gitIn(t, host, "commit", "-q", "-m", "feat")
	commit := gitIn(t, host, "rev-parse", "HEAD")
	gitIn(t, host, "checkout", "-q", "main")
	gitIn(t, host, "update-ref", "refs/agent/s/feat", commit)
	job := importer.VerifyJob{Repo: host, Slug: repo.SlugFor(host), Ref: "refs/agent/s/feat", Branch: "feat", Commit: commit,
		Command: `echo "kept=$(ls deps/kept) moved=$(ls -A deps/moved) status=$(git status --porcelain)"`}
	if r := localVerify(t, job); !r.Executed() || r.Exit != 0 || !strings.Contains(r.Output, "kept=lib.txt moved= status=\n") {
		t.Errorf("%+v", r)
	}
}
