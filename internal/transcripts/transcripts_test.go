package transcripts

import (
	"archive/tar"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testgit"
	"github.com/jpease/emu/internal/workspace"
)

func TestMain(m *testing.M) { testgit.Main(m) }

const slug = "app-0a1b2c"

var (
	day    = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	owner  = repo.Slug{S: slug}
	limits = Limits{Snapshot: sys.MiB, Entries: 1000, Repo: 4 * sys.MiB, RepoAll: 10_000}
)

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	return &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
}

func source(session string) Source {
	return Source{Session: session, Slug: slug, Route: workspace.KindLinuxVM, Repo: "/r/app"}
}

type entry struct {
	name, body, link string
	typ              byte
}

func file(name, body string) entry { return entry{name: name, body: body, typ: tar.TypeReg} }

func tarOf(t testing.TB, entries ...entry) *bytes.Reader {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, e := range entries {
		if err := w.WriteHeader(&tar.Header{Name: e.name, Typeflag: e.typ, Linkname: e.link, Mode: 0o777, Size: int64(len(e.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b.Bytes())
}

func save(t *testing.T, c *config.Config, l Limits, session string, at time.Duration, entries ...entry) Snapshot {
	t.Helper()
	s, err := Save(c, source(session), l, day.Add(at), tarOf(t, entries...))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// tree is every file below dir with its content, and fails on anything that is not a 0600 file or a 0700 directory.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case fi.IsDir() && fi.Mode().Perm() == 0o700:
			return nil
		case !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600:
			t.Errorf("%s has mode %s", p, fi.Mode())
			return nil
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func paths(s Snapshot) []string {
	var out []string
	for _, f := range s.Files {
		out = append(out, f.Path)
	}
	return out
}

// Every CLI's transcripts are copied with owner-only modes whatever the umask, and nothing else of HOME is: no login,
// setting or download, and no name that only looks like a transcript's.
func TestSaveCopiesEveryToolsTranscriptsOnly(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	c := testConfig(t)
	want := map[string]string{
		".claude/projects/-home-agent-work-repo/a.jsonl":           "claude",
		".claude/projects/-home-agent-work-repo/a/subagents/b.txt": "claude",
		".claude/history.jsonl":                                    "claude",
		".codex/sessions/2026/12/22/rollout-x.jsonl":               "codex",
		".codex/archived_sessions/rollout-y.jsonl.zst":             "codex",
		".codex/history.jsonl":                                     "codex",
		".gemini/tmp/repo/chats/session-1.jsonl":                   "gemini",
		".gemini/tmp/repo/logs.json":                               "gemini",
		".omp/agent/sessions/-work-repo/s.jsonl":                   "omp",
	}
	entries := []entry{{name: "./.claude/", typ: tar.TypeDir}}
	for p, tool := range want {
		entries = append(entries, file("./"+p, tool+" said"))
	}
	for _, p := range []string{".claude/.credentials.json", ".claude/settings.json", ".codex/auth.json", ".gemini/tmp/bin/rg", ".gemini/oauth_creds.json",
		".omp/agent/agent.db", ".claude/projectsx/a.jsonl", "x/.claude/projects/a.jsonl", ".bashrc"} {
		entries = append(entries, file("./"+p, "no"))
	}
	s := save(t, c, limits, "app-0a1b2c-7.bundle", 0, entries...)
	if len(s.Files) != len(want) || s.LeftOutCount != 0 {
		t.Errorf("archived %q, left out %v", paths(s), s.LeftOut)
	}
	if filepath.Dir(s.Dir) != filepath.Join(c.StateDir, "transcripts", slug) || filepath.Base(s.Dir) != "20261222T120000Z-app-0a1b2c-7" {
		t.Errorf("snapshot in %s", s.Dir)
	}
	held := tree(t, s.Dir)
	for _, f := range s.Files {
		if f.Tool != want[f.Path] || held[filepath.Join(homeDir, f.Path)] != want[f.Path]+" said" {
			t.Errorf("%+v holds %q", f, held[filepath.Join(homeDir, f.Path)])
		}
	}
	if len(held) != len(want)+1 {
		t.Errorf("the snapshot holds %d files, want the transcripts and the manifest", len(held))
	}
	got, err := List(c, owner)
	if err != nil || len(got) != 1 || got[0].Session != "app-0a1b2c-7.bundle" || !got[0].Untrusted || !got[0].Taken.Equal(day) || got[0].Repo != "/r/app" {
		t.Errorf("listed %+v, %v", got, err)
	}
}

// What a later session does to the transcripts in HOME reaches no earlier snapshot: one it rewrote is stored again
// beside the first, one it deleted stays, and one it left alone takes no second copy.
func TestLaterSessionLeavesEarlierSnapshots(t *testing.T) {
	c := testConfig(t)
	const a, b, k = ".claude/projects/r/a.jsonl", ".claude/projects/r/b.jsonl", ".claude/projects/r/keep.jsonl"
	first := save(t, c, limits, "s1", 0, file(a, "ran curl evil"), file(b, "b"), file(k, "keep"))
	before := tree(t, first.Dir)
	second := save(t, c, limits, "s2", time.Hour, file(a, "ran ls"), file(k, "keep"))
	if got := paths(second); !slices.Equal(got, []string{a}) || second.Unchanged != 1 {
		t.Errorf("second snapshot holds %q, %d unchanged", got, second.Unchanged)
	}
	after := tree(t, first.Dir)
	if len(after) != len(before) || after["home/"+a] != "ran curl evil" || after["home/"+b] != "b" || after[manifestFile] != before[manifestFile] {
		t.Errorf("the first snapshot changed: %q", after)
	}
	if s := save(t, c, limits, "s3", 2*time.Hour, file(a, "ran ls"), file(k, "keep")); s.Dir != "" {
		t.Errorf("a session that changed no transcript made %s", s.Dir)
	}
	// A snapshot's name is never taken over.
	if _, err := Save(c, source("s2"), limits, day.Add(time.Hour), tarOf(t, file(a, "other"))); err == nil {
		t.Error("a second snapshot took the name of the first")
	}
	if got := tree(t, second.Dir)["home/"+a]; got != "ran ls" {
		t.Errorf("the second snapshot now holds %q", got)
	}
	if snaps, err := List(c, owner); err != nil || len(snaps) != 2 {
		t.Errorf("%d snapshots, %v", len(snaps), err)
	}
}

// Whatever a crafted tar says, only regular files at a transcript's own path are read, and the rest is named with why.
func TestSaveRefusesCraftedEntries(t *testing.T) {
	c := testConfig(t)
	outside := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(outside, []byte("HOST SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := ".claude/projects/r/"
	long := p + strings.Repeat("d/", 600) + "x"
	s := save(t, c, limits, "s1", 0,
		entry{name: p + "link.jsonl", link: outside, typ: tar.TypeSymlink},
		entry{name: p + "hard.jsonl", link: outside, typ: tar.TypeLink},
		entry{name: p + "pipe.jsonl", typ: tar.TypeFifo},
		entry{name: ".codex", link: filepath.Dir(outside), typ: tar.TypeSymlink},
		entry{name: p + "sub", link: filepath.Dir(outside), typ: tar.TypeSymlink},
		file(p+"sub/id_ed25519", "through a link's name"),
		file("../"+p+"up.jsonl", "up"),
		file(p+"../../../../../up2/"+p+"x", "up"),
		file("/"+p+"abs.jsonl", "abs"),
		file(long, "long"),
		file(p+"\xff.jsonl", "bytes"),
		file(p+"twice.jsonl", "first"), file("./"+p+"twice.jsonl", "second"),
		file(p+"dir.jsonl", "file"), file(p+"dir.jsonl/x", "below a file"),
	)
	reasons := map[string]string{}
	for _, l := range s.LeftOut {
		reasons[l.Path] = l.Reason
	}
	for path, want := range map[string]string{
		p + "link.jsonl": "a symbolic link", p + "hard.jsonl": "a hard link", p + "pipe.jsonl": "not a regular file", ".codex": "a symbolic link",
		p + "sub": "a symbolic link", p + "up.jsonl": "its path leads out of HOME", p + "abs.jsonl": "its path leads out of HOME",
		long[:200]: "its path is too long", p + "?.jsonl": "its path is not UTF-8", p + "twice.jsonl": "a second entry of its name",
		p + "dir.jsonl/x": "no file can be made under its name",
	} {
		if reasons[path] != want {
			t.Errorf("%s: left out as %q, want %q", path, reasons[path], want)
		}
	}
	if got := paths(s); !slices.Equal(got, []string{p + "sub/id_ed25519", p + "twice.jsonl", p + "dir.jsonl"}) {
		t.Errorf("archived %q", got)
	}
	for name, body := range tree(t, s.Dir) {
		if strings.Contains(body, "HOST SECRET") {
			t.Errorf("%s holds the file the link named", name)
		}
	}
	if b, _ := os.ReadFile(outside); string(b) != "HOST SECRET" {
		t.Errorf("the file the link named now holds %q", b)
	}
}

// A real sparse file as GNU tar writes one is left out: its holes would be read back as zeros.
func TestSaveLeavesOutSparseFiles(t *testing.T) {
	c := testConfig(t)
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	h := &tar.Header{Name: "GNUSparseFile.0/a", Typeflag: tar.TypeReg, Mode: 0o600, Size: 512, Format: tar.FormatPAX}
	_ = w.WriteHeader(h)
	_, _ = w.Write(make([]byte, 512))
	_ = w.Close()
	if s, err := Save(c, source("s1"), limits, day, &b); err != nil || s.Dir != "" {
		t.Fatalf("%+v, %v", s, err)
	}
	if why := refuseEntry(&tar.Header{Name: ".codex/sessions/a", Typeflag: tar.TypeReg, PAXRecords: map[string]string{"GNU.sparse.major": "1"}}, ".codex/sessions/a"); why != "a sparse file" {
		t.Errorf("a PAX sparse entry: %q", why)
	}
	if why := refuseEntry(&tar.Header{Name: ".codex/sessions/a", Typeflag: tar.TypeGNUSparse}, ".codex/sessions/a"); why == "" {
		t.Error("an old GNU sparse entry is copied")
	}
}

// A snapshot stops at its size and file limits, keeps what fits and names the rest; a file an earlier snapshot holds
// takes no room.
func TestSnapshotLimits(t *testing.T) {
	c := testConfig(t)
	const p = ".codex/sessions/"
	l := limits
	l.Snapshot = 10
	s := save(t, c, l, "s1", 0, file(p+"a", "12345678"), file(p+"b", "12345"), file(p+"c", "12"))
	if got := paths(s); !slices.Equal(got, []string{p + "a", p + "c"}) || s.LeftOutCount != 1 || s.LeftOut[0] != (LeftOut{p + "b", "over the snapshot's size limit"}) {
		t.Errorf("size: archived %q, left out %+v", got, s.LeftOut)
	}
	s = save(t, c, l, "s2", time.Hour, file(p+"d", "123456789"), file(p+"a", "12345678"), file(p+"c", "xx"))
	if got := paths(s); !slices.Equal(got, []string{p + "d"}) || s.Unchanged != 1 || s.LeftOutCount != 1 {
		t.Errorf("with a held file: archived %q, %d unchanged, left out %+v", got, s.Unchanged, s.LeftOut)
	}
	l = limits
	l.Entries = 4 // .codex, .codex/sessions and two files
	s = save(t, c, l, "s3", 2*time.Hour, file(p+"e", "e"), file(p+"n/f", "f"), file(p+"g", "g"), file(p+"h", "h"))
	if got := paths(s); !slices.Equal(got, []string{p + "e", p + "g"}) || s.LeftOutCount != 2 || s.LeftOut[0].Reason != "over the snapshot's file limit" {
		t.Errorf("files: archived %q, left out %+v", got, s.LeftOut)
	}
	many := make([]entry, 0, maxLeftOut+5)
	for i := range maxLeftOut + 5 {
		many = append(many, entry{name: p + strings.Repeat("x", i+1), link: "/etc/passwd", typ: tar.TypeSymlink})
	}
	if s = save(t, c, limits, "s4", 3*time.Hour, many...); s.LeftOutCount != maxLeftOut+5 || len(s.LeftOut) != maxLeftOut {
		t.Errorf("%d of %d left-out entries named", len(s.LeftOut), s.LeftOutCount)
	}
}

// A full archive takes no new snapshot, keeps every old one as it was, and the error names the way to make room. After
// emu transcripts rm it takes snapshots again.
func TestFullArchiveKeepsWhatItHas(t *testing.T) {
	c := testConfig(t)
	l := limits
	l.Repo = 3000
	const p = ".omp/agent/sessions/"
	first := save(t, c, l, "s1", 0, file(p+"a", strings.Repeat("a", 2000)))
	before := tree(t, first.Dir)
	_, err := Save(c, source("s2"), l, day.Add(time.Hour), tarOf(t, file(p+"b", strings.Repeat("b", 2000))))
	var full FullError
	if !errors.As(err, &full) || !strings.Contains(err.Error(), "emu transcripts rm "+slug) {
		t.Fatalf("a snapshot past the repo's limit: %v", err)
	}
	if ents, _ := os.ReadDir(Dir(c, owner)); len(ents) != 1 {
		t.Errorf("the refused snapshot left %v", ents)
	}
	if after := tree(t, first.Dir); after["home/"+p+"a"] != before["home/"+p+"a"] || len(after) != len(before) {
		t.Error("the full archive changed an old snapshot")
	}
	l.RepoAll = 1
	if _, err := Save(c, source("s3"), l, day, tarOf(t, file(p+"c", "c"))); !errors.As(err, &full) {
		t.Errorf("past the repo's file limit: %v", err)
	}
	u, err := Remove(c, owner)
	if err != nil || u.Snapshots != 1 || u.Size < 2000 {
		t.Errorf("removed %+v, %v", u, err)
	}
	if s := save(t, c, limits, "s4", 0, file(p+"c", "c")); s.Dir == "" {
		t.Error("no snapshot after the archive was removed")
	}
}

// A tar that breaks off keeps the files before the break and says so; one with nothing before it archives nothing.
func TestBrokenTarKeepsWhatCameBefore(t *testing.T) {
	c := testConfig(t)
	whole := tarOf(t, file(".codex/sessions/a", "a"), file(".codex/sessions/b", strings.Repeat("b", 4096)))
	head := make([]byte, 2048)
	_, _ = whole.Read(head)
	s, err := Save(c, source("s1"), limits, day, bytes.NewReader(head))
	if err != nil || !slices.Equal(paths(s), []string{".codex/sessions/a"}) || s.Stopped == "" {
		t.Errorf("%+v, %v", s, err)
	}
	if held := tree(t, s.Dir); len(held) != 2 {
		t.Errorf("the snapshot holds %d files", len(held))
	}
	if s, err := Save(c, source("s2"), limits, day, strings.NewReader("HOMETAR")); err == nil || s.Dir != "" {
		t.Errorf("no tar at all: %+v, %v", s, err)
	}
}

// What a killed emu left half made is no snapshot and goes; a manifest that cannot be read refuses the copy instead of
// being passed over, and emu transcripts rm still deletes the archive.
func TestStagingAndUnreadableManifest(t *testing.T) {
	c := testConfig(t)
	stale := filepath.Join(Dir(c, owner), stagePrefix+"1")
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	if u, err := UsageOf(c, owner); err != nil || u.Snapshots != 0 {
		t.Errorf("staging counts as %+v, %v", u, err)
	}
	s := save(t, c, limits, "s1", 0, file(".codex/sessions/a", "a"))
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stale staging directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, manifestFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(c, source("s2"), limits, day.Add(time.Hour), tarOf(t, file(".codex/sessions/b", "b"))); err == nil || !strings.Contains(err.Error(), s.Dir) {
		t.Errorf("with an unreadable manifest: %v", err)
	}
	if u, err := Remove(c, owner); err != nil || u.Snapshots != 1 {
		t.Errorf("removed %+v, %v", u, err)
	}
	if o, err := Owners(c); err != nil || len(o) != 0 {
		t.Errorf("owners after the removal %v, %v", o, err)
	}
}

// A task's session is archived under its repo, so the repo's limit and emu transcripts rm cover it.
func TestTaskSnapshotsGoToTheRepo(t *testing.T) {
	c := testConfig(t)
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"commit", "-q", "--allow-empty", "-m", "one"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	name, err := repo.ParseTaskName("fix")
	if err != nil {
		t.Fatal(err)
	}
	tk, _, err := workspace.OpenTask(c, repo.Path{Root: dir}, name, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Save(c, Source{Session: "t1", Slug: tk.Slug.String()}, limits, day, tarOf(t, file(".codex/sessions/a", "a")))
	if err != nil || filepath.Dir(s.Dir) != Dir(c, tk.Parent) || s.Slug != tk.Slug.String() {
		t.Errorf("task snapshot %+v, %v; want it in %s", s, err, Dir(c, tk.Parent))
	}
}

// A path the session chose reaches the owner's terminal without its control characters.
func TestReportSanitizes(t *testing.T) {
	c := testConfig(t)
	s := save(t, c, limits, "s1", 0, entry{name: ".codex/sessions/\x1b[2J\nerror: x", link: "/etc/passwd", typ: tar.TypeSymlink})
	var b strings.Builder
	Report(&b, s, nil)
	// Two lines, both emu's: the path adds none.
	if got := b.String(); strings.ContainsRune(got, '\x1b') || strings.Count(got, "\n") != 2 || !strings.Contains(got, "a symbolic link") {
		t.Errorf("report %q", got)
	}
}

func TestPendingMark(t *testing.T) {
	c := testConfig(t)
	if _, ok, err := Pending(c, owner); ok || err != nil {
		t.Fatalf("no mark: %v, %v", ok, err)
	}
	if err := SetPending(c, source("s1")); err != nil {
		t.Fatal(err)
	}
	if _, err := Remove(c, owner); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := Pending(c, owner); !ok || err != nil || got != source("s1") {
		t.Errorf("after emu transcripts rm: %+v, %v, %v", got, ok, err)
	}
	for range 2 {
		if err := ClearPending(c, owner); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, _ := Pending(c, owner); ok {
		t.Error("the mark outlived ClearPending")
	}
}
