package repo

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseBranchName(t *testing.T) {
	for _, tc := range []struct {
		in string
		ok bool
	}{
		{"main", true},
		{"feature/x-1", true},
		{"v1.2", true},
		{"", false},
		{"-x", false},
		{"--upload-pack=sh", false},
		{"HEAD", false},
		{"@", false},
		{"a..b", false},
		{"a b", false},
		{"a:b", false},
		{"a~1", false},
		{"a^", false},
		{"a?", false},
		{"a*", false},
		{"a[0]", false},
		{"a\\b", false},
		{"a@{1}", false},
		{"/a", false},
		{"a/", false},
		{"a//b", false},
		{"a.", false},
		{".a", false},
		{"a/.b", false},
		{"a.lock", false},
		{"a.lock/b", false},
		{"a\x07", false},
		{"+x", true},
	} {
		b, err := ParseBranchName(tc.in)
		if (err == nil) != tc.ok || (err == nil && b.String() != tc.in) {
			t.Errorf("ParseBranchName(%q) = %q, %v; want ok=%v", tc.in, b, err, tc.ok)
		}
	}
}

func TestChooseSeedSource(t *testing.T) {
	feat, _ := ParseBranchName("feat")
	for _, tc := range []struct {
		name      string
		requested *BranchName
		current   string
		bundle    string
		branch    string
		host      string
		refspec   string
	}{
		{"current branch", nil, "main", "refs/heads/main", "main", "refs/host/main", "+refs/heads/main:refs/host/main"},
		{"requested wins", &feat, "main", "refs/heads/feat", "feat", "refs/host/feat", "+refs/heads/feat:refs/host/feat"},
		{"detached", nil, "", "HEAD", "", "refs/host/HEAD", "+HEAD:refs/host/HEAD"},
		{"requested while detached", &feat, "", "refs/heads/feat", "feat", "refs/host/feat", "+refs/heads/feat:refs/host/feat"},
	} {
		s := chooseSeedSource(tc.requested, tc.current)
		if s.BundleRef() != tc.bundle || s.Branch() != tc.branch || s.HostRef() != tc.host || s.Refspec() != tc.refspec {
			t.Errorf("%s: got %q %q %q %q", tc.name, s.BundleRef(), s.Branch(), s.HostRef(), s.Refspec())
		}
	}
}

func TestParseSync(t *testing.T) {
	o, err := ParseSync([]string{"/r", "--branch", "dev"})
	if err != nil || o.RepoArg != "/r" || o.Branch == nil || o.Branch.String() != "dev" {
		t.Errorf("ParseSync = %+v, %v", o, err)
	}
	if o, err := ParseSync(nil); err != nil || o.RepoArg != "." || o.Branch != nil {
		t.Errorf("ParseSync(nil) = %+v, %v", o, err)
	}
	for _, bad := range [][]string{{"--branch"}, {"--branch", "-x"}, {"--nope"}, {"a", "b"}} {
		if _, err := ParseSync(bad); err == nil {
			t.Errorf("ParseSync(%v) accepted", bad)
		}
	}
}

// A session's clone commits as agent unless the host's identity is asked for; a host value that is unset stays agent's.
func TestCloneIdentity(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	gitT(t, dir, "init", "-q")
	gitT(t, dir, "config", "user.name", "Owner Name")
	if name, email := CloneIdentity(ctx, dir, true); name != "Owner Name" || email != "agent@localhost" {
		t.Errorf("host identity without an email = %q %q", name, email)
	}
	gitT(t, dir, "config", "user.email", "owner@example.com")
	if name, email := CloneIdentity(ctx, dir, true); name != "Owner Name" || email != "owner@example.com" {
		t.Errorf("host identity = %q %q", name, email)
	}
	if name, email := CloneIdentity(ctx, dir, false); name != "agent" || email != "agent@localhost" {
		t.Errorf("default identity = %q %q", name, email)
	}
}

func limitsRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "main")
	gitT(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "init")
	return dir
}

func commitAll(t *testing.T, dir string) {
	t.Helper()
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "more")
}

// noted is what NoteSubmodules prints for dir's branch main.
func noted(t *testing.T, dir string) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	NoteSubmodules(context.Background(), dir, SeedSource{branch: "main"}, false)
	os.Stderr = old
	_ = w.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestNoteSubmodulesPlainRepoIsSilent(t *testing.T) {
	dir := limitsRepo(t)
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.txt text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir)
	if got := noted(t, dir); got != "" {
		t.Fatalf("NoteSubmodules says %q, want nothing", got)
	}
}

// A gitlink the host has no copy of is named, and the seed goes on without it.
func TestNoteSubmodulesNamesGitlink(t *testing.T) {
	dir := limitsRepo(t)
	head := gitT(t, dir, "rev-parse", "HEAD")
	gitT(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+head+",vendor/lib")
	gitT(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "sub")
	if got := noted(t, dir); !strings.Contains(got, "submodules are not seeded: vendor/lib") || strings.Contains(got, "read-only") {
		t.Fatalf("NoteSubmodules says %q, want vendor/lib named as not seeded", got)
	}
	if err := MakeBundle(context.Background(), dir, SeedSource{branch: "main"}, filepath.Join(t.TempDir(), "b")); err != nil {
		t.Error(err)
	}
}

// A repo's default trunk is the branch origin/HEAD names when the repo has it locally, and nothing else: the branch
// HEAD is on never stands in for it, as it may be the owner's private work.
func TestDefaultTrunk(t *testing.T) {
	for _, tc := range []struct {
		name       string
		originHead string // the branch refs/remotes/origin/HEAD names; "" for none
		local      bool   // the repo has a local branch of that name
		detach     bool
		want       string
	}{
		{name: "origin/HEAD names a local branch", originHead: "trunk", local: true, want: "trunk"},
		{name: "origin/HEAD names the checked-out branch", originHead: "main", local: true, want: "main"},
		{name: "no origin/HEAD: not the checked-out branch"},
		{name: "origin/HEAD with no local branch: not the checked-out branch", originHead: "trunk"},
		{name: "detached, origin/HEAD names a local branch", originHead: "trunk", local: true, detach: true, want: "trunk"},
		{name: "detached, no origin/HEAD", detach: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := limitsRepo(t)
			if tc.originHead != "" {
				gitT(t, dir, "update-ref", "refs/remotes/origin/"+tc.originHead, "HEAD")
				gitT(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+tc.originHead)
				if tc.local && tc.originHead != "main" {
					gitT(t, dir, "branch", tc.originHead)
				}
			}
			if tc.detach {
				gitT(t, dir, "checkout", "-q", "--detach")
			}
			got := DefaultTrunk(context.Background(), dir)
			if (got == nil) != (tc.want == "") || got != nil && got.String() != tc.want {
				t.Errorf("DefaultTrunk = %v, want %q", got, tc.want)
			}
		})
	}
}

// A seed's refusal of a base the host lacks names what named it: the policy base, or origin/HEAD for a task's trunk.
func TestWithBaseFromNamesTheSource(t *testing.T) {
	dir := limitsRepo(t)
	gone := &BranchName{Name: "gone"}
	for from, want := range map[string]string{"": "policy base: ", BaseFromPolicy: "policy base: ", BaseFromOriginHead: "origin/HEAD: "} {
		_, err := SeedSource{branch: "main"}.WithBaseFrom(context.Background(), dir, gone, from)
		if err == nil || !strings.HasPrefix(err.Error(), want) || !strings.Contains(err.Error(), `"gone"`) {
			t.Errorf("from %q: %v, want an error starting %q naming the branch", from, err, want)
		}
	}
	if src, err := (SeedSource{branch: "main"}).WithBaseFrom(context.Background(), dir, &BranchName{Name: "main"}, BaseFromOriginHead); err != nil || src.Base() != "main" {
		t.Errorf("an existing base: %+v, %v", src, err)
	}
}

// A tag with the branch's name does not change which branch is checked out or what it is called.
func TestSeedSourceWithATagOfTheSameName(t *testing.T) {
	d := t.TempDir()
	run := func(a ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", d}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", a, err, out)
		}
	}
	check := func(want string) {
		t.Helper()
		if got := CurrentBranch(context.Background(), d); got != want {
			t.Errorf("CurrentBranch = %q, want %q", got, want)
		}
	}
	run("init", "-q", "-b", "main")
	check("main") // unborn
	run("commit", "-q", "--allow-empty", "-m", "i")
	run("tag", "main")
	src, err := ResolveSeedSource(context.Background(), d, nil)
	if err != nil || src.Branch() != "main" {
		t.Fatalf("source %q, %v; want main", src.Branch(), err)
	}
	run("checkout", "-qb", "rel/v2")
	run("tag", "rel/v2")
	check("rel/v2")
	run("checkout", "-q", "--detach")
	check("")
}
