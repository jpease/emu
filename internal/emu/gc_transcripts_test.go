package emu

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/transcripts"
	"github.com/jpease/emu/internal/workspace"
)

// archiveTaken is archiveTranscript with the time the snapshot was taken.
func archiveTaken(t *testing.T, c *config.Config, slug repo.Slug, root repo.Path, taken time.Time) transcripts.Snapshot {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	if err := w.WriteHeader(&tar.Header{Name: ".codex/sessions/a.jsonl", Typeflag: tar.TypeReg, Mode: 0o600, Size: 4}); err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("text"))
	_ = w.Close()
	s, err := transcripts.Save(c, transcripts.Source{Session: "s1", Slug: slug.String(), Route: workspace.KindMacOS, Repo: root.String()},
		transcripts.LimitsFor(plenty), taken, &b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// gcTranscriptsRun is emu gc with a criterion no workspace of gcFixture matches, so only transcripts are at stake.
func gcTranscriptsRun(t *testing.T, c *config.Config, args ...string) string {
	t.Helper()
	o, err := workspace.ParseGC(append([]string{"--larger-than", "1t"}, args...))
	if err != nil {
		t.Fatal(err)
	}
	out := stdoutOf(t, func() { err = GC(c, o) })
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func held(s transcripts.Snapshot) bool {
	_, err := os.Stat(filepath.Join(s.Dir, "home", ".codex", "sessions", "a.jsonl"))
	return err == nil
}

func setTranscriptMaxAge(t *testing.T, c *config.Config) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte("transcript_max_age = \"30d\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// emu gc lists the transcripts past transcript_max_age and deletes them only with --delete; without the key nothing
// is listed or deleted.
func TestGCPrunesOldTranscripts(t *testing.T) {
	c, _, roots := gcFixture(t)
	var old []transcripts.Snapshot
	var young transcripts.Snapshot
	for slug, root := range roots {
		if len(old) == 0 {
			old = append(old, archiveTaken(t, c, slug, root, time.Now().Add(-40*24*time.Hour)))
		} else {
			young = archiveTaken(t, c, slug, root, time.Now().Add(-24*time.Hour))
		}
	}
	if out := gcTranscriptsRun(t, c, "--delete", "--force"); strings.Contains(out, "transcripts") || !held(old[0]) {
		t.Fatalf("without the key, held %v, gc printed:\n%s", held(old[0]), out)
	}
	setTranscriptMaxAge(t, c)
	out := gcTranscriptsRun(t, c)
	if !strings.Contains(out, "would prune   transcripts of ") || !strings.Contains(out, "1 snapshot, ") || !held(old[0]) {
		t.Fatalf("held %v, gc printed:\n%s", held(old[0]), out)
	}
	var doc workspace.GCDoc
	if err := json.Unmarshal([]byte(gcTranscriptsRun(t, c, "--json", "--delete", "--force")), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Transcripts) != 1 || doc.Transcripts[0].Action != "pruned" || doc.Transcripts[0].Snapshots != 1 || doc.Transcripts[0].Bytes != 4 {
		t.Errorf("transcripts = %+v", doc.Transcripts)
	}
	if held(old[0]) || !held(young) {
		t.Errorf("held: old %v, young %v", held(old[0]), held(young))
	}
}

// A quarantined workspace, the repo's own or a named one, keeps the whole archive.
func TestGCKeepsAQuarantinedReposTranscripts(t *testing.T) {
	for _, named := range []bool{false, true} {
		c, _, roots := gcFixture(t)
		setTranscriptMaxAge(t, c)
		for slug, root := range roots {
			s := archiveTaken(t, c, slug, root, time.Now().Add(-40*24*time.Hour))
			marked := slug
			if named {
				name, err := repo.ParseWorkspaceName("two")
				if err != nil {
					t.Fatal(err)
				}
				if marked, err = workspace.SlugOf(c, root, name); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := workspace.SetQuarantine(c, marked, root); err != nil {
				t.Fatal(err)
			}
			out := gcTranscriptsRun(t, c, "--delete", "--force")
			if !held(s) || !strings.Contains(out, "keep          transcripts of "+slug.String()) {
				t.Errorf("named %v: held %v, gc printed:\n%s", named, held(s), out)
			}
			break
		}
	}
}
