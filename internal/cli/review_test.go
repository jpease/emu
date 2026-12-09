package cli

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
)

// emu review shows the gitleaks findings of an imported branch, by file and rule, never the secret. Runs only where
// gitleaks is installed.
func TestReviewShowsSecretFindings(t *testing.T) {
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks not installed")
	}
	const secret = "AKIAQWERTYUIOPASDFGH" // the shape of an AWS access key id, not a real one
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", name)
		git("commit", "-qm", "add "+name)
	}
	git("init", "-q", "-b", "main")
	write("README", "base\n")
	git("checkout", "-q", "-b", "agent")
	write("leak.txt", "aws = \""+secret+"\"\n")
	sha := git("rev-parse", "HEAD")
	git("checkout", "-q", "main")
	git("branch", "-qD", "agent")
	root, err := repo.ResolveRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	slug, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	git("update-ref", "refs/agent/"+slug.String()+"/agent", sha)

	for _, args := range [][]string{{dir}, {"--branch", "agent", dir}} {
		cmd, err := parseReviewCommand(args)
		if err != nil {
			t.Fatal(err)
		}
		out := captureStdout(t, func() { err = cmd.Exec(&config.Config{ConfigDir: t.TempDir()}) })
		if err != nil {
			t.Fatalf("review %q: %v", args, err)
		}
		report, _, _ := strings.Cut(out, "\n== commits\n") // the --branch diff below shows the secret, as a diff does
		if !strings.Contains(report, "leak.txt:1  aws-access-token  commit "+sha[:12]) || strings.Contains(report, secret) {
			t.Errorf("review %q report lacks the finding or shows the secret:\n%s", args, report)
		}
	}
}

// captureStdout returns what fn writes to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { os.Stdout = old }()
	fn()
	_ = w.Close()
	return <-done
}
