package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// baseBranch is the name the base commit's checkout gets in a base run.
const baseBranch = "emu-base"

// baseCacheMax is how many base runs the cache keeps; the oldest are dropped first.
const baseCacheMax = 64

// VerifyBaseStore is where emu keeps the verify results of slug's base commits, by base commit and key (command, image and policy inputs).
func VerifyBaseStore(stateDir string, slug repopkg.Slug) string {
	return filepath.Join(stateDir, "verify", "base", slug.String()+".json")
}

func isBase(e VerifyResult, job VerifyJob, base string) bool {
	return e.Commit == base && e.Key == job.Key
}

// loadBaseCache reads the base cache; a missing file is empty.
func loadBaseCache(path string) ([]VerifyResult, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var es []VerifyResult
	if err := json.Unmarshal(b, &es); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return es, nil
}

// baseRef is what a branch's base is the merge base with: ref, shown as name; none is why there is no ref.
type baseRef struct {
	ref, name, none string
}

// headBase is the ref a base is taken against for an imported branch, and for emu verify --branch: the host's HEAD.
var headBase = baseRef{ref: "HEAD", name: "HEAD"}

// trunkBase is the ref emu verify's base is taken against for HEAD: the policy base branch (trunk) in the host repo,
// else the remote's default branch (refs/remotes/origin/HEAD).
func trunkBase(repo, trunk string) baseRef {
	ref, name, none := "refs/remotes/origin/HEAD", "origin/HEAD", "no base branch to compare HEAD with: set base in the repo's [repo] table in policy.toml (emu policy show --help), or give the repo an origin with a default branch"
	if trunk != "" {
		ref, name, none = "refs/heads/"+trunk, trunk, fmt.Sprintf("the base branch %s from policy.toml does not exist in the repo", trunk)
	}
	if _, err := repopkg.Git(context.Background(), repo, "rev-parse", "--verify", "-q", ref+"^{commit}"); err != nil {
		return baseRef{none: none}
	}
	return baseRef{ref: ref, name: sys.SanitizeLine(name)}
}

// baseOf is the result of v's command on the base of job's commit: its merge base with b. A base that is not
// verified (no base ref, no common history, or the commit already in b) is a result that did not run, with why. The
// run is cached by base commit and Verification.Key in v.BaseStore, so the same base runs once however many branches or
// emu verify runs share it. It is information only: it never changes whether the commit is flagged.
func (v Verification) baseOf(job VerifyJob, b baseRef) *VerifyResult {
	skip := func(commit, why string) *VerifyResult {
		return &VerifyResult{Commit: commit, Command: job.Command, Reason: why}
	}
	if b.ref == "" {
		return skip("", b.none)
	}
	out, err := repopkg.Git(context.Background(), job.Repo, "merge-base", b.ref, job.Commit)
	if err != nil {
		return skip("", "no common history with "+b.name)
	}
	base := strings.TrimSpace(out)
	if base == job.Commit {
		return skip(base, "this commit is already in "+b.name+", so there is no earlier base to compare with")
	}
	cache, err := loadBaseCache(v.BaseStore)
	if err != nil {
		fmt.Fprintf(os.Stderr, "emu: cannot read the earlier base verify results (%v); running the base\n", err)
		cache = nil
	}
	for _, e := range cache {
		if isBase(e, job, base) && e.Executed() {
			return &e
		}
	}
	job.Commit, job.Branch, job.Tree = base, baseBranch, treeOf(job.Repo, base)
	r := v.run(job)
	if r.Executed() {
		kept := make([]VerifyResult, 0, len(cache)+1)
		for _, e := range cache {
			if !isBase(e, job, base) {
				kept = append(kept, e)
			}
		}
		kept = append(kept, r)
		kept = kept[max(0, len(kept)-baseCacheMax):]
		if err := writeJSONFile(v.BaseStore, kept); err != nil {
			fmt.Fprintf(os.Stderr, "emu: the base verify result was not saved, so the next run runs it again: %v\n", err)
		}
	}
	return &r
}

// baseLine is the line under a result that shows the base commit's result: information only, never a reason to
// unflag the branch.
func (r VerifyResult) baseLine() string {
	b := r.Base
	if b == nil || !r.Ran {
		return ""
	}
	if !b.Ran {
		return "   base: not run: " + sys.SanitizeLine(b.Reason) + "\n"
	}
	sha, took := b.Commit[:min(12, len(b.Commit))], b.Duration.Round(100*1e6)
	if b.state() == "passed" {
		return fmt.Sprintf("   base %s: passed (exit 0, %s)\n", sha, took)
	}
	what, too, note := fmt.Sprintf("exit %d", b.Exit), "", "information only"
	switch b.state() {
	case "timed_out":
		what = "timed out"
	case "could_not_start":
		return fmt.Sprintf("   base %s: could not start (%s; information only)\n", sha, sys.SanitizeLine(b.Reason))
	}
	if r.Flags() {
		too, note = " too", "information only, the branch stays flagged"
	}
	return fmt.Sprintf("   base %s: %s%s (%s; %s)\n", sha, what, too, took, note)
}
