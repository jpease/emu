package importer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/imageext"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/service"
	"github.com/jpease/emu/internal/siblings"
	"github.com/jpease/emu/internal/sys"
)

// VerifyJob is one run of a repo's verify command (policy verify) against one imported commit. The backend gets the
// commit from Ref in the host repo Repo; nothing of the repo runs on the host.
type VerifyJob struct {
	Repo   string // the host repo
	Slug   repopkg.Slug
	Ref    string // refs/agent/<slug>/<branch>, already written; it points at Commit
	Branch string // the imported branch, checked out under this name
	Commit string
	// BundleRepo is the repo the job's bundle is made in, where Ref names Commit; "" is Repo. emu land's combined verify
	// sets it to a throwaway repo that borrows Repo's objects, so the owner's repo never holds the ref (#234).
	BundleRepo string
	Tree       string        // Commit's tree, stored with the result, so a commit with the same tree finds it
	Command    string        // run with bash -c
	Image      imageext.Name // the repo's policy image; "" is the base image
	CPUs       string        // the repo's cpus and mem, as its sessions get them on this backend
	Mem        sys.Mem
	// What a session of the repo gets from host policy, all from the host's policy and files, never from the branch:
	Include  []repopkg.IncludePath // policy include, checked against the host repo; copied into the checkout
	Env      []string              // the [repo.env] table as NAME=value
	Siblings siblings.Plan         // policy siblings, checked on the host; mounted read-only beside the repo's root
	Base     string                // policy base: the host branch, present in the checkout as refs/remotes/origin/<base>; ""
	Shm      sys.Mem               // /dev/shm size; 0 is the backend's session default
	MinFree  sys.Size              // the repo's min_free, as its sessions get it; 0 for none
	Report   ReportSpec            // policy verify_report: the test report to take out of the container; zero for none
	Key      string                // Verification.Key: stored with the result, so a changed input runs again
	// Timeout is policy verify_timeout, the command's time limit; 0 is the backend's default (driver.VerifyLimit).
	Timeout time.Duration
	// Hosts is policy verify_allow: the hosts the run reaches through emu's proxy besides the registry proxy (D-191);
	// nil for none, so the run reaches the registry proxy alone.
	Hosts []string
	// Docker is policy verify_docker: the run gets a Docker engine of its own (D-473), whose memory is DockerMem (policy
	// docker_mem; 0 is Mem). Only the Linux VM route runs such a job; the others leave it unready (D-360).
	Docker    bool
	DockerMem sys.Mem
	// Services are policy services, which that engine runs before the command starts (D-747); nil without Docker. A run
	// with one that is not ready is not run: its result would say nothing about the commit.
	Services []service.Service
	// Seed is the history the run starts from, prepared once per import: the backend sends the commits of Ref that are
	// not in Seed.Tips, not the whole history. Zero for a run that is sent the whole history of Ref.
	Seed VerifySeed
}

// NotRun is the result of j when the backend does not run it, with why.
func (j VerifyJob) NotRun(reason string) VerifyResult {
	return VerifyResult{Commit: j.Commit, Command: j.Command, Reason: reason}
}

// CouldNotStart is the result of j when a run was tried and never reached the command: docker did not start the
// container, or one of emu's own steps (the bundle, the fetch, the checkout, the include copy) failed. It flags the
// branch like a failed run. exit is the client's exit status, -1 when it never ran; why is one line, and output is
// what the steps printed.
func (j VerifyJob) CouldNotStart(why string, exit int) VerifyResult {
	return VerifyResult{Commit: j.Commit, Command: j.Command, Ran: true, NotStarted: true, Reason: why, Exit: exit}
}

// Starting is the line a backend prints once it starts j's command, naming where it runs and what that reaches. A
// backend that returns NotRun never calls it, so the import never announces a run that does not happen.
func (j VerifyJob) Starting(where string) {
	sys.Info("verify %s: running on %s in %s", sys.SanitizeLine(j.Branch), j.Commit[:min(12, len(j.Commit))], where)
}

// Verifier runs verify jobs; every driver.Driver is one.
type Verifier interface {
	Verify(ctx context.Context, job VerifyJob) VerifyResult
}

// VerifyResult is one run of the verify command against Commit, or why it did not run (Ran false, Reason). It is
// stored by emu import and shown by emu review for the commit it names, or for another commit with the same Tree (an
// `emu land --apply` the owner committed, or a commit signed again): the command sees the checked-out tree, so the
// result is that tree's (From then names the commit it ran on). A run that was tried but never reached
// the command (NotStarted: docker did not start the container, or a step of emu's own failed) has Ran true, so it
// flags the branch; Reason says what stopped it and Output holds what the steps printed.
type VerifyResult struct {
	Commit     string        `json:"commit"`
	Tree       string        `json:"tree,omitempty"` // Commit's tree; "" in a result stored before trees were kept
	From       string        `json:"from,omitempty"` // the commit it ran on, when that is not Commit but has its tree
	Command    string        `json:"command"`
	Image      string        `json:"image,omitempty"` // the image it ran in
	Key        string        `json:"key,omitempty"`   // Verification.Key of the run: every input that changes it
	Ran        bool          `json:"ran"`
	NotStarted bool          `json:"not_started,omitempty"` // the command never started; set from emu's own status, never from output or exit status
	Reason     string        `json:"reason,omitempty"`
	Exit       int           `json:"exit"`
	Duration   time.Duration `json:"duration_ns"`
	TimedOut   bool          `json:"timed_out"`
	Output     string        `json:"output"`  // the sanitized tail of stdout and stderr
	Dropped    int64         `json:"dropped"` // bytes of output before the tail, not kept
	// FetchErrors is how many of the run's requests emu's registry proxy answered with a 5xx (an upstream that failed,
	// or a proxy too busy to fetch), counted from the proxy's own log, never from the output (D-181). Counted only for a
	// run that failed or timed out; 0 otherwise.
	FetchErrors int `json:"fetch_errors,omitempty"`
	// Hosts are the hosts the run reached through emu's proxy besides the registry proxy, policy verify_allow (D-191);
	// none for a run that reached the registry proxy alone.
	Hosts []string `json:"hosts,omitempty"`
	// Images are the images the run's Docker engine held at its end besides the session images emu put there, as
	// NAME@DIGEST, for a run with verify_docker (D-473): what it pulled, read from the engine once the command ended and
	// sanitized there. Tags resolve when the run pulls them, so the same commit can verify differently another day.
	// Branch code drives the engine, so the list is information, never a check.
	Images []string      `json:"images,omitempty"`
	Manual bool          `json:"manual,omitempty"` // run by emu verify, not by an import; an import never reuses it in place of a run
	Base   *VerifyResult `json:"base,omitempty"`   // the same command on the commit's base; information only unless Report compares them
	// Report is the test report the command left (policy verify_report): nil when the repo names none, else its tests or
	// why they are not usable. The only thing besides the exit status that Flags reads, and only to remove a failing
	// exit's flag or to flag a run that exited 0 (see baseline).
	Report *TestReport `json:"report,omitempty"`
}

// Flags reports whether the result flags its branch: the command failed or timed out, or it could not start. It never
// blocks an import. Nothing removes a flag but a comparison of the test report with the base's, made only when the
// policy names a report (verify_report): a run that finished, with a failing exit status, whose report shows no failure
// the base's does not have and no failing test of the base gone, is not flagged; one that exited 0 is flagged when
// that comparison finds a new failure or a failing test of the base gone. A run that timed out or could not start, and
// any run without a usable comparison, is flagged on its exit status alone (#253, DECISIONS D-148).
func (r VerifyResult) Flags() bool {
	if !r.Ran {
		return false
	}
	if r.NotStarted || r.TimedOut {
		return true
	}
	if c := r.baseline(); c.Made() {
		return c.Regressed()
	}
	return r.Exit != 0
}

// Executed reports whether the command itself ran to a result: what a later import may reuse, and what is worth
// comparing with a base. A run that could not start says nothing about the commit, so it runs again.
func (r VerifyResult) Executed() bool { return r.Ran && !r.NotStarted }

// fetchFailed reports whether r failed or timed out with a dependency fetch failing on the way (FetchErrors): it may
// say more about a registry than about the commit, so a later import runs it again rather than keep it. The flag
// stands either way.
func (r VerifyResult) fetchFailed() bool {
	s := r.state()
	return r.FetchErrors > 0 && (s == "failed" || s == "timed_out")
}

// reusable reports whether a later import, or a later base lookup, may keep r instead of running it again.
func (r VerifyResult) reusable() bool {
	return r.Executed() && !r.fetchFailed() && !r.Report.refusedLongName()
}

// fetchLine is the line shown under a failed or timed-out run whose dependency fetches failed; "" for any other.
func (r VerifyResult) fetchLine() string {
	if !r.fetchFailed() {
		return ""
	}
	return fmt.Sprintf("     dependency fetch failed (%d upstream errors): may not be a test failure\n     the next import runs it again\n", r.FetchErrors)
}

// state is r as `emu review --json` names it: not_run, could_not_start, timed_out, failed or passed. The class comes
// from emu's own status and the timer; the command's output never picks it, and its exit status only splits failed
// from passed.
func (r VerifyResult) state() string {
	switch {
	case !r.Ran:
		return "not_run"
	case r.NotStarted:
		return "could_not_start"
	case r.TimedOut:
		return "timed_out"
	case r.Exit != 0:
		return "failed"
	}
	return "passed"
}

// Outcome says how a flagged run ended, after its command's name, in text for the agent.
func (d VerifyDoc) Outcome() string {
	switch {
	case d.TimedOut:
		return "ran into its time limit"
	case d.Exit != nil && *d.Exit != 0:
		return fmt.Sprintf("exited %d", *d.Exit)
	}
	return "exited 0, but its test report shows a failure the base's does not"
}

// NotTheAgents says why a flagged run is not for the agent to fix: the command never started, or dependency fetches
// failed. "" for any other.
func (d VerifyDoc) NotTheAgents() string {
	switch {
	case d.State == "could_not_start":
		return "verify could not start"
	case d.FetchErrors > 0:
		return "dependency fetches failed during verify"
	}
	return ""
}

// hint is the one line shown with a command that exited 126 or 127: those statuses usually mean a program the command
// calls is missing or not executable, but any command can exit with them, so this is advice and the result is still
// failed. "" for any other result, and for a manual run, which is the reproduction the hint points at.
func (r VerifyResult) hint() string {
	if r.state() != "failed" || r.Manual || (r.Exit != 126 && r.Exit != 127) {
		return ""
	}
	return fmt.Sprintf("exit %d usually means a program the command calls is missing or not executable; `emu verify` runs it again to check", r.Exit)
}

// verifyTailLines is how many lines of the stored output the text reports show; --json carries all of it.
const verifyTailLines = 20

func (r VerifyResult) String() string { return r.render(verifyTailLines) }

// render is String with the last tailLines lines of the output.
func (r VerifyResult) render(tailLines int) string {
	return r.own(tailLines) + r.baseLine() + r.baselineText()
}

// own is render without the base's line.
func (r VerifyResult) own(tailLines int) string {
	if !r.Ran {
		return "   verify not run: " + sys.SanitizeLine(r.Reason) + "\n"
	}
	label, upper := "verify", "VERIFY"
	if r.Manual {
		label, upper = "verify (manual run)", "VERIFY (manual run)"
	}
	on := r.Commit[:min(12, len(r.Commit))]
	if r.From != "" {
		on = r.From[:min(12, len(r.From))] + " (same tree)"
	}
	what := fmt.Sprintf("`%s` on %s in %s", sys.SanitizeLine(r.Command), on, sys.SanitizeLine(r.Image))
	if len(r.Hosts) > 0 {
		what += ", also reaching " + sys.SanitizeLine(strings.Join(r.Hosts, " "))
	}
	if len(r.Images) > 0 {
		what += ", with Docker images " + sys.SanitizeLine(strings.Join(r.Images, " "))
	}
	took := r.Duration.Round(100 * time.Millisecond)
	switch r.state() {
	case "passed":
		if r.Flags() {
			return strings.Replace(fmt.Sprintf("   VERIFY FLAGGED (%s, exit 0, %s; its report differs from the base's: flagged, not blocked)\n", what, took), "VERIFY", upper, 1)
		}
		return fmt.Sprintf("   %s: passed (%s, exit 0, %s)\n", label, what, took)
	case "timed_out":
		return strings.Replace(fmt.Sprintf("   VERIFY TIMED OUT after %s (%s; flagged, not blocked)\n", took, what), "VERIFY", upper, 1) + r.fetchLine() + r.tail(tailLines)
	case "could_not_start":
		head := fmt.Sprintf("   VERIFY COULD NOT START (%s, %s; flagged, not blocked)\n     not a test failure, the command never ran: %s\n", what, took, sys.SanitizeLine(r.Reason))
		return strings.Replace(head, "VERIFY", upper, 1) + r.tail(tailLines)
	}
	if !r.Flags() {
		return fmt.Sprintf("   %s: failed with exit %d, not flagged (%s, %s; no new failure against the base)\n", label, r.Exit, what, took) + r.fetchLine() + r.tail(tailLines)
	}
	head := strings.Replace(fmt.Sprintf("   VERIFY FAILED (%s, exit %d, %s; flagged, not blocked)\n", what, r.Exit, took), "VERIFY", upper, 1)
	head += r.fetchLine()
	if h := r.hint(); h != "" {
		head += "     hint: " + h + "\n"
	}
	return head + r.tail(tailLines)
}

// tail is the last n lines of the output, indented, and fenced when stdout is read by a program.
func (r VerifyResult) tail(n int) string {
	out := strings.TrimRight(sys.Sanitize(r.Output), "\n")
	if out == "" {
		return "     (no output)\n"
	}
	lines := strings.Split(out, "\n")
	var b strings.Builder
	if len(lines) > n || r.Dropped > 0 {
		b.WriteString("     ... last output:\n")
		lines = lines[max(0, len(lines)-n):]
	}
	for _, l := range lines {
		b.WriteString("     | " + l + "\n")
	}
	return sys.OutputFence().Wrap("VERIFY OUTPUT", b.String())
}

// Verification is the repo's verify command for emu import and emu review, from the host policy only, and the file
// its results are kept in.
type Verification struct {
	Command     string        // policy verify; "" when the repo's table sets none
	Image       imageext.Name // policy image
	CPUs        string        // import only: the caps the backend gives the run
	Mem         sys.Mem
	MinFree     sys.Size
	Store       string                 // VerifyStore of the repo
	BaseStore   string                 // VerifyBaseStore of the repo: the base commit's results
	Combined    string                 // VerifyCombinedStore of the repo: the results of the trees emu land's series leave
	Trunk       string                 // policy base: the host branch emu verify takes HEAD's base from; "" when the repo's table sets none
	Landed      string                 // where the landed check of a branch tip is kept (workspace.LandedCachePath)
	Reviewed    string                 // where emu review --branch records the commit it showed (workspace.ReviewedRecordPath)
	Published   string                 // where emu land --push records the commit it pushed (workspace.PublishedRecordPath)
	Analyses    string                 // where the review analysis of a branch tip is kept (workspace.AnalysisCachePath)
	Verifier    Verifier               // import only: the backend the import exported from
	SeedDir     func() (string, error) // makes the empty directory a run's VerifySeed is built in; nil is a directory in os.TempDir
	ScratchRepo func() (string, error) // makes the empty directory emu land's combined verify builds its throwaway repo in; nil is a directory in os.TempDir
	Push        bool                   // the repo's policy sets push_remote and push_repo: the land step offered is emu land --push
	Task        string                 // import only: the task whose workspace this is, for the --task of the commands the report prints; "" for the repo's own
	Workspace   repopkg.WorkspaceName  // import only: the named workspace this is, for their --workspace
	// Resume is the command that resumes the workspace's latest conversation on text, "" when there is none to resume;
	// import of the repo's own workspace only.
	Resume func(text string) string

	// The inputs a session of the repo gets from host policy, as the policy states them (so emu review and emu import
	// agree on Key without the host checks below):
	IncludeRels []string      // policy include
	Env         []string      // [repo.env] as NAME=value, in name order
	SiblingRels []string      // policy siblings
	Shm         sys.Mem       // policy shm; 0 is the backend's default
	Report      ReportSpec    // policy verify_report
	Timeout     time.Duration // policy verify_timeout; 0 is the default (driver.VerifyTimeout)
	Hosts       []string      // policy verify_allow: what the run reaches through emu's proxy besides the registry proxy
	Docker      bool          // policy verify_docker: the run asks for a Docker engine (the Linux VM route only, D-360, D-470)
	DockerMem   sys.Mem       // policy docker_mem with verify_docker; 0 is Mem
	// Engine names the sources of the Docker engine a verify_docker run gets: the Linux image's asset digest (D-473);
	// "" without verify_docker.
	Engine string
	// Runtime is policy container_runtime, "" when unset. It is keyed on every host, though only a container uses it.
	Runtime string
	// Services are policy services with verify_docker; nil without it.
	Services []service.Service
	// Host-checked forms of the above, import and emu verify only (Trunk is the base). Unready, when set, is why they
	// could not be made: the run does not happen and says so.
	Include  []repopkg.IncludePath
	Siblings siblings.Plan
	Unready  string

	seed *verifySeed // set by verifyBranches and VerifyManualTo, which remove it when they end
}

// verifyNet names what a verify run's network reaches, in Key.
const verifyNet = "registry-proxy"

// Key is what identifies a run of v's command: the command, the image and every policy input of the run (include
// paths, env, siblings, base, shm, time limit, Docker, its engine and services), and what its network reaches, so a
// stored result is reused only while all of them are unchanged. It names inputs, not their contents: an edited vendor/
// with the same include key does not run again.
func (v Verification) Key() string {
	b, _ := json.Marshal(struct {
		Command, Image, Base   string
		Include, Env, Siblings []string
		Shm                    sys.Mem
		Report                 string `json:",omitempty"` // left out when unset, so a repo without verify_report keeps its stored results
		// Net is what the run reaches: the registry proxy since #15 (D-181), so a result stored from a network-less run
		// runs again once.
		Net string
		// Timeout and Hosts are verify_timeout and verify_allow (D-191), left out when unset like Report: a raised limit
		// runs a timed-out commit again, and a changed host list changes what the run reaches.
		Timeout time.Duration `json:",omitempty"`
		Hosts   []string      `json:",omitempty"`
		// Docker is verify_docker (D-360), left out when off like Report: a result stored without an engine is never
		// reused for a run that asks for one.
		Docker bool `json:",omitempty"`
		// Engine is the Docker engine's sources (D-473), left out without one: a result stored by another engine is
		// never reused.
		Engine string `json:",omitempty"`
		// Runtime is container_runtime (D-736), left out when unset like Report: a sandboxed kernel can change a result.
		Runtime string `json:",omitempty"`
		// Services are what the run finds running (D-747), left out without any.
		Services []service.Service `json:",omitempty"`
	}{v.Command, string(v.Image), v.Trunk, v.IncludeRels, v.Env, v.SiblingRels, v.Shm, v.Report.String(), verifyNet, v.Timeout, v.Hosts, v.Docker, v.Engine, v.Runtime, v.Services})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// verifyInterrupted is why a run ctx cut short, or never started, has no result.
const verifyInterrupted = "the import was interrupted; the next import runs it"

// run is v's backend's result for job, or the reason the policy inputs could not be made, with the key and tree stored.
// ctx ending makes it not run, whatever the backend returned: a killed client looks like a failing command.
func (v Verification) run(ctx context.Context, job VerifyJob) VerifyResult {
	r := job.NotRun(v.Unready)
	if ctx.Err() == nil && v.Unready == "" {
		stop := progressEvery(verifyProgress, func(elapsed time.Duration) {
			sys.Info("verify %s: still running (%s so far)", sys.SanitizeLine(job.Branch), elapsed.Round(time.Second))
		})
		if seed, err := v.seed.get(job.Repo, job.Base); err != nil {
			r = job.CouldNotStart("cannot prepare the history the verify run starts from: "+err.Error(), -1)
		} else {
			job.Seed = seed
			r = v.Verifier.Verify(ctx, job)
		}
		stop()
	}
	if ctx.Err() != nil {
		r = job.NotRun(verifyInterrupted)
	}
	r.Key, r.Tree = job.Key, job.Tree
	if r.Ran {
		r.Hosts = job.Hosts
	}
	return r
}

// verifyProgress is how often a running verify command says so on standard error: it can run for the whole
// VerifyTimeout, and a caller that sees nothing for that long cannot tell a hang from a slow test run.
var verifyProgress = time.Minute

// progressEvery calls say with the time since it began every interval until the returned stop is called.
func progressEvery(interval time.Duration, say func(elapsed time.Duration)) (stop func()) {
	done, finished := make(chan struct{}), make(chan struct{})
	start := time.Now()
	go func() {
		defer close(finished)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				say(time.Since(start))
			}
		}
	}()
	return func() { close(done); <-finished }
}

// job is the VerifyJob for commit of branch at ref in repo: the one place the policy's command, image and caps become
// a job, for emu import and emu verify alike, so both give the backend the same run.
func (v Verification) job(repo string, slug repopkg.Slug, ref, branch, commit string) VerifyJob {
	return VerifyJob{Repo: repo, Slug: slug, Ref: ref, Branch: branch, Commit: commit, Tree: treeOf(repo, commit), Command: v.Command,
		Image: v.Image, CPUs: v.CPUs, Mem: v.Mem, MinFree: v.MinFree, Include: v.Include, Env: v.Env, Siblings: v.Siblings, Base: v.Trunk, Shm: v.Shm,
		Report: v.Report, Key: v.Key(), Timeout: v.Timeout, Hosts: v.Hosts, Docker: v.Docker, DockerMem: v.DockerMem, Services: v.Services}
}

// treeOf is commit's tree in repo; "" when git cannot name it.
func treeOf(repo, commit string) string {
	out, err := reviewOutput(repo, "rev-parse", "--verify", "--quiet", commit+"^{tree}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// resultFor is the stored result for commit under key: the one that names commit, else one that ran to a result on
// another commit with the same tree, returned as commit's with From naming the commit it ran on. Of several such
// results the one of the lowest commit name is taken, so the choice does not depend on the store's order. A result
// carrying a test report (verify_report) is never taken for another commit: whether it flags comes from comparing
// that report with its own commit's base (baseline), and another commit with the same tree can have another base.
func resultFor(stored map[string]VerifyResult, commit, tree, key string) (VerifyResult, bool) {
	if r, ok := stored[commit]; ok && r.Key == key {
		return r, true
	}
	if tree == "" {
		return VerifyResult{}, false
	}
	var found VerifyResult
	ok := false
	for c, r := range stored {
		if r.Tree == tree && r.Key == key && r.Executed() && r.Report == nil && (!ok || c < found.Commit) {
			found, ok = r, true
		}
	}
	if !ok {
		return VerifyResult{}, false
	}
	if found.From == "" {
		found.From = found.Commit
	}
	found.Commit = commit
	return found, true
}

// VerifyStore is where emu import keeps the verify results of slug's imported branches.
func VerifyStore(stateDir string, slug repopkg.Slug) string {
	return filepath.Join(stateDir, "verify", slug.String()+".json")
}

// notConfigured is why a branch is not verified when the policy sets no verify command.
const notConfigured = "no verify command: the repo's [repo] table in policy.toml sets no verify key (emu verify --suggest proposes one)"

// loadVerifyResults reads a results file, by commit; a missing file is none.
func loadVerifyResults(path string) (map[string]VerifyResult, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]VerifyResult{}, nil
	}
	if err != nil {
		return nil, err
	}
	var rs []VerifyResult
	if err := json.Unmarshal(b, &rs); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := make(map[string]VerifyResult, len(rs))
	for _, r := range rs {
		out[r.Commit] = r
	}
	return out, nil
}

// saveVerifyResults replaces the results file with rs.
func saveVerifyResults(path string, rs []VerifyResult) error { return writeJSONFile(path, rs) }

// writeJSONFile replaces path with v as indented JSON, creating its directory.
func writeJSONFile(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteAtomic(path, append(b, '\n'), 0o600)
}

// verifyBranches runs v's command against each imported branch tip, after the refs are written, and returns the
// results in heads' order with the line that says where a result this import did not make comes from, "" for one it
// made; nothing when v has no command. A result
// is kept when the store holds a run with the same key (Key: command, image and policy inputs) on the same commit, or
// on a commit with the same tree (resultFor); its base result is run if it has none. Anything else (a moved branch
// with a new tree, a changed command, an earlier "not run") runs again. A run that does not happen replaces no result
// that ran for the same commit and key: that one stays, with its base. The store is then rewritten to hold exactly
// these results and those of the other branches under ns, so results for commits no branch points at any more are
// dropped. Once ctx ends, the runs still to do are not run.
func verifyBranches(ctx context.Context, repo string, slug repopkg.Slug, ns string, heads []head, v Verification) ([]VerifyResult, []string) {
	if v.Command == "" {
		return nil, nil
	}
	v.seed = newVerifySeed(v.SeedDir)
	defer v.seed.remove()
	out, notes := make([]VerifyResult, len(heads)), make([]string, len(heads))
	prev, err := loadVerifyResults(v.Store)
	if err != nil {
		sys.Warn("cannot read the earlier verify results (%v); running every branch", err)
		prev = map[string]VerifyResult{}
	}
	for i, h := range heads {
		job := v.job(repo, slug, ns+"/"+h.branch, h.branch, h.sha)
		out[i], notes[i] = v.headResult(ctx, job, prev)
		if out[i].Ran {
			prev[h.sha] = out[i]
		}
	}
	if err := saveVerifyResults(v.Store, append(slices.Clone(out), otherResults(repo, ns, heads, prev)...)); err != nil {
		sys.Warn("verify results not saved; emu review will not show them: %v", err)
	}
	return out, notes
}

// otherResults is the results in prev of the commits the refs under ns name besides heads: another route's branches.
func otherResults(repo, ns string, heads []head, prev map[string]VerifyResult) []VerifyResult {
	all, err := importedHeads(repo, ns)
	if err != nil {
		sys.Warn("%v; the verify results of its other branches are dropped", err)
		return nil
	}
	seen := map[string]bool{}
	for _, h := range heads {
		seen[h.sha] = true
	}
	var out []VerifyResult
	for _, h := range all {
		if r, ok := prev[h.sha]; ok && !seen[h.sha] {
			seen[h.sha] = true
			out = append(out, r)
		}
	}
	return out
}

// headResult is the result an import reports for job, with its base, and the note verifyBranches returns for it, from
// prev, the stored results by commit.
func (v Verification) headResult(ctx context.Context, job VerifyJob, prev map[string]VerifyResult) (VerifyResult, string) {
	r, ok := resultFor(prev, job.Commit, job.Tree, job.Key)
	note := ""
	if ok && r.reusable() && !r.Manual {
		note = "kept from an earlier import of this commit"
		if r.From != "" {
			note = "kept from an earlier import of a commit with the same tree"
		}
	} else {
		r = v.run(ctx, job)
		if old, ok := prev[job.Commit]; !r.Ran && ok && old.Ran && old.Key == job.Key {
			return old, "this import could not run verify: " + sys.SanitizeLine(r.Reason) + "; this is the earlier result"
		}
	}
	if r.Executed() && (r.Base == nil || !r.Base.reusable()) {
		r.Base = v.baseOf(ctx, job, headBase)
	}
	return r, note
}

// verifyText is import's verify summary: one block per branch, or one line when the policy sets no command.
func verifyText(heads []head, rs []VerifyResult, notes []string, v Verification) string {
	if v.Command == "" {
		return "verify not run on any branch: no verify key in policy.toml's [repo] table\n" + sys.TryLine("emu verify --suggest") + "\n"
	}
	var b strings.Builder
	reach := "network: emu's registry proxy only"
	if len(v.Hosts) > 0 {
		reach = "network: emu's registry proxy and " + sys.SanitizeLine(strings.Join(v.Hosts, " "))
	}
	if v.Timeout > 0 {
		reach += ", timeout " + sys.Timeout(v.Timeout).String()
	}
	fmt.Fprintf(&b, "Verify `%s` (%s; a verify failure flags a branch, never blocks it):\n", sys.SanitizeLine(v.Command), reach)
	for i, h := range heads {
		fmt.Fprintf(&b, "== %s\n%s", sys.SanitizeLine(h.branch), rs[i].String())
		if notes[i] != "" {
			b.WriteString("     (" + notes[i] + ")\n")
		}
	}
	b.WriteString(resumeLine(heads, rs, v))
	return b.String()
}

// resumeLine names the command that sends the first flagged result back to the agent; "" when nothing is flagged, a
// flag is not the agent's to fix, or there is no conversation to resume. A snapshot (IsSnapshot) is passed over: the
// export makes it again from what the session leaves. The agent runs emu-verify for the output, so the command holds
// no session text but the branch's name.
func resumeLine(heads []head, rs []VerifyResult, v Verification) string {
	if v.Resume == nil {
		return ""
	}
	text := ""
	for i := range rs {
		if !rs[i].Flags() || IsSnapshot(heads[i].branch) {
			continue
		}
		d := verifyDoc(&rs[i])
		if d.NotTheAgents() != "" {
			return ""
		}
		if text == "" {
			_, branch := SplitRoute(heads[i].branch)
			text = fmt.Sprintf("The import gate failed on your branch %s: `%s` %s. Run $EMU_CONTEXT/emu-verify to see the failure, fix it and commit.",
				sys.SanitizeLine(branch), sys.SanitizeLine(v.Command), d.Outcome())
		}
	}
	if text == "" {
		return ""
	}
	command := v.Resume(text)
	if command == "" {
		return ""
	}
	return "to send the failure back to the agent:\n" + sys.TryLine(command) + "\n"
}

// withVerify gives each head the result review shows for its tip: the stored run of v's command on exactly that
// commit or on one with the same tree (resultFor), else why there is none. A result for another tree (the branch
// moved) or another command is never shown.
func withVerify(heads []head, v Verification) []head {
	out := make([]head, len(heads))
	var stored map[string]VerifyResult
	var err error
	if v.Command != "" {
		stored, err = loadVerifyResults(v.Store)
	}
	for i, h := range heads {
		r := VerifyResult{Commit: h.sha, Command: v.Command}
		switch s, ok := resultFor(stored, h.sha, h.tree, v.Key()); {
		case v.Command == "":
			r.Reason = notConfigured
		case err != nil:
			r.Reason = "cannot read the verify results: " + err.Error()
		case ok:
			r = s
		default:
			r.Reason = fmt.Sprintf("no result for %s with the current verify command, image and inputs; emu import runs it when it imports this commit",
				h.sha[:min(12, len(h.sha))])
		}
		h.verify = &r
		out[i] = h
	}
	return out
}
