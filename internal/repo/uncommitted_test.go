package repo

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// snapshot is every file of dir's work tree and git directory by content, so a changed index, ref, reflog or object
// store shows.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(p)
		files[strings.TrimPrefix(p, dir)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// withUncommitted seeds dir's checked-out branch with its uncommitted changes, and fails if that changed anything in
// dir.
func withUncommitted(t *testing.T, dir string) (SeedSource, Uncommitted, error) {
	t.Helper()
	ctx := context.Background()
	src, err := ResolveSeedSource(ctx, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	src, u, werr := src.WithUncommitted(ctx, dir, t.TempDir())
	after := snapshot(t, dir)
	for p, b := range after {
		if was, ok := before[p]; !ok || was != b {
			t.Errorf("the seed changed %s in the host repo", p)
		}
	}
	if len(after) != len(before) {
		t.Errorf("the host repo has %d files, had %d", len(after), len(before))
	}
	return src, u, werr
}

// cloneOf clones src's bundle.
func cloneOf(t *testing.T, dir string, src SeedSource) string {
	t.Helper()
	tmp := t.TempDir()
	if err := MakeBundle(context.Background(), dir, src, filepath.Join(tmp, "b")); err != nil {
		t.Fatal(err)
	}
	gitT(t, tmp, "clone", "-q", "-b", src.Branch(), "b", "c")
	return filepath.Join(tmp, "c")
}

// The clone has the staged and the unstaged changes of tracked files as one commit on the branch's tip, and no
// untracked or ignored file. Nothing in the host repo changes.
func TestUncommittedChangesAreSeeded(t *testing.T) {
	dir := limitsRepo(t)
	write(t, dir, ".gitignore", "*.log\n")
	for _, f := range []string{"unstaged", "staged", "both", "gone", "run.sh", "odd\n\"name"} {
		write(t, dir, f, "old\n")
	}
	commitAll(t, dir)
	head := gitT(t, dir, "rev-parse", "HEAD")
	gitT(t, dir, "tag", "v1")
	write(t, dir, "unstaged", "new\n")
	write(t, dir, "odd\n\"name", "new\n")
	write(t, dir, "staged", "new\n")
	write(t, dir, "both", "staged\n")
	write(t, dir, "sub/added", "new\n")
	gitT(t, dir, "add", "staged", "both", "sub/added")
	write(t, dir, "both", "newer\n")
	if err := os.Remove(filepath.Join(dir, "gone")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("staged", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "add", "-N", "link")
	write(t, dir, "untracked", "secret\n")
	write(t, dir, "x.log", "ignored\n")

	src, u, err := withUncommitted(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Untracked) != 1 || u.Untracked[0] != "untracked" {
		t.Errorf("untracked = %q", u.Untracked)
	}
	clone := cloneOf(t, dir, src)
	if got := gitT(t, clone, "rev-parse", "HEAD", "HEAD^", "v1"); got != u.Commit+"\n"+head+"\n"+head {
		t.Errorf("HEAD, its parent and the tag = %q; want %s on %s", got, u.Commit, head)
	}
	for f, want := range map[string]string{"unstaged": "new\n", "staged": "new\n", "both": "newer\n", "sub/added": "new\n", "odd\n\"name": "new\n"} {
		if b, err := os.ReadFile(filepath.Join(clone, f)); err != nil || string(b) != want {
			t.Errorf("%q = %q, %v; want %q", f, b, err, want)
		}
	}
	for _, f := range []string{"gone", "untracked", "x.log"} {
		if _, err := os.Lstat(filepath.Join(clone, f)); !os.IsNotExist(err) {
			t.Errorf("%s is in the clone (%v)", f, err)
		}
	}
	if l, err := os.Readlink(filepath.Join(clone, "link")); err != nil || l != "staged" {
		t.Errorf("link -> %q, %v", l, err)
	}
	if st, err := os.Stat(filepath.Join(clone, "run.sh")); err != nil || st.Mode()&0o100 == 0 {
		t.Errorf("run.sh is not executable: %v", err)
	}
}

// With nothing to seed the source is the branch's tip, also when a file was only touched. A detached HEAD is seeded
// with its changes too.
func TestUncommittedCleanAndDetached(t *testing.T) {
	dir := limitsRepo(t)
	write(t, dir, "a", "old\n")
	write(t, dir, ".env.example", "old\n")
	commitAll(t, dir)
	write(t, dir, "a", "old\n")
	write(t, dir, ".env.example", "old\n")
	if _, u, err := withUncommitted(t, dir); err != nil || u.Commit != "" {
		t.Errorf("a clean tree gave commit %q, %v", u.Commit, err)
	}
	gitT(t, dir, "checkout", "-q", "--detach")
	write(t, dir, "a", "new\n")
	src, u, err := withUncommitted(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "b")
	if err := MakeBundle(context.Background(), dir, src, bundle); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, dir, "bundle", "list-heads", bundle); got != u.Commit+" HEAD" {
		t.Errorf("bundle holds %q, want %s as HEAD", got, u.Commit)
	}
}

// A changed file with a name on the deny list stops the seed, staged or not, and is named. One that is deleted does
// not.
func TestUncommittedRefusesCredentialFiles(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, dir string)
		want   string
	}{
		{"staged", func(t *testing.T, dir string) { write(t, dir, "app/.env", "K=v\n"); gitT(t, dir, "add", "app/.env") }, "app/.env"},
		{"tracked and edited", func(t *testing.T, dir string) { write(t, dir, "server.pem", "new\n") }, "server.pem"},
		{"deleted", func(t *testing.T, dir string) { _ = os.Remove(filepath.Join(dir, "server.pem")) }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := limitsRepo(t)
			write(t, dir, "server.pem", "old\n")
			commitAll(t, dir)
			tc.change(t, dir)
			_, _, err := withUncommitted(t, dir)
			if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v; want it to name %q", err, tc.want)
			}
		})
	}
}

// The repo's clean filters never run. A file with one is seeded as it is staged, and named. git's own line-ending
// conversion still applies.
func TestUncommittedRunsNoCleanFilter(t *testing.T) {
	dir := limitsRepo(t)
	ran := filepath.Join(t.TempDir(), "ran")
	write(t, dir, ".gitattributes", "*.bin filter=mark\n*.txt text\n")
	write(t, dir, "edited.bin", "old\n")
	write(t, dir, "staged.bin", "old\n")
	write(t, dir, "crlf.txt", "old\n")
	commitAll(t, dir)
	gitT(t, dir, "config", "filter.mark.clean", "sed s/new/cleaned/")
	write(t, dir, "staged.bin", "new\n")
	// Older than the index, so that git need not read the file again.
	if err := os.Chtimes(filepath.Join(dir, "staged.bin"), time.Time{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "add", "staged.bin")
	gitT(t, dir, "config", "filter.mark.clean", "touch "+ran+"; cat")
	write(t, dir, "edited.bin", "new secret\n")
	write(t, dir, "crlf.txt", "new\r\n")
	src, u, err := withUncommitted(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the clean filter ran")
	}
	if len(u.Staged) != 1 || u.Staged[0] != "edited.bin" {
		t.Errorf("seeded as staged = %q; want edited.bin", u.Staged)
	}
	clone := cloneOf(t, dir, src)
	for f, want := range map[string]string{"edited.bin": "old", "staged.bin": "cleaned", "crlf.txt": "new"} {
		if got := gitT(t, clone, "show", "HEAD:"+f); got != want {
			t.Errorf("%s = %q, want %q", f, got, want)
		}
	}
}

// An unfinished merge has no one version of a file to seed.
func TestUncommittedRefusesConflicts(t *testing.T) {
	dir := limitsRepo(t)
	write(t, dir, "a", "old\n")
	commitAll(t, dir)
	oid := gitT(t, dir, "rev-parse", "HEAD:a")
	in := filepath.Join(t.TempDir(), "in")
	if err := os.WriteFile(in, []byte("0 "+strings.Repeat("0", len(oid))+"\ta\n100644 "+oid+" 1\ta\n100644 "+oid+" 2\ta\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("sh", "-c", `git -C "$1" update-index --index-info < "$2"`, "sh", dir, in).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, _, err := withUncommitted(t, dir); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Errorf("err = %v; want the conflict named", err)
	}
}
