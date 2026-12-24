package emu

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

func TestParseClean(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		want CleanOptions
	}{
		{nil, CleanOptions{target: "."}},
		{[]string{"x-abc123", "--caches"}, CleanOptions{target: "x-abc123", caches: true}},
		{[]string{"--lang", "rust,go", "/r"}, CleanOptions{target: "/r", langs: []repo.Lang{repo.LangRust, repo.LangGo}}},
		{[]string{"--home", "--force", "/r"}, CleanOptions{target: "/r", home: true, force: true}},
	} {
		if got, err := ParseClean(tc.args); err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseClean(%q) = %+v, %v; want %+v", tc.args, got, err, tc.want)
		}
	}
	for _, bad := range [][]string{{"--lang"}, {"--lang", "cobol"}, {"-x"}, {"a", "b"}, {"--home", "--caches"}, {"--lang", "go", "--home"}} {
		if _, err := ParseClean(bad); err == nil {
			t.Errorf("parseClean(%q) accepted", bad)
		}
	}
}

// writeAll creates each path (relative to dir) with content.
func writeAll(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		writeFile(t, dir, n)
	}
}

func exists(dir, name string) bool {
	_, err := os.Lstat(filepath.Join(dir, name))
	return err == nil
}

var rustAndNode = repo.NewBuild([]repo.Lang{repo.LangRust, repo.LangNode}, nil).Patterns()

// commitFile commits name with content to the clone.
func commitFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "add", name)
	gitT(t, dir, "commit", "-qm", "add "+name)
}

// A workspace that holds only build output has nothing to export or lose.
func TestBuildOutputAloneIsNotWork(t *testing.T) {
	t.Parallel()
	host, agent := agentClone(t)
	writeAll(t, agent, "target/debug/app", "node_modules/a/index.js")
	if _, err := runExport(t, agent, rustAndNode...); err != nil {
		t.Fatalf("export: %v", err)
	}
	if got := gitT(t, agent, "for-each-ref", "refs/heads/"+workspace.WipBranch); got != "" {
		t.Errorf("export made %s from build output alone: %s", workspace.WipBranch, got)
	}
	slug := repo.Slug{S: "s"}
	if got := statusOfClone(t, host, agent, slug, rustAndNode...); got != (workspace.WorkState{}) {
		t.Errorf("status with the patterns: %+v, want nothing to lose", got)
	}
	if got := statusOfClone(t, host, agent, slug); got != (workspace.WorkState{Dirty: true}) {
		t.Errorf("status without patterns: %+v, want uncommitted changes", got)
	}
	writeAll(t, agent, "src/lib.rs")
	if got := statusOfClone(t, host, agent, slug, rustAndNode...); got != (workspace.WorkState{Dirty: true}) {
		t.Errorf("status with a source file: %+v, want uncommitted changes", got)
	}
}

// runClean runs cleanScript against a scratch clone and HOME instead of the container's /work/repo and /home/agent.
func runClean(t *testing.T, agent, home string, args ...string) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{"-c", strings.ReplaceAll(wsscript.CleanScript, "/work/repo", agent), "emu"}, args...)...)
	cmd.Env = append(os.Environ(), "HOME="+home)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clean %q: %v\n%s", args, err, out)
	}
}

func TestCleanScript(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	commitFile(t, agent, "target/keep.txt", "v1\n")
	writeAll(t, agent, "target/debug/app", "web/node_modules/a/index.js", "src/target/mod.rs", "new.rs", ".build/x")
	home := t.TempDir()
	writeAll(t, home, ".cargo/registry/index/x", ".cargo/bin/cargo-x", ".npm/_cacache/y", ".claude/login")
	// A read-only directory, like Go's module cache.
	if err := os.Chmod(filepath.Join(home, ".cargo/registry/index"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(home, ".cargo/registry/index"), 0o755) })
	// Read-only build output, and build output that is a symlink to a read-only directory elsewhere.
	outside := t.TempDir()
	writeAll(t, outside, "keep")
	writeAll(t, agent, "target/ro/f")
	if err := os.Symlink(outside, filepath.Join(agent, "node_modules")); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(agent, "target/ro"), outside} {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(d, 0o755) })
	}

	runClean(t, agent, home, repo.NewBuild([]repo.Lang{repo.LangRust, repo.LangNode}, nil).CleanArgs(false)...)
	if fi, err := os.Stat(outside); err != nil || fi.Mode().Perm() != 0o555 || !exists(outside, "keep") {
		t.Errorf("clean reached through the node_modules symlink: %v, %v", fi, err)
	}
	for _, gone := range []string{"target/debug/app", "target/ro", "web/node_modules"} {
		if exists(agent, gone) {
			t.Errorf("%s survived clean", gone)
		}
	}
	for _, kept := range []string{"target/keep.txt", "src/target/mod.rs", "new.rs", ".build/x", "f.txt", ".git"} {
		if !exists(agent, kept) {
			t.Errorf("clean removed %s", kept)
		}
	}
	if !exists(home, ".cargo/registry/index/x") {
		t.Error("clean without --caches touched HOME")
	}

	runClean(t, agent, home, repo.NewBuild([]repo.Lang{repo.LangRust, repo.LangNode}, nil).CleanArgs(true)...)
	for _, gone := range []string{".cargo/registry", ".npm"} {
		if exists(home, gone) {
			t.Errorf("%s survived clean --caches", gone)
		}
	}
	for _, kept := range []string{".cargo/bin/cargo-x", ".claude/login"} {
		if !exists(home, kept) {
			t.Errorf("clean --caches removed %s", kept)
		}
	}

	for _, bad := range []string{"../x", "/etc", ""} {
		cmd := exec.Command("bash", "-c", strings.ReplaceAll(wsscript.CleanScript, "/work/repo", agent), "emu", "--", bad)
		cmd.Env = append(os.Environ(), "HOME="+home)
		if cmd.Run() == nil {
			t.Errorf("clean accepted home directory %q", bad)
		}
	}
}

func TestBuildSizeScript(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	home := t.TempDir()
	for path, mib := range map[string]int{agent + "/target/debug/app": 1, agent + "/src/target/mod.rs": 5, home + "/.cargo/registry/x": 2, home + "/.claude/login": 7} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, mib<<20), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	measure := func(args ...string) sys.Size {
		t.Helper()
		cmd := exec.Command("bash", append([]string{"-c", strings.ReplaceAll(wsscript.SizeScript, "/work/repo", agent), "emu"}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("size %q: %v", args, err)
		}
		n, err := driver.ParseKiB(string(out))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	b := repo.NewBuild([]repo.Lang{repo.LangRust}, nil)
	if got := measure(b.CleanArgs(false)...); got < sys.MiB || got >= 2*sys.MiB {
		t.Errorf("output only = %s, want just target/ (about 1 MiB)", got)
	}
	if got := measure(b.CleanArgs(true)...); got < 3*sys.MiB || got >= 4*sys.MiB {
		t.Errorf("output and caches = %s, want target/ and .cargo/registry (about 3 MiB)", got)
	}
	if got := measure(); got != 0 {
		t.Errorf("no patterns = %s, want 0", got)
	}
}
