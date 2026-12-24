package importer

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// seedChecker is a Verifier that, as the verify container does, reads the job's seed as an alternate object store.
type seedChecker struct {
	t      *testing.T
	f      *fakeVerifier
	probe  string   // an empty repo to look the seed up from
	absent []string // commits the seed must not hold
	leaks  []string
}

func (s *seedChecker) Verify(ctx context.Context, j VerifyJob) VerifyResult {
	holds := func(sha string) bool {
		cmd := exec.Command("git", "-C", s.probe, "cat-file", "-e", sha+"^{commit}")
		cmd.Env = append(os.Environ(), "GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(j.Seed.Dir, "objects"))
		return cmd.Run() == nil
	}
	for _, tip := range j.Seed.Tips {
		if !holds(tip) {
			s.t.Errorf("the seed lacks its tip %s", tip)
		}
	}
	for _, sha := range s.absent {
		if holds(sha) {
			s.leaks = append(s.leaks, sha)
		}
	}
	return s.f.Verify(ctx, j)
}

// emu import's verify of N changed branches builds one seed, for HEAD's history, shares it between every job (the
// branch runs and the base runs), leaves each job's ref as it was, and removes the seed when it is done. The seed holds
// HEAD's history and not the commits of the imported branches.
func TestVerifyBranchesBuildOneSeed(t *testing.T) {
	host, agent := agentClone(t)
	useScanner(t, &fakeScanner{out: "[]"})
	var tips []string
	for _, b := range []string{"b1", "b2", "b3"} {
		gitT(t, agent, "checkout", "-q", "-b", b, "main")
		commitFile(t, agent, b+".txt", b+"\n")
		tips = append(tips, gitT(t, agent, "rev-parse", "HEAD"))
	}
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	hostHead := gitT(t, host, "rev-parse", "HEAD")

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "git.log")
	shim := "#!/bin/sh\necho \"$@\" >> '" + log + "'\nexec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	f := &fakeVerifier{}
	v := verification(t, f)
	probe := t.TempDir()
	gitT(t, probe, "init", "-q")
	chk := &seedChecker{t: t, f: f, probe: probe, absent: tips}
	v.Verifier = chk
	importWith(t, host, bundle, v)

	jobs := f.jobs
	if len(f.branchJobs()) < 3 || len(f.baseJobs()) == 0 {
		t.Fatalf("jobs = %+v", jobs)
	}
	dir := jobs[0].Seed.Dir
	for _, j := range jobs {
		if j.Seed.Dir == "" || j.Seed.Dir != dir || !slices.Equal(j.Seed.Tips, []string{hostHead}) {
			t.Errorf("%s job seed = %+v, want one shared seed of HEAD %s", j.Branch, j.Seed, hostHead)
		}
	}
	for i, b := range []string{"b1", "b2", "b3"} {
		found := false
		for _, j := range f.branchJobs() {
			found = found || (j.Branch == b && j.Ref == "refs/agent/s/"+b && j.Commit == tips[i])
		}
		if !found {
			t.Errorf("no job of ref refs/agent/s/%s at %s", b, tips[i])
		}
	}
	if len(chk.leaks) > 0 {
		t.Errorf("the seed holds commits of the imported branches: %v", chk.leaks)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the seed %s was not removed: %v", dir, err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), " pack-objects "); n != 1 {
		t.Errorf("%d pack-objects for %d branches, want one:\n%s", n, len(f.branchJobs()), data)
	}
}

// An import whose results are all kept from an earlier one runs no job and so builds no seed.
func TestVerifyBranchesBuildNoSeedWithoutJobs(t *testing.T) {
	host, _, bundle, _ := agentWork(t)
	f := &fakeVerifier{}
	v := verification(t, f)
	importWith(t, host, bundle, v)
	first := len(f.jobs)
	made := 0
	v.SeedDir = func() (string, error) { made++; return os.MkdirTemp("", "emu-verify-seed-") }
	importWith(t, host, bundle, v)
	if len(f.jobs) != first || made != 0 {
		t.Errorf("a second import with kept results ran %d more jobs and made %d seeds", len(f.jobs)-first, made)
	}
}

// Building the seed writes nothing in the host repo: git's own pack-objects given a destination writes a temporary
// pack in the repo's object directory and links it into place, which fails across volumes and leaves the temporary
// files behind. The repo's object directory is made read-only here, so any write into it (the cross-volume case's
// temporary pack included) fails the build. The seed is one pack and its index (and the reverse index git writes), all
// written in the seed.
func TestBuildVerifySeedLeavesTheRepoAlone(t *testing.T) {
	t.Parallel()
	host := t.TempDir()
	gitT(t, host, "init", "-q", "-b", "main")
	commitFile(t, host, "a.txt", "a\n")
	readOnlyDirs(t, filepath.Join(host, ".git", "objects"))
	seed, err := BuildVerifySeed(host, "", func() (string, error) { return t.TempDir(), nil })
	if err != nil {
		t.Fatalf("building the seed wrote into the repo's object directory: %v", err)
	}
	var names []string
	ents, err := os.ReadDir(filepath.Join(seed.Dir, "objects", "pack"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if ext := filepath.Ext(e.Name()); ext != ".rev" {
			names = append(names, ext)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{".idx", ".pack"}) {
		t.Errorf("the seed's pack directory holds %v, want one .idx and one .pack", names)
	}
}

// readOnlyDirs makes root and every directory under it read-only until the test ends.
func readOnlyDirs(t *testing.T, root string) {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, d := range dirs {
			_ = os.Chmod(d, 0o755)
		}
	})
}

// The seed holds the base branch's history and names its commit, even when HEAD is elsewhere.
func TestBuildVerifySeedHoldsBase(t *testing.T) {
	t.Parallel()
	host := t.TempDir()
	gitT(t, host, "init", "-q", "-b", "main")
	commitFile(t, host, "a.txt", "a\n")
	gitT(t, host, "checkout", "-q", "-b", "side")
	commitFile(t, host, "b.txt", "b\n")
	sideTip := gitT(t, host, "rev-parse", "HEAD")
	gitT(t, host, "checkout", "-q", "main")
	commitFile(t, host, "c.txt", "c\n")
	mainTip := gitT(t, host, "rev-parse", "HEAD")
	gitT(t, host, "checkout", "-q", "side")
	seed, err := BuildVerifySeed(host, "main", func() (string, error) { return t.TempDir(), nil })
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(seed.Tips, []string{sideTip, mainTip}) {
		t.Errorf("tips = %v, want HEAD %s and base %s", seed.Tips, sideTip, mainTip)
	}
	if got, _ := os.ReadFile(filepath.Join(seed.Dir, VerifySeedBaseFile)); strings.TrimSpace(string(got)) != mainTip {
		t.Errorf("base file = %q, want %s", got, mainTip)
	}
	for _, tip := range seed.Tips {
		cmd := exec.Command("git", "-C", host, "cat-file", "-e", tip)
		cmd.Env = append(os.Environ(), "GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(seed.Dir, "objects"))
		if err := cmd.Run(); err != nil {
			t.Errorf("tip %s: %v", tip, err)
		}
	}
	// A base branch the repo lacks is left out: the backend refuses the run for it with its own message.
	none, err := BuildVerifySeed(host, "nosuch", func() (string, error) { return t.TempDir(), nil })
	if _, serr := os.Stat(filepath.Join(none.Dir, VerifySeedBaseFile)); err != nil || !slices.Equal(none.Tips, []string{sideTip}) || !os.IsNotExist(serr) {
		t.Errorf("a missing base branch: %+v, %v, %v", none, err, serr)
	}
}
