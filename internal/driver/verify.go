package driver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// VerifyTimeout is the wall clock one verify run's command gets on every backend that runs it, unless the repo's policy
// verify_timeout sets another (VerifyLimit, D-191), from VerifyTimeoutMin to VerifyTimeoutMax. RunVerify stops the run
// then; the backend's reap removes a run whose emu import is gone. It counts from the client's start, so on the macOS VM
// route the clone and boot before it are not part of it (DECISIONS D-186).
const VerifyTimeout = 30 * time.Minute

// The bounds of policy verify_timeout (D-191).
const (
	VerifyTimeoutMin = 5 * time.Minute
	VerifyTimeoutMax = 4 * time.Hour
)

// VerifyLimit is the time limit of job's command: its policy verify_timeout, else VerifyTimeout.
func VerifyLimit(job importer.VerifyJob) time.Duration {
	if job.Timeout > 0 {
		return job.Timeout
	}
	return VerifyTimeout
}

// VerifyHosts are job's policy verify_allow hosts (D-191), which the policy checked, as the proxy takes them; nil for
// none.
func VerifyHosts(job importer.VerifyJob) []proxy.Host {
	var out []proxy.Host
	for _, h := range job.Hosts {
		out = append(out, proxy.Host(h))
	}
	return out
}

// VerifyReach names what job's run reaches, for the line that announces it: emu's registry proxy, and through emu's
// proxy the policy's verify_allow hosts when it has any.
func VerifyReach(job importer.VerifyJob) string {
	if len(job.Hosts) == 0 {
		return "emu's registry proxy"
	}
	return "emu's registry proxy and, through emu's proxy, the policy's verify_allow hosts " + sys.SanitizeLine(strings.Join(job.Hosts, " "))
}

// verifyOutputCap is how many bytes of the end of a verify run's output are kept; the rest is counted and dropped.
const verifyOutputCap = 8 << 10

// VerifyScript runs as the agent user in the container a backend runs a verify job in, or on the macOS VM route in a
// throwaway clone of the golden with /work, /in and /seed moved to the guest's paths (DECISIONS D-186): it
// makes /work/repo with the history of the job's importer.VerifySeed, mounted read-only at /seed, as an alternate
// object store, cut where a shallow host repo's is (importer.VerifySeedCutsFile), fetches the one-ref thin bundle of the host repo that arrives on stdin (the ref's commits that are not
// in the seed; empty when there are none), checks out the imported commit in /work/repo under the branch's
// name, and runs the command there. $5, the ref the policy base branch is given (repo.BaseRefOf), is set to the commit
// the seed's base file names when set, and the host's tags on the seed's history are created from its tags file
// (importer.VerifySeedTagsFile). The submodules the seed holds are checked out as in a session's clone
// (importer.VerifySeedSubmodulesFile); one the commit moved elsewhere is an empty directory. What the host's policy adds to the checkout crosses beside the bundle: the include
// paths as /in/inc.tar, extracted over the checkout as a session's include copy is, and the siblings as read-only
// mounts. The host's Git LFS objects of the commit's tree cross the same way, as /in/lfs.tar (VerifyLFSTar), set up before the checkout (wsscript.LFSApply) so the
// checkout gives those files their content. A checkout that is not exactly the commit fails before the command starts.
//
// Standard output is the status channel and standard error is the output: the script moves fd 1 to fd 2 and keeps
// the container's stdout as fd 3, so everything emu's steps and the command print arrives as output. Only once every
// step has succeeded does it write VerifyStarted to fd 3, and it closes fd 3 before the exec, so the command never
// holds the channel. A host reading the status finds VerifyStarted if and only if the command was about to start;
// nothing the command prints or returns can add it, because the command only runs after it was written.
//
// When the repo's policy names a test report ($6, a path relative to the checkout; $7 is the most bytes to send, one
// more than importer.ReportMax), the command runs as a child with fd 3 closed instead of being exec'd, and once it
// has exited the script writes VerifyReportMark and the file's first $7 bytes to fd 3, if the file is a regular file
// and not a symlink. The report leaves on the status channel, not in the output, so no output can stand in for it; it
// is still content the command wrote, and the host treats it as that (importer.ReadReport). The script then exits
// with the command's status.
const VerifyScript = `set -eu
` + wsscript.SubmoduleFuncs + `
exec 3>&1 1>&2
ref=$1 branch=$2 commit=$3
cat > /work/emu-verify.bundle
git init -q /work/repo
cd /work/repo
echo /seed/objects > .git/objects/info/alternates
if [ -f /seed/cuts ]; then cat /seed/cuts > .git/shallow; fi
if [ -s /work/emu-verify.bundle ]; then git fetch -q --no-tags /work/emu-verify.bundle "$ref"; fi
rm -f /work/emu-verify.bundle
if [ -n "${5:-}" ]; then git update-ref "$5" "$(cat /seed/base)"; fi
if [ -f /seed/tags ]; then
  awk '{ print "create " $2 " " $1 }' /seed/tags | git update-ref --stdin || echo "emu: warning: the host's tags are missing from this checkout"
fi
if [ -f /in/lfs.tar ]; then LFS_TAR=/in/lfs.tar; fi
` + wsscript.LFSApply + `
git checkout -q -B "$branch" "$commit"
if [ -f /seed/submodules ]; then
  emu_submodules HEAD /seed/submodules 1 || echo "emu: warning: a submodule is missing from this checkout"
fi
if [ -f /in/inc.tar ]; then tar -xf /in/inc.tar -C /work/repo --no-same-owner; fi
echo emu-verify-started >&3
if [ -z "${6:-}" ]; then
  exec 3>&-
  exec bash -c "$4"
fi
status=0
bash -c "$4" 3>&- || status=$?
if [ -f "$6" ] && [ ! -L "$6" ]; then
  { echo emu-verify-report; head -c "$7" -- "$6"; } >&3 || true
fi
exit "$status"
`

// VerifyStarted is the line VerifyScript writes to the status channel (the container's stdout) when its own steps
// are done and the command is about to start.
const VerifyStarted = "emu-verify-started\n"

// VerifyReportMark is the line VerifyScript writes to the status channel before the report file's bytes, after the
// command has exited.
const VerifyReportMark = "emu-verify-report\n"

// VerifyIncludeTar is the name of the include copy in the directory a backend mounts at /in.
const VerifyIncludeTar = "inc.tar"

// VerifyLFSTar is the name of the Git LFS objects of the verified commit's tree (repo.StageLFSObjects) in the
// directory a backend mounts at /in.
const VerifyLFSTar = "lfs.tar"

// VerifyScriptArgs are VerifyScript's arguments for job: the ref, the branch, the commit, the command and the
// base branch's ref, refs/remotes/origin/<base> ("" for no base), the report path ("" for none) and how many bytes
// of it to send.
func VerifyScriptArgs(job importer.VerifyJob) []string {
	return []string{"emu", job.Ref, job.Branch, job.Commit, job.Command, repo.BaseRefOf(job.Base), job.Report.Path, strconv.Itoa(importer.ReportMax + 1)}
}

// bundleRepo is the repo job's bundle is made in: its BundleRepo when set, a combined verify's throwaway repo that names
// job.Ref, else its Repo (#234).
func bundleRepo(job importer.VerifyJob) string {
	if job.BundleRepo != "" {
		return job.BundleRepo
	}
	return job.Repo
}

// verifyBundleArgs are the arguments of the git command that makes job's bundle: the job's ref, thin, with the commits
// of the seed's tips as prerequisites, so it holds the commits of the branch and nothing else.
func verifyBundleArgs(job importer.VerifyJob) []string {
	args := []string{"bundle", "create", "-", job.Ref}
	for _, tip := range job.Seed.Tips {
		args = append(args, "^"+tip)
	}
	return args
}

// verifyBundleNeeded reports whether job's commit has commits the seed lacks. When it does not (a base commit, a
// manual run of HEAD), the bundle would be empty, which git refuses to make, and the run is sent none. A commit git
// cannot answer for gets a bundle, whose creation or the run's checkout then fails with git's own message.
func verifyBundleNeeded(job importer.VerifyJob) bool {
	if len(job.Seed.Tips) == 0 {
		return true
	}
	args := []string{"rev-list", "-n1", job.Commit}
	for _, tip := range job.Seed.Tips {
		args = append(args, "^"+tip)
	}
	out, err := repo.Git(context.Background(), bundleRepo(job), args...)
	return err != nil || strings.TrimSpace(out) != ""
}

// RunVerify runs job through run, a host process (what: "docker run") that runs VerifyScript inside the backend's
// boundary with VerifyScriptArgs, as RunVerifyClient does with job's VerifyLimit.
func RunVerify(job importer.VerifyJob, image, what string, run *exec.Cmd, stop func() error) importer.VerifyResult {
	return RunVerifyClient(job, image, what, VerifyLimit(job), func(stdin io.Reader, stdout, stderr io.Writer) error {
		run.Stdin, run.Stdout, run.Stderr = stdin, stdout, stderr
		return run.Run()
	}, stop)
}

// VerifyClient runs one verify job's VerifyScript inside a backend's boundary to its end: with stdin (the job's thin
// bundle; nil when none is sent), with stdout as the status channel and stderr as the output (see VerifyScript). An
// error with an exit status (an ExitCode method) is the client's exit; any other error is a client that failed.
type VerifyClient func(stdin io.Reader, stdout, stderr io.Writer) error

// RunVerifyClient runs job through run (what names the client: "docker run", "ssh"). It streams a thin bundle of
// job.Ref from the host repo into run's stdin (verifyBundleArgs; none when the seed holds the commit), keeps the last
// verifyOutputCap bytes of its output, and calls stop until it succeeds once limit has passed since the client
// started. Only git bundle runs on the host; it executes nothing from the repo, and it is killed after
// repo.GitTimeout like every host-side git command that works on a repo's data.
func RunVerifyClient(job importer.VerifyJob, image, what string, limit time.Duration, run VerifyClient, stop func() error) importer.VerifyResult {
	start := time.Now()
	out, status := &tailBuffer{limit: verifyOutputCap}, &statusBuffer{}
	var stdin *os.File
	var bundle *exec.Cmd
	var bundleCtx context.Context
	var bundleErr bytes.Buffer
	if verifyBundleNeeded(job) {
		var cancelBundle context.CancelFunc
		bundle, bundleCtx, cancelBundle = repo.GitBounded(bundleRepo(job), verifyBundleArgs(job)...)
		defer cancelBundle()
		bundle.Stderr = &bundleErr
		var err error
		if stdin, err = startBundle(bundle); err != nil {
			r := job.CouldNotStart(repo.Bounded(bundleCtx, err, "git bundle").Error(), -1)
			r.Image = image
			return r
		}
	}
	var timedOut atomic.Bool
	done := make(chan struct{})
	timer := time.AfterFunc(limit, func() {
		timedOut.Store(true)
		RetryUntil(done, time.Second, stop)
	})
	var runErr error
	if stdin != nil {
		runErr = run(stdin, status, out)
		_ = stdin.Close() // a bundle still writing gets EPIPE rather than blocking once the client is gone
	} else {
		runErr = run(nil, status, out)
	}
	took := time.Since(start)
	timer.Stop()
	close(done)
	if bundle != nil {
		if err := repo.Bounded(bundleCtx, bundle.Wait(), "git bundle"); err != nil && runErr != nil {
			why := strings.TrimSpace(bundleErr.String())
			if why == "" {
				why = err.Error()
			}
			_, _ = io.WriteString(out, "\n") // the command's output may have ended mid-line
			sys.Say(out, sys.ErrorLine, "git bundle of %s on the host failed: %s", job.Ref, why)
		}
	}
	r := verifyOutcome(job, image, what, runErr, status.started(), timedOut.Load(), took, out)
	if r.Executed() && !job.Report.IsZero() {
		data, found := status.report()
		r.Report = importer.ReadReport(job.Report, data, found)
	}
	return r
}

// tailBuffer keeps the last limit bytes written to it and counts the bytes it dropped before them.
type tailBuffer struct {
	limit   int
	buf     []byte
	dropped int64
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > t.limit {
		t.dropped += int64(len(p) - t.limit)
		p = p[len(p)-t.limit:]
	}
	if over := len(t.buf) + len(p) - t.limit; over > 0 {
		t.dropped += int64(over)
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	t.buf = append(t.buf, p...)
	return n, nil
}

// text is the kept output, sanitized: when bytes were dropped it starts after the first newline, so it never opens
// with a partial line or a split character.
func (t *tailBuffer) text() string {
	b := t.buf
	if t.dropped > 0 {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return sys.Sanitize(strings.ToValidUTF8(string(b), "?"))
}

// statusBuffer keeps the first bytes of the status channel (the container's stdout, see VerifyScript).
type statusBuffer struct{ buf []byte }

// statusCap bounds what is kept: VerifyStarted is the first thing on the channel, and after it comes at most the
// report mark and one byte more than importer.ReportMax of the report, which is how a larger file shows. Nothing later
// matters.
const statusCap = len(VerifyStarted) + len(VerifyReportMark) + importer.ReportMax + 1

func (s *statusBuffer) Write(p []byte) (int, error) {
	if room := statusCap - len(s.buf); room > 0 {
		s.buf = append(s.buf, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

// started reports whether VerifyScript got to the command.
func (s *statusBuffer) started() bool { return bytes.HasPrefix(s.buf, []byte(VerifyStarted)) }

// report is the report file's bytes as VerifyScript sent them after the command, and whether it sent a file at all. It
// is the command's own content: all the status channel promises is that these bytes did not come from its output.
func (s *statusBuffer) report() ([]byte, bool) {
	rest, ok := bytes.CutPrefix(s.buf, []byte(VerifyStarted))
	if !ok {
		return nil, false
	}
	return bytes.CutPrefix(rest, []byte(VerifyReportMark))
}

// verifyOutcome is the result of a verify run in image that ended with runErr after took, timedOut when emu stopped
// it, started when the status channel said emu's own steps finished (statusBuffer). The class comes from that status,
// the timer and the exit status, never from the output: a run whose steps did not finish is "could not start" (a
// client that never ran, docker's own 125, ssh's 255, a failed fetch or checkout) whatever it printed or exited with,
// and one whose steps did finish is passed, failed or timed out, an exit of 125, 126 or 127 included. The exit status
// and the output are kept as they were.
func verifyOutcome(job importer.VerifyJob, image, what string, runErr error, started, timedOut bool, took time.Duration, out *tailBuffer) importer.VerifyResult {
	var exit interface{ ExitCode() int }
	if runErr != nil && !errors.As(runErr, &exit) && started {
		return job.NotRun(what + " failed after the command started: " + runErr.Error())
	}
	r := importer.VerifyResult{Commit: job.Commit, Command: job.Command, Image: image, Ran: true, Duration: took,
		TimedOut: timedOut, Output: out.text(), Dropped: out.dropped}
	switch {
	case runErr != nil && exit == nil:
		r.NotStarted, r.Exit, r.Reason = true, -1, what+" failed: "+runErr.Error()
		return r
	case exit != nil:
		r.Exit = exit.ExitCode()
	}
	if !started {
		r.NotStarted = true
		how := fmt.Sprintf("%s exited with status %d", what, r.Exit)
		if timedOut {
			how = "emu stopped " + what + " at the time limit"
		}
		r.Reason = how + " before the verify command started: " + what + " did not start the run, or a step of emu's own (bundle, fetch, checkout, include copy) failed; the output says which"
	}
	return r
}

// startBundle starts bundle with its stdout on a pipe and returns the pipe's read end, the client's stdin, which the
// caller closes once the client has ended. The write end is closed here, so the client sees the end of the bundle
// when git exits.
func startBundle(bundle *exec.Cmd) (*os.File, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	bundle.Stdout = w
	err = bundle.Start()
	_ = w.Close()
	if err != nil {
		_ = r.Close()
		return nil, sys.Errorf("git bundle: %v", err)
	}
	return r, nil
}

// VerifyTry is the command that runs job again by hand: emu verify on the same branch of the same repo.
func VerifyTry(job importer.VerifyJob) string {
	own := repo.SlugAt(job.Repo)
	name, named := repo.NameOfSlug(job.Slug, own)
	if job.Slug != own && !named {
		return "emu verify --help" // a task's workspace: its emu verify needs the task's name, which the job lacks
	}
	try := "emu verify" + name.Flag()
	if branch, ok := strings.CutPrefix(job.Ref, "refs/agent/"+job.Slug.String()+"/"); ok {
		try += " --branch " + sys.ShellQuote(branch)
	}
	return try + " " + sys.ShellQuote(job.Repo)
}
