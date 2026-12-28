package homeseed

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/wsscript"
)

func write(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// The policy's lexical check: the two forms of from, a to below HOME, and the deny list and emu's reserved paths
// refused by name before any file is looked at.
func TestParseEntry(t *testing.T) {
	for _, tc := range []struct{ from, to, want string }{
		{"~/.claude/CLAUDE.md", "", ""},
		{"~/.omp/agent/agents", "", ""},
		{"/opt/team/AGENTS.md", ".omp/agent/AGENTS.md", ""},
		{"/opt/team/AGENTS.md", "", ""}, // the home check is Check's: the file system decides
		{"~/x", "./a/../b", ""},
		{"", "", "give ~/PATH or an absolute path"},
		{".claude/CLAUDE.md", "", "give ~/PATH or an absolute path"},
		{"~", "", "give ~/PATH or an absolute path"},
		{"~/", "", "not ~ itself"},
		{"~/../etc/passwd", "", "not ~ itself"},
		{"~/a\nb", "", "give ~/PATH"},
		{"~/.claude/.credentials.json", "", `".credentials.json" matches`},
		{"~/.codex/auth.json", "", `"auth.json" matches`},
		{"~/.gemini/oauth_creds.json", "", `"oauth_creds.json" matches`},
		{"~/.config/emu/env", "", "~/.config/emu is a credential or session store"},
		{"~/.netrc", "", `".netrc" matches`},
		{"~/.ssh/config", "", `".ssh" matches`},
		{"~/.env.local", "", `".env.local" matches ".env.*"`},
		{"~/keys/deploy.PEM", "", `matches "*.pem"`},
		{"~/.claude/projects", "", "~/.claude/projects is a credential or session store"},
		{"~/.codex/sessions", "", `"sessions" matches`},
		{"/opt/x/id_ed25519", "x", `"id_ed25519" matches`},
		{"/opt/team/AGENTS.md", "/abs", "must be a path relative to the session's HOME"},
		{"/opt/team/AGENTS.md", "../x", "must be a path below the session's HOME"},
		{"/opt/team/AGENTS.md", ".", "must be a path below the session's HOME"},
		{"~/a", "work/x", "~/work is emu's own"},
		{"~/a", ".EMU/x", "~/.emu is emu's own"},
		{"~/a", "emu-outbox", "~/emu-outbox is emu's own"},
		{"~/a", "emu-handoff.md", "~/emu-handoff.md is emu's own"},
		{"~/a", ".emu-seed.x", "is emu's own"},
		{"~/a", ".aws/config", `".aws" matches`},
	} {
		_, err := ParseEntry(tc.from, tc.to)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%q -> %q: %v", tc.from, tc.to, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%q -> %q: %v, want %q", tc.from, tc.to, err, tc.want)
		}
	}
	if e, err := ParseEntry("/opt/a", "x/./y/"); err != nil || e.To != "x/y" || e.String() != "/opt/a -> x/y" {
		t.Errorf("to is cleaned: %+v, %v", e, err)
	}
}

// entries parses each from (and to, after "=>") for a test.
func entries(t *testing.T, specs ...string) []Entry {
	t.Helper()
	var out []Entry
	for _, s := range specs {
		from, to, _ := strings.Cut(s, "=>")
		e, err := ParseEntry(from, to)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

// Check refuses, on the host and before anything is copied, every class of source the deny list names, including
// a credential nested in a listed directory, a symlink out of a listed directory, a source outside the owner's home
// without a destination, overlapping destinations, and a seed over the size cap; each error names the path.
func TestCheckRefuses(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	emuState := filepath.Join(home, ".local", "state", "emu")
	write(t, filepath.Join(home, ".claude/skills/review/SKILL.md"), "skill\n")
	write(t, filepath.Join(home, ".claude/skills/review/.credentials.json"), "{}\n")
	write(t, filepath.Join(home, ".claude/projects/x/session.json"), "{}\n")
	write(t, filepath.Join(home, ".omp/agent/agents/worker-a.md"), "a\n")
	write(t, filepath.Join(home, ".omp/agent/auth.json"), "{}\n")
	write(t, filepath.Join(home, ".config/emu/env"), "ANTHROPIC_API_KEY=x\n")
	write(t, filepath.Join(home, ".config/tool/settings.json"), "{}\n")
	write(t, filepath.Join(emuState, "context/x"), "AGENTS.md\n")
	write(t, filepath.Join(home, "notes/plan.md"), "plan\n")
	write(t, filepath.Join(outside, "secret.md"), "outside\n")
	write(t, filepath.Join(outside, "AGENTS.md"), "team\n")
	write(t, filepath.Join(home, "linked/inner.md"), "inner\n")
	if err := os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(home, "linked/leak.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, ".omp/agent/auth.json"), filepath.Join(home, "notes/auth-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(home, "big/blob.bin")
	write(t, big, "")
	if err := os.Truncate(big, int64(MaxSize)+1); err != nil {
		t.Fatal(err)
	}
	extra := []string{filepath.Join(home, ".config/emu"), emuState}
	for _, tc := range []struct {
		name string
		e    []Entry
		want string
	}{
		{"credential nested in a listed directory", entries(t, "~/.claude/skills"), ".claude/skills/review/.credentials.json: \".credentials.json\" matches"},
		{"session store inside a listed directory", entries(t, "~/.claude"), filepath.Join(home, ".claude/projects")},
		{"login next to the listed files", entries(t, "~/.omp/agent"), filepath.Join(home, ".omp/agent/auth.json")},
		{"emu's env file in a listed directory", entries(t, "~/.config"), filepath.Join(home, ".config/emu")},
		{"emu's state directory", entries(t, "~/.local"), ".local/state/emu: it is or lies below"},
		{"symlink out of the listed directory", entries(t, "~/linked"), filepath.Join(home, "linked/leak.md") + " is a symlink that leaves"},
		{"symlink to a credential", entries(t, "~/notes"), "auth-link"},
		{"outside the home without to", entries(t, outside+"/AGENTS.md"), "lies outside your home"},
		{"through a symlink out of the home", entries(t, "~/elsewhere/AGENTS.md"), "lies outside your home"},
		{"the whole home", entries(t, "/=>root"), "holds your whole home"},
		{"missing", entries(t, "~/nowhere.md"), "nowhere.md does not exist"},
		{"overlapping destinations", entries(t, "~/.config/tool", outside+"/AGENTS.md=>.config/tool/AGENTS.md"), "another entry already seeds"},
		{"over the size cap", entries(t, "~/big"), "exceed 64 MiB"},
	} {
		if _, err := Check(home, extra, tc.e); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	s, err := Check(home, extra, entries(t, "~/.config/tool", outside+"/AGENTS.md=>.omp/agent/AGENTS.md", "~/.omp/agent/agents"))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Files(); !slices.Equal(got, []string{".config/tool/settings.json", ".omp/agent/AGENTS.md", ".omp/agent/agents/worker-a.md"}) {
		t.Errorf("files %q", got)
	}
}

// A file swapped after the check is refused when the tar is written, not copied.
func TestWriteTarRefusesASwappedFile(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, ".claude/CLAUDE.md")
	write(t, p, "rules\n")
	s, err := Check(home, nil, entries(t, "~/.claude/CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	// A new file renamed over the checked one: a different inode at the same path.
	write(t, p+".new", "other\n")
	if err := os.Rename(p+".new", p); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteTar(io.Discard); err == nil || !strings.Contains(err.Error(), "changed after it was checked") {
		t.Errorf("swapped file: %v", err)
	}
}

// refresh stages s with the record file's paths, runs HomeSeedScript on agentHome with /in moved to the staging
// directory, and writes the record from what the script printed, as the routes do. It returns the script's stderr.
func refresh(t *testing.T, s Seed, agentHome, record string) string {
	t.Helper()
	prev, err := ReadRecord(record)
	if err != nil {
		t.Fatal(err)
	}
	in := t.TempDir()
	if err := s.Stage(in, prev); err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(wsscript.HomeSeedScript, "/in/", in+"/")
	cmd := exec.Command("bash", "-c", script, "emu", agentHome)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	runErr := cmd.Run()
	if err := WriteRecord(record, Record(s.Files(), out.String(), prev, runErr == nil)); err != nil {
		t.Fatal(err)
	}
	if runErr != nil {
		t.Fatalf("home seed script: %v\n%s", runErr, stderr.String())
	}
	return stderr.String()
}

// The image's entrypoint writes a context file holding only its pointer to the guide into every HOME, so a path listed
// after a repo's first session replaces that file. One with text of its own is left and named.
func TestRefreshReplacesTheEntrypointsGuidePointer(t *testing.T) {
	host, agent, ctx := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(ctx, "emu-guide.md"), "guide\n")
	write(t, filepath.Join(agent, ".codex/AGENTS.md"), "the session's own\n")
	cmd := exec.Command("bash", "../../image/emu-entrypoint.sh", "true")
	cmd.Env = append(os.Environ(), "HOME="+agent, "EMU_CONTEXT="+ctx, "EMU_RUSTUP_SRC="+filepath.Join(ctx, "none"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("entrypoint: %v\n%s", err, out)
	}
	if !strings.Contains(read(t, filepath.Join(agent, ".claude/CLAUDE.md")), "emu-guide.md") {
		t.Fatal("the entrypoint wrote no pointer")
	}
	write(t, filepath.Join(host, ".claude/CLAUDE.md"), "owner rules\n")
	write(t, filepath.Join(host, ".codex/AGENTS.md"), "owner rules\n")
	s, err := Check(host, nil, entries(t, "~/.claude/CLAUDE.md", "~/.codex/AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "record")
	stderr := refresh(t, s, agent, record)
	if got := read(t, filepath.Join(agent, ".claude/CLAUDE.md")); got != "owner rules\n" {
		t.Errorf("CLAUDE.md = %q", got)
	}
	if got := read(t, filepath.Join(agent, ".codex/AGENTS.md")); !strings.HasPrefix(got, "the session's own\n") || !strings.Contains(stderr, ".codex/AGENTS.md") {
		t.Errorf("AGENTS.md = %q, stderr %q", got, stderr)
	}
	if rec, err := ReadRecord(record); err != nil || !slices.Equal(rec, []string{".claude/CLAUDE.md"}) {
		t.Errorf("record %q, %v", rec, err)
	}
}

// A directory the session made read-only does not stop the next refresh from replacing what emu seeded in it.
func TestRefreshIntoAReadOnlyDirectory(t *testing.T) {
	host, agent := t.TempDir(), t.TempDir()
	record := filepath.Join(t.TempDir(), "record")
	write(t, filepath.Join(host, ".claude/rules/a.md"), "rule\n")
	s, err := Check(host, nil, entries(t, "~/.claude/rules"))
	if err != nil {
		t.Fatal(err)
	}
	refresh(t, s, agent, record)
	dir := filepath.Join(agent, ".claude/rules")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	refresh(t, s, agent, record)
	if got := read(t, filepath.Join(dir, "a.md")); got != "rule\n" {
		t.Errorf("a.md = %q", got)
	}
}

// The seeded files appear in HOME; the next start replaces a file the session edited and removes one dropped from
// the host's source; a file the session or its tool wrote itself beside them, in the same directories, survives; the
// host is never written; a path HOME already held that emu did not place is left, and a symlink the session put in
// the way is not followed.
func TestRefreshIsOneWayAndDeletesOnlyWhatItPlaced(t *testing.T) {
	host, agent := t.TempDir(), t.TempDir()
	record := filepath.Join(t.TempDir(), "record")
	write(t, filepath.Join(host, ".claude/CLAUDE.md"), "owner rules\n")
	write(t, filepath.Join(host, ".omp/agent/agents/worker-a.md"), "a\n")
	write(t, filepath.Join(host, ".omp/agent/agents/worker-b.md"), "b\n")
	write(t, filepath.Join(host, ".omp/agent/agents/hook.sh"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(host, ".omp/agent/agents/hook.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("worker-a.md", filepath.Join(host, ".omp/agent/agents/default.md")); err != nil {
		t.Fatal(err)
	}
	es := entries(t, "~/.claude/CLAUDE.md", "~/.omp/agent/agents")
	check := func() Seed {
		t.Helper()
		s, err := Check(host, nil, es)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	refresh(t, check(), agent, record)
	if got := read(t, filepath.Join(agent, ".claude/CLAUDE.md")); got != "owner rules\n" {
		t.Errorf("CLAUDE.md = %q", got)
	}
	if got := read(t, filepath.Join(agent, ".omp/agent/agents/default.md")); got != "a\n" {
		t.Errorf("the symlink inside the source does not reach its target: %q", got)
	}
	if fi, err := os.Stat(filepath.Join(agent, ".omp/agent/agents/hook.sh")); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("hook.sh lost its execute bit: %v, %v", fi, err)
	}
	rec, err := ReadRecord(record)
	if err != nil || len(rec) != 5 {
		t.Fatalf("record %q, %v", rec, err)
	}

	// The session edits a seeded file; its tool writes a login next to it; it adds a file to a seeded directory.
	write(t, filepath.Join(agent, ".claude/CLAUDE.md"), "agent edit\n")
	write(t, filepath.Join(agent, ".claude/.credentials.json"), "tool login\n")
	write(t, filepath.Join(agent, ".omp/agent/agents/mine.md"), "session's own\n")
	write(t, filepath.Join(agent, ".claude/settings.json"), "tool settings\n")
	// The owner drops worker-b and starts seeding settings.json, which the tool already wrote in this HOME.
	if err := os.Remove(filepath.Join(host, ".omp/agent/agents/worker-b.md")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(host, ".claude/settings.json"), "owner settings\n")
	es = entries(t, "~/.claude/CLAUDE.md", "~/.claude/settings.json", "~/.omp/agent/agents")

	stderr := refresh(t, check(), agent, record)
	if got := read(t, filepath.Join(agent, ".claude/CLAUDE.md")); got != "owner rules\n" {
		t.Errorf("the session's edit survived the next start: %q", got)
	}
	if exists(filepath.Join(agent, ".omp/agent/agents/worker-b.md")) {
		t.Error("a file dropped from the host source survived")
	}
	for f, want := range map[string]string{".claude/.credentials.json": "tool login\n", ".omp/agent/agents/mine.md": "session's own\n",
		".claude/settings.json": "tool settings\n"} {
		if got := read(t, filepath.Join(agent, f)); got != want {
			t.Errorf("%s = %q, want it left as the session wrote it", f, got)
		}
	}
	if !strings.Contains(stderr, "~/.claude/settings.json is already in HOME") {
		t.Errorf("stderr %q: want the unplaced path named", stderr)
	}
	if rec, _ := ReadRecord(record); slices.Contains(rec, ".claude/settings.json") || !slices.Contains(rec, ".claude/CLAUDE.md") {
		t.Errorf("record %q: want what was placed and nothing else", rec)
	}
	if got := read(t, filepath.Join(host, ".claude/CLAUDE.md")); got != "owner rules\n" {
		t.Errorf("host CLAUDE.md = %q", got)
	}

	// The session swaps a seeded directory for a symlink out of HOME: nothing is written through it, the symlink
	// goes and the host's copy is back.
	target := t.TempDir()
	write(t, filepath.Join(target, "worker-a.md"), "not emu's\n")
	if err := os.RemoveAll(filepath.Join(agent, ".omp/agent/agents")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(agent, ".omp/agent/agents")); err != nil {
		t.Fatal(err)
	}
	refresh(t, check(), agent, record)
	if got := read(t, filepath.Join(target, "worker-a.md")); got != "not emu's\n" || exists(filepath.Join(target, "default.md")) {
		t.Errorf("the refresh wrote through a symlink: %q", got)
	}
	if fi, err := os.Lstat(filepath.Join(agent, ".omp/agent/agents")); err != nil || !fi.IsDir() {
		t.Errorf("the symlink was not replaced by a directory: %v, %v", fi, err)
	}
	if got := read(t, filepath.Join(agent, ".omp/agent/agents/worker-a.md")); got != "a\n" {
		t.Errorf("worker-a.md = %q, want the host's copy", got)
	}

	// An empty home_seed removes every copy it placed and nothing else.
	refresh(t, Seed{}, agent, record)
	if exists(filepath.Join(agent, ".claude/CLAUDE.md")) || !exists(filepath.Join(agent, ".claude/.credentials.json")) {
		t.Error("an empty home_seed left a copy or deleted the tool's login")
	}
	if rec, _ := ReadRecord(record); rec != nil {
		t.Errorf("record %q after an empty refresh", rec)
	}
}

// Only the paths a refresh asked for are recorded, whatever the script printed; a failed refresh keeps the old ones.
func TestRecord(t *testing.T) {
	files := []string{"a", "b/c"}
	if got := Record(files, "b/c\n.ssh/id_rsa\n../x\na\n", nil, true); !slices.Equal(got, []string{"a", "b/c"}) {
		t.Errorf("record %q", got)
	}
	if got := Record(files, "a\n", []string{"old", "a"}, false); !slices.Equal(got, []string{"old", "a"}) {
		t.Errorf("failed refresh %q", got)
	}
}

// A record line emu would not have written is never passed on for deletion.
func TestReadRecordDropsInvalidLines(t *testing.T) {
	f := filepath.Join(t.TempDir(), "rec")
	write(t, f, ".claude/CLAUDE.md\n../escape\n/abs\nwork/repo\n.ssh/config\n./x\n.omp/agent/agents/a.md\n")
	got, err := ReadRecord(f)
	if err != nil || !slices.Equal(got, []string{".claude/CLAUDE.md", ".omp/agent/agents/a.md"}) {
		t.Errorf("record %q, %v", got, err)
	}
	if err := WriteRecord(f, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an empty record was kept: %v", err)
	}
}

// Extract writes nothing outside its directory, even for a seed whose symlink leads out and that names a file below it
// (#416). Check builds no such seed.
func TestExtractNeverLeavesItsDirectory(t *testing.T) {
	dir, host, outside := t.TempDir(), t.TempDir(), resolvedDir(t)
	link, file := filepath.Join(host, "link"), filepath.Join(host, "file")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	write(t, file, "x")
	fi, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	s := Seed{items: []item{{src: link, dest: "0/link", link: outside, target: outside}, {src: file, dest: "0/link/file", id: idOf(fi)}}}
	if err := s.Extract(dir); err == nil {
		t.Error("Extract through a symlink that leaves the directory succeeded")
	}
	if left, err := os.ReadDir(outside); err != nil || len(left) != 0 {
		t.Errorf("outside the directory: %v %v, want nothing", left, err)
	}
	if got, err := os.Readlink(filepath.Join(dir, "0/link")); err != nil || got != outside {
		t.Errorf("the symlink was not extracted first (%q %v), so the test proves nothing", got, err)
	}
}

// resolvedDir is a temporary directory by its resolved path.
func resolvedDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The tar names each file by its path in HOME and keeps a symlink inside its source relative.
func TestWriteTarNames(t *testing.T) {
	home, team := t.TempDir(), t.TempDir()
	write(t, filepath.Join(team, "AGENTS.md"), "team\n")
	write(t, filepath.Join(home, ".omp/agent/agents/sub/a.md"), "a\n")
	if err := os.Symlink(filepath.Join(home, ".omp/agent/agents/sub/a.md"), filepath.Join(home, ".omp/agent/agents/top.md")); err != nil {
		t.Fatal(err)
	}
	s, err := Check(home, nil, entries(t, team+"/AGENTS.md=>.omp/agent/AGENTS.md", "~/.omp/agent/agents"))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := s.WriteTar(&b); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(&b)
	var got []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, h.Name+" "+h.Linkname)
	}
	want := []string{".omp/agent/AGENTS.md ", ".omp/agent/agents/sub/a.md ", ".omp/agent/agents/top.md sub/a.md"}
	if !slices.Equal(got, want) {
		t.Errorf("tar %q, want %q", got, want)
	}
}

// A session cannot keep its own copy of a seeded path by putting a symlink or a file where a parent directory, or the
// destination itself, belongs: the next refresh removes it and places the host's copy, and writes nothing through it.
func TestRefreshReplacesWhatBlocksAPath(t *testing.T) {
	for name, block := range map[string]func(t *testing.T, agent, out string){
		"parent symlink": func(t *testing.T, agent, out string) {
			if err := os.RemoveAll(filepath.Join(agent, ".claude")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(out, filepath.Join(agent, ".claude")); err != nil {
				t.Fatal(err)
			}
		},
		"parent is a file": func(t *testing.T, agent, out string) {
			if err := os.RemoveAll(filepath.Join(agent, ".claude")); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(agent, ".claude"), "a file\n")
		},
		"destination symlink": func(t *testing.T, agent, out string) {
			dest := filepath.Join(agent, ".claude/CLAUDE.md")
			if err := os.Remove(dest); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(out, "CLAUDE.md"), dest); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			host, agent, record, out := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "rec"), t.TempDir()
			t.Setenv("HOME", host)
			write(t, filepath.Join(host, ".claude/CLAUDE.md"), "owner rules\n")
			s, err := Check(host, nil, entries(t, "~/.claude/CLAUDE.md"))
			if err != nil {
				t.Fatal(err)
			}
			refresh(t, s, agent, record)
			block(t, agent, out)
			refresh(t, s, agent, record)
			dest := filepath.Join(agent, ".claude/CLAUDE.md")
			if got := read(t, dest); got != "owner rules\n" {
				t.Errorf("CLAUDE.md = %q, want the host's copy", got)
			}
			if fi, err := os.Lstat(dest); err != nil || !fi.Mode().IsRegular() {
				t.Errorf("destination is not a regular file: %v, %v", fi, err)
			}
			if exists(filepath.Join(out, "CLAUDE.md")) {
				t.Error("the refresh wrote through a symlink")
			}
			if rec, _ := ReadRecord(record); !slices.Equal(rec, []string{".claude/CLAUDE.md"}) {
				t.Errorf("record %q", rec)
			}
		})
	}
}

// Unplaced names the paths the script did not report placing.
func TestUnplaced(t *testing.T) {
	if got := Unplaced([]string{"a", "b/c", "d"}, "d\na\nzzz\n"); !slices.Equal(got, []string{"b/c"}) {
		t.Errorf("unplaced %q", got)
	}
}

// A nested repository's .git never enters a session, at any depth.
func TestCheckSkipsNestedGit(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, "skills/review/SKILL.md"), "s\n")
	write(t, filepath.Join(home, "skills/review/.git/config"), "[remote]\n")
	write(t, filepath.Join(home, "skills/.git"), "gitdir: ../x\n")
	write(t, filepath.Join(home, "skills/other/.GIT/config"), "[remote]\n")
	s, err := Check(home, nil, entries(t, "~/skills"))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Files(); !slices.Equal(got, []string{"skills/review/SKILL.md"}) {
		t.Errorf("files %q", got)
	}
}

// A store reached through a symlinked ancestor is judged by the path as written too.
func TestCheckRefusesStoreBehindSymlinkedParent(t *testing.T) {
	home, elsewhere := t.TempDir(), t.TempDir()
	write(t, filepath.Join(elsewhere, "gh/hosts.yml"), "x\n")
	if err := os.Symlink(elsewhere, filepath.Join(home, ".config")); err != nil {
		t.Fatal(err)
	}
	_, err := Check(home, nil, entries(t, "~/.config=>cfg"))
	if err == nil || !strings.Contains(err.Error(), filepath.Join(home, ".config/gh")) {
		t.Errorf("err = %v, want one naming %s", err, filepath.Join(home, ".config/gh"))
	}
}

func TestDeniedNewNames(t *testing.T) {
	for _, n := range []string{".envrc", ".dev.vars", "prod.env", "credentials.toml", "credentials.tfrc.json", ".vault-token",
		"AuthKey.p8", "a.ppk", "store.jks", "db.kdbx", "terraform.tfstate", "terraform.tfstate.backup", ".sentryclirc", "fish_history"} {
		if DeniedName("dir/"+n) == "" {
			t.Errorf("%s is not denied", n)
		}
		home := t.TempDir()
		write(t, filepath.Join(home, "d", n), "x\n")
		if _, err := Check(home, nil, entries(t, "~/d")); err == nil {
			t.Errorf("%s was seeded", n)
		}
	}
	if DeniedName("notes/environment.md") != "" {
		t.Error("environment.md is denied")
	}
}

func TestDeniedBelowIsCaseInsensitive(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a/.GIT/config"), "x\n")
	if rel, why, err := DeniedBelow(dir); err != nil || why == "" || rel != "a/.GIT" {
		t.Errorf("DeniedBelow = %q, %q, %v", rel, why, err)
	}
	if DeniedName("x/.ENV") == "" || DeniedName("x/.KUBE") == "" {
		t.Error("deny names are case-sensitive")
	}
}

// A seeded directory that becomes a file or a symlink of the same name on the host takes the place of the directory the
// deleted copies leave empty. One that still holds a file of the tool's is kept, with that file, and named.
func TestRefreshReplacesADirectoryItsCopiesLeaveEmpty(t *testing.T) {
	for name, become := range map[string]func(host string) error{
		"file": func(host string) error {
			return os.WriteFile(filepath.Join(host, "skills/a"), []byte("now a file\n"), 0o644)
		},
		"link": func(host string) error { return os.Symlink("b", filepath.Join(host, "skills/a")) },
	} {
		for _, toolFile := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, tool file %v", name, toolFile), func(t *testing.T) {
				host, agent := t.TempDir(), t.TempDir()
				record := filepath.Join(t.TempDir(), "record")
				write(t, filepath.Join(host, "skills/a/deep/SKILL.md"), "a\n")
				write(t, filepath.Join(host, "skills/a/x/y.md"), "y\n")
				write(t, filepath.Join(host, "skills/b/SKILL.md"), "b\n")
				check := func() Seed {
					t.Helper()
					s, err := Check(host, nil, entries(t, "~/skills"))
					if err != nil {
						t.Fatal(err)
					}
					return s
				}
				refresh(t, check(), agent, record)
				if toolFile {
					write(t, filepath.Join(agent, "skills/a/cache"), "the tool's\n")
				}
				if err := os.RemoveAll(filepath.Join(host, "skills/a")); err != nil {
					t.Fatal(err)
				}
				if err := become(host); err != nil {
					t.Fatal(err)
				}
				stderr := refresh(t, check(), agent, record)
				rec, err := ReadRecord(record)
				if err != nil {
					t.Fatal(err)
				}
				if toolFile {
					if read(t, filepath.Join(agent, "skills/a/cache")) != "the tool's\n" || !strings.Contains(stderr, "~/skills/a is already in HOME") || slices.Contains(rec, "skills/a") {
						t.Errorf("record %q, stderr %q; want the tool's directory kept and named", rec, stderr)
					}
					return
				}
				if fi, err := os.Lstat(filepath.Join(agent, "skills/a")); err != nil || fi.IsDir() || !slices.Contains(rec, "skills/a") {
					t.Errorf("skills/a is %v, %v, record %q, stderr %q; want the host's copy placed", fi, err, rec, stderr)
				}
			})
		}
	}
}

// The directories go up to HOME, which stays, but never through a symlink the session put in their place.
func TestRefreshRemovesNoDirectoryThroughASymlink(t *testing.T) {
	host, agent, outside := t.TempDir(), t.TempDir(), t.TempDir()
	record := filepath.Join(t.TempDir(), "record")
	write(t, filepath.Join(host, "one/two/f.md"), "f\n")
	write(t, filepath.Join(host, "skills/a/SKILL.md"), "a\n")
	s, err := Check(host, nil, entries(t, "~/one", "~/skills"))
	if err != nil {
		t.Fatal(err)
	}
	refresh(t, s, agent, record)
	if err := os.RemoveAll(filepath.Join(agent, "skills")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(outside, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(agent, "skills")); err != nil {
		t.Fatal(err)
	}
	refresh(t, Seed{}, agent, record)
	if exists(filepath.Join(agent, "one")) || !exists(agent) {
		t.Error("the empty directories stayed, or HOME went")
	}
	if !exists(filepath.Join(outside, "a")) || !exists(filepath.Join(agent, "skills")) {
		t.Error("a directory behind the session's symlink, or the symlink, went")
	}
}
