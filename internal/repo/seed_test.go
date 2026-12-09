package repo

import (
	"context"
	"os"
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

func TestSeedLimitsPlainRepoIsSilent(t *testing.T) {
	dir := limitsRepo(t)
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.txt text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir)
	if got := SeedLimits(context.Background(), dir, SeedSource{branch: "main"}); len(got) != 0 {
		t.Fatalf("SeedLimits = %q, want none", got)
	}
}

func TestSeedLimitsNamesGitlink(t *testing.T) {
	dir := limitsRepo(t)
	head := gitT(t, dir, "rev-parse", "HEAD")
	gitT(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+head+",vendor/lib")
	gitT(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "sub")
	got := SeedLimits(context.Background(), dir, SeedSource{branch: "main"})
	if len(got) != 1 || !strings.Contains(got[0], "submodules") || !strings.Contains(got[0], "vendor/lib") {
		t.Fatalf("SeedLimits = %q, want one submodule note naming vendor/lib", got)
	}
}

func TestSeedLimitsNamesLFSAttributesInSubdirectory(t *testing.T) {
	dir := limitsRepo(t)
	for path, body := range map[string]string{
		".gitattributes":        "*.txt text\n",
		"assets/.gitattributes": "*.bin filter=lfs diff=lfs merge=lfs -text\n",
	} {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commitAll(t, dir)
	got := SeedLimits(context.Background(), dir, SeedSource{branch: "main"})
	if len(got) != 1 || !strings.Contains(got[0], "LFS") || !strings.Contains(got[0], "assets/.gitattributes") {
		t.Fatalf("SeedLimits = %q, want one LFS note naming assets/.gitattributes", got)
	}
}

func TestSeedLimitsReportsBoth(t *testing.T) {
	dir := limitsRepo(t)
	head := gitT(t, dir, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.bin filter=lfs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+head+",a")
	gitT(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "more")
	if got := SeedLimits(context.Background(), dir, SeedSource{branch: "main"}); len(got) != 2 {
		t.Fatalf("SeedLimits = %q, want a submodule and an LFS note", got)
	}
}
