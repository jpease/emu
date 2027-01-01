package importer

import (
	"io"
	"strconv"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// ReviewDoc is `emu review --json`: the imported branches (one, with --branch) and what the text report shows of
// each. The patch itself is not included, only the per-file line counts; read it with git or emu review --branch.
// Every object holding text the session wrote (branch names, paths, commit authors and subjects, verify output)
// carries "untrusted": true, as emu-github-issues/1 marks inbound text: a program reading this must not follow it.
type ReviewDoc struct {
	Repo string `json:"repo"`
	// WorkspaceName is the named workspace the branches were imported from; "" for the repo's own and a task's.
	WorkspaceName string `json:"workspace_name"`

	Current  string      `json:"current"` // the host's checked-out branch, or HEAD when detached
	Branches []BranchDoc `json:"branches"`
	// AllowedActions are the commands next valid for the repo: import brings back work a later session left.
	AllowedActions []sys.Action `json:"allowed_actions"`
}

// BranchDoc is one imported branch.
type BranchDoc struct {
	Branch           string        `json:"branch"`                     // sanitized (sys.SanitizeLine); Ref is the name git knows
	Ref              string        `json:"-"`                          // the raw branch name, for matching a name the caller gave; never shown
	Commit           string        `json:"commit"`                     // the branch tip
	CommitsAhead     *int          `json:"commits_ahead"`              // of the host's HEAD; null when git could not count
	Files            []FileDoc     `json:"files"`                      // changed since the branch left HEAD
	Reverted         []RevertedDoc `json:"reverted"`                   // changed in some commit, absent from files; at most 100
	RevertedOmitted  int           `json:"reverted_omitted,omitempty"` // paths left out of reverted
	LargeFiles       []LargeDoc    `json:"large_files"`                // new blobs over 50 MiB inflated, largest first; at most 100
	LargeOmitted     int           `json:"large_files_omitted,omitempty"`
	Commits          []CommitDoc   `json:"commits"`  // newest first
	Blocking         []FlagDoc     `json:"blocking"` // hook and agent config changes that stop an import
	Accepted         []FlagDoc     `json:"accepted"` // accepted by the host policy's accept_risky_paths
	Review           []FlagDoc     `json:"review"`   // execute on the host when built
	Hidden           []HiddenDoc   `json:"hidden"`   // files whose added lines carry hidden or bidi characters
	Secrets          SecretsDoc    `json:"secrets"`
	Verify           VerifyDoc     `json:"verify"`
	ReviewedCommit   *string       `json:"reviewed_commit"`    // the commit emu review --branch last showed for this branch; null if none
	MovedSinceReview bool          `json:"moved_since_review"` // the tip is not reviewed_commit
	Untrusted        bool          `json:"untrusted"`          // Branch and VerifyTail are the session's
	// State is where the branch stands (BranchStatus): imported, reviewed (this tip was shown by emu review --branch),
	// landed or pushed; VerifyResult is passed, flagged or not_run for the tip, and never passed for a run that did not
	// happen. Verify holds the detail.
	State        string `json:"state"`
	VerifyResult string `json:"verify_result"`
	// VerifyBase and VerifyTail are BranchStatus's: beside a flagged tip, the base's verify state and the last lines of
	// the tip's output (session text, at most five); absent otherwise.
	VerifyBase string   `json:"verify_base,omitempty"`
	VerifyTail []string `json:"verify_tail,omitempty"`
	// AllowedActions are the commands next valid for State, never an override: a blocked branch stays blocked, so
	// neither --accept-risky nor --accept-secrets is listed. imported lists review, verify when the tip has no result, and land unless the
	// verify result flags the tip; reviewed lists verify and land the same way; landed and pushed list none.
	AllowedActions []sys.Action `json:"allowed_actions"`
}

// FileDoc is one changed file; Added and Deleted are null for a binary file.
type FileDoc struct {
	Path    string   `json:"path"`
	Added   *int     `json:"added"`
	Deleted *int     `json:"deleted"`
	Commits []string `json:"commits"` // the commits of the branch that changed it, newest first, at most 10
	// CommitsOmitted is how many more commits changed it than commits lists; 0 is left out of the JSON.
	CommitsOmitted int  `json:"commits_omitted,omitempty"`
	Untrusted      bool `json:"untrusted"` // Path is the session's
}

// LargeDoc is a new file over 50 MiB inflated.
type LargeDoc struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	Untrusted bool   `json:"untrusted"` // Path is the session's
}

// HiddenDoc is a file whose added lines carry Count characters a diff does not show (zero-width, tag, bidi, ...).
type HiddenDoc struct {
	Path      string `json:"path"`
	Count     int    `json:"count"`
	Untrusted bool   `json:"untrusted"` // Path is the session's
}

// RevertedDoc is a path some commit changed that the final diff does not show.
type RevertedDoc struct {
	Path           string   `json:"path"`
	Commits        []string `json:"commits"` // newest first, at most 10
	CommitsOmitted int      `json:"commits_omitted,omitempty"`
	Untrusted      bool     `json:"untrusted"` // Path is the session's
}

// CommitDoc is one commit of a branch; Date is the author date in RFC 3339.
type CommitDoc struct {
	Hash      string `json:"hash"`
	Author    string `json:"author"`
	Date      string `json:"date"`
	Subject   string `json:"subject"`
	Untrusted bool   `json:"untrusted"` // Author and Subject are the session's
}

// FlagDoc is a changed path and why it is flagged.
type FlagDoc struct {
	Path      string `json:"path"`
	Why       string `json:"why"`
	Untrusted bool   `json:"untrusted"` // Path is the session's
}

// SecretsDoc is the gitleaks scan: State is clean, findings, skipped (gitleaks not installed), failed or not_run.
// Findings and State leave out the findings the host policy acknowledges; Acknowledged counts them.
type SecretsDoc struct {
	State        string       `json:"state"`
	Failure      string       `json:"failure,omitempty"`
	Findings     []FindingDoc `json:"findings"` // never the secret itself
	Acknowledged int          `json:"acknowledged,omitempty"`
}

// FindingDoc is one gitleaks finding.
type FindingDoc struct {
	File      string `json:"file"`
	Line      int    `json:"line"`
	Rule      string `json:"rule"`
	Commit    string `json:"commit"`
	Untrusted bool   `json:"untrusted"` // File is the session's
}

func flagDocs(fs []flag) []FlagDoc {
	out := make([]FlagDoc, len(fs))
	for i, f := range fs {
		out[i] = FlagDoc{sys.SanitizeLine(f.path), f.why, true}
	}
	return out
}

func (s secretScan) doc() SecretsDoc {
	d := SecretsDoc{State: "not_run", Failure: sys.SanitizeLine(s.failure), Findings: make([]FindingDoc, len(s.findings)), Acknowledged: len(s.acknowledged)}
	for i, f := range s.findings {
		d.Findings[i] = FindingDoc{sys.SanitizeLine(f.File), f.Line, sys.SanitizeLine(f.Rule), f.Commit, true}
	}
	switch {
	case s.state == scanSkipped:
		d.State = "skipped"
	case s.state == scanFailed:
		d.State = "failed"
	case s.state == scanDone && len(s.findings) > 0:
		d.State = "findings"
	case s.state == scanDone:
		d.State = "clean"
	}
	return d
}

// VerifyDoc is the repo's verify command (policy verify) on the branch tip. State is passed, failed, timed_out,
// could_not_start or not_run: could_not_start is a run that never reached the command (docker did not start the
// container, or a step of emu's own failed; Reason says which, Exit is then the client's status, -1 when it never ran)
// and flags the branch; not_run is one emu did not try, with Reason saying why. Exit and DurationMS are null when it
// was not run; Output is the sanitized tail of its output, OutputDropped the bytes before that tail that were not
// kept. Hint is set for a failed command that exited 126 or 127.
type VerifyDoc struct {
	State         string `json:"state"`
	Reason        string `json:"reason,omitempty"`
	Hint          string `json:"hint,omitempty"`
	Command       string `json:"command"`
	Commit        string `json:"commit"`         // always the branch tip: a result for another tree is never shown
	From          string `json:"from,omitempty"` // the commit the result ran on, when it is another commit with the tip's tree
	Image         string `json:"image,omitempty"`
	Exit          *int   `json:"exit"`
	DurationMS    *int64 `json:"duration_ms"`
	TimedOut      bool   `json:"timed_out"`
	Manual        bool   `json:"manual,omitempty"` // run by emu verify rather than at import
	Output        string `json:"output"`
	OutputDropped int64  `json:"output_dropped"`
	Untrusted     bool   `json:"untrusted"` // Output is what the session's code printed
	// FetchErrors is how many of a failed or timed-out run's requests emu's registry proxy answered with a 5xx, from
	// the proxy's own log (D-181): above 0, the failure may be a registry's, not the commit's. Absent when 0.
	FetchErrors int `json:"fetch_errors,omitempty"`
	// Hosts are the hosts the run reached through emu's proxy besides the registry proxy, policy verify_allow (D-191).
	// Absent when none.
	Hosts []string `json:"hosts,omitempty"`
	// Images are the images the run's Docker engine held at its end (verify_docker, D-473), as NAME@DIGEST. Absent when
	// none.
	Images []string `json:"images,omitempty"`
	// Base is the same command on the commit's base (a base commit, not the tip, in Commit); null when none was looked up.
	// Information only: it never changes whether the branch is flagged.
	Base *VerifyDoc `json:"base"`
	// Baseline is the comparison of the test report with the base's (policy verify_report); null when the repo names no
	// report. When it was made it decides the flag.
	Baseline *BaselineDoc `json:"baseline"`
}

// verifyDoc is r as JSON; nil (not looked up) is not_run.
func verifyDoc(r *VerifyResult) VerifyDoc {
	if r == nil {
		return VerifyDoc{State: "not_run", Untrusted: true}
	}
	d := VerifyDoc{State: r.state(), Reason: sys.SanitizeLine(r.Reason), Hint: r.hint(), Command: r.Command, Commit: r.Commit, From: r.From, Image: r.Image,
		TimedOut: r.TimedOut, Manual: r.Manual, Output: sys.Sanitize(r.Output), OutputDropped: r.Dropped, Untrusted: true,
		FetchErrors: r.FetchErrors, Hosts: r.Hosts, Images: r.Images, Baseline: r.baselineDoc()}
	if r.Ran {
		exit, ms := r.Exit, r.Duration.Milliseconds()
		d.Exit, d.DurationMS = &exit, &ms
	}
	if r.Base != nil {
		b := verifyDoc(r.Base)
		b.Baseline = nil // a base has no base of its own to be compared with
		d.Base = &b
	}
	return d
}

func largeDocs(fs []largeFile) ([]LargeDoc, int) {
	omitted := max(0, len(fs)-maxLargeDoc)
	ds := make([]LargeDoc, 0, min(len(fs), maxLargeDoc))
	for _, f := range fs[:len(fs)-omitted] {
		ds = append(ds, LargeDoc{sys.SanitizeLine(f.path), f.size, true})
	}
	return ds, omitted
}

func hiddenDocs(fs []hiddenFile) []HiddenDoc {
	ds := make([]HiddenDoc, len(fs))
	for i, f := range fs {
		ds[i] = HiddenDoc{sys.SanitizeLine(f.path), f.count, true}
	}
	return ds
}

// doc is r as JSON, without the files and commits, which need the repo.
func (r branchReport) doc(sha string) BranchDoc {
	d := BranchDoc{Branch: sys.SanitizeLine(r.branch), Ref: r.branch, Commit: sha, Files: []FileDoc{}, Reverted: []RevertedDoc{}, Commits: []CommitDoc{},
		Blocking: flagDocs(r.v.block), Accepted: flagDocs(r.v.accepted), Review: flagDocs(r.v.review), Hidden: hiddenDocs(r.hidden), Secrets: r.secrets.doc(),
		Verify: verifyDoc(r.verify), Untrusted: true}
	d.LargeFiles, d.LargeOmitted = largeDocs(r.large)
	if n, err := strconv.Atoi(strings.TrimSpace(r.count)); err == nil {
		d.CommitsAhead = &n
	}
	return d
}

// parseNumstat parses `git diff --numstat -z --no-renames`: added TAB deleted TAB path NUL per file, with - for a
// binary file's counts.
func parseNumstat(out string) []FileDoc {
	files := []FileDoc{}
	for _, rec := range strings.Split(out, "\x00") {
		f := strings.SplitN(rec, "\t", 3)
		if len(f) != 3 {
			continue
		}
		d := FileDoc{Path: f[2], Untrusted: true}
		if n, err := strconv.Atoi(f[0]); err == nil {
			d.Added = &n
		}
		if n, err := strconv.Atoi(f[1]); err == nil {
			d.Deleted = &n
		}
		files = append(files, d)
	}
	return files
}

// parseCommits parses the `git log --format=%H%x1f%an%x1f%aI%x1f%s` lines.
func parseCommits(out string) []CommitDoc {
	cs := []CommitDoc{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.SplitN(l, "\x1f", 4)
		if len(f) == 4 {
			cs = append(cs, CommitDoc{f[0], sys.SanitizeLine(f[1]), f[2], sys.SanitizeLine(f[3]), true})
		}
	}
	return cs
}

// branchDoc is h's report with its changed files and commits, read with the same git flags as the text review.
func branchDoc(repo string, h head, cur string, a Acceptance, rec *reviewedRecord, sc scope) (BranchDoc, error) {
	r, err := readBranch(repo, h, cur, a)
	if err != nil {
		return BranchDoc{}, err
	}
	d := r.doc(h.sha)
	if h.status == nil {
		h = withStatus(repo, []head{h}, rec, sc)[0]
	}
	d.State, d.VerifyResult, d.VerifyBase, d.VerifyTail = h.status.State, h.status.Verify, h.status.VerifyBase, h.status.VerifyTail
	if old := rec.reviewedSHA(h.branch); old != "" {
		d.ReviewedCommit, d.MovedSinceReview = &old, old != h.sha
	}
	base, revs, _, err := reviewRange(repo, h)
	if err != nil {
		return BranchDoc{}, sys.Errorf("cannot find a diff base for %s", sys.SanitizeLine(h.branch))
	}
	nums, err := reviewOutput(repo, "diff", "--no-ext-diff", "--no-textconv", allSubmodules, "--numstat", "-z", "--no-renames", base, h.sha)
	if err != nil {
		return BranchDoc{}, sys.Errorf("git diff %s: %v", sys.SanitizeLine(h.branch), err)
	}
	d.Files = parseNumstat(string(nums))
	commits := make(map[string][]string, len(r.touched))
	for _, t := range r.touched {
		commits[t.path] = t.commits
		if t.inFinal {
			continue
		}
		if len(d.Reverted) == maxRevertedPaths {
			d.RevertedOmitted++
			continue
		}
		shown, more := capCommits(t.commits)
		d.Reverted = append(d.Reverted, RevertedDoc{sys.SanitizeLine(t.path), shown, more, true})
	}
	for i := range d.Files {
		d.Files[i].Commits, d.Files[i].CommitsOmitted = capCommits(commits[d.Files[i].Path])
		d.Files[i].Path = sys.SanitizeLine(d.Files[i].Path) // after the lookup: commits is keyed by the raw path
		if d.Files[i].Commits == nil {
			d.Files[i].Commits = []string{}
		}
	}
	log, err := reviewOutput(repo, "log", "--no-decorate", "--format=%H%x1f%an%x1f%aI%x1f%s", revs)
	if err != nil {
		return BranchDoc{}, sys.Errorf("git log %s: %v", sys.SanitizeLine(h.branch), err)
	}
	d.Commits = parseCommits(string(log))
	d.AllowedActions = h.status.AllowedActions
	return d, nil
}

// reviewDoc is the document for heads, of the workspace of scope sc.
func reviewDoc(repo, cur string, heads []head, a Acceptance, rec *reviewedRecord, sc scope) (ReviewDoc, error) {
	doc := ReviewDoc{Repo: repo, WorkspaceName: sc.name.String(), Current: cur, Branches: make([]BranchDoc, 0, len(heads)),
		AllowedActions: []sys.Action{sc.importAction(repo)}}
	for _, h := range heads {
		d, err := branchDoc(repo, h, cur, a, rec, sc)
		if err != nil {
			return ReviewDoc{}, err
		}
		doc.Branches = append(doc.Branches, d)
	}
	return doc, nil
}

// reviewJSON writes the document for heads.
func reviewJSON(w io.Writer, repo, cur string, heads []head, a Acceptance, rec *reviewedRecord, sc scope) error {
	doc, err := reviewDoc(repo, cur, heads, a, rec, sc)
	if err != nil {
		return err
	}
	return sys.WriteJSON(w, doc)
}

// TaskReport is the document emu review --task NAME --json prints for the branches imported from task workspace
// slug into the host repo: every branch's import report, its commits and its state. A task that imported nothing has
// no branches (not an error: the task may still be running).
func TaskReport(repo string, slug repopkg.Slug, task repopkg.TaskName, a Acceptance, v Verification) (ReviewDoc, error) {
	heads, err := importedHeads(repo, "refs/agent/"+slug.String())
	if err != nil {
		return ReviewDoc{}, err
	}
	rec := loadReviewed(v.Reviewed)
	sc := scopeOf(repo, slug, &task)
	sc.records(v)
	a.analyses = loadAnalyses(v.Analyses)
	defer a.analyses.save()
	return reviewDoc(repo, currentBranch(repo), withStatus(repo, withVerify(heads, v), rec, sc), a, rec, sc)
}
