//go:build integration

package docker

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/transcripts"
	"github.com/jpease/emu/internal/workspace"
)

// homeWith makes a HOME volume and runs script in it as the session's user would.
func homeWith(t *testing.T, slug repopkg.Slug, script string) {
	t.Helper()
	home := homeVolume(slug)
	if out, err := exec.Command("docker", "volume", "create", home).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "volume", "rm", "-f", home).Run() })
	inHome(t, slug, script)
}

func inHome(t *testing.T, slug repopkg.Slug, script string) {
	t.Helper()
	args := append(helperArgs("-v", homeVolume(slug)+":/home/agent"), "-w", "/home/agent", testinstance.Image, "bash", "-ec", script)
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
}

const plantTranscripts = `
mkdir -p .claude/projects/r .codex/sessions/2026 .gemini/tmp/r/chats .gemini/tmp/bin .omp/agent/sessions/r
echo claude > .claude/projects/r/a.jsonl
ln .claude/projects/r/a.jsonl .claude/projects/r/twin.jsonl
echo codex > .codex/sessions/2026/a.jsonl
echo gemini > .gemini/tmp/r/chats/a.jsonl
echo tool > .gemini/tmp/bin/rg
echo omp > .omp/agent/sessions/r/a.jsonl
echo TOKEN > .codex/auth.json
ln -s /etc/passwd .claude/projects/r/planted.jsonl
ln -s /etc .claude/projects/planted
ln -s /etc .codex/archived_sessions
`

func transcriptConfig(t *testing.T) *config.Config {
	t.Helper()
	c, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// checkPlanted checks a snapshot of plantTranscripts: every tool's files, 0600, and nothing a planted link names.
func checkPlanted(t *testing.T, s transcripts.Snapshot) {
	t.Helper()
	for path, want := range map[string]string{".claude/projects/r/a.jsonl": "claude\n", ".codex/sessions/2026/a.jsonl": "codex\n",
		".gemini/tmp/r/chats/a.jsonl": "gemini\n", ".omp/agent/sessions/r/a.jsonl": "omp\n"} {
		p := filepath.Join(s.Dir, "home", path)
		fi, err := os.Lstat(p)
		if err != nil || fi.Mode() != 0o600 {
			t.Errorf("%s: %v, %v", path, fi, err)
			continue
		}
		if b, _ := os.ReadFile(p); string(b) != want {
			t.Errorf("%s holds %q", path, b)
		}
	}
	_ = filepath.WalkDir(s.Dir, func(p string, d fs.DirEntry, _ error) error {
		if b, _ := os.ReadFile(p); d.Type()&fs.ModeSymlink != 0 || strings.Contains(string(b), "root:x:0") || strings.Contains(string(b), "TOKEN") {
			t.Errorf("%s is a link or holds what lies outside the transcripts", p)
		}
		return nil
	})
}

// A container session whose emu run was killed leaves its mark and its HOME volume; the next pass archives the
// volume's transcripts, links left out, and a later session's rewrite leaves that snapshot as it was.
func TestContainerTranscriptsArchive(t *testing.T) {
	needDocker(t)
	c := transcriptConfig(t)
	slug := repopkg.SlugFor("/transcripts/" + t.Name())
	homeWith(t, slug, plantTranscripts)
	ctx := context.Background()
	archiveTranscripts(ctx, c, slug) // no mark: no session is owed a snapshot
	if s, err := transcripts.List(c, slug); err != nil || len(s) != 0 {
		t.Fatalf("without a mark: %+v, %v", s, err)
	}
	markTranscripts(c, transcripts.SourceOf(c, "emu-claude-killed", slug, workspace.KindContainer))
	archiveTranscripts(ctx, c, slug)
	s, err := transcripts.List(c, slug)
	if err != nil || len(s) != 1 || s[0].Session != "emu-claude-killed" || s[0].LeftOutCount != 3 || len(s[0].Files) != 5 {
		t.Fatalf("after the kill: %+v, %v", s, err)
	}
	checkPlanted(t, s[0])
	if _, marked, _ := transcripts.Pending(c, slug); marked {
		t.Error("the mark outlived its snapshot")
	}

	inHome(t, slug, "echo rewritten > .claude/projects/r/a.jsonl; rm -r .codex .omp")
	markTranscripts(c, transcripts.SourceOf(c, "emu-claude-later", slug, workspace.KindContainer))
	archiveTranscripts(ctx, c, slug)
	if s, err = transcripts.List(c, slug); err != nil || len(s) != 2 {
		t.Fatalf("after a later session: %+v, %v", s, err)
	}
	checkPlanted(t, s[0])
}

// A CLI's whole directory replaced by a link is not entered.
func TestContainerTranscriptsLinkedDirectory(t *testing.T) {
	needDocker(t)
	c := transcriptConfig(t)
	slug := repopkg.SlugFor("/transcripts/" + t.Name())
	homeWith(t, slug, `ln -s / .codex; ln -s /etc .claude; mkdir -p .omp/agent/sessions; echo omp > .omp/agent/sessions/a.jsonl`)
	markTranscripts(c, transcripts.SourceOf(c, "s", slug, workspace.KindContainer))
	archiveTranscripts(context.Background(), c, slug)
	s, err := transcripts.List(c, slug)
	if err != nil || len(s) != 1 || len(s[0].Files) != 1 || s[0].Files[0].Path != ".omp/agent/sessions/a.jsonl" || s[0].LeftOutCount != 2 {
		t.Fatalf("%+v, %v", s, err)
	}
}

// A container session's end archives its transcripts, and the start of the next session those of one whose emu run was
// killed, before that session writes to the HOME. It calls the driver, as emu run takes this route on Linux only.
func TestContainerSessionTranscripts(t *testing.T) {
	needDocker(t)
	c, ctx := transcriptConfig(t), context.Background()
	d := Driver{Config: c}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "init")
	root := repopkg.Path{Root: dir}
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	idle := workspace.Idle{Slug: slug}
	t.Cleanup(func() { _ = d.Destroy(ctx, idle, driver.ScopeAll) })
	if err := d.Doctor(ctx, root, sys.GiB); err != nil {
		t.Fatal(err)
	}
	seed := func(made bool) {
		t.Helper()
		if seeded, err := d.Seed(ctx, idle, driver.SeedSpec{Root: root, Slug: slug}); err != nil || seeded != made {
			t.Fatalf("Seed = %v, %v; want %v", seeded, err, made)
		}
	}
	session := func(script string) {
		t.Helper()
		o := &driver.RunOptions{Tool: tool.ToolShell, Net: proxy.NetLLM, CPUs: "1", Timeout: sys.Timeout(2 * time.Minute), Extra: []string{"bash", "-ec", script}}
		if rc, err := d.Run(ctx, idle, driver.Session{Opts: o, Slug: slug}); err != nil || rc != 0 {
			t.Fatalf("session: rc %d, %v", rc, err)
		}
	}
	list := func(want int) []transcripts.Snapshot {
		t.Helper()
		s, err := transcripts.List(c, slug)
		if err != nil || len(s) != want {
			t.Fatalf("%d snapshots, %v; want %d", len(s), err, want)
		}
		return s
	}
	seed(true)
	session("cd; " + plantTranscripts)
	checkPlanted(t, list(1)[0])

	// What a killed emu run leaves: the HOME its session wrote to, and the mark.
	inHome(t, slug, "echo late > .codex/sessions/late.jsonl")
	markTranscripts(c, transcripts.SourceOf(c, "killed", slug, workspace.KindContainer))
	seed(false)
	s := list(2)
	if s[1].Session != "killed" || len(s[1].Files) != 1 || s[1].Files[0].Path != ".codex/sessions/late.jsonl" {
		t.Errorf("the killed session's snapshot: %+v", s[1])
	}
	session("rm -r ~/.codex ~/.claude")
	checkPlanted(t, list(2)[0])
}

// Deleting HOME or exporting the clone first archives a killed session's transcripts.
func TestContainerTranscriptsBeforeExportAndDeletion(t *testing.T) {
	needDocker(t)
	c := transcriptConfig(t)
	for name, step := range map[string]func(*testing.T, repopkg.Slug){
		"clean --home": func(t *testing.T, slug repopkg.Slug) {
			if err := (Driver{Config: c}).Destroy(context.Background(), workspace.Idle{Slug: slug}, driver.ScopeHome); err != nil {
				t.Fatal(err)
			}
			if exec.Command("docker", "volume", "inspect", homeVolume(slug)).Run() == nil {
				t.Error("the HOME volume is still there")
			}
		},
		"import": func(t *testing.T, slug repopkg.Slug) {
			ws := workspaceVolume(slug)
			if err := exec.Command("docker", "volume", "create", ws).Run(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = exec.Command("docker", "volume", "rm", "-f", ws).Run() })
			// The volume holds no clone, so the export itself fails; the snapshot comes before it.
			_ = containerExport(c, importer.ExportJob{Repo: "/r", Slug: slug, Out: t.TempDir(), Limit: 1 << 20})
		},
	} {
		t.Run(name, func(t *testing.T) {
			slug := repopkg.SlugFor("/transcripts/" + t.Name())
			homeWith(t, slug, plantTranscripts)
			markTranscripts(c, transcripts.SourceOf(c, "killed", slug, workspace.KindContainer))
			step(t, slug)
			s, err := transcripts.List(c, slug)
			if err != nil || len(s) != 1 {
				t.Fatalf("%+v, %v", s, err)
			}
			checkPlanted(t, s[0])
		})
	}
}

// The Linux VM route's home.tar is GNU tar's over the whole HOME: with the same planted links it archives the same.
func TestLinuxGuestTarTranscripts(t *testing.T) {
	needDocker(t)
	c := transcriptConfig(t)
	slug := repopkg.SlugFor("/transcripts/" + t.Name())
	homeWith(t, slug, plantTranscripts)
	args := append(helperArgs("-v", homeVolume(slug)+":/home/agent:ro"), "-w", "/home/agent", testinstance.Image, "bash", "-ec",
		"find . -mindepth 1 -maxdepth 1 -print0 | tar --no-xattrs --null --anchored -T - -cf -")
	var out bytes.Buffer
	cmd := exec.Command("docker", args...)
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	src := transcripts.SourceOf(c, "clone", slug, workspace.KindLinuxVM)
	s, err := transcripts.Save(c, src, transcripts.LimitsFor(1<<40), time.Now(), &out)
	if err != nil || s.LeftOutCount != 4 { // the three links, and one of the two names of a hard-linked file
		t.Fatalf("%+v, %v", s, err)
	}
	if len(s.Files) != 4 {
		t.Errorf("archived %+v", s.Files)
	}
}

// A HOME without transcripts is an empty tar, not a failure.
func TestContainerTranscriptsNone(t *testing.T) {
	needDocker(t)
	slug := repopkg.SlugFor("/transcripts/" + t.Name())
	homeWith(t, slug, "echo x > .bashrc")
	args := transcriptsArgs(homeVolume(slug), testinstance.Image)
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil || strings.Trim(string(out), "\x00") != "" {
		t.Errorf("%v\n%q", err, out)
	}
}
