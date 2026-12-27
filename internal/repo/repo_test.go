package repo

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestParseTopLevel(t *testing.T) {
	cases := []struct {
		out  string
		want string
		ok   bool
	}{
		{"/work/example dir/repo\n", "/work/example dir/repo", true},
		{"/r/trailing space \n", "/r/trailing space ", true},
		{"/r", "/r", true},
		{"", "", false},
		{"\n", "", false},
		{"relative/path\n", "", false},
	}
	for _, c := range cases {
		got, err := parseTopLevel(c.out)
		if (err == nil) != c.ok || got.String() != c.want {
			t.Errorf("parseTopLevel(%q) = %q, %v; want %q ok=%v", c.out, got, err, c.want, c.ok)
		}
	}
}

func realpath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestResolveRepo(t *testing.T) {
	dir := realpath(t, t.TempDir())
	repo := filepath.Join(dir, "with space")
	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, repo, "init", "-q")
	gitT(t, repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "init")
	wt := filepath.Join(dir, "wt")
	gitT(t, repo, "worktree", "add", "-q", wt)
	if err := os.MkdirAll(filepath.Join(wt, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ arg, want string }{
		{repo, repo},
		{sub, repo},
		{filepath.Join(wt, "deep"), wt},
	} {
		got, err := ResolveRepo(context.Background(), c.arg)
		if err != nil || got.String() != c.want {
			t.Errorf("ResolveRepo(%q) = %q, %v; want %q", c.arg, got, err, c.want)
		}
	}

	t.Chdir(sub)
	if got, err := ResolveRepo(context.Background(), "."); err != nil || got.String() != repo {
		t.Errorf("ResolveRepo(.) from subdirectory = %q, %v; want %q", got, err, repo)
	}
}

func TestResolveRepoErrors(t *testing.T) {
	plain := realpath(t, t.TempDir())
	if _, err := ResolveRepo(context.Background(), plain); err == nil || !strings.Contains(err.Error(), "not inside a git work tree") {
		t.Errorf("non-repo directory: err = %v", err)
	}
	missing := filepath.Join(plain, "missing")
	if _, err := ResolveRepo(context.Background(), missing); err == nil || !strings.Contains(err.Error(), "no such directory") {
		t.Errorf("missing directory: err = %v", err)
	}
	file := filepath.Join(plain, "f")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveRepo(context.Background(), file); err == nil || !strings.Contains(err.Error(), "no such directory") {
		t.Errorf("file path: err = %v", err)
	}
}

// visibleComponent is one non-hidden path component of [A-Za-z0-9._-].
var visibleComponent = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*$`)

func TestSlugIsOneVisibleComponent(t *testing.T) {
	cases := []struct{ path, prefix string }{
		{"/src/repo", "repo-"},
		{"/src/.dotfiles", "_dotfiles-"},
		{"/src/..x", "_.x-"},
		{"/src/.config repo", "_config_repo-"},
		{"/src/v1.2", "v1.2-"},
	}
	for _, c := range cases {
		got := SlugFor(c.path).String()
		if !strings.HasPrefix(got, c.prefix) || !visibleComponent.MatchString(got) {
			t.Errorf("slugFor(%q) = %q, want prefix %q and one non-hidden component", c.path, got, c.prefix)
		}
	}
}

func TestSlugName(t *testing.T) {
	for in, want := range map[string]string{
		"repo":      "repo",
		"v1.2":      "v1.2",
		".hidden":   "_hidden",
		"..x":       "_.x",
		"a..b":      "a._b",
		"a...b":     "a._.b",
		"a....b":    "a._._b",
		"a..":       "a._",
		"a.":        "a.",
		"x.lock":    "x.lock",
		"a b":       "a_b",
		"ünï":       "_n_",
		"/":         "_",
		"-leading":  "-leading",
		"trailing-": "trailing-",
	} {
		if got := slugName(in); got != want {
			t.Errorf("slugName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSlugIsValidRefComponent(t *testing.T) {
	for _, base := range []string{"repo", "a..b", "a...b", "a.", "a..", "x.lock", ".lock", "..lock", "...", "a@{b", "a~b", "-x", "ünï"} {
		slug := SlugFor("/src/" + base).String()
		if strings.Contains(slug, "..") {
			t.Errorf("slugFor(%q) = %q contains \"..\"", base, slug)
		}
		if out, err := exec.Command("git", "check-ref-format", "refs/agent/"+slug+"/main").CombinedOutput(); err != nil {
			t.Errorf("slugFor(%q) = %q is not a valid ref component: %v %s", base, slug, err, out)
		}
	}
}

func TestIncludeDrift(t *testing.T) {
	file := fileID{dev: 1, ino: 10, kind: 0}
	for _, tc := range []struct {
		name     string
		was, now fileID
		ok       bool
	}{
		{"same object", file, file, true},
		{"replaced file, new inode", file, fileID{dev: 1, ino: 11}, false},
		{"other device, same inode", file, fileID{dev: 2, ino: 10}, false},
		{"file became a directory", file, fileID{dev: 1, ino: 10, kind: fs.ModeDir}, false},
		{"directory unchanged", fileID{1, 5, fs.ModeDir}, fileID{1, 5, fs.ModeDir}, true},
	} {
		err := includeDrift("--include", "x", tc.was, tc.now)
		if (err == nil) != tc.ok {
			t.Errorf("%s: includeDrift = %v, want ok=%v", tc.name, err, tc.ok)
		}
	}
}

func TestRecheckIncludes(t *testing.T) {
	repo, outside := t.TempDir(), t.TempDir()
	write := func(p string) {
		t.Helper()
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(repo, "keep"))
	write(filepath.Join(repo, "swap"))
	write(filepath.Join(repo, "gone"))
	write(filepath.Join(outside, "secret"))
	if err := os.Mkdir(filepath.Join(repo, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(repo, "dir", "f"))
	root := Path{Root: repo}
	inc, err := ParseIncludePaths(root, "--include", []string{"keep", "swap", "gone", "dir/f"})
	if err != nil {
		t.Fatal(err)
	}
	if err := RecheckIncludes(root, inc); err != nil {
		t.Fatalf("unchanged tree: %v", err)
	}
	replace := func(p string, with func(string)) {
		t.Helper()
		full := filepath.Join(repo, p)
		if err := os.Remove(full); err != nil {
			t.Fatal(err)
		}
		with(full)
	}
	for _, tc := range []struct {
		name   string
		paths  []IncludePath
		mutate func()
	}{
		{"file replaced by another file", inc[1:2], func() {
			// Created before the old one goes, so the new file cannot reuse its inode.
			write(filepath.Join(repo, "swap.new"))
			if err := os.Rename(filepath.Join(repo, "swap.new"), filepath.Join(repo, "swap")); err != nil {
				t.Fatal(err)
			}
		}},
		{"file replaced by a symlink out of the repo", inc[1:2], func() {
			replace("swap", func(p string) {
				if err := os.Symlink(filepath.Join(outside, "secret"), p); err != nil {
					t.Fatal(err)
				}
			})
		}},
		{"file removed", inc[2:3], func() { replace("gone", func(string) {}) }},
		{"parent directory replaced by a symlink out of the repo", inc[3:4], func() {
			if err := os.RemoveAll(filepath.Join(repo, "dir")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(repo, "dir")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		tc.mutate()
		if err := RecheckIncludes(root, tc.paths); err == nil {
			t.Errorf("%s: recheckIncludes = nil, want an error", tc.name)
		}
	}
	if err := RecheckIncludes(root, inc[:1]); err != nil {
		t.Errorf("untouched path after the others changed: %v", err)
	}
}

// Context paths are include paths the host does not track, with literal names; their patterns match only them.
func TestParseContextPaths(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for _, f := range []string{"AGENTS.md", ".claude/settings.json", "README.md", "docs/a.md"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "leak")); err != nil {
		t.Fatal(err)
	}
	run("init", "-q")
	run("add", "README.md", "docs/a.md")
	root := Path{Root: dir}
	ps, err := ParseContextPaths(context.Background(), root, []string{"AGENTS.md", ".claude/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ContextPatterns([]string{"AGENTS.md", ".claude/"}); !reflect.DeepEqual(got, []string{"/AGENTS.md", "/.claude"}) {
		t.Errorf("patterns = %q", got)
	}
	if len(ps) != 2 || ps[1].String() != ".claude" {
		t.Errorf("paths = %v", ps)
	}
	for _, tc := range []struct{ raw, want string }{
		{"README.md", "is tracked"},
		{"docs", "is tracked"},
		{"leak", "inside the repo"},
		{"../x", "inside the repo"},
		{"missing", "does not exist"},
		{"*.md", "glob characters"},
	} {
		if _, err := ParseContextPaths(context.Background(), root, []string{tc.raw}); err == nil || !strings.Contains(err.Error(), tc.want) ||
			!strings.Contains(err.Error(), ContextLabel) {
			t.Errorf("%s: %v, want %q", tc.raw, err, tc.want)
		}
	}
	a, b := IncludePath{rel: ".claude"}, IncludePath{rel: ".claude/rules"}
	if !a.Overlaps(b) || !b.Overlaps(a) || a.Overlaps(IncludePath{rel: ".claudex"}) {
		t.Error("Overlaps is wrong")
	}
}

// Include warns about a denied name; context refuses it.
func TestDeniedContentIncludeWarnsContextRefuses(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{".env", "cfg/.env.local", "plain/a.txt", "nested/sub/.git/config"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	root := Path{Root: dir}
	for raw, want := range map[string]string{".env": ".env", "cfg": ".env.local", "nested": ".git", "plain": ""} {
		p, err := ParseIncludePath(root, "policy include", raw)
		if err != nil {
			t.Fatal(err)
		}
		w, err := DeniedContent(root, p)
		if err != nil || (want == "") != (w == "") || !strings.Contains(w, want) {
			t.Errorf("include %s: %q, %v; want a reason with %q", raw, w, err, want)
		}
		_, cerr := ParseContextPaths(context.Background(), root, []string{raw})
		if (want == "") != (cerr == nil) || (cerr != nil && !strings.Contains(cerr.Error(), want)) {
			t.Errorf("context %s: %v", raw, cerr)
		}
	}
}

func trackedRepo(t *testing.T, setup func(dir string)) string {
	t.Helper()
	dir := t.TempDir()
	setup(dir)
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// A tracked project.yml that links elsewhere is never followed: RouteOf reads nothing through it.
func TestRouteOfDoesNotFollowSymlink(t *testing.T) {
	target := filepath.Join(t.TempDir(), "manifest.yml")
	if err := os.WriteFile(target, []byte("name: App\ntargets:\n  App: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := trackedRepo(t, func(dir string) {
		if err := os.Symlink(target, filepath.Join(dir, "project.yml")); err != nil {
			t.Fatal(err)
		}
	})
	if got := RouteOf(context.Background(), dir); got != RouteLinux {
		t.Errorf("RouteOf with a symlinked project.yml = %v, want linux", got)
	}
	if got := readTracked(filepath.Join(dir, "project.yml")); got != "" {
		t.Errorf("readTracked followed a symlink: %q", got)
	}
}

// project.yml is read up to a cap: a key after it does not route the repo, and a plain one still does.
func TestRouteOfCapsProjectYML(t *testing.T) {
	big := trackedRepo(t, func(dir string) {
		pad := strings.Repeat("# padding\n", maxRouteFile/len("# padding\n")+1)
		if err := os.WriteFile(filepath.Join(dir, "project.yml"), []byte(pad+"name: App\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if got := RouteOf(context.Background(), big); got != RouteLinux {
		t.Errorf("RouteOf with the key past the cap = %v, want linux", got)
	}
	if got := len(readTracked(filepath.Join(big, "project.yml"))); got != maxRouteFile {
		t.Errorf("readTracked read %d bytes, want the cap %d", got, maxRouteFile)
	}
	small := trackedRepo(t, func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, "project.yml"), []byte("name: App\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if got := RouteOf(context.Background(), small); got != RouteApple {
		t.Errorf("RouteOf with a plain xcodegen project.yml = %v, want apple", got)
	}
}

// A device is not a regular file: it is never read.
func TestReadTrackedRefusesDevice(t *testing.T) {
	if got := readTracked("/dev/zero"); got != "" {
		t.Errorf("readTracked(/dev/zero) = %d bytes, want none", len(got))
	}
}

// A git that never answers is killed after GitTimeout, with an error that says so. The error is the same when the limit
// is over before git starts (#412).
func TestGitTimesOut(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := GitTimeout
	t.Cleanup(func() { GitTimeout = old })
	ctx, dir := context.Background(), t.TempDir()
	for _, limit := range []time.Duration{200 * time.Millisecond, time.Nanosecond} {
		t.Run(limit.String(), func(t *testing.T) {
			GitTimeout = limit
			_, gitErr := Git(ctx, dir, "status")
			_, listErr := LFSPointersIn(ctx, dir, "HEAD")
			_, readErr := readLFSPointers(ctx, dir, []string{"HEAD"})
			for name, err := range map[string]error{"Git": gitErr, "LFSPointersIn": listErr, "readLFSPointers": readErr} {
				if err == nil || !strings.Contains(err.Error(), "timed out") {
					t.Errorf("%s on a hung git: err = %v, want a timeout", name, err)
				}
			}
		})
	}
}

// The borrowing repo takes the host's object format, whatever git's default is, and reads the host's objects.
func TestInitBorrowing(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		for _, byDefault := range []string{"", "sha256"} {
			t.Run(format+" default "+byDefault, func(t *testing.T) {
				host, dir := t.TempDir(), t.TempDir()
				gitT(t, host, "init", "-q", "--object-format="+format)
				gitT(t, host, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--no-gpg-sign", "--allow-empty", "-m", "one")
				head := gitT(t, host, "rev-parse", "HEAD")
				if byDefault != "" {
					t.Setenv("GIT_DEFAULT_HASH", byDefault)
				}
				if err := InitBorrowing(context.Background(), host, dir); err != nil {
					t.Fatal(err)
				}
				if got := gitT(t, dir, "cat-file", "-t", head); got != "commit" {
					t.Errorf("cat-file -t %s = %q", head, got)
				}
			})
		}
	}
}

// DropGitEnv unsets what ties git to one repository and keeps git's configuration, so a repo named by its path is the
// one read.
func TestDropGitEnv(t *testing.T) {
	for _, name := range repoEnv {
		t.Setenv(name, "x")
	}
	t.Setenv("GIT_CONFIG_COUNT", "0")
	if err := DropGitEnv(); err != nil {
		t.Fatal(err)
	}
	for _, name := range repoEnv {
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("%s = %q, want it unset", name, v)
		}
	}
	if _, ok := os.LookupEnv("GIT_CONFIG_COUNT"); !ok {
		t.Error("GIT_CONFIG_COUNT was unset")
	}

	ctx := context.Background()
	a, b := realpath(t, t.TempDir()), realpath(t, t.TempDir())
	for dir, msg := range map[string]string{a: "a", b: "b"} {
		gitT(t, dir, "init", "-q")
		gitT(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", msg)
	}
	want, err := RootCommits(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", filepath.Join(a, ".git"))
	if err := DropGitEnv(); err != nil {
		t.Fatal(err)
	}
	p, err := ResolveRepo(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := RootCommits(ctx, p.String()); err != nil || got != want {
		t.Errorf("RootCommits = %q, %v; want %q", got, err, want)
	}
}
