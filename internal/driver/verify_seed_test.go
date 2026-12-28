package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
)

// seeded is job with the importer.VerifySeed of its repo's HEAD and base, in a temporary directory, and that directory.
func seeded(t *testing.T, job importer.VerifyJob) (importer.VerifyJob, string) {
	t.Helper()
	seed, err := importer.BuildVerifySeed(job.Repo, job.Base, func() (string, error) { return t.TempDir(), nil })
	if err != nil {
		t.Fatal(err)
	}
	job.Seed = seed
	return job, seed.Dir
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commitBlob commits a file of size bytes of text unique to name, so each commit adds a blob that does not delta away.
func commitBlob(t *testing.T, dir, name string, size int) {
	t.Helper()
	var b strings.Builder
	for i := 0; b.Len() < size; i++ {
		b.WriteString(name + " " + strconv.Itoa(i*7919%100003) + "\n")
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", name)
}

// A thin bundle holds the branch's own commits and names HEAD and the base as prerequisites: its size does not grow
// with the history behind them, and git is asked for one bundle per branch of the refs the job names, unchanged.
func TestVerifyBundleIsThin(t *testing.T) {
	host := t.TempDir()
	gitIn(t, host, "init", "-q", "-b", "main")
	for i := 0; i < 12; i++ {
		commitBlob(t, host, "hist"+strconv.Itoa(i), 200<<10)
	}
	var jobs []importer.VerifyJob
	for _, b := range []string{"a", "b", "c"} {
		gitIn(t, host, "checkout", "-q", "-b", b, "main")
		commitBlob(t, host, "work-"+b, 1<<10)
		gitIn(t, host, "update-ref", "refs/agent/s/"+b, "HEAD")
		j := importer.VerifyJob{Repo: host, Slug: repo.SlugFor(host), Ref: "refs/agent/s/" + b, Branch: b, Commit: gitIn(t, host, "rev-parse", "HEAD"), Base: "main"}
		jobs = append(jobs, j)
	}
	gitIn(t, host, "checkout", "-q", "main")
	jobs[0], _ = seeded(t, jobs[0])
	seed := jobs[0].Seed
	full := bundleSize(t, host, "bundle", "create", "-", "refs/agent/s/a", "refs/heads/main")
	for _, j := range jobs {
		j.Seed = seed
		args := verifyBundleArgs(j)
		want := []string{"bundle", "create", "-", j.Ref, "^" + gitIn(t, host, "rev-parse", "main")}
		if strings.Join(args, " ") != strings.Join(want, " ") {
			t.Errorf("bundle args = %q, want %q", args, want)
		}
		if !verifyBundleNeeded(j) {
			t.Errorf("%s: no bundle for a commit the seed lacks", j.Branch)
		}
		if got := bundleSize(t, host, args...); got > 64<<10 || got*20 > full {
			t.Errorf("%s: the bundle is %d bytes, the whole-history bundle %d: it should scale with the branch", j.Branch, got, full)
		}
	}
}

// An N-branch verify makes N bundles, one per job, each of the job's own ref with the seed's tip as a prerequisite, and
// none of the whole history.
func TestRunVerifyMakesOneThinBundlePerBranch(t *testing.T) {
	host := t.TempDir()
	gitIn(t, host, "init", "-q", "-b", "main")
	commitBlob(t, host, "base", 1<<10)
	var jobs []importer.VerifyJob
	for _, b := range []string{"a", "b", "c", "d"} {
		gitIn(t, host, "checkout", "-q", "-b", b, "main")
		commitBlob(t, host, "work-"+b, 1<<10)
		gitIn(t, host, "update-ref", "refs/agent/s/"+b, "HEAD")
		jobs = append(jobs, importer.VerifyJob{Repo: host, Slug: repo.SlugFor(host), Ref: "refs/agent/s/" + b, Branch: b, Commit: gitIn(t, host, "rev-parse", "HEAD"), Base: "main"})
	}
	gitIn(t, host, "checkout", "-q", "main")
	seed, _ := seeded(t, jobs[0])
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
	for _, j := range jobs {
		j.Seed = seed.Seed
		run := exec.Command("sh", "-c", "cat > /dev/null; echo emu-verify-started")
		if r := RunVerify(j, "local", "sh", run, func() error { return nil }); !r.Executed() || r.Exit != 0 {
			t.Fatalf("%s: %+v", j.Branch, r)
		}
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	tip := gitIn(t, host, "rev-parse", "main")
	var bundles []string
	for _, l := range strings.Split(string(data), "\n") {
		if strings.Contains(l, " bundle create ") {
			bundles = append(bundles, l)
		}
	}
	if len(bundles) != len(jobs) {
		t.Fatalf("%d bundles for %d branches:\n%s", len(bundles), len(jobs), data)
	}
	for i, j := range jobs {
		if !strings.HasSuffix(bundles[i], " bundle create - "+j.Ref+" ^"+tip) {
			t.Errorf("bundle %d = %q, want the ref %s with ^%s", i, bundles[i], j.Ref, tip)
		}
	}
}

func bundleSize(t *testing.T, host string, args ...string) int {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", host}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %q: %v", args, err)
	}
	return len(out)
}

// A commit already in the seed (a base commit, HEAD itself) is sent no bundle; git would refuse an empty one.
func TestVerifyBundleNotNeededForSeededCommit(t *testing.T) {
	host := t.TempDir()
	gitIn(t, host, "init", "-q", "-b", "main")
	commitBlob(t, host, "one", 1<<10)
	first := gitIn(t, host, "rev-parse", "HEAD")
	commitBlob(t, host, "two", 1<<10)
	job, _ := seeded(t, importer.VerifyJob{Repo: host, Ref: "refs/heads/main", Commit: first})
	if verifyBundleNeeded(job) {
		t.Error("a commit in HEAD's history is sent a bundle")
	}
}

// A host repo that is itself shallow gives a run the history it has.
func TestRunVerifyOfAShallowRepo(t *testing.T) {
	full, host := t.TempDir(), filepath.Join(t.TempDir(), "app")
	gitIn(t, full, "init", "-q", "-b", "main")
	for _, n := range []string{"one", "two", "three"} {
		commitBlob(t, full, n, 1<<10)
	}
	gitIn(t, full, "clone", "-q", "--depth", "2", "file://"+full, host)
	gitIn(t, host, "checkout", "-q", "-b", "feat")
	commitBlob(t, host, "work", 1<<10)
	gitIn(t, host, "update-ref", "refs/agent/s/feat", "HEAD")
	gitIn(t, host, "checkout", "-q", "main")
	job := localVerifyJob(t, `test -f work && test "$(git rev-list --count HEAD)" = 3 && git fsck`)
	job.Repo, job.Commit = host, gitIn(t, host, "rev-parse", "refs/agent/s/feat")
	if r := localVerify(t, job); !r.Executed() || r.Exit != 0 {
		t.Errorf("result = %+v", r)
	}
}

// The run is VerifyScript itself over a thin bundle: the branch's commit past HEAD arrives in the bundle, the history
// behind it from the seed, the base branch is set from the seed, and no other commit of the host is in the checkout.
func TestRunVerifyThinBundleSeesOnlyHeadAndBase(t *testing.T) {
	host := t.TempDir()
	gitIn(t, host, "init", "-q", "-b", "main")
	commitBlob(t, host, "base", 1<<10)
	gitIn(t, host, "checkout", "-q", "-b", "other")
	commitBlob(t, host, "other", 1<<10)
	gitIn(t, host, "tag", "other-1")
	otherSHA := gitIn(t, host, "rev-parse", "HEAD")
	gitIn(t, host, "update-ref", "refs/agent/s/other", "HEAD")
	gitIn(t, host, "checkout", "-q", "main")
	gitIn(t, host, "tag", "-a", "-m", "first", "v1")
	commitBlob(t, host, "head", 1<<10)
	gitIn(t, host, "tag", "feat") // the branch's own name
	gitIn(t, host, "checkout", "-q", "-b", "feat")
	commitBlob(t, host, "work", 1<<10)
	gitIn(t, host, "update-ref", "refs/agent/s/feat", "HEAD")
	gitIn(t, host, "checkout", "-q", "main")
	job := localVerifyJob(t, `test -f work && test -f head && test -f base && git rev-parse --verify -q origin/main^{commit}`+
		` && ! git cat-file -e `+otherSHA+` && test "$(git rev-list --count --all)" = 3`+
		` && test "$(git tag | tr "\n" " ")" = "feat v1 " && test "$(git symbolic-ref HEAD)" = refs/heads/feat && git describe`)
	job.Repo, job.Commit, job.Base = host, gitIn(t, host, "rev-parse", "refs/agent/s/feat"), "main"
	want := gitIn(t, host, "describe", "refs/agent/s/feat")
	if r := localVerify(t, job); !r.Executed() || r.Exit != 0 || !strings.HasSuffix(r.Output, want+"\n") {
		t.Errorf("result = %+v, want exit 0 and git describe's %s", r, want)
	}
}
