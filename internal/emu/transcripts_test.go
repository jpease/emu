package emu

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/transcripts"
	"github.com/jpease/emu/internal/workspace"
)

// archiveTranscript adds a snapshot of one codex transcript, at path name below its sessions, for slug's workspace.
func archiveTranscript(t *testing.T, c *config.Config, slug repo.Slug, repoPath, name string) transcripts.Snapshot {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	if err := w.WriteHeader(&tar.Header{Name: ".codex/sessions/" + name, Typeflag: tar.TypeReg, Mode: 0o600, Size: 4}); err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("text"))
	_ = w.Close()
	s, err := transcripts.Save(c, transcripts.Source{Session: "s1", Slug: slug.String(), Route: workspace.KindMacOS, Repo: repoPath},
		transcripts.LimitsFor(plenty), time.Now(), &b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// printed is what f writes to stdout.
func printed(t *testing.T, f func() error) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	ferr := f()
	os.Stdout = old
	_ = w.Close()
	b, _ := io.ReadAll(r)
	if ferr != nil {
		t.Fatal(ferr)
	}
	return string(b)
}

// emu rm deletes the workspaces and their HOMEs, keeps the transcript archive and says how to delete it; emu
// transcripts still finds it by workspace name, by path and by basename, and rm --force deletes it.
func TestRemoveKeepsTheTranscriptArchive(t *testing.T) {
	c, slug, ctr, vm := removeFixture(t, "", "", "")
	root := t.TempDir()
	s := archiveTranscript(t, c, slug, filepath.Join(root, "myapp"), "a\x1b[2J.jsonl")
	out := printed(t, func() error { return Remove(c, workspace.RmOptions{Target: slug.String(), Force: true}) })
	if len(ctr.destroyed) != 1 || len(vm.destroyed) != 1 {
		t.Fatalf("destroyed %v and %v", ctr.destroyed, vm.destroyed)
	}
	if !strings.Contains(out, "kept the transcript archive of "+slug.String()+" (1 snapshot, ") || !strings.Contains(out, "emu transcripts rm "+slug.String()) {
		t.Errorf("emu rm printed %q", out)
	}
	for _, target := range []string{slug.String(), "myapp"} {
		out := printed(t, func() error { return TranscriptsList(c, target, false) })
		if !strings.Contains(out, s.Dir) || !strings.Contains(out, ".codex/sessions/a[2J.jsonl") || strings.ContainsRune(out, '\x1b') {
			t.Errorf("ls %s printed %q", target, out)
		}
	}
	if out := printed(t, func() error { return TranscriptsList(c, "", false) }); !strings.HasPrefix(out, slug.String()+"  1 snapshot, ") {
		t.Errorf("ls printed %q", out)
	}
	var got []transcripts.Snapshot
	if err := json.Unmarshal([]byte(printed(t, func() error { return TranscriptsList(c, slug.String(), true) })), &got); err != nil || len(got) != 1 ||
		got[0].Dir != s.Dir || !got[0].Untrusted {
		t.Errorf("ls --json: %+v, %v", got, err)
	}
	printed(t, func() error { return TranscriptsRemove(c, "myapp", true) })
	if _, err := os.Stat(transcripts.Dir(c, slug)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("after emu transcripts rm: %v", err)
	}
	var ref sys.Refusal
	if err := TranscriptsRemove(c, slug.String(), true); !errors.As(err, &ref) || ref.Try != "emu transcripts ls" {
		t.Errorf("rm of no archive: %v", err)
	}
}

// Without --force and without a terminal emu transcripts rm refuses and deletes nothing.
func TestTranscriptsRemoveAsks(t *testing.T) {
	old := console
	console = func() sys.Console { return sys.Console{In: strings.NewReader(""), Out: io.Discard} }
	t.Cleanup(func() { console = old })
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	s := archiveTranscript(t, c, repo.Slug{S: "app-0a1b2c"}, "/r/app", "a")
	if err := TranscriptsRemove(c, "app-0a1b2c", false); err == nil {
		t.Error("deleted without asking")
	}
	if _, err := os.Stat(s.Dir); err != nil {
		t.Error(err)
	}
}

// A path names its repo's archive. A bare name that is a directory of one repo and names another repo's archive is
// refused, and so is a basename two archives share.
func TestTranscriptArchiveTargets(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	root := commitRepo(t, "a.go")
	own, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	archiveTranscript(t, c, own, root.String(), "a")
	other := repo.Slug{S: "web-0a1b2c"}
	archiveTranscript(t, c, other, "/r/web", "a")
	if got, err := archiveOf(c, root.String()); err != nil || got != own {
		t.Errorf("path: %v, %v", got, err)
	}
	if err := os.Mkdir(filepath.Join(root.String(), "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root.String())
	if got, err := archiveOf(c, "web"); err == nil || !strings.Contains(err.Error(), other.String()) {
		t.Errorf("an ambiguous name: %v, %v", got, err)
	}
	if got, err := archiveOf(c, "./web"); err != nil || got != own {
		t.Errorf("./web: %v, %v", got, err)
	}
	archiveTranscript(t, c, repo.Slug{S: "api-0a1b2c"}, "/a/api", "a")
	archiveTranscript(t, c, repo.Slug{S: "api-1a2b3c"}, "/b/api", "a")
	if got, err := archiveOf(c, "api"); err == nil {
		t.Errorf("a shared basename: %v", got)
	}
}
