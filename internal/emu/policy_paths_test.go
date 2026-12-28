package emu

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// policyFor writes a policy file holding table for root and returns a config reading it.
func policyFor(t *testing.T, root repo.Path, table string) *config.Config {
	t.Helper()
	c := &config.Config{ConfigDir: t.TempDir(), TmpDir: t.TempDir(), StateDir: t.TempDir()}
	text := fmt.Sprintf("tool = \"shell\"\n[repo.%q]\n%s\n", root.String(), table)
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return c
}

// hostRepo makes a committed repo with the given tracked files and returns its resolved root.
func hostRepo(t *testing.T, tracked ...string) repo.Path {
	t.Helper()
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "main")
	writeAll(t, dir, tracked...)
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-qm", "base")
	root, err := repo.ResolveRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// A policy include is applied like --include, before it: same checks, and a flag adds to it.
func TestPolicyIncludeIsCheckedLikeTheFlag(t *testing.T) {
	t.Parallel()
	root := hostRepo(t, "Cargo.toml", ".gitignore")
	dir, outside := root.String(), t.TempDir()
	writeAll(t, dir, "vendor/serde/lib.rs", "data/x.csv", "target/debug/app", ".claude/settings.json")
	writeAll(t, outside, "secret")
	if err := os.Symlink(outside, filepath.Join(dir, "leak")); err != nil {
		t.Fatal(err)
	}
	resolve := func(table string, args ...string) (resolvedRun, error) {
		t.Helper()
		c := policyFor(t, root, table)
		o, err := ParseRun(append(args, dir))
		if err != nil {
			t.Fatal(err)
		}
		return resolveRun(context.Background(), c, o, root, docker.Driver{Config: c})
	}
	r, err := resolve(`include = ["vendor", "data"]`, "--include", "data", "--include", ".claude")
	if err != nil {
		t.Fatal(err)
	}
	if got := repo.IncludeArgs(r.include); !slices.Equal(got, []string{"vendor", "data", ".claude"}) {
		t.Errorf("include = %q, want the policy's, then the flag's, once each", got)
	}
	for _, tc := range []struct{ name, table, want string }{
		{"symlink out of the repo", `include = ["leak"]`, "policy include must be a path inside the repo"},
		{"through a symlink", `include = ["leak/secret"]`, "policy include must be a path inside the repo"},
		{"missing", `include = ["nowhere"]`, "policy include: "},
		{"build output", `include = ["target"]`, "policy include target is build output (rust /target/)"},
		{"policy build output", "include = [\"data\"]\nbuild_output = [\"/data/\"]", "policy include data is build output (policy build_output /data/)"},
		{"context and include", "include = [\".claude\"]\ncontext = [\".claude/settings.json\"]", "overlaps include path .claude"},
		{"tracked context", `context = ["Cargo.toml"]`, "policy context Cargo.toml is tracked"},
	} {
		if _, err := resolve(tc.table); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

// runContext runs ContextScript against a scratch clone: paths copied from host, then "--" and the previous paths.
func runContext(t *testing.T, host, agent string, paths, prev []string) string {
	t.Helper()
	tmp := t.TempDir()
	tarball := filepath.Join(tmp, "ctx.tar")
	if len(paths) > 0 {
		if out, err := exec.Command("tar", append([]string{"-C", host, "-cf", tarball, "--"}, paths...)...).CombinedOutput(); err != nil {
			t.Fatalf("tar: %v\n%s", err, out)
		}
	}
	script := strings.NewReplacer("/work/repo", agent, "/work/.context", filepath.Join(tmp, ".context"), "/in/ctx.tar", tarball).
		Replace(wsscript.ContextScript)
	args := append(append(append([]string{"-c", script, "emu"}, paths...), "--"), prev...)
	out, err := exec.Command("bash", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("context %q -- %q: %v\n%s", paths, prev, err, out)
	}
	return string(out)
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A refresh replaces old copies although the copy, what it holds or its destination is read-only.
func TestContextRefreshOverReadOnlyDirectories(t *testing.T) {
	t.Parallel()
	host, agent := agentClone(t)
	writeAll(t, host, "ref/ro/f")
	ref, ro := filepath.Join(host, "ref"), filepath.Join(host, "ref/ro")
	t.Cleanup(func() {
		for _, d := range []string{ref, ro, filepath.Join(agent, "ref"), filepath.Join(agent, "ref/ro")} {
			_ = os.Chmod(d, 0o755)
		}
	})
	for _, d := range []string{ro, ref} {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
		runContext(t, host, agent, []string{"ref"}, nil)
		runContext(t, host, agent, []string{"ref"}, []string{"ref"})
		if got := readText(t, filepath.Join(agent, "ref/ro/f")); got != "ref/ro/f\n" {
			t.Errorf("ref/ro/f = %q with %s read-only", got, d)
		}
	}
}

// Context paths reach the clone, git ignores them, export and the status probe never see them, and every refresh
// replaces the session's edits with the host's copy.
func TestContextIsOneWayAndIgnored(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	host, agent := agentClone(t)
	writeAll(t, host, "AGENTS.md", ".claude/settings.json", ".claude/rules/go.md", "NOTES.md")
	ctx := []string{"AGENTS.md", ".claude"}
	runContext(t, host, agent, ctx, nil)
	for _, f := range []string{"AGENTS.md", ".claude/settings.json", ".claude/rules/go.md"} {
		if !exists(agent, f) {
			t.Errorf("%s did not reach the clone", f)
		}
	}
	if st := gitT(t, agent, "status", "--porcelain", "--ignored=no"); st != "" {
		t.Errorf("git status lists context: %q", st)
	}
	gitT(t, agent, "add", "-A")
	if staged := gitT(t, agent, "diff", "--cached", "--name-only"); staged != "" {
		t.Errorf("git add -A staged context: %q", staged)
	}

	// The session edits a context file and adds one under a context directory; neither is work.
	writeAll(t, agent, ".claude/rules/new.md")
	if err := os.WriteFile(filepath.Join(agent, "AGENTS.md"), []byte("agent edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	patterns := repo.ContextPatterns(ctx)
	if got := statusOfClone(t, host, agent, repo.Slug{S: "s"}, patterns...); got != (workspace.WorkState{}) {
		t.Errorf("status with context only: %+v, want nothing to lose", got)
	}
	// Even with the clone's exclude block gone (the agent can edit .git), the host's patterns keep context out.
	if err := os.Remove(filepath.Join(agent, ".git/info/exclude")); err != nil {
		t.Fatal(err)
	}
	if _, err := runExport(t, agent, patterns...); err != nil {
		t.Fatalf("export: %v", err)
	}
	if got := gitT(t, agent, "for-each-ref", "refs/heads/"+workspace.WipBranch); got != "" {
		t.Errorf("export committed context: %s", got)
	}

	// The next session starts from the host's copy; the edit and the added file are gone, the host is untouched.
	runContext(t, host, agent, ctx, ctx)
	if got := readText(t, filepath.Join(agent, "AGENTS.md")); got != "AGENTS.md\n" {
		t.Errorf("AGENTS.md after refresh = %q, want the host's", got)
	}
	if exists(agent, ".claude/rules/new.md") {
		t.Error("a file the session added under .claude survived the refresh")
	}
	if got := readText(t, filepath.Join(host, "AGENTS.md")); got != "AGENTS.md\n" {
		t.Errorf("host AGENTS.md = %q", got)
	}
	if ex := readText(t, filepath.Join(agent, ".git/info/exclude")); !strings.Contains(ex, "/AGENTS.md\n/.claude\n") {
		t.Errorf("exclude block = %q", ex)
	}

	// A path dropped from the list is removed with its exclude line; a path the clone tracks and the list drops is no longer context and is left alone.
	commitFile(t, agent, "NOTES.md", "agent's notes\n")
	out := runContext(t, host, agent, []string{"AGENTS.md", "NOTES.md"}, ctx)
	if exists(agent, ".claude") {
		t.Error(".claude survived being dropped from context")
	}
	if got := readText(t, filepath.Join(agent, "NOTES.md")); got != "NOTES.md\n" || !strings.Contains(out, "context NOTES.md is tracked") {
		t.Errorf("tracked NOTES.md = %q, output %q", got, out)
	}
	if got := gitT(t, agent, "ls-files", "NOTES.md"); got != "NOTES.md" {
		t.Errorf("the refresh changed the index: %q", got)
	}
	if ex := readText(t, filepath.Join(agent, ".git/info/exclude")); strings.Contains(ex, "/.claude") || strings.Count(ex, "# emu context: begin") != 1 {
		t.Errorf("exclude after shrinking = %q", ex)
	}
	runContext(t, host, agent, nil, []string{"AGENTS.md", "NOTES.md"})
	if exists(agent, "AGENTS.md") || strings.Contains(readText(t, filepath.Join(agent, ".git/info/exclude")), "emu context") {
		t.Error("an empty context list left a copy or the exclude block behind")
	}
	if !exists(agent, "NOTES.md") {
		t.Error("the tracked NOTES.md was deleted")
	}

	// A session that force-adds a context file and commits it: the export carries the commit, the import refuses it,
	// and the next refresh puts the host's copy back.
	runContext(t, host, agent, ctx, nil)
	if err := os.WriteFile(filepath.Join(agent, ".claude/rules/go.md"), []byte("agent rule\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, agent, "add", "-f", ".claude/rules/go.md")
	gitT(t, agent, "commit", "-qm", "context")
	bundle, err := runExport(t, agent, repo.ContextPatterns(ctx)...)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	err = importer.ImportBundle(host, repo.Slug{S: "s"}, bundle, importer.Acceptance{Context: ctx}, importer.Verification{})
	if err == nil || !strings.Contains(err.Error(), "context path") {
		t.Errorf("import of a committed context path: err = %v, want a refusal naming the context path", err)
	}
	if got := gitT(t, host, "for-each-ref", "refs/agent/"); got != "" {
		t.Errorf("the refused import wrote %q", got)
	}
	out = runContext(t, host, agent, ctx, ctx)
	if got := readText(t, filepath.Join(agent, ".claude/rules/go.md")); got != ".claude/rules/go.md\n" || !strings.Contains(out, "context .claude is tracked") {
		t.Errorf("tracked context file after refresh = %q, output %q", got, out)
	}
}

// seedClone runs SeedScript into a scratch workspace from a bundle of src, as seedVolume does, and returns the clone.
func seedClone(t *testing.T, host string, src repo.SeedSource) string {
	t.Helper()
	tmp := t.TempDir()
	bundle := filepath.Join(tmp, "seed.bundle")
	if err := repo.MakeBundle(context.Background(), host, src, bundle); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(tmp, "work")
	script := strings.NewReplacer("/work/", work+"/", "/in/seed.bundle", bundle).Replace(wsscript.SeedScript)
	cmd := exec.Command("bash", "-c", script)
	name, email := repo.CloneIdentity(context.Background(), host, false)
	cmd.Env = append(os.Environ(), "BRANCH="+src.Branch(), "BASE="+src.Base(), "GIT_NAME="+name, "GIT_EMAIL="+email)
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("seed: %v\n%s", err, out)
	}
	return filepath.Join(work, "repo")
}

// With base set, the host's trunk is in the clone as origin/<base> and nowhere else: no remote, no local branch,
// not exported, not imported, not unimported work; emu sync moves it.
func TestBaseRefIsSeededNeverExported(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	host, _ := agentClone(t)
	gitT(t, host, "checkout", "-qb", "feature")
	gitT(t, host, "commit", "-q", "--allow-empty", "-m", "feature work")
	gitT(t, host, "checkout", "-q", "main")
	gitT(t, host, "commit", "-q", "--allow-empty", "-m", "trunk moves on")
	main := repo.BranchName{Name: "main"}
	feature := repo.BranchName{Name: "feature"}
	src, err := repo.ResolveSeedSource(context.Background(), host, &feature)
	if err != nil {
		t.Fatal(err)
	}
	if src, err = src.WithBase(context.Background(), host, &main); err != nil {
		t.Fatal(err)
	}
	clone := seedClone(t, host, src)
	if got, want := gitT(t, clone, "rev-parse", "origin/main"), gitT(t, host, "rev-parse", "main"); got != want {
		t.Errorf("origin/main = %q, want the host's main %q", got, want)
	}
	if got := gitT(t, clone, "merge-base", "HEAD", "origin/main"); got == "" {
		t.Error("no merge base with origin/main")
	}
	if got := gitT(t, clone, "remote"); got != "" {
		t.Errorf("clone has a remote: %q", got)
	}
	if got := gitT(t, clone, "for-each-ref", "--format=%(refname)", "refs/heads"); got != "refs/heads/feature" {
		t.Errorf("local branches = %q, want only feature", got)
	}
	if got := statusOfClone(t, host, clone, repo.Slug{S: "s"}); got != (workspace.WorkState{}) {
		t.Errorf("unchanged clone with a base: %+v, want nothing to lose", got)
	}
	bundle, err := runExport(t, clone)
	if err != nil {
		t.Fatal(err)
	}
	if heads := gitT(t, clone, "bundle", "list-heads", bundle); strings.Contains(heads, "main") {
		t.Errorf("export carries the base: %s", heads)
	}
	if err := importer.ImportBundle(host, repo.Slug{S: "s"}, bundle, importer.Acceptance{}, importer.Verification{}); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, host, "for-each-ref", "--format=%(refname)", "refs/agent"); got != "refs/agent/s/feature" {
		t.Errorf("import wrote %q, want only refs/agent/s/feature", got)
	}

	// emu sync refreshes the base with the seeded ref.
	gitT(t, host, "commit", "-q", "--allow-empty", "-m", "trunk again")
	dir := t.TempDir()
	sb := filepath.Join(dir, "sync.bundle")
	if err := repo.MakeBundle(context.Background(), host, src, sb); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", strings.NewReplacer("/work/repo", clone, "/in/sync.bundle", sb).Replace(wsscript.SyncScript))
	cmd.Env = append(os.Environ(), "REFSPEC="+src.Refspec(), "BASE_REFSPEC="+src.BaseRefspec())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	if got, want := gitT(t, clone, "rev-parse", "origin/main"), gitT(t, host, "rev-parse", "main"); got != want {
		t.Errorf("origin/main after sync = %q, want %q", got, want)
	}

	// A detached seed whose HEAD is the base's tip stays detached, with no local branch for the base.
	gitT(t, host, "checkout", "-q", "--detach", "main")
	src, err = repo.ResolveSeedSource(context.Background(), host, nil)
	if err != nil {
		t.Fatal(err)
	}
	if src, err = src.WithBase(context.Background(), host, &main); err != nil {
		t.Fatal(err)
	}
	clone = seedClone(t, host, src)
	if out, err := exec.Command("git", "-C", clone, "symbolic-ref", "-q", "HEAD").Output(); err == nil {
		t.Errorf("detached seed is on %s", out)
	}
	if got := gitT(t, clone, "for-each-ref", "--format=%(refname)", "refs/heads"); got != "" {
		t.Errorf("detached seed has local branches %q", got)
	}
	if gitT(t, clone, "rev-parse", "origin/main") != gitT(t, clone, "rev-parse", "HEAD") {
		t.Error("origin/main missing from the detached seed")
	}
	if _, err := src.WithBase(context.Background(), host, &repo.BranchName{Name: "trunk"}); err == nil || !strings.Contains(err.Error(), "policy base") {
		t.Errorf("missing base branch: %v", err)
	}
}

// seedSpecDriver records the SeedSpec a session's seed is given.
type seedSpecDriver struct {
	driver.Driver
	spec driver.SeedSpec
}

func (d *seedSpecDriver) Seed(_ context.Context, _ workspace.Idle, s driver.SeedSpec) (bool, error) {
	d.spec = s
	return true, nil
}

// A session's new clone is configured to commit as agent whatever the host repo's identity is, and policy
// host_git_identity reaches the seed.
func TestSeededCloneIdentity(t *testing.T) {
	t.Parallel()
	host, _ := agentClone(t)
	gitT(t, host, "config", "user.name", "Owner")
	gitT(t, host, "config", "user.email", "owner@example.com")
	src, err := repo.ResolveSeedSource(context.Background(), host, nil)
	if err != nil {
		t.Fatal(err)
	}
	clone := seedClone(t, host, src)
	if name, email := gitT(t, clone, "config", "user.name"), gitT(t, clone, "config", "user.email"); name != "agent" || email != "agent@localhost" {
		t.Errorf("the clone commits as %s <%s>", name, email)
	}
	for _, want := range []bool{false, true} {
		d := &seedSpecDriver{}
		o := &driver.RunOptions{HostGitIdentity: want}
		if _, _, err := seedSession(context.Background(), d, o, repo.Path{Root: host}, resolvedRun{}, workspace.Idle{}); err != nil || d.spec.HostIdentity != want {
			t.Errorf("host_git_identity %v: the seed got %v, %v", want, d.spec.HostIdentity, err)
		}
	}
}

// A task's seed bundles its default trunk (D-330) when the policy sets no base, so a session seeded from a task branch
// the trunk has moved past can rebase it onto origin/<trunk>, which holds the host's trunk; the trunk is no local
// branch of the clone. A policy base wins over the trunk, and only the trunk's refusal names origin/HEAD.
func TestTaskSeedCarriesTheTrunkForARebase(t *testing.T) {
	t.Parallel()
	host, _ := agentClone(t)
	gitT(t, host, "checkout", "-qb", "fix")
	writeFile(t, host, "fix.txt")
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "fix work")
	gitT(t, host, "checkout", "-q", "main")
	writeFile(t, host, "landed.txt")
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "another branch lands")
	gitT(t, host, "update-ref", "refs/remotes/origin/main", "main")
	gitT(t, host, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	ctx := context.Background()
	fix, release := repo.BranchName{Name: "fix"}, repo.BranchName{Name: "release"}
	d := &seedSpecDriver{}
	o := &driver.RunOptions{Branch: &fix, Base: &release, Trunk: repo.DefaultTrunk(ctx, host)}
	if o.Trunk == nil || o.Trunk.Name != "main" {
		t.Fatalf("default trunk %v, want main", o.Trunk)
	}
	if _, _, err := seedSession(ctx, d, o, repo.Path{Root: host}, resolvedRun{}, workspace.Idle{}); err != nil || d.spec.Base != &release || d.spec.BaseFrom != "" {
		t.Fatalf("with a policy base the seed bundles %v from %q (%v), want the policy base", d.spec.Base, d.spec.BaseFrom, err)
	}
	o.Base = nil
	if _, _, err := seedSession(ctx, d, o, repo.Path{Root: host}, resolvedRun{}, workspace.Idle{}); err != nil || d.spec.Base != o.Trunk || d.spec.BaseFrom != repo.BaseFromOriginHead {
		t.Fatalf("a task's seed bundles %v from %q (%v), want its trunk from origin/HEAD", d.spec.Base, d.spec.BaseFrom, err)
	}
	src, err := repo.ResolveSeedSource(ctx, host, d.spec.Branch)
	if err != nil {
		t.Fatal(err)
	}
	if src, err = src.WithBaseFrom(ctx, host, d.spec.Base, d.spec.BaseFrom); err != nil {
		t.Fatal(err)
	}
	clone := seedClone(t, host, src)
	if got := gitT(t, clone, "for-each-ref", "--format=%(refname)", "refs/heads"); got != "refs/heads/fix" {
		t.Errorf("local branches = %q, want only fix", got)
	}
	gitT(t, clone, "rebase", "-q", "origin/main")
	if got, want := gitT(t, clone, "rev-parse", "HEAD~1"), gitT(t, host, "rev-parse", "main"); got != want {
		t.Errorf("fix rebased onto %s, want the host's main %s", got, want)
	}
}

// A policy build_output pattern counts in the --max-build measure, is deleted by emu clean, and is neither
// exported nor unimported work; so is a nested crate's target/ with no policy at all.
func TestPolicyBuildOutputAndNestedCrate(t *testing.T) {
	t.Parallel()
	root := hostRepo(t, "engine/Cargo.toml", "src/output/keep.rs")
	host := root.String()
	agent := filepath.Join(t.TempDir(), "agent")
	gitT(t, host, "clone", "-q", host, agent)
	b := repo.BuildOf(context.Background(), host, []string{"/output/"})
	if !slices.Contains(b.Patterns(), "/engine/target/") || !slices.Contains(b.Patterns(), "/output/") {
		t.Fatalf("patterns = %q", b.Patterns())
	}
	for _, f := range []string{"output/render.wav", "engine/target/debug/engine"} {
		p := filepath.Join(agent, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 1<<20), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeAll(t, agent, "src/output/new.rs")
	slug := repo.Slug{S: "s"}

	// Unimported work: only src/output/new.rs.
	if got := statusOfClone(t, host, agent, slug, b.Patterns()...); got != (workspace.WorkState{Dirty: true}) {
		t.Errorf("status = %+v, want the source file dirty", got)
	}
	if _, err := runExport(t, agent, b.Patterns()...); err != nil {
		t.Fatal(err)
	}
	files := gitT(t, agent, "ls-tree", "-r", "--name-only", workspace.WipBranch)
	if !strings.Contains(files, "src/output/new.rs") || strings.Contains(files, "render.wav") || strings.Contains(files, "engine/target") {
		t.Errorf("exported tree:\n%s", files)
	}
	gitT(t, agent, "branch", "-D", workspace.WipBranch)

	// The --max-build measure covers both, and the warning names the limit.
	home := t.TempDir()
	cmd := exec.Command("bash", append([]string{"-c", strings.ReplaceAll(wsscript.SizeScript, "/work/repo", agent), "emu"}, b.CleanArgs(false)...)...)
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	size, err := driver.ParseKiB(string(out))
	if err != nil || size < 2*sys.MiB || size >= 3*sys.MiB {
		t.Errorf("measured %s (%v), want output/ and engine/target/ (about 2 MiB)", size, err)
	}
	var measured []string
	warnBuildSize(slug, repo.NewBuild(nil, []string{"/output/"}), sys.MiB, func(got repo.Build) (sys.Size, error) {
		measured = got.CleanArgs(true)
		return size, nil
	})
	if !slices.Equal(measured, []string{"/output/", "--"}) {
		t.Errorf("a repo with only policy build output measured %q", measured)
	}
	if w := driver.BuildSizeWarning(slug, size, sys.MiB); !strings.Contains(w, "above --max-build") {
		t.Errorf("warning = %q", w)
	}

	// emu clean deletes both and keeps the source directory that shares the name.
	runClean(t, agent, home, b.CleanArgs(false)...)
	for _, gone := range []string{"output", "engine/target"} {
		if exists(agent, gone) {
			t.Errorf("%s survived clean", gone)
		}
	}
	if !exists(agent, "src/output/new.rs") || !exists(agent, "src/output/keep.rs") {
		t.Error("clean removed source under src/output")
	}
}

// A session of a repo whose policy turns docker on is refused on the container route before anything is copied, with
// the refusal naming emu's engine VM (D-360); docker = false runs as before. The Linux VM route takes it (D-470), with
// docker_mem for its engine.
func TestDockerSessionRefused(t *testing.T) {
	t.Parallel()
	root := hostRepo(t, "go.mod")
	for _, tc := range []struct {
		table   string
		refused bool
	}{{"docker = true", true}, {"docker = true\ndocker_mem = \"4g\"", true}, {"docker = false", false},
		{"docker = true\n[repo.\"" + root.String() + "\".services.redis]\nimage = \"redis:7\"\nport = 6379", true}} {
		c := policyFor(t, root, tc.table)
		o, err := ParseRun([]string{root.String()})
		if err != nil {
			t.Fatal(err)
		}
		d := docker.Driver{Config: c}
		_, err = resolveRun(context.Background(), c, o, root, d)
		want := policy.DockerRefusal("docker", strings.Contains(tc.table, "services"), d.Kind())
		switch {
		case tc.refused && (err == nil || err.Error() != want.Error()):
			t.Errorf("%q: %v, want %v", tc.table, err, want)
		case !tc.refused && err != nil:
			t.Errorf("%q: %v", tc.table, err)
		}
		o, err = ParseRun([]string{root.String()})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := resolveRun(context.Background(), c, o, root, vm.NewLinux(c)); err != nil {
			t.Errorf("%q on the Linux VM route: %v", tc.table, err)
		}
		if strings.Contains(tc.table, "docker_mem") && (o.DockerMem == nil || *o.DockerMem != sys.Mem(4*sys.GiB)) {
			t.Errorf("%q: docker_mem %v", tc.table, o.DockerMem)
		}
	}
}

// A Linux VM session whose default mem the memory cap makes smaller says so at its start; one with a mem of its own
// says nothing, and its verify run gets that mem under the key it always had.
func TestSmallDefaultMemIsNoted(t *testing.T) {
	root := hostRepo(t, "go.mod")
	keys := map[string]bool{}
	for _, tc := range []struct {
		vmMem, table, mem string
		noted             bool
	}{{"4g", "", "2g", true}, {"16g", "", "6g", false}, {"4g", "mem = \"1g\"", "1g", false}, {"16g", "mem = \"1g\"", "1g", false}} {
		c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), HostStateDir: t.TempDir()}
		text := fmt.Sprintf("vm_mem = %q\n[repo.%q]\nverify = \"just check\"\n%s\n", tc.vmMem, root.String(), tc.table)
		if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		o, err := ParseRun([]string{"shell", root.String()})
		if err != nil {
			t.Fatal(err)
		}
		d := vm.NewLinux(c)
		out := captureStderr(t, func() { _, err = resolveRun(context.Background(), c, o, root, d) })
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "note: mem defaults to "+tc.mem+" on this host") != tc.noted {
			t.Errorf("vm_mem %s, %q: stderr %q", tc.vmMem, tc.table, out)
		}
		p, err := policy.LoadPolicy(c.ConfigDir)
		if err != nil {
			t.Fatal(err)
		}
		v, err := importVerification(c, p, root.String(), repo.Slug{S: "r-1"}, d)
		if err != nil || v.Mem.String() != tc.mem {
			t.Errorf("vm_mem %s, %q: verify mem %s, %v; want %s", tc.vmMem, tc.table, v.Mem, err, tc.mem)
		}
		keys[v.Key()] = true
	}
	if len(keys) != 1 {
		t.Errorf("mem changed the verify key: %v", keys)
	}
}
