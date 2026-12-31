package docker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/siblings"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// optionsBeforeImage are the `docker run` options of args, up to its image, which the tests name "img".
func optionsBeforeImage(t *testing.T, args []string) []string {
	t.Helper()
	at := slices.Index(args, "img")
	if at < 0 {
		t.Fatalf("image img not in %q", args)
	}
	return args[:at]
}

// pairs reports whether opts holds flag followed by value.
func hasPair(opts []string, flag, value string) bool {
	for i := 0; i+1 < len(opts); i++ {
		if opts[i] == flag && opts[i+1] == value {
			return true
		}
	}
	return false
}

// A verify run gets, from the same host policy and through the same code, what a session of the repo gets: its policy
// env, its /dev/shm, its siblings at the same container paths, its include paths as the same tar, and its base branch
// as refs/remotes/origin/<base>. The `docker run` argument lists of the two are compared for each input.
func TestVerifyArgsMatchSessionInputs(t *testing.T) {
	tmp := t.TempDir()
	host, state := filepath.Join(tmp, "work", "app"), filepath.Join(tmp, "state")
	for _, d := range []string{filepath.Join(host, "vendor"), filepath.Join(tmp, "shared")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for f, body := range map[string]string{filepath.Join(host, "vendor", "dep.txt"): "dep\n", filepath.Join(tmp, "shared", "lib.txt"): "lib\n"} {
		if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", host}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", a, err, out)
		}
	}
	c := &config.Config{TmpDir: filepath.Join(tmp, "tmp"), StateDir: state}
	root := repo.Path{Root: host}
	slug := repo.SlugFor(host)

	// What the policy says.
	shm := sys.Mem(2 * sys.GiB)
	base := repo.BranchName{Name: "main"}
	o := &driver.RunOptions{Tool: tool.ToolShell, CPUs: "2", Net: proxy.NetDev, Shm: &shm, Base: &base,
		Env:         map[string]string{"DATABASE_URL": "postgresql://localhost:5433/t", "FLAG": "1"},
		RepoInclude: []string{"vendor"}, Siblings: []string{"../../shared"}}
	inc, err := repo.ParseIncludePaths(root, "policy include", o.RepoInclude)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := siblings.Check(host, tmp, []string{state}, o.Siblings)
	if err != nil {
		t.Fatal(err)
	}

	// The session's `docker run`.
	siblingOpts, err := siblingArgsFor(c, slug, plan.Rels)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := planContainer(o, slug, "img", containerHost{term: "xterm", pid: 7, siblings: siblingOpts})
	if err != nil {
		t.Fatal(err)
	}
	sessOpts := optionsBeforeImage(t, sess.args)

	// Verify's, from the job the importer makes from the same policy.
	job := importer.VerifyJob{Repo: host, Slug: slug, Ref: "refs/heads/main", Branch: "main", Commit: strings.Repeat("c", 40), Command: "just check",
		CPUs: "2", Mem: sys.Mem(4 * sys.GiB), Include: inc, Env: driver.PolicyEnv(o.Env), Siblings: plan, Base: base.Name, Shm: *o.Shm}
	d := Driver{Config: c}
	mounts, release, err := d.verifyMounts(context.Background(), job, filepath.Join(state, "siblings", "verify-x"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ver := verifyArgs(job, "emu-verify-x", "img", "emu-verify-x-vnet", Deadline{Unix: 1795000000}, cpuPlan{}, mounts)
	verOpts := optionsBeforeImage(t, ver)

	if !hasPair(sessOpts, "--shm-size", "2048m") || !hasPair(verOpts, "--shm-size", "2048m") {
		t.Errorf("shm: session %q, verify %q", sessOpts, verOpts)
	}
	for _, kv := range driver.PolicyEnv(o.Env) {
		if !hasPair(sessOpts, "-e", kv) || !hasPair(verOpts, "-e", kv) {
			t.Errorf("env %s: session has it %v, verify %v", kv, hasPair(sessOpts, "-e", kv), hasPair(verOpts, "-e", kv))
		}
	}
	// The sibling lands at the same container path, read-only.
	wantPath := "/shared:ro"
	sessSib, verSib := mountsEndingIn(sessOpts, wantPath), mountsEndingIn(verOpts, wantPath)
	if len(sessSib) != 1 || len(verSib) != 1 {
		t.Errorf("sibling mount %s: session %q, verify %q", wantPath, sessSib, verSib)
	}
	for _, m := range verSib {
		src, _, _ := strings.Cut(m, ":")
		if _, err := os.Stat(filepath.Join(src, "lib.txt")); err != nil {
			t.Errorf("the staged sibling lacks lib.txt: %v", err)
		}
	}
	// The include paths arrive as the tar a session's include copy reads.
	var incDir string
	for _, m := range mountsEndingIn(verOpts, ":/in:ro") {
		incDir, _, _ = strings.Cut(m, ":")
	}
	out, err := exec.Command("tar", "-tf", filepath.Join(incDir, driver.VerifyIncludeTar)).Output()
	if err != nil || !strings.Contains(string(out), "vendor/dep.txt") {
		t.Errorf("include tar: %q, %v", out, err)
	}
	// The base lands where a seed puts it, and the verify script is told to set it there.
	src, err := repo.ResolveSeedSource(context.Background(), host, nil)
	if err != nil {
		t.Fatal(err)
	}
	if src, err = src.WithBase(context.Background(), host, &base); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ver, src.BaseRef()) || src.BaseRef() != "refs/remotes/origin/main" {
		t.Errorf("verify script args %q lack the seed's base ref %q", ver[len(verOpts):], src.BaseRef())
	}
	// Nothing else of the host reaches the run: its mounts are the include tar and the sibling only.
	if n := strings.Count(strings.Join(verOpts, " "), " -v "); n != 2 {
		t.Errorf("verify mounts %d host paths, want the include tar and the sibling: %q", n, verOpts)
	}
	release()
	if _, err := os.Stat(incDir); !os.IsNotExist(err) {
		t.Errorf("the include directory outlived the run: %v", err)
	}
}

// mountsEndingIn are the `-v` values of opts that end in suffix.
func mountsEndingIn(opts []string, suffix string) []string {
	var out []string
	for i := 0; i+1 < len(opts); i++ {
		if opts[i] == "-v" && strings.HasSuffix(opts[i+1], suffix) {
			out = append(out, opts[i+1])
		}
	}
	return out
}
