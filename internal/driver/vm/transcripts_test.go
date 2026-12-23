package vm

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/transcripts"
)

// snapshots are the archived ones of the rig's repo.
func (r *rig) snapshots() []transcripts.Snapshot {
	r.t.Helper()
	s, err := transcripts.List(r.c, r.slug)
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

// archived is the content of the transcript at path in s, whose file must be the owner's alone.
func archived(t *testing.T, s transcripts.Snapshot, path string) string {
	t.Helper()
	p := filepath.Join(s.Dir, "home", path)
	if fi, err := os.Lstat(p); err != nil || fi.Mode() != 0o600 {
		t.Errorf("%s: %v, %v; want a 0600 file", p, fi, err)
	}
	b, _ := os.ReadFile(p)
	return string(b)
}

const claudeLog, codexLog = ".claude/projects/r/a.jsonl", ".codex/sessions/2026/a.jsonl"

// Each session's end adds its transcripts, from the home.tar it exports; the next session's rewrite of one changes the
// store's HOME and not the first snapshot, and removing the workspace removes neither.
func TestSessionEndArchivesTranscripts(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.homeTar = tarOf(t, reg("./"+claudeLog, "fetched evil.sh"), reg("./"+codexLog, "codex"), reg("./.codex/auth.json", "TOKEN"))
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	first := r.snapshots()
	if len(first) != 1 || len(first[0].Files) != 2 || first[0].Session != filepath.Base(r.clonePath(4242)) || first[0].Repo != r.root {
		t.Fatalf("after one session: %+v", first)
	}
	r.homeTar = tarOf(t, reg("./"+claudeLog, "nothing happened"))
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("second session: rc %d, err %v", rc, err)
	}
	if err := r.d.Destroy(context.Background(), r.idle(), driver.ScopeAll); err != nil {
		t.Fatal(err)
	}
	all := r.snapshots()
	if len(all) != 2 {
		t.Fatalf("%d snapshots after two sessions", len(all))
	}
	if a, c, b := archived(t, all[0], claudeLog), archived(t, all[0], codexLog), archived(t, all[1], claudeLog); a != "fetched evil.sh" || c != "codex" || b != "nothing happened" {
		t.Errorf("first %q and %q, second %q", a, c, b)
	}
}

// A session killed before its export has no snapshot until its clone is exported: by emu import, or by the next
// session's recovery before that session starts.
func TestKilledSessionIsArchivedAtItsRecovery(t *testing.T) {
	for _, by := range []string{"import", "run"} {
		t.Run(by, func(t *testing.T) {
			r := newRig(t)
			r.seed()
			old := r.leftoverClone(999)
			r.guestSeeded = true
			r.homeTar = tarOf(t, reg("./"+claudeLog, "killed"))
			if s := r.snapshots(); len(s) != 0 {
				t.Fatalf("before the recovery: %+v", s)
			}
			if by == "import" {
				job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
				if err := r.d.Export(context.Background(), r.idle(), job); err != nil {
					t.Fatal(err)
				}
			} else {
				r.onClone = func() { // the next session's fresh clone: the killed one's transcripts are archived by now
					if len(r.snapshots()) != 1 {
						t.Error("the next session started before the killed one was archived")
					}
				}
				if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
					t.Fatalf("rc %d, err %v", rc, err)
				}
			}
			s := r.snapshots()
			if len(s) != 1 || s[0].Session != filepath.Base(old) || archived(t, s[0], claudeLog) != "killed" {
				t.Errorf("after the recovery: %+v", s)
			}
		})
	}
}

// A home.tar the archive refuses costs the snapshot and a warning, never the export.
func TestExportSurvivesAnUnreadableHomeTar(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.homeTar = "no tar"
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if m, _ := r.d.ws(r.slug).readMeta(); m.Exported != filepath.Base(r.clonePath(4242)) || len(r.snapshots()) != 0 {
		t.Errorf("exported %q, snapshots %+v", m.Exported, r.snapshots())
	}
}

// Links planted as a transcript, as a directory of them and as a CLI's whole directory go through the export's own tar
// command and archive nothing from outside HOME.
func TestPlantedLinksArchiveNothingFromOutsideHome(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the guest's tar is macOS's bsdtar")
	}
	r := newRig(t)
	home, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(outside, "sessions", "secret.jsonl"), "HOST SECRET")
	writeFile(t, filepath.Join(home, claudeLog), "mine")
	for link, to := range map[string]string{
		".claude/projects/r/planted.jsonl": filepath.Join(outside, "sessions", "secret.jsonl"),
		".claude/projects/planted":         filepath.Join(outside, "sessions"),
		".codex":                           outside,
	} {
		if err := os.Symlink(to, filepath.Join(home, link)); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("/bin/sh", "-c", builtinHomeTar)
	cmd.Env = append(os.Environ(), "HOME="+home)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	r.seed()
	r.homeTar = out.String()
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	s := r.snapshots()
	if len(s) != 1 || len(s[0].Files) != 1 || archived(t, s[0], claudeLog) != "mine" || s[0].LeftOutCount != 3 {
		t.Fatalf("snapshot %+v; want the one real file and three links left out", s)
	}
	_ = filepath.WalkDir(transcripts.Dir(r.c, r.slug), func(p string, _ os.DirEntry, _ error) error {
		if b, _ := os.ReadFile(p); strings.Contains(string(b), "HOST SECRET") {
			t.Errorf("%s holds the file outside HOME", p)
		}
		return nil
	})
}

// The Linux VM route takes its snapshot in the same export step, under its own route name.
func TestLinuxVMRouteArchivesTranscripts(t *testing.T) {
	r := newRig(t)
	r.d.plat = &linux
	p := filepath.Join(t.TempDir(), homeTar)
	writeFile(t, p, tarOf(t, reg("./.omp/agent/sessions/w/s.jsonl", "omp"), reg("./.gemini/tmp/w/chats/c.jsonl", "gemini")))
	s := &session{d: r.d, p: sessionPlan{slug: r.slug, repo: r.root}, clone: r.clonePath(7)}
	if err := s.archiveTranscripts(p); err != nil {
		t.Fatal(err)
	}
	got := r.snapshots()
	if len(got) != 1 || got[0].Route != r.d.Kind() || got[0].Route != "linux-vm" || archived(t, got[0], ".omp/agent/sessions/w/s.jsonl") != "omp" ||
		archived(t, got[0], ".gemini/tmp/w/chats/c.jsonl") != "gemini" {
		t.Errorf("%+v", got)
	}
}
