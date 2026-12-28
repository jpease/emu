package emu

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// subHost is a host repo with submodule vendor/lib, called lib, checked out at the second of its commits.
type subHost struct {
	host, lib string
	first     string // the submodule's first commit
	recorded  string
}

func newSubHost(t *testing.T) subHost {
	t.Helper()
	host, _ := agentClone(t)
	lib := t.TempDir()
	gitT(t, lib, "init", "-q", "-b", "main")
	s := subHost{host: host, lib: lib}
	s.first = commitBody(t, lib, "lib.txt", "one\n")
	s.recorded = commitBody(t, lib, "lib.txt", "two\n")
	gitT(t, host, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", "--name", "lib", lib, "vendor/lib")
	gitT(t, host, "commit", "-qm", "add the submodule")
	return s
}

// commitBody commits body as file name in dir, and returns the commit.
func commitBody(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-qm", name)
	return gitT(t, dir, "rev-parse", "HEAD")
}

// source is the seed of s's checked-out branch.
func (s subHost) source(t *testing.T) repo.SeedSource {
	t.Helper()
	src, err := repo.ResolveSeedSource(context.Background(), s.host, nil)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

// The clone has the submodule's files at the recorded commit, read-only, with its history and no remote, and git takes
// it for the submodule it is. It is no work of the session's, also after a git gc, and an export leaves nothing out.
func TestSeededSubmodule(t *testing.T) {
	t.Parallel()
	s := newSubHost(t)
	clone := seedClone(t, s.host, s.source(t))
	sub := filepath.Join(clone, "vendor", "lib")
	if got := readText(t, filepath.Join(sub, "lib.txt")); got != "two\n" {
		t.Errorf("lib.txt = %q", got)
	}
	if st, err := os.Stat(filepath.Join(sub, "lib.txt")); err != nil || st.Mode()&0o222 != 0 {
		t.Errorf("lib.txt can be written: %v", err)
	}
	if got := gitT(t, sub, "rev-list", "HEAD"); got != s.recorded+"\n"+s.first {
		t.Errorf("history = %q", got)
	}
	for _, dir := range []string{clone, sub} {
		if cfg := gitT(t, dir, "config", "--local", "--list"); strings.Contains(cfg, "url") || gitT(t, dir, "remote") != "" {
			t.Errorf("%s has a remote:\n%s", dir, cfg)
		}
	}
	if got := gitT(t, clone, "submodule", "status"); !strings.HasPrefix(got, s.recorded+" vendor/lib") {
		t.Errorf("git submodule status = %q", got)
	}
	gitT(t, clone, "gc", "-q", "--prune=now")
	gitT(t, sub, "fsck")
	if got := gitT(t, clone, "status", "--porcelain"); got != "" {
		t.Errorf("the clone is dirty: %q", got)
	}
	if st := statusOfClone(t, s.host, clone, repo.Slug{S: "s"}); st != (workspace.WorkState{}) {
		t.Errorf("an untouched submodule counts as work: %+v", st)
	}
	if _, said, err := exportOutput(t, clone, nil); err != nil || strings.Contains(said, "vendor/lib") {
		t.Errorf("export: %v, said %q", err, said)
	}
	if got := gitT(t, clone, "for-each-ref", "--format=%(refname)"); got != "refs/heads/main" {
		t.Errorf("refs of the clone = %q", got)
	}
}

// What a session leaves in a submodule stays behind, so the workspace holds it as a nested repository.
func TestTouchedSubmoduleCountsAsWork(t *testing.T) {
	t.Parallel()
	s := newSubHost(t)
	for name, touch := range map[string]func(sub string){
		"a change": func(sub string) {
			_ = os.Chmod(filepath.Join(sub, "lib.txt"), 0o644)
			if err := os.WriteFile(filepath.Join(sub, "lib.txt"), []byte("agent\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"an untracked file": func(sub string) { writeFile(t, sub, "new.txt") },
		"a commit":          func(sub string) { gitT(t, sub, "commit", "-q", "--allow-empty", "-m", "agent") },
		"a commit on a branch it left": func(sub string) {
			gitT(t, sub, "checkout", "-qb", "work")
			gitT(t, sub, "commit", "-q", "--allow-empty", "-m", "agent")
			gitT(t, sub, "checkout", "-q", "--detach", s.recorded)
		},
	} {
		clone := seedClone(t, s.host, s.source(t))
		touch(filepath.Join(clone, "vendor", "lib"))
		if st := statusOfClone(t, s.host, clone, repo.Slug{S: "s"}); st.Nested != 1 {
			t.Errorf("%s: %+v; want a nested repository", name, st)
		}
		if _, said, err := exportOutput(t, clone, nil); err != nil || !strings.Contains(said, "vendor/lib is a git repository of its own") {
			t.Errorf("%s: export %v, said %q", name, err, said)
		}
	}
	clone := seedClone(t, s.host, s.source(t))
	gitT(t, filepath.Join(clone, "vendor", "lib"), "checkout", "-q", s.first)
	if st := statusOfClone(t, s.host, clone, repo.Slug{S: "s"}); st.Nested != 0 || !st.Dirty {
		t.Errorf("another commit of the host's: %+v; want the clone's changed pointer alone", st)
	}
}

// emu sync brings the commits that the host's new trees record, and leaves the work tree alone. After a merge git
// submodule update finds them without a network, for a moved and for a new submodule. A reset checks them out itself.
func TestSyncBringsSubmoduleCommits(t *testing.T) {
	t.Parallel()
	s := newSubHost(t)
	src := s.source(t)
	clones := map[string]string{"merge": seedClone(t, s.host, src), "reset": seedClone(t, s.host, src)}
	third := commitBody(t, s.lib, "lib.txt", "three\n")
	gitT(t, filepath.Join(s.host, "vendor", "lib"), "-c", "protocol.file.allow=always", "pull", "-q")
	other := t.TempDir()
	gitT(t, other, "init", "-q", "-b", "main")
	commitBody(t, other, "other.txt", "other\n")
	gitT(t, s.host, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", "--name", "deps/other", other, "deps/other")
	gitT(t, s.host, "add", "-A")
	gitT(t, s.host, "commit", "-qm", "move one submodule, add another")
	head := gitT(t, s.host, "rev-parse", "HEAD")

	for how, clone := range clones {
		var env []string
		if how == "reset" {
			env = []string{"RESET=" + head}
		}
		if out, err := runSync(t, s.host, clone, src, env...); err != nil {
			t.Fatalf("%s: sync: %v\n%s", how, err, out)
		}
		if how == "merge" {
			if got := gitT(t, filepath.Join(clone, "vendor", "lib"), "rev-parse", "HEAD"); got != s.recorded {
				t.Errorf("the sync moved the submodule to %s", got)
			}
			gitT(t, clone, "merge", "-q", "refs/host/main")
			gitT(t, clone, "submodule", "--quiet", "update")
		}
		if got := gitT(t, filepath.Join(clone, "vendor", "lib"), "rev-parse", "HEAD"); got != third {
			t.Errorf("%s: vendor/lib at %s, want %s", how, got, third)
		}
		if got := readText(t, filepath.Join(clone, "deps", "other", "other.txt")); got != "other\n" {
			t.Errorf("%s: other.txt = %q", how, got)
		}
		gitT(t, clone, "gc", "-q", "--prune=now")
		if st := statusOfCloneAt(t, s.host, clone, repo.Slug{S: "s"}, head); st != (workspace.WorkState{}) {
			t.Errorf("%s: %+v; want nothing to lose", how, st)
		}
	}
}

// The clone gets what the host has: a shallow copy comes shallow, one that is not checked out comes from
// .git/modules, and one the host lacks at the recorded commit, and a submodule's own submodules, are named and stay
// empty.
func TestSubmoduleCopiesOfTheHost(t *testing.T) {
	inner := newSubHost(t)
	host, _ := agentClone(t)
	add := func(name, from string, args ...string) {
		gitT(t, host, append(append([]string{"-c", "protocol.file.allow=always", "submodule", "--quiet", "add", "--name", name}, args...), "file://"+from, name)...)
	}
	// Each has commits of its own: equal ones share their objects in the clone.
	libs := map[string]string{}
	for _, name := range []string{"shallow", "stored", "gone"} {
		libs[name] = t.TempDir()
		gitT(t, libs[name], "init", "-q", "-b", "main")
		commitBody(t, libs[name], "lib.txt", name+" one\n")
		commitBody(t, libs[name], "lib.txt", name+" two\n")
	}
	add("shallow", libs["shallow"], "--depth", "1")
	add("stored", libs["stored"])
	add("nesting", inner.host)
	add("gone", libs["gone"])
	gitT(t, host, "commit", "-qm", "submodules")
	gitT(t, host, "submodule", "--quiet", "deinit", "-f", "stored")
	gitT(t, host, "submodule", "--quiet", "deinit", "-f", "gone")
	if err := os.RemoveAll(filepath.Join(host, ".git", "modules", "gone")); err != nil {
		t.Fatal(err)
	}
	src, err := repo.ResolveSeedSource(context.Background(), host, nil)
	if err != nil {
		t.Fatal(err)
	}
	said := captureStderr(t, func() { repo.NoteSubmodules(context.Background(), host, src, false) })
	for _, want := range []string{"submodules are read-only in the session: nesting, shallow, stored\n", "submodules are not seeded: gone\n",
		"nested submodules are not seeded: nesting/vendor/lib\n"} {
		if !strings.Contains(said, want) {
			t.Errorf("the seed does not say %q:\n%s", want, said)
		}
	}
	clone := seedClone(t, host, src)
	for name, want := range map[string]string{"shallow": "1", "stored": "2"} {
		if got := gitT(t, filepath.Join(clone, name), "rev-list", "--count", "HEAD"); got != want {
			t.Errorf("%s has %s commits, want %s", name, got, want)
		}
	}
	for _, empty := range []string{"gone", "nesting/vendor/lib"} {
		if es, err := os.ReadDir(filepath.Join(clone, empty)); err != nil || len(es) != 0 {
			t.Errorf("%s holds %v, %v", empty, es, err)
		}
	}
	if st := statusOfClone(t, host, clone, repo.Slug{S: "s"}); st != (workspace.WorkState{}) {
		t.Errorf("%+v; want nothing to lose", st)
	}
}

// A name in .gitmodules that leaves the modules directory reaches no other repository, on the host or in the clone.
func TestSubmoduleNameCannotLeaveModules(t *testing.T) {
	t.Parallel()
	s := newSubHost(t)
	private := filepath.Join(t.TempDir(), "private")
	gitT(t, s.lib, "clone", "-q", s.lib, private)
	name, err := filepath.Rel(filepath.Join(s.host, ".git", "modules"), filepath.Join(private, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	gitT(t, s.host, "submodule", "--quiet", "deinit", "-f", "vendor/lib")
	if err := os.WriteFile(filepath.Join(s.host, ".gitmodules"), []byte("[submodule \""+name+"\"]\n\tpath = vendor/lib\n\turl = x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, s.host, "commit", "-qam", "rename")
	clone := seedClone(t, s.host, s.source(t))
	if es, err := os.ReadDir(filepath.Join(clone, "vendor", "lib")); err != nil || len(es) != 0 {
		t.Errorf("vendor/lib holds %v, %v", es, err)
	}
}
