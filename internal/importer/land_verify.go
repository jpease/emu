package importer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
)

// combinedBranch is the name the combined tree's checkout gets in its verify run.
const combinedBranch = "emu-combined"

// combinedRefs is the ref that names a series' stand-in in its throwaway repo (combinedRepo) while its run reads it: a
// backend sends a run its commits as a bundle of the job's ref (git bundle records refs, never a bare commit), and the
// stand-in has no ref of its own (D-532). The ref is in the throwaway repo, never the owner's (#234).
const combinedRefs = "refs/emu/verify/"

// VerifyCombinedStore is where emu land keeps the verify results of the trees its series leave, by tree and
// Verification.Key, the latest baseCacheMax of them.
func VerifyCombinedStore(stateDir string, slug repopkg.Slug) string {
	return filepath.Join(stateDir, "verify", "combined", slug.String()+".json")
}

// VerifyCombined runs v's command on the tree p's series leaves, and sets the result in p.CombinedVerify and in the
// confirmation (ConfirmSeries.Verify); nothing for a single landing. slug is the repo's own workspace's, whose v it is.
// The run is import's (Verification.job: the same command, image, policy inputs, key and time limit, through the same
// backend) on p.Combined, a stand-in with that tree, and the base beside it is the same command on the checked-out
// branch's tip p.Head (baseOf, cached as every base is). A result for the same tree and key in v.Combined is kept
// without a run, its base looked up again when the checked-out tip moved. Like a branch's, the result flags and never
// blocks (D-531). It runs outside the import lock: Land checks each step's tree again under it.
func VerifyCombined(p *LandPlan, slug repopkg.Slug, v Verification) {
	if len(p.Steps) < 2 {
		return
	}
	r := combinedResult(*p, slug, v)
	c := confirmVerify(&r)
	p.CombinedVerify, p.Confirmation.Untrusted.Verify = &r, &c
}

// combinedResult is VerifyCombined's result for p: kept from v.Combined when it holds one for the tree and key whose
// base is the checked-out tip, else run (or kept, with its base run again) and kept when it may be reused.
func combinedResult(p LandPlan, slug repopkg.Slug, v Verification) VerifyResult {
	tree := p.Confirmation.Tree
	if v.Command == "" {
		return VerifyResult{Commit: p.Combined, Tree: tree, Reason: notConfigured}
	}
	cache, err := loadBaseCache(v.Combined)
	if err != nil {
		fmt.Fprintf(os.Stderr, "emu: cannot read the earlier combined verify results (%v); running the combined tree\n", err)
		cache = nil
	}
	key := v.Key()
	same := func(e VerifyResult) bool { return e.Tree == tree && e.Key == key }
	var kept *VerifyResult
	for _, e := range cache {
		if same(e) && e.reusable() {
			kept = &e
		}
	}
	if kept != nil && kept.Base != nil && kept.Base.Commit == p.Head && kept.Base.reusable() {
		return asCombined(*kept, p.Combined)
	}
	r := v.runCombined(p, slug, kept)
	if kept == nil && r.reusable() {
		if err := cacheResult(v.Combined, cache, r, same); err != nil {
			fmt.Fprintf(os.Stderr, "emu: the combined verify result was not saved, so the next emu land runs it again: %v\n", err)
		}
	}
	return r
}

// runCombined runs v's command on p.Combined, or takes kept for it when set, and the base beside it. The run's bundle
// is made in a throwaway repo (combinedRepo) that names p.Combined under combinedRefs, so the owner's repo never holds
// the ref, and a run killed partway leaves nothing in it (#234).
func (v Verification) runCombined(p LandPlan, slug repopkg.Slug, kept *VerifyResult) VerifyResult {
	repo := p.Steps[0].Target.Root
	scratch, err := newCombinedRepo(repo, v.ScratchRepo, p.Combined)
	if err != nil {
		return VerifyResult{Commit: p.Combined, Tree: p.Confirmation.Tree, Command: v.Command, Key: v.Key(),
			Reason: "cannot make the throwaway repo the combined tree's stand-in is bundled from: " + err.Error()}
	}
	defer scratch.remove()
	v.seed = newVerifySeed(v.SeedDir)
	defer v.seed.remove()
	job := v.job(repo, slug, combinedRefs+p.Combined, combinedBranch, p.Combined)
	job.BundleRepo = scratch.dir
	var r VerifyResult
	if kept != nil {
		r = asCombined(*kept, p.Combined)
	} else {
		r = v.run(job)
	}
	if r.Executed() {
		r.Base = v.baseOf(job, headBase)
	}
	return r
}

// combinedRepo is the throwaway repo a combined verify run bundles its stand-in from: a bare repo whose object store
// borrows the host repo's through an alternate, with combinedRefs naming the stand-in (#234). It is made per run in a
// directory from mkdir and removed when the run ends; a killed run leaves it in that directory, where emu's temp sweep
// removes it once the process is gone (config.SweepTemp, run by emu run and emu import).
type combinedRepo struct{ dir string }

// newCombinedRepo makes the throwaway repo for commit, a commit of host's object store, in mkdir's directory (nil is a
// directory in os.TempDir). On an error nothing is left behind.
func newCombinedRepo(host string, mkdir func() (string, error), commit string) (combinedRepo, error) {
	if mkdir == nil {
		mkdir = func() (string, error) { return os.MkdirTemp("", "emu-verify-repo-") }
	}
	dir, err := mkdir()
	if err != nil {
		return combinedRepo{}, err
	}
	r := combinedRepo{dir: dir}
	ctx := context.Background()
	objects, err := repopkg.Git(ctx, host, "rev-parse", "--git-path", "objects")
	if err == nil {
		_, err = repopkg.Git(ctx, dir, "init", "-q", "--bare")
	}
	if err == nil {
		objects = strings.TrimSpace(objects)
		if !filepath.IsAbs(objects) {
			objects = filepath.Join(host, objects)
		}
		err = os.WriteFile(filepath.Join(dir, "objects", "info", "alternates"), []byte(objects+"\n"), 0o600)
	}
	if err == nil {
		err = updateRefs(dir, "create "+combinedRefs+commit+" "+commit+"\n")
	}
	if err != nil {
		r.remove()
		return combinedRepo{}, err
	}
	return r, nil
}

// remove deletes the throwaway repo.
func (r combinedRepo) remove() {
	if r.dir != "" {
		_ = os.RemoveAll(r.dir)
	}
}

// asCombined is a kept result r as the result of stand-in, which has its tree: From names the commit it ran on, as
// resultFor names one.
func asCombined(r VerifyResult, standIn string) VerifyResult {
	if r.From == "" && r.Commit != standIn {
		r.From = r.Commit
	}
	r.Commit = standIn
	return r
}
