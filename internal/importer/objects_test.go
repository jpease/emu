package importer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jpease/emu/internal/repo"
)

// A repo path is never read as a pattern: in "proj [v2]" an import keeps the objects it fetched, and an old
// quarantine is swept.
func TestImportIntoARepoWhosePathHasABracket(t *testing.T) {
	useScanner(t, &fakeScanner{out: "[]"})
	host, agent := filepath.Join(t.TempDir(), "proj [v2]"), filepath.Join(t.TempDir(), "agent")
	gitT(t, t.TempDir(), "init", "-q", "-b", "main", host)
	commitFile(t, host, "f.txt", "base\n")
	gitT(t, host, "clone", "-q", host, agent)
	commitFile(t, agent, "src/lib.go", "package lib\n")
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	var err error
	out := captureStdout(t, func() { err = ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{}) })
	if err != nil {
		t.Fatalf("import: %v\n%s", err, out)
	}
	if got, want := gitT(t, host, "rev-parse", "refs/agent/s/main"), gitT(t, agent, "rev-parse", "HEAD"); got != want {
		t.Errorf("refs/agent/s/main = %s, want %s", got, want)
	}

	objects := filepath.Join(host, ".git", "objects")
	old := filepath.Join(objects, "emu-quarantine-old")
	if err := os.Mkdir(old, 0o755); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * staleQuarantine)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	sweepQuarantines(objects, time.Now().Add(-staleQuarantine))
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale quarantine survived: %v", err)
	}
}

// A quarantine that cannot be read is an error: nothing was moved into the repository.
func TestPromoteReportsAReadError(t *testing.T) {
	t.Parallel()
	q := &quarantine{dir: filepath.Join(t.TempDir(), "gone"), real: t.TempDir()}
	if err := q.promote(); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("promote = %v, want the read error", err)
	}
}
