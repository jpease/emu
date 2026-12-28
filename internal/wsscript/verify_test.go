package wsscript

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/testgit"
)

func TestMain(m *testing.M) { testgit.Main(m) }

// verifyFixture is a session as emu-verify sees it: the staged context directory and the repo at work/repo.
type verifyFixture struct {
	ctx, work, repo string
}

// newVerifyFixture stages emu-verify with cmd as the policy command (and the include and base files when given) and
// makes a repo on branch topic with one commit of tracked.txt.
func newVerifyFixture(t *testing.T, cmd string, extra map[string]string) verifyFixture {
	t.Helper()
	work, err := filepath.EvalSymlinks(t.TempDir()) // the path git reports for the repo
	if err != nil {
		t.Fatal(err)
	}
	f := verifyFixture{ctx: t.TempDir(), work: work}
	f.repo = filepath.Join(f.work, "repo")
	files := map[string]string{VerifyCommandFile: cmd, VerifyTimeoutFile: "1800", VerifyEnvFile: "EMU_TEST_GATE=1\n"}
	for k, v := range extra {
		files[k] = v
	}
	writeFile(t, filepath.Join(f.ctx, VerifyExe), VerifySessionScript, 0o555)
	for k, v := range files {
		writeFile(t, filepath.Join(f.ctx, k), v, 0o444)
	}
	f.git(t, "init", "-q", "-b", "topic", f.repo)
	writeFile(t, filepath.Join(f.repo, "tracked.txt"), "committed\n", 0o644)
	f.git(t, "-C", f.repo, "add", "tracked.txt")
	f.git(t, "-C", f.repo, "commit", "-q", "-m", "one")
	return f
}

func writeFile(t *testing.T, p, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func (f verifyFixture) git(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// run runs emu-verify from the repo, as the agent would, with env added and args as its arguments.
func (f verifyFixture) run(t *testing.T, env []string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(filepath.Join(f.ctx, VerifyExe), args...)
	cmd.Dir = f.repo
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "EMU_CONTEXT="+f.ctx)
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &exit):
		return string(out), exit.ExitCode()
	}
	t.Fatalf("emu-verify: %v", err)
	return "", 0
}

// It runs the policy command in a clean clone of HEAD, beside the repo on its volume and on the branch's name, with
// an empty HOME and EMU_VERIFY=1, without the working copy's uncommitted, staged or untracked changes; its status is
// the command's; it removes the clone, the HOME and the lock after.
func TestEmuVerifyRunsTheCommandOnACleanCloneOfHEAD(t *testing.T) {
	cmd := `echo "dir=$PWD"; echo "home=$HOME"; echo "homefiles=$(ls -A "$HOME" | wc -l | tr -d ' ')"; ` +
		`echo "head=$(git rev-parse HEAD) branch=$(git symbolic-ref --short HEAD)"; echo "tracked=$(cat tracked.txt)"; ` +
		`echo "verify=$EMU_VERIFY"; ls -A | tr '\n' ' '; echo; exit 3`
	f := newVerifyFixture(t, cmd, nil)
	head := f.git(t, "-C", f.repo, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(f.repo, "tracked.txt"), "edited\n", 0o644)
	writeFile(t, filepath.Join(f.repo, "staged.txt"), "x", 0o644)
	f.git(t, "-C", f.repo, "add", "staged.txt")
	writeFile(t, filepath.Join(f.repo, "untracked.txt"), "x", 0o644)
	out, rc := f.run(t, nil)
	if rc != 3 {
		t.Fatalf("rc %d, want the command's 3\n%s", rc, out)
	}
	clone, home := filepath.Join(f.work, ".emu-verify-repo"), filepath.Join(f.work, ".emu-verify-home")
	for _, want := range []string{"dir=" + clone + "\n", "home=" + home + "\n", "homefiles=0\n",
		"head=" + head + " branch=topic\n", "tracked=committed\n", "verify=1\n", ".git tracked.txt \n", "failed (exit 3) on HEAD " + head} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q\n%s", want, out)
		}
	}
	for _, p := range []string{clone, home, filepath.Join(f.work, ".emu-verify.lock")} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s left behind: %v", p, err)
		}
	}
	if got := f.git(t, "-C", f.repo, "status", "--porcelain"); got != "A  staged.txt\n M tracked.txt\n?? untracked.txt" {
		t.Errorf("the working copy changed:\n%s", got)
	}
}

// A tag named like the branch does not put "heads/" into the name the clone is checked out under.
func TestEmuVerifyBranchBesideATagOfTheSameName(t *testing.T) {
	f := newVerifyFixture(t, "git symbolic-ref HEAD", nil)
	f.git(t, "-C", f.repo, "branch", "-m", "main")
	f.git(t, "-C", f.repo, "tag", "main")
	if out, rc := f.run(t, nil); rc != 0 || !strings.Contains(out, "\nrefs/heads/main\n") {
		t.Errorf("rc %d, want the clone on refs/heads/main:\n%s", rc, out)
	}
}

// A file the command needs that the agent did not commit makes it fail; committed, it passes.
func TestEmuVerifyFailsOnAnUncommittedFileTheCommandNeeds(t *testing.T) {
	f := newVerifyFixture(t, "test -f needed.txt", nil)
	writeFile(t, filepath.Join(f.repo, "needed.txt"), "x", 0o644)
	if out, rc := f.run(t, nil); rc != 1 {
		t.Fatalf("uncommitted needed.txt: rc %d, want 1\n%s", rc, out)
	}
	f.git(t, "-C", f.repo, "add", "needed.txt")
	f.git(t, "-C", f.repo, "commit", "-q", "-m", "two")
	if out, rc := f.run(t, nil); rc != 0 || !strings.Contains(out, "passed (exit 0)") {
		t.Fatalf("committed needed.txt: rc %d\n%s", rc, out)
	}
}

// Nothing the agent controls names the command: an argument is refused, and the environment (BASH_ENV, an exported
// function, $EMU_CONTEXT pointing elsewhere, a variable named like the file) and files in the repo of the staged
// files' names do not change what runs.
func TestEmuVerifyCommandIsTheStagedOne(t *testing.T) {
	f := newVerifyFixture(t, "echo owner-ran", nil)
	if out, rc := f.run(t, nil, "echo", "agent-ran"); rc != 2 || strings.Contains(out, "-ran") {
		t.Errorf("with an argument: rc %d\n%s", rc, out)
	}
	evil := t.TempDir()
	writeFile(t, filepath.Join(evil, "env.sh"), "echo agent-ran-bash-env\n", 0o644)
	writeFile(t, filepath.Join(evil, VerifyCommandFile), "echo agent-ran-context", 0o644)
	writeFile(t, filepath.Join(f.repo, VerifyCommandFile), "echo agent-ran-repo", 0o644)
	writeFile(t, filepath.Join(f.repo, VerifyExe), "#!/bin/sh\necho agent-ran-repo-script\n", 0o755)
	f.git(t, "-C", f.repo, "add", ".")
	f.git(t, "-C", f.repo, "commit", "-q", "-m", "agent's files")
	out, rc := f.run(t, []string{"BASH_ENV=" + filepath.Join(evil, "env.sh"), "ENV=" + filepath.Join(evil, "env.sh"),
		"BASH_FUNC_bash%%=() { echo agent-ran-function; }", "EMU_CONTEXT=" + evil, "VERIFY_COMMAND=echo agent-ran-var",
		"EMU_VERIFY_COMMAND=echo agent-ran-var"})
	if rc != 0 || !strings.Contains(out, "owner-ran\n") || strings.Contains(out, "agent-ran") {
		t.Errorf("rc %d\n%s", rc, out)
	}
}

// The command's environment is the session's with verify-env applied: a bare name is unset and NAME=value is set. A
// fetch through the session's web proxy fails when verify-env drops the proxy variables, and works when it does not.
func TestEmuVerifyAppliesTheStagedEnvironment(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "from-github") }))
	defer proxy.Close()
	const cmd = `echo "goproxy=$GOPROXY hex=$HEX_MIRROR kept=$KEPT"; curl -fsS -m 20 http://github.invalid/repo`
	session := []string{"http_proxy=" + proxy.URL, "no_proxy=", "NO_PROXY=", "GOPROXY=http://registry,direct", "KEPT=a b"}
	for _, tc := range []struct {
		name, env string
		passes    bool
	}{
		{"no web proxy", "http_proxy\nNEVER_SET\nGOPROXY=http://registry\nHEX_MIRROR=http://registry/hex\n", false},
		{"web proxy kept", "GOPROXY=http://registry\nHEX_MIRROR=http://registry/hex\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newVerifyFixture(t, cmd, map[string]string{VerifyEnvFile: tc.env})
			out, rc := f.run(t, session)
			if !strings.Contains(out, "goproxy=http://registry hex=http://registry/hex kept=a b\n") {
				t.Errorf("the command did not get the staged environment\n%s", out)
			}
			if (rc == 0) != tc.passes || strings.Contains(out, "from-github") != tc.passes {
				t.Errorf("rc %d, want a pass %v\n%s", rc, tc.passes, out)
			}
		})
	}
}

// A session without the registry proxy is told before the command that dependency installs will fail. One that has it
// gets no such line, on llm too.
func TestEmuVerifySaysASessionCannotInstall(t *testing.T) {
	const note = "the command cannot install dependencies in this llm session"
	f := newVerifyFixture(t, "echo COMMAND-$((1+1))", map[string]string{VerifyNoRegistryFile: ""})
	out, _ := f.run(t, []string{"EMU_NET=llm"})
	if before, _, ok := strings.Cut(out, "\nCOMMAND-2\n"); !ok || !strings.Contains(before, note) {
		t.Errorf("no note before the command's output\n%s", out)
	}
	f = newVerifyFixture(t, "echo COMMAND-$((1+1))", nil)
	if out, _ := f.run(t, []string{"EMU_NET=llm"}); strings.Contains(out, note) {
		t.Errorf("a session with the registry proxy got the note\n%s", out)
	}
}

// Its output says, before and after the command's, that it is advice and how it differs from emu import's run.
func TestEmuVerifyOutputNamesTheDifferenceFromTheImportRun(t *testing.T) {
	f := newVerifyFixture(t, "echo COMMAND-$((1+1))", nil) // its output is not its text
	out, rc := f.run(t, nil)
	if rc != 0 {
		t.Fatalf("rc %d\n%s", rc, out)
	}
	before, after, ok := strings.Cut(out, "\nCOMMAND-2\n")
	for _, part := range []string{before, after} {
		for _, want := range []string{"advisory only: emu import's verify run decides", "session's network stays reachable",
			"emu import's run reaches emu's registry proxy and the policy's verify_allow hosts only"} {
			if !ok || !strings.Contains(part, want) {
				t.Errorf("%q missing around the command's output\n%s", want, out)
			}
		}
	}
}

// The clone gets the policy include paths from the working copy and the base as refs/remotes/origin/<base>, as the
// import's run gets them from the host.
func TestEmuVerifyAddsTheIncludePathsAndTheBase(t *testing.T) {
	f := newVerifyFixture(t, `cat inc/local.txt && git rev-parse -q --verify refs/remotes/origin/main`,
		map[string]string{VerifyIncludeFile: "inc/local.txt\x00missing\x00", VerifyBaseFile: "main"})
	writeFile(t, filepath.Join(f.repo, "inc", "local.txt"), "included\n", 0o644)
	head := f.git(t, "-C", f.repo, "rev-parse", "HEAD")
	f.git(t, "-C", f.repo, "update-ref", "refs/remotes/origin/main", head)
	out, rc := f.run(t, nil)
	if rc != 0 || !strings.Contains(out, "included\n"+head+"\n") || !strings.Contains(out, "include path missing is not in") {
		t.Errorf("rc %d\n%s", rc, out)
	}
}

// The clone gets the host's tags, as the import's run does, and none the agent made.
func TestEmuVerifyHasTheHostsTags(t *testing.T) {
	f := newVerifyFixture(t, `echo "tags=$(git tag | tr '\n' ' ')"; git describe`, nil)
	f.git(t, "-C", f.repo, "tag", "-a", "-m", "first", "v1")
	tag := f.git(t, "-C", f.repo, "rev-parse", "refs/tags/v1")
	writeFile(t, filepath.Join(f.repo, ".git", "emu-host-tags"), tag+" refs/tags/v1\n", 0o644)
	f.git(t, "-C", f.repo, "tag", "mine")
	if out, rc := f.run(t, nil); rc != 0 || !strings.Contains(out, "\ntags=v1 \nv1\n") {
		t.Errorf("rc %d, want the host's v1 alone\n%s", rc, out)
	}
}

// The clone has the submodules the host seeded. A commit the session made in one is not there, as in emu import's run.
func TestEmuVerifyHasTheSeededSubmodules(t *testing.T) {
	f := newVerifyFixture(t, `echo "lib=$(cat vendor/lib/lib.txt 2>/dev/null)"`, nil)
	lib := filepath.Join(f.work, "lib")
	f.git(t, "init", "-q", "-b", "main", lib)
	writeFile(t, filepath.Join(lib, "lib.txt"), "seeded\n", 0o644)
	f.git(t, "-C", lib, "add", "-A")
	f.git(t, "-C", lib, "commit", "-q", "-m", "lib")
	commit := f.git(t, "-C", lib, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(f.repo, ".gitmodules"), "[submodule \"lib\"]\n\tpath = vendor/lib\n\turl = x\n", 0o644)
	f.git(t, "-C", f.repo, "fetch", "-q", lib, "main")
	f.git(t, "-C", f.repo, "add", ".gitmodules")
	f.git(t, "-C", f.repo, "update-index", "--add", "--cacheinfo", "160000,"+commit+",vendor/lib")
	f.git(t, "-C", f.repo, "commit", "-q", "-m", "submodule")
	setUp := exec.Command("bash", "-c", SubmoduleFuncs+`emu_submodules HEAD /dev/null 1`)
	setUp.Dir = f.repo
	if out, err := setUp.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, rc := f.run(t, nil); rc != 0 || !strings.Contains(out, "lib=seeded\n") {
		t.Errorf("rc %d:\n%s", rc, out)
	}
	sub := filepath.Join(f.repo, "vendor", "lib")
	f.git(t, "-C", sub, "commit", "-q", "--allow-empty", "-m", "the session's")
	f.git(t, "-C", f.repo, "commit", "-qam", "point at it")
	if out, rc := f.run(t, nil); rc != 0 || !strings.Contains(out, "lib=\n") {
		t.Errorf("a commit of the session's: rc %d:\n%s", rc, out)
	}
}

// A clone whose history is cut (policy seed_depth) is verified too.
func TestEmuVerifyInACutClone(t *testing.T) {
	f := newVerifyFixture(t, `echo "commits=$(git rev-list --count HEAD)"`, nil)
	f.git(t, "-C", f.repo, "commit", "-q", "--allow-empty", "-m", "two")
	f.git(t, "-C", f.repo, "commit", "-q", "--allow-empty", "-m", "three")
	writeFile(t, filepath.Join(f.repo, ".git", "shallow"), f.git(t, "-C", f.repo, "rev-parse", "HEAD~1")+"\n", 0o644)
	if out, rc := f.run(t, nil); rc != 0 || !strings.Contains(out, "commits=2\n") {
		t.Errorf("rc %d:\n%s", rc, out)
	}
}

// One run at a time: a lock held by a live process refuses with 125 (could not start); one left by a process that is
// gone is taken over.
func TestEmuVerifyRunsOneAtATime(t *testing.T) {
	f := newVerifyFixture(t, "echo owner-ran", nil)
	lock := filepath.Join(f.work, ".emu-verify.lock")
	if err := os.Symlink(strconv.Itoa(os.Getpid()), lock); err != nil {
		t.Fatal(err)
	}
	if out, rc := f.run(t, nil); rc != 125 || !strings.Contains(out, "another emu-verify is running") || strings.Contains(out, "owner-ran") {
		t.Errorf("held lock: rc %d\n%s", rc, out)
	}
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(strconv.Itoa(gone.Process.Pid), lock); err != nil {
		t.Fatal(err)
	}
	if out, rc := f.run(t, nil); rc != 0 || !strings.Contains(out, "owner-ran") {
		t.Errorf("stale lock: rc %d\n%s", rc, out)
	}
}

// gone reports whether pid has ended within a few seconds.
func gone(pid int) bool {
	for range 50 {
		if syscall.Kill(pid, 0) != nil {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// The command stops at the staged time limit (D-191): a command still running then is ended with everything it
// started, the status is 124 and the output says so; a command that ends first, even just inside the limit, keeps its
// own status, and what it left running in the background is ended before the clone and the stop marker go.
func TestEmuVerifyStopsAtTheTimeLimit(t *testing.T) {
	for _, tc := range []struct {
		name, limit, tail string
		rc                int
		said              string
	}{
		{"past the limit", "2", "sleep 300", 124, "stopped at the time limit of 2s"},
		{"just inside the limit", "2", "sleep 1.5; exit 3", 3, "failed (exit 3)"},
		{"within the limit", "60", "exit 4", 4, "failed (exit 4)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "child.pid")
			f := newVerifyFixture(t, "sleep 300 & echo $! > "+pidFile+"; "+tc.tail, map[string]string{VerifyTimeoutFile: tc.limit})
			start := time.Now()
			out, rc := f.run(t, nil)
			if rc != tc.rc || !strings.Contains(out, tc.said) || time.Since(start) > 30*time.Second {
				t.Errorf("rc %d after %s, want %d saying %q\n%s", rc, time.Since(start), tc.rc, tc.said, out)
			}
			b, err := os.ReadFile(pidFile)
			pid, perr := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil || perr != nil {
				t.Fatalf("the command's background child: %v %v", err, perr)
			}
			if !gone(pid) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
				t.Errorf("the command's background child %d outlived emu-verify", pid)
			}
			for _, left := range []string{".emu-verify-repo", ".emu-verify.stopped"} {
				if _, err := os.Lstat(filepath.Join(f.work, left)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s was left behind: %v", left, err)
				}
			}
		})
	}
}

// Without the staged environment it does not start the command (125).
func TestEmuVerifyNeedsItsEnvironment(t *testing.T) {
	f := newVerifyFixture(t, "echo owner-ran", nil)
	if err := os.Remove(filepath.Join(f.ctx, VerifyEnvFile)); err != nil {
		t.Fatal(err)
	}
	if out, rc := f.run(t, nil); rc != 125 || strings.Contains(out, "owner-ran") {
		t.Errorf("rc %d\n%s", rc, out)
	}
}

// Without a staged time limit, or with one that is not a number of seconds, it does not start the command (125).
func TestEmuVerifyNeedsItsTimeLimit(t *testing.T) {
	for name, limit := range map[string]*string{"missing": nil, "not a number": new("30m"), "zero": new("0"), "empty": new("")} {
		f := newVerifyFixture(t, "echo owner-ran", nil)
		p := filepath.Join(f.ctx, VerifyTimeoutFile)
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		if limit != nil {
			writeFile(t, p, *limit, 0o444)
		}
		if out, rc := f.run(t, nil); rc != 125 || strings.Contains(out, "owner-ran") {
			t.Errorf("%s: rc %d\n%s", name, rc, out)
		}
	}
}
