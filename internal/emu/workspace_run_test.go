package emu

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// probeClones runs probeDriver on this machine, with each clone (or "" for an unseeded workspace) standing in for
// the repo of /ws/<index>, and returns what probeOutcome makes of each report.
func probeClones(t *testing.T, host string, clones []string, patterns ...string) []workspace.WorkState {
	t.Helper()
	root, err := repo.ResolveRepo(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	view, hv, err := readHost(context.Background(), root, repo.Slug{S: "s"}, "")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	jobs := make([]docker.ProbeJob, len(clones))
	for i, c := range clones {
		jobs[i] = docker.ProbeJob{Patterns: patterns, Haves: hv}
		dir := filepath.Join(base, strconv.Itoa(i))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if c != "" {
			if err := os.Symlink(c, filepath.Join(dir, "repo")); err != nil {
				t.Fatal(err)
			}
		}
	}
	driver := strings.ReplaceAll(docker.ProbeDriver, "/ws/", base+"/")
	cmd := exec.Command("bash", "-c", driver, "emu", wsscript.StatusScript)
	cmd.Stdin = strings.NewReader(docker.ProbeStdin(jobs))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("driver: %v", err)
	}
	states := make([]workspace.WorkState, len(clones))
	for i, r := range docker.ParseProbes(string(out), len(jobs), 0) {
		states[i] = workspace.ProbeOutcome(r.Out, r.RC, view)
	}
	return states
}

func TestProbeDriver(t *testing.T) {
	t.Parallel()
	host, clean := agentClone(t)
	work, dirty := filepath.Join(t.TempDir(), "work"), filepath.Join(t.TempDir(), "dirty")
	gitT(t, host, "clone", "-q", host, work)
	gitT(t, host, "clone", "-q", host, dirty)
	gitT(t, work, "commit", "-q", "--allow-empty", "-m", "one")
	writeFile(t, dirty, "later.txt")

	got := probeClones(t, host, []string{clean, "", work, dirty})
	want := []workspace.WorkState{{}, {}, {Commits: 1}, {Dirty: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("states = %+v, want %+v", got, want)
	}
}

// statusOfClone runs statusScript against a scratch clone, with the given build-output patterns.
func statusOfClone(t *testing.T, host, agent string, slug repo.Slug, patterns ...string) workspace.WorkState {
	t.Helper()
	return statusOfCloneAt(t, host, agent, slug, "", patterns...)
}

// statusOfCloneAt is statusOfClone for a workspace whose record holds hostHead.
func statusOfCloneAt(t *testing.T, host, agent string, slug repo.Slug, hostHead string, patterns ...string) workspace.WorkState {
	t.Helper()
	root, err := repo.ResolveRepo(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	view, hv, err := readHost(context.Background(), root, slug, hostHead)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{"-c", wsscript.StatusScript, "emu"}, patterns...)...)
	cmd.Env = append(os.Environ(), "EMU_REPO="+agent)
	cmd.Stdin = strings.NewReader(strings.Join(hv, "\n") + "\n")
	out, err := cmd.Output()
	return workspace.ProbeOutcome(string(out), sys.StatusOf(err), view)
}

// A clone configured to hide untracked files still has its new ones exported and counted, in the main work tree and a
// linked one; ignored files stay nothing to lose.
func TestStatusCountsUntrackedFilesDespiteConfig(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	slug := repo.Slug{S: "s"}
	for _, tc := range []struct{ name, dir, branch string }{
		{"main work tree", "", "emu-wip-export"},
		{"linked worktree", ".worktrees/a", "emu-wip-worktree/a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, agent := agentClone(t)
			if err := os.WriteFile(filepath.Join(host, ".gitignore"), []byte("*.log\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitT(t, host, "add", "-A")
			gitT(t, host, "commit", "-qm", "ignore")
			gitT(t, agent, "pull", "-q")
			gitT(t, agent, "config", "status.showUntrackedFiles", "no")
			dir := filepath.Join(agent, tc.dir)
			if tc.dir != "" {
				gitT(t, agent, "worktree", "add", "-q", "-b", "wt/a", dir)
			}
			writeFile(t, dir, "build.log")
			if st := statusOfClone(t, host, agent, slug); st != (workspace.WorkState{}) {
				t.Fatalf("ignored file: %+v, want nothing to lose", st)
			}
			writeFile(t, dir, "new.txt")
			if st := statusOfClone(t, host, agent, slug); st != (workspace.WorkState{Dirty: true}) {
				t.Fatalf("hidden untracked file: %+v, want uncommitted changes", st)
			}
			bundle, err := runExport(t, agent)
			if err != nil {
				t.Fatalf("export: %v", err)
			}
			if files := gitT(t, agent, "ls-tree", "-r", "--name-only", tc.branch); !strings.Contains(files, "new.txt") {
				t.Errorf("%s holds %q, want new.txt", tc.branch, files)
			}
			if err := importer.ImportBundle(host, slug, bundle, importer.Acceptance{}, importer.Verification{}); err != nil {
				t.Fatalf("import: %v", err)
			}
			if st := statusOfClone(t, host, agent, slug); st != (workspace.WorkState{}) {
				t.Errorf("after import: %+v, want nothing to lose", st)
			}
		})
	}
}

// A workspace on a branch without a commit is measured like any other, with or without other branches.
func TestStatusOnAnUnbornBranch(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	slug := repo.Slug{S: "s"}
	for _, otherBranches := range []bool{true, false} {
		host, agent := agentClone(t)
		gitT(t, agent, "checkout", "-q", "--orphan", "pages")
		if !otherBranches {
			gitT(t, agent, "branch", "-q", "-D", "main")
		}
		if st := statusOfClone(t, host, agent, slug); st != (workspace.WorkState{Dirty: true}) {
			t.Fatalf("other branches=%v: %+v, want uncommitted changes", otherBranches, st)
		}
		bundle, err := runExport(t, agent)
		if err != nil {
			t.Fatalf("export: %v", err)
		}
		if err := importer.ImportBundle(host, slug, bundle, importer.Acceptance{}, importer.Verification{}); err != nil {
			t.Fatalf("import: %v", err)
		}
		if st := statusOfClone(t, host, agent, slug); st != (workspace.WorkState{}) {
			t.Errorf("other branches=%v, after import: %+v, want nothing to lose", otherBranches, st)
		}
		c := gitT(t, agent, "commit-tree", "-p", "origin/main", "-m", "other", "origin/main^{tree}")
		gitT(t, agent, "branch", "other", c)
		if st := statusOfClone(t, host, agent, slug); st != (workspace.WorkState{Commits: 1}) {
			t.Errorf("other branches=%v, commit on another branch: %+v, want 1 commit", otherBranches, st)
		}
	}
}

func TestStatusScript(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	host, agent := agentClone(t)
	slug := repo.Slug{S: "s"}
	if got := statusOfClone(t, host, agent, slug); got != (workspace.WorkState{}) {
		t.Fatalf("fresh clone: %+v, want nothing to lose", got)
	}
	// The host moving on leaves the workspace without any of its tips; the seeded commits are still the host's.
	for range 5 {
		gitT(t, host, "commit", "-q", "--allow-empty", "-m", "host work")
	}
	if got := statusOfClone(t, host, agent, slug); got != (workspace.WorkState{}) {
		t.Fatalf("host ahead: %+v, want nothing to lose", got)
	}

	gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "one")
	gitT(t, agent, "checkout", "-q", "-b", "feat")
	gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "two")
	gitT(t, agent, "checkout", "-q", "--detach")
	gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "three")
	if err := os.WriteFile(filepath.Join(agent, "f.txt"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, agent, "new.txt")
	objects, porcelain := gitT(t, agent, "count-objects", "-v"), gitT(t, agent, "status", "--porcelain")
	if got := statusOfClone(t, host, agent, slug); got != (workspace.WorkState{Commits: 3, Dirty: true}) {
		t.Errorf("after work: %+v, want 3 commits and uncommitted changes", got)
	}
	if got := gitT(t, agent, "count-objects", "-v"); got != objects {
		t.Errorf("status wrote objects into the workspace:\n%s\nwas\n%s", got, objects)
	}
	if got := gitT(t, agent, "status", "--porcelain"); got != porcelain {
		t.Errorf("status changed the work tree state: %q, was %q", got, porcelain)
	}

	bundle, err := runExport(t, agent)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if err := importer.ImportBundle(host, slug, bundle, importer.Acceptance{}, importer.Verification{}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if got := statusOfClone(t, host, agent, slug); got != (workspace.WorkState{}) {
		t.Errorf("after import: %+v, want nothing to lose", got)
	}

	writeFile(t, agent, "later.txt")
	if got := statusOfClone(t, host, agent, slug); got != (workspace.WorkState{Dirty: true}) {
		t.Errorf("edit after import: %+v, want uncommitted changes", got)
	}

	if got := statusOfClone(t, host, t.TempDir(), slug); got != (workspace.WorkState{}) {
		t.Errorf("unseeded: %+v, want nothing to lose", got)
	}
}

// Work left only in a stash or on a tag is work emu import has not brought back: the status probe counts it, so
// Removable refuses the deletion without --force, and importing the export clears it again.
func TestStatusScriptStashAndTags(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	slug := repo.Slug{S: "s"}
	stash := func(t *testing.T, agent string) {
		writeFile(t, agent, "stashed.txt")
		gitT(t, agent, "add", "stashed.txt")
		gitT(t, agent, "stash", "push", "-q", "-m", "baseline test")
	}
	tag := func(t *testing.T, agent string) {
		gitT(t, agent, "checkout", "-q", "--detach")
		gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "tagged")
		gitT(t, agent, "tag", "-a", "-m", "release", "keep")
		gitT(t, agent, "checkout", "-q", "main")
	}
	for _, tc := range []struct {
		name     string
		setup    []func(*testing.T, string)
		wantWork bool
	}{
		{"clean", nil, false},
		{"stash only", []func(*testing.T, string){stash}, true},
		{"tag only", []func(*testing.T, string){tag}, true},
		{"stash and tag", []func(*testing.T, string){stash, tag}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, agent := agentClone(t)
			for _, f := range tc.setup {
				f(t, agent)
			}
			if got := gitT(t, agent, "status", "--porcelain"); got != "" {
				t.Fatalf("work tree not clean: %q", got)
			}
			st := statusOfClone(t, host, agent, slug)
			// The recorded host head is a have too; it must not make work only a stash or tag holds read as imported.
			if withHead := statusOfCloneAt(t, host, agent, slug, gitT(t, host, "rev-parse", "HEAD")); withHead != st {
				t.Fatalf("with the host head as a have: %+v, without: %+v", withHead, st)
			}
			w := workspace.Info{Repo: host}
			err := workspace.Removable(w, st, false, "emu rm --force")
			if !tc.wantWork {
				if st != (workspace.WorkState{}) || err != nil {
					t.Fatalf("state %+v, err %v; want nothing to lose", st, err)
				}
				return
			}
			if st.Commits == 0 || st.Dirty || err == nil {
				t.Fatalf("state %+v, err %v; want unimported commits and a refusal", st, err)
			}
			if err := workspace.Removable(w, st, true, "emu rm --force"); err != nil {
				t.Errorf("--force: %v", err)
			}
			bundle, err := runExport(t, agent)
			if err != nil {
				t.Fatalf("export: %v", err)
			}
			if got := gitT(t, agent, "for-each-ref", "--format=%(refname)", "refs/heads/emu-stash", "refs/heads/emu-tag"); got != "" {
				t.Errorf("transient branches left behind: %q", got)
			}
			if err := importer.ImportBundle(host, slug, bundle, importer.Acceptance{}, importer.Verification{}); err != nil {
				t.Fatalf("import: %v", err)
			}
			if got := statusOfClone(t, host, agent, slug); got != (workspace.WorkState{}) {
				t.Errorf("after import: %+v, want nothing to lose", got)
			}
		})
	}
}

// manyCommits adds n empty commits on top of host's main with one git fast-import.
func manyCommits(t *testing.T, host string, n int) {
	t.Helper()
	var b strings.Builder
	now := time.Now().Unix() // later than the seed: git's walk gives up early on a chain older than its parent
	for i := range n {
		from := "from refs/heads/main^0\n"
		if i > 0 {
			from = "from :" + strconv.Itoa(i) + "\n"
		}
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\ncommitter t <t@t> %d +0000\ndata 1\nx\n%s\n", i+1, now+int64(i), from)
	}
	cmd := exec.Command("git", "-C", host, "fast-import", "--quiet")
	cmd.Stdin = strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fast-import: %v\n%s", err, out)
	}
}

// The host-side read for one workspace's status runs a fixed handful of git commands, none of them `git rev-list --all`
// without a cap, however long the host's history; the status is still right when the host has moved on by more commits
// than the cap: with the recorded host head the probe lists only the agent's commit, without it also the seed commit,
// which the host holds and the status does not count.
func TestHostStatusReadIsBoundedByTheWork(t *testing.T) {
	t.Parallel()
	host, agent := agentClone(t)
	seed := gitT(t, host, "rev-parse", "HEAD")
	manyCommits(t, host, 20_000)
	gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "agent work")
	root, err := repo.ResolveRepo(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, head string
		wantLines  int // the tree line and the listed commits
	}{{"host head recorded", seed, 2}, {"nothing recorded", "", 3}} {
		t.Run(tc.name, func(t *testing.T) {
			var log []string
			view, hv, err := workspace.ReadHostView(context.Background(), countingGit(root.String(), &log), repo.Slug{S: "s"}, []string{"refs/agent/s/emu-wip-export"}, tc.head)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", wsscript.StatusScript, "emu")
			cmd.Env = append(os.Environ(), "EMU_REPO="+agent)
			cmd.Stdin = strings.NewReader(strings.Join(hv, "\n") + "\n")
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			if got := workspace.ProbeOutcome(string(out), 0, view); got != (workspace.WorkState{Commits: 1}) {
				t.Errorf("status %+v, want the agent's commit unimported", got)
			}
			if n := len(strings.Split(strings.TrimSpace(string(out)), "\n")); n != tc.wantLines {
				t.Errorf("the probe listed %d lines, want %d:\n%s", n, tc.wantLines, out)
			}
			if len(hv) > 40 {
				t.Errorf("%d haves for a 20000-commit host", len(hv))
			}
			for _, c := range log {
				if strings.HasPrefix(c, "rev-list") && !strings.Contains(c, "-n1") && !strings.Contains(c, "--max-count=") && !strings.Contains(c, "--stdin") {
					t.Errorf("unbounded git %s", c)
				}
			}
			if want := 6; tc.head != "" && len(log) != want { // HEAD, tips, recent, wip, head check, and one cat-file: the agent commit is missing from the host, so no walk
				t.Errorf("git ran %d times:\n%s\nwant %d", len(log), strings.Join(log, "\n"), want)
			}
		})
	}
}

// countingGit wraps host's git and logs each call's arguments.
func countingGit(host string, log *[]string) workspace.HostGit {
	g := workspace.GitOn(host)
	return func(ctx context.Context, stdin string, args ...string) (string, error) {
		*log = append(*log, strings.Join(args, " "))
		return g(ctx, stdin, args...)
	}
}

// The haves emu import reads (workspace.ReadHostView with the recorded host head) let the export leave out the commits
// the host holds, also once the host has moved on by more commits than the haves sample: the bundle builds on the seed.
// Without a recorded head it holds the whole history. Either imports, and the probe then finds nothing to lose.
func TestExportWithHostHaves(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	host, agent := agentClone(t)
	slug := repo.Slug{S: "s"}
	seed := gitT(t, host, "rev-parse", "HEAD")
	manyCommits(t, host, 20_000)
	gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "work")
	for _, tc := range []struct {
		name, head string
		want       []string
	}{{"host head recorded", seed, []string{seed}}, {"nothing recorded", "", nil}} {
		t.Run(tc.name, func(t *testing.T) {
			_, hv, err := workspace.ReadHostView(context.Background(), workspace.GitOn(host), slug, nil, tc.head)
			if err != nil {
				t.Fatal(err)
			}
			bundle, err := exportWith(t, agent, hv)
			if err != nil {
				t.Fatalf("export: %v", err)
			}
			b, err := os.ReadFile(bundle)
			if err != nil {
				t.Fatal(err)
			}
			header, _, _ := strings.Cut(string(b), "\n\n")
			var prereqs []string
			for _, l := range strings.Split(header, "\n") {
				if p, ok := strings.CutPrefix(l, "-"); ok {
					prereqs = append(prereqs, p)
				}
			}
			if !reflect.DeepEqual(prereqs, tc.want) {
				t.Errorf("prerequisites %q, want %q", prereqs, tc.want)
			}
			if err := importer.ImportBundle(host, slug, bundle, importer.Acceptance{}, importer.Verification{}); err != nil {
				t.Fatalf("import: %v", err)
			}
			if got := statusOfCloneAt(t, host, agent, slug, tc.head); got != (workspace.WorkState{}) {
				t.Errorf("after import: %+v, want nothing to lose", got)
			}
			gitT(t, host, "update-ref", "-d", "refs/agent/s/main") // the next case starts from a host without the import
		})
	}
}

// The haves go to a workspace the session controls, so they hold only the host's HEAD history and the workspace's own
// imported refs, never the ids of the host's other branches. A workspace that built on one of those commits (here the
// host's HEAD moved to another branch since the seed) exports them again: the bundle is fuller, not wrong, and the
// recorded host head still keeps the common case incremental.
func TestHostHavesLeaveOutOtherBranches(t *testing.T) {
	t.Parallel()
	host, agent := agentClone(t)
	slug := repo.Slug{S: "s"}
	seed := gitT(t, host, "rev-parse", "HEAD")
	gitT(t, host, "checkout", "-q", "-b", "private")
	gitT(t, host, "commit", "-q", "--allow-empty", "-m", "private work")
	private := gitT(t, host, "rev-parse", "HEAD")
	gitT(t, host, "checkout", "-q", "main")
	gitT(t, host, "update-ref", "refs/agent/s/old", seed)
	gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "work")

	_, hv, err := workspace.ReadHostView(context.Background(), workspace.GitOn(host), slug, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(hv, private) || !slices.Contains(hv, seed) {
		t.Errorf("haves %v: want the host's HEAD %s and not the other branch's %s", hv, seed, private)
	}

	// The workspace built on the other branch's commit: the bundle carries it, where it would have been a prerequisite.
	gitT(t, agent, "fetch", "-q", host, "private")
	gitT(t, agent, "reset", "-q", "--hard", private)
	gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "on private")
	bundle, err := exportWith(t, agent, hv)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	b, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(string(b), "\n\n")
	if strings.Contains(header, "-"+private) {
		t.Errorf("the bundle names the other branch's commit as a prerequisite:\n%s", header)
	}
	if !strings.Contains(header, "-"+seed) {
		t.Errorf("the bundle does not build on the seed, which the host sent:\n%s", header)
	}
}

// A file of an ignored name that the session staged with git add -f is uncommitted work: the status counts it and the
// export takes it as the work tree has it, in the main work tree and a linked one, until it is imported. One staged and
// then deleted is gone from the work tree, and so from both.
func TestStatusAndExportTakeStagedIgnoredFiles(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	slug := repo.Slug{S: "s"}
	for _, tc := range []struct{ name, dir, branch string }{
		{"main work tree", "", "emu-wip-export"},
		{"linked worktree", ".worktrees/a", "emu-wip-worktree/a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, agent := ignoringClone(t)
			dir := filepath.Join(agent, tc.dir)
			if tc.dir != "" {
				gitT(t, agent, "worktree", "add", "-q", "-b", "wt/a", dir)
			}
			for _, f := range []string{"notes.log", "gone.log", "target/out.bin", "never staged.log"} {
				writeFile(t, dir, f)
			}
			gitT(t, dir, "add", "-f", "gone.log")
			if err := os.Remove(filepath.Join(dir, "gone.log")); err != nil {
				t.Fatal(err)
			}
			if st := statusOfClone(t, host, agent, slug, "/target/"); st != (workspace.WorkState{}) {
				t.Fatalf("ignored files, none staged that is there: %+v, want nothing to lose", st)
			}
			gitT(t, dir, "add", "-f", "notes.log", "target/out.bin")
			if err := os.WriteFile(filepath.Join(dir, "notes.log"), []byte("edited since\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			index := gitT(t, dir, "ls-files", "-s")
			if st := statusOfClone(t, host, agent, slug, "/target/"); st != (workspace.WorkState{Dirty: true}) {
				t.Fatalf("staged ignored file: %+v, want uncommitted changes", st)
			}
			bundle, err := runExport(t, agent, "/target/")
			if err != nil {
				t.Fatalf("export: %v", err)
			}
			if got := gitT(t, agent, "diff", "--name-only", "HEAD", tc.branch); got != "notes.log\ntarget/out.bin" {
				t.Errorf("%s adds %q, want the staged files alone", tc.branch, got)
			}
			if got := gitT(t, agent, "show", tc.branch+":notes.log"); got != "edited since" {
				t.Errorf("notes.log = %q, want the work tree's", got)
			}
			if got := gitT(t, dir, "ls-files", "-s"); got != index {
				t.Errorf("the session's index changed:\n%s\nwas\n%s", got, index)
			}
			if err := importer.ImportBundle(host, slug, bundle, importer.Acceptance{}, importer.Verification{}); err != nil {
				t.Fatalf("import: %v", err)
			}
			if st := statusOfClone(t, host, agent, slug, "/target/"); st != (workspace.WorkState{}) {
				t.Errorf("after import: %+v, want nothing to lose", st)
			}
		})
	}
}

// ignoringClone is agentClone with *.log and target/ ignored.
func ignoringClone(t *testing.T) (host, agent string) {
	t.Helper()
	host, agent = agentClone(t)
	if err := os.WriteFile(filepath.Join(host, ".gitignore"), []byte("*.log\ntarget/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "ignore")
	gitT(t, agent, "pull", "-q")
	return host, agent
}

// An unfinished merge leaves unmerged paths in the index, among them an ignored one HEAD does not hold: the export
// takes the work tree's version of each, with the staged ignored file beside them. A file that a staged directory
// replaced goes too.
func TestExportTakesStagedFilesFromAnUnmergedIndex(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	host, agent := ignoringClone(t)
	commit := func(content, msg string) {
		t.Helper()
		for _, f := range []string{"f.txt", "old.log"} {
			if err := os.WriteFile(filepath.Join(agent, f), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		gitT(t, agent, "add", "-f", "f.txt", "old.log")
		gitT(t, agent, "commit", "-qm", msg)
	}
	writeFile(t, agent, "was-a-file")
	gitT(t, agent, "add", "was-a-file")
	commit("base\n", "base")
	gitT(t, agent, "checkout", "-qb", "x")
	commit("theirs\n", "theirs")
	gitT(t, agent, "checkout", "-q", "main")
	gitT(t, agent, "rm", "-q", "old.log")
	if err := os.WriteFile(filepath.Join(agent, "f.txt"), []byte("ours\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, agent, "commit", "-qam", "ours")
	if out, err := exec.Command("git", "-C", agent, "merge", "x").CombinedOutput(); err == nil {
		t.Fatalf("the merge did not conflict: %s", out)
	}
	writeFile(t, agent, "notes.log")
	gitT(t, agent, "add", "-f", "notes.log")
	if err := os.Remove(filepath.Join(agent, "was-a-file")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, agent, "was-a-file/now.txt")
	gitT(t, agent, "add", "-A", "was-a-file")
	if u := gitT(t, agent, "diff", "--name-only", "--diff-filter=U"); u != "f.txt\nold.log" {
		t.Fatalf("unmerged paths %q", u)
	}
	if st := statusOfClone(t, host, agent, repo.Slug{S: "s"}); !st.Dirty {
		t.Errorf("status %+v, want uncommitted changes", st)
	}
	if _, err := runExport(t, agent); err != nil {
		t.Fatalf("export: %v", err)
	}
	if got := gitT(t, agent, "diff", "--name-only", "--no-renames", "HEAD", "emu-wip-export"); got != "f.txt\nnotes.log\nold.log\nwas-a-file\nwas-a-file/now.txt" {
		t.Errorf("the export's commit changes %q", got)
	}
	if got := gitT(t, agent, "show", "emu-wip-export:old.log"); got != "theirs" {
		t.Errorf("old.log = %q, want the work tree's", got)
	}
	if got := gitT(t, agent, "show", "emu-wip-export:f.txt"); !strings.Contains(got, "<<<<<<<") {
		t.Errorf("f.txt = %q, want the conflict as the work tree has it", got)
	}
}
