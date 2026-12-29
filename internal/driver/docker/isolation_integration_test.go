//go:build integration

package docker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	repopkg "github.com/jpease/emu/internal/repo"
)

func slugString(repo string) (string, error) {
	s, err := repopkg.SlugOf(repopkg.Path{Root: repo})
	return s.String(), err
}

// A session on one repo must not change what a session on another repo works on or runs. Containers: each repo has
// its own workspace and HOME volume, and the agent CLIs on the read-only root come before anything HOME puts on PATH.
func TestContainerStateIsolatedPerRepo(t *testing.T) {
	needContainerRoute(t)
	a, b := newRepo(t, "go.mod"), newRepo(t, "go.mod")
	plant := `
echo planted > ~/planted
mkdir -p ~/.npm-global/bin && printf '#!/bin/sh\necho HIJACKED\n' > ~/.npm-global/bin/claude && chmod +x ~/.npm-global/bin/claude
if touch "$(readlink -f /usr/local/bin/claude)" 2>/dev/null; then echo cli=writable; else echo cli=readonly; fi`
	r := run(t, a, "run", "--timeout", "5m", "shell", "--", "bash", "-c", plant)
	if got := line(r.out, "cli="); r.rc != 0 || got != "readonly" {
		t.Fatalf("rc=%d cli=%s\n%s", r.rc, got, r.out)
	}
	r = run(t, a, "run", "--timeout", "5m", "shell", "--", "bash", "-c", `echo "claude=$(command -v claude)"`)
	if got := line(r.out, "claude="); got != "/usr/local/bin/claude" {
		t.Errorf("a claude planted in HOME shadows the image's: %q (rebuild the image: emu build refresh)\n%s", got, r.out)
	}
	r = run(t, b, "run", "--timeout", "5m", "shell", "--", "bash", "-c",
		`if [ -e ~/planted ] || [ -e ~/.npm-global/bin/claude ]; then echo home=shared; else echo home=own; fi`)
	if got := line(r.out, "home="); got != "own" {
		t.Errorf("repo B's session sees repo A's HOME: %q\n%s", got, r.out)
	}
}

// emu run --uncommitted gives a session the uncommitted changes of tracked files, and nothing git does not track. The
// import has the session's commit alone, and the host's changes stay as they were. A staged credential file stops the
// run.
func TestContainerSeedsUncommittedChanges(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	for f, body := range map[string]string{"go.mod": "edited\n", "untracked": "x\n", ".env": "K=v\n"} {
		if err := os.WriteFile(filepath.Join(repo, f), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, repo, "add", ".env")
	if r := run(t, repo, "run", "--uncommitted", "--timeout", "5m", "shell", "--", "true"); r.rc == 0 || !strings.Contains(r.out, ".env") {
		t.Fatalf("a staged .env: rc=%d\n%s", r.rc, r.out)
	}
	gitIn(t, repo, "rm", "-q", "--cached", ".env")
	r := run(t, repo, "run", "--uncommitted", "--timeout", "5m", "shell", "--", "bash", "-c",
		`echo "mod=$(cat go.mod)"; echo "files=$(ls -A | grep -v '^.git$' | tr '\n' ' ')"; echo work > work.txt; git add -A; git commit -qm "from the session"`)
	if mod, files := line(r.out, "mod="), line(r.out, "files="); r.rc != 0 || mod != "edited" || files != "go.mod" {
		t.Fatalf("rc=%d go.mod=%q files=%q\n%s", r.rc, mod, files, r.out)
	}
	if r = run(t, repo, "import"); r.rc != 0 {
		t.Fatalf("import: rc=%d\n%s", r.rc, r.out)
	}
	slug, err := slugString(repo)
	if err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, repo, "diff", "--name-only", "HEAD", "refs/agent/"+slug+"/main"); got != "work.txt" {
		t.Errorf("imported changes = %q, want work.txt alone", got)
	}
	if got := gitIn(t, repo, "status", "--porcelain", "--untracked-files=no"); got != "M go.mod" {
		t.Errorf("host status = %q", got)
	}
	checkNothingToLose(t, repo)
}

// A session has the submodule's files at the recorded commit, and emu rm needs no --force while they are untouched.
func TestContainerSeedsSubmodules(t *testing.T) {
	needContainerRoute(t)
	repo, lib := newRepo(t, "go.mod"), t.TempDir()
	gitIn(t, lib, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(lib, "lib.txt"), []byte("lib\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, lib, "add", "-A")
	gitIn(t, lib, "commit", "-qm", "lib")
	gitIn(t, repo, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", lib, "vendor/lib")
	gitIn(t, repo, "commit", "-qm", "submodule")
	r := run(t, repo, "run", "--timeout", "5m", "shell", "--", "bash", "-c",
		`echo "lib=$(cat vendor/lib/lib.txt)"; echo "at=$(git -C vendor/lib rev-parse HEAD)"; echo "remotes=$(git -C vendor/lib remote)"; if echo x >> vendor/lib/lib.txt; then echo write=yes; else echo write=no; fi`)
	if r.rc != 0 || line(r.out, "lib=") != "lib" || line(r.out, "at=") != gitIn(t, lib, "rev-parse", "HEAD") || line(r.out, "remotes=") != "" || line(r.out, "write=") != "no" {
		t.Fatalf("rc=%d\n%s", r.rc, r.out)
	}
	checkNothingToLose(t, repo)
}

// checkNothingToLose checks that emu rm names no unimported work in repo's workspace: without a terminal it stops only
// at its question.
func checkNothingToLose(t *testing.T, repo string) {
	t.Helper()
	r := run(t, repo, "rm")
	if r.rc == 0 || !strings.Contains(r.out, "needs a confirmation") || strings.Contains(r.out, "holds") {
		t.Errorf("emu rm: rc=%d, want its question alone\n%s", r.rc, r.out)
	}
}

// With the policy's seed_depth a session has that many commits, and its work imports.
func TestContainerSeedDepth(t *testing.T) {
	needContainerRoute(t)
	repo, cfg := newRepo(t, "go.mod"), t.TempDir()
	for _, m := range []string{"two", "three", "four"} {
		gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", m)
	}
	if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), []byte("[repo."+strconv.Quote(repo)+"]\nseed_depth = 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMU_CONFIG", cfg)
	r := run(t, repo, "run", "--timeout", "5m", "shell", "--", "bash", "-c",
		`echo "commits=$(git rev-list --count HEAD)"; echo work > work.txt; git add -A; git commit -qm work`)
	if got := line(r.out, "commits="); r.rc != 0 || got != "2" {
		t.Fatalf("rc=%d commits=%s\n%s", r.rc, got, r.out)
	}
	if r = run(t, repo, "import"); r.rc != 0 {
		t.Fatalf("import: rc=%d\n%s", r.rc, r.out)
	}
	slug, err := slugString(repo)
	if err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, repo, "rev-list", "--count", "refs/agent/"+slug+"/main"); got != "5" {
		t.Errorf("the imported branch has %s commits, want the session's on the repo's four", got)
	}
}

// Two sessions on one repo run at once, one in a named workspace (D-725): each sees its own clone and HOME, and their
// commits import to distinct refs. emu rm of one leaves the other's volumes.
func TestContainerSecondWorkspace(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	t.Cleanup(func() { run(t, repo, "rm", "--force", "--workspace", "two") })
	stop := startSession(t, repo) // it leaves ./live-marker in its own clone
	r := run(t, repo, "run", "--workspace", "two", "--mem", "1g", "--timeout", "5m", "shell", "--", "bash", "-c",
		`if [ -e live-marker ]; then echo clone=shared; else echo clone=own; fi; echo two > two.txt; git add -A; git commit -qm "from two"`)
	if got := line(r.out, "clone="); r.rc != 0 || got != "own" {
		t.Fatalf("the second session: rc=%d clone=%s\n%s", r.rc, got, r.out)
	}
	stop()
	if r = run(t, repo, "run", "--timeout", "5m", "shell", "--", "bash", "-c", `git add -A; git commit -qm "from own"`); r.rc != 0 {
		t.Fatalf("rc=%d\n%s", r.rc, r.out)
	}
	own, err := repopkg.SlugOf(repopkg.Path{Root: repo})
	if err != nil {
		t.Fatal(err)
	}
	name, err := repopkg.ParseWorkspaceName("two")
	if err != nil {
		t.Fatal(err)
	}
	two := repopkg.NamedSlug(own, name)
	for _, args := range [][]string{{"import"}, {"import", "--workspace", "two"}} {
		if r = run(t, repo, args...); r.rc != 0 {
			t.Fatalf("emu %q: rc=%d\n%s", args, r.rc, r.out)
		}
	}
	for s, want := range map[repopkg.Slug]string{own: "from own", two: "from two"} {
		if got := gitIn(t, repo, "log", "-1", "--format=%s", "refs/agent/"+s.String()+"/main"); got != want {
			t.Errorf("%s holds %q, want %q", s, got, want)
		}
	}
	if r = run(t, repo, "rm", "--force", "--workspace", "two"); r.rc != 0 {
		t.Fatalf("emu rm: rc=%d\n%s", r.rc, r.out)
	}
	for v, want := range map[string]bool{workspaceVolume(own): true, homeVolume(own): true, workspaceVolume(two): false, homeVolume(two): false} {
		if got := exec.Command("docker", "volume", "inspect", v).Run() == nil; got != want {
			t.Errorf("after emu rm of the second workspace, volume %s exists: %v, want %v", v, got, want)
		}
	}
}

// The status probe runs the workspace's git filters (D-007). A clean filter planted in repo A's workspace that lists
// /ws must find only A's workspace there, though repo B has a workspace too and emu ls probes both.
func TestContainerStatusProbeSeesOnlyItsWorkspace(t *testing.T) {
	needContainerRoute(t)
	a, b := newRepo(t, "go.mod"), newRepo(t, "go.mod")
	for _, r := range []string{a, b} {
		if res := run(t, r, "run", "--timeout", "5m", "shell", "--", "true"); res.rc != 0 {
			t.Fatalf("session failed (%d)\n%s", res.rc, res.out)
		}
	}
	slug, err := repopkg.SlugOf(repopkg.Path{Root: a})
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	plant := `cd /work/repo && git config filter.spy.clean 'ls -A /ws | sed "s/^/spy=/" >&2; cat' &&
echo '* filter=spy' > .git/info/attributes && echo x > spy.txt`
	args := append(helperArgs("-v", workspaceVolume(slug)+":/work", "-e", "HOME=/tmp"), c.Image, "bash", "-c", plant)
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
		t.Fatalf("planting the filter: %v\n%s", err, out)
	}
	job := ProbeJob{volume: workspaceVolume(slug)}
	probe := exec.Command("docker", probeDockerArgs(c.Image, job)...)
	probe.Stdin = strings.NewReader(ProbeStdin([]ProbeJob{job}))
	out, _ := probe.CombinedOutput()
	var seen []string
	for _, l := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(l, "spy="); ok {
			seen = append(seen, v)
		}
	}
	if len(seen) == 0 {
		t.Fatalf("the planted filter did not run in the probe\n%s", out)
	}
	for _, v := range seen {
		if v != "0" {
			t.Errorf("the probe of A's workspace has /ws/%s beside its own /ws/0\n%s", v, out)
		}
	}
}
