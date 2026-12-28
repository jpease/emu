package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
)

// stageContext writes a staged GitHub context directory as emu run leaves it.
func (r *rig) stageContext(files map[string]string) string {
	r.t.Helper()
	dir := r.t.TempDir()
	for n, s := range files {
		writeFile(r.t, filepath.Join(dir, n), s)
	}
	return dir
}

func (r *rig) runWithContext(dir string) (int, error) {
	return r.d.Run(context.Background(), r.idle(), driver.Session{Opts: r.opts(), Slug: r.slug, GitHubContext: dir})
}

// tarFiles reads a tar into name -> content and name -> mode, failing on anything but regular files.
func tarFiles(t *testing.T, b []byte) (map[string]string, map[string]int64) {
	t.Helper()
	files, modes := map[string]string{}, map[string]int64{}
	tr := tar.NewReader(bytes.NewReader(b))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, modes
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			t.Fatalf("%s: type %c", h.Name, h.Typeflag)
		}
		data, _ := io.ReadAll(tr)
		files[h.Name], modes[h.Name] = string(data), h.Mode
	}
}

// The staged context goes in as one tar on the guest admin's ssh, is installed by root at macLayout.context root-owned
// and read-only, and EMU_CONTEXT names it in the tool's environment; nothing else touches it.
func TestGitHubContextInstalledReadOnlyOutsideTheWorkspace(t *testing.T) {
	r := newRig(t)
	r.seed()
	staged := map[string]string{"issue-84.md": "# UNTRUSTED INPUT: issue 84\n", "issue-84.json": "{}\n"}
	if rc, err := r.runWithContext(r.stageContext(staged)); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v", rc, err)
	}
	if got := r.log(); !ranBeforeTool(got, "ssh install github context") || !ranBeforeTool(got, "ssh receive env") {
		t.Errorf("session events %q; want the context and the environment installed before the tool", got)
	}
	if u := r.users["install github context"]; u != "admin" {
		t.Errorf("context installed as %q; want the guest admin (the agent cannot make root-owned files)", u)
	}
	files, modes := tarFiles(t, []byte(r.stdins["install github context"]))
	if !maps.Equal(files, staged) {
		t.Errorf("context tar %q; want %q", files, staged)
	}
	for n, m := range modes {
		if m != 0o444 {
			t.Errorf("%s mode %o in the tar; want 0444", n, m)
		}
	}
	cmd := r.remote(macLayout.context)
	for _, want := range []string{"/usr/bin/sudo", "-n", `/bin/rm -rf "$d" "$d.new"`, "/bin/mkdir -m 700", "/usr/bin/tar -xf - -C",
		"/usr/sbin/chown -R root:wheel", "/bin/chmod -R a=rX", `/bin/mv "$d.new" "$d"`, macLayout.context} {
		if !strings.Contains(cmd, want) {
			t.Errorf("install command lacks %q:\n%s", want, cmd)
		}
	}
	if out, err := exec.Command("/bin/bash", "-n", "-c", macLayout.installScript()).CombinedOutput(); err != nil {
		t.Errorf("install script: %v\n%s", err, out)
	}
	if env := r.stdins["receive env"]; !strings.Contains(env, envFile([]string{"EMU_CONTEXT=" + macLayout.context})) {
		t.Errorf("session environment lacks EMU_CONTEXT:\n%s", env)
	}
	n := 0
	for _, c := range r.remotes {
		if strings.Contains(c, macLayout.context) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d guest commands name %s; want only the install (export, status and the tars never see it)", n, macLayout.context)
	}
}

// macLayout.context lies outside everything the store keeps of a session: the agent's home (home.tar), the clone
// (repo.tar) and emu's own files.
func TestGitHubContextOutsideHomeAndRepoTars(t *testing.T) {
	for _, dir := range []string{macLayout.home, macLayout.work, macLayout.repo, macLayout.emu} {
		if macLayout.context == dir || strings.HasPrefix(macLayout.context, dir+"/") {
			t.Errorf("%s lies in %s", macLayout.context, dir)
		}
	}
	if !strings.HasPrefix(macLayout.context, "/private/var/") {
		t.Errorf("%s is not under /private/var, which the agent cannot write", macLayout.context)
	}
	for name, c := range map[string]string{"home.tar": builtinHomeTar, "repo.tar": macLayout.repoTarCommand()} {
		if strings.Contains(c, macLayout.context) || strings.Contains(c, "/private/var") {
			t.Errorf("%s command names the context: %s", name, c)
		}
	}
}

// A session without staged context installs none and sets no EMU_CONTEXT; a session without the guest admin's name
// (its self-check and refresh steps need the admin's login) refuses before booting anything.
func TestGitHubContextOnlyWhenStaged(t *testing.T) {
	r := newRig(t)
	r.seed()
	if _, err := r.runSession(r.opts()); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(r.log(), "ssh install github context") || strings.Contains(r.stdins["receive env"], "EMU_CONTEXT") {
		t.Errorf("context without --issue: %q\n%s", r.log(), r.stdins["receive env"])
	}

	r2 := newRig(t)
	r2.seed()
	if err := os.Remove(r2.d.keys().adminUser()); err != nil {
		t.Fatal(err)
	}
	if _, err := r2.runSession(r2.opts()); err == nil || !strings.Contains(err.Error(), "emu vm golden create") {
		t.Errorf("no admin-user: %v", err)
	}
	if len(r2.log()) != 0 {
		t.Errorf("booted without the admin's name: %q", r2.log())
	}
}

// tarEntry is one entry of a home.tar fixture.
type tarEntry struct {
	name, body, link string
	typ              byte
}

func tarOf(t *testing.T, entries ...tarEntry) string {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Linkname: e.link, Mode: 0o644}
		if e.typ == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if e.typ == tar.TypeDir {
			h.Mode = 0o755
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func reg(name, body string) tarEntry { return tarEntry{name: name, body: body, typ: tar.TypeReg} }

var outboxDirEntry = tarEntry{name: "./emu-outbox/", typ: tar.TypeDir}

const draftA = "---\ntitle: Task: add the export check\n---\n## Description\nbody\n"

// The outbox is read from the store's home.tar with the limits of the container routes: regular *.md files directly
// in it, symlinks, hard links and oversized drafts counted and left out, other files and deeper entries ignored.
func TestReadOutboxFromTheStore(t *testing.T) {
	many := []tarEntry{outboxDirEntry}
	for i := range ghctx.MaxDrafts + 3 {
		many = append(many, reg(fmt.Sprintf("./emu-outbox/d%03d.md", i), draftA))
	}
	for _, tc := range []struct {
		name    string
		home    string // "" for no home.tar
		drafts  []string
		skipped int
	}{
		{name: "no home.tar"},
		{name: "no outbox", home: tarOf(t, reg("./.zshrc", "x"))},
		{name: "drafts", home: tarOf(t, outboxDirEntry,
			reg("./emu-outbox/a.md", draftA),
			tarEntry{name: "./emu-outbox/link.md", link: "/Users/agent/.ssh/id_ed25519", typ: tar.TypeSymlink},
			tarEntry{name: "./emu-outbox/hard.md", link: "./.zshrc", typ: tar.TypeLink},
			reg("./emu-outbox/big.md", strings.Repeat("x", ghctx.MaxDraftBytes+1)),
			reg("./emu-outbox/notes.txt", "not a draft"),
			reg("./emu-outbox/sub/c.md", draftA),
			reg("./work/emu-outbox/d.md", draftA),
		), drafts: []string{"a.md"}, skipped: 3},
		{name: "outbox is a symlink", home: tarOf(t,
			tarEntry{name: "./emu-outbox", link: "/private/etc", typ: tar.TypeSymlink},
			reg("./emu-outbox/a.md", draftA),
		)},
		{name: "past MaxDrafts", home: tarOf(t, many...), skipped: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if tc.home != "" {
				writeFile(t, r.d.ws(r.slug).path(homeTar), tc.home)
			}
			raw, skipped, err := r.d.readOutbox(r.slug)
			if err != nil {
				t.Fatal(err)
			}
			drafts, refused, err := ghctx.ReadDrafts(raw)
			if err != nil || len(refused) != 0 {
				t.Fatalf("ReadDrafts: %v, refused %+v", err, refused)
			}
			if skipped != tc.skipped {
				t.Errorf("skipped %d; want %d", skipped, tc.skipped)
			}
			if tc.name == "past MaxDrafts" {
				if len(drafts) != ghctx.MaxDrafts {
					t.Errorf("%d drafts; want %d", len(drafts), ghctx.MaxDrafts)
				}
				return
			}
			var names []string
			for _, d := range drafts {
				names = append(names, d.File)
			}
			if !slices.Equal(names, tc.drafts) {
				t.Errorf("drafts %q; want %q", names, tc.drafts)
			}
		})
	}
}

// A killed session's drafts are in its leftover clone, not the store: emu outbox refuses, naming emu import, and
// lists them once the driver's recovery has exported the clone into the store.
func TestReadOutboxAfterAKilledSession(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.leftoverClone(999)
	r.guestSeeded = true
	r.homeTar = tarOf(t, outboxDirEntry, reg("./emu-outbox/claim.md", draftA))
	var ref sys.Refusal
	if _, _, err := r.d.readOutbox(r.slug); !errors.As(err, &ref) || ref.Try != "emu import" {
		t.Fatalf("leftover clone: %v", err)
	}
	job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
	if err := r.d.Export(context.Background(), r.idle(), job); err != nil {
		t.Fatal(err)
	}
	raw, skipped, err := r.d.readOutbox(r.slug)
	if err != nil || skipped != 0 {
		t.Fatalf("after recovery: skipped %d, %v", skipped, err)
	}
	if drafts, _, err := ghctx.ReadDrafts(raw); err != nil || len(drafts) != 1 || drafts[0].File != "claim.md" {
		t.Errorf("after recovery: %+v, %v", drafts, err)
	}
}

// A home.tar the guest's agent wrote may hold one name twice; both entries are refused, so neither can be shown
// and the other sent.
func TestReadOutboxRefusesRepeatedEntryNames(t *testing.T) {
	r := newRig(t)
	writeFile(t, r.d.ws(r.slug).path(homeTar), tarOf(t, outboxDirEntry,
		reg("./emu-outbox/a.md", draftA),
		reg("./emu-outbox/b.md", draftA),
		reg("./emu-outbox/a.md", strings.Replace(draftA, "export check", "other thing", 1)),
	))
	raw, _, err := r.d.readOutbox(r.slug)
	if err != nil {
		t.Fatal(err)
	}
	drafts, refused, err := ghctx.ReadDrafts(raw)
	if err != nil || len(drafts) != 1 || drafts[0].File != "b.md" || len(refused) != 2 || refused[0].Reason != "duplicate name" {
		t.Errorf("drafts %+v, refused %+v, err %v; want b.md kept and both a.md entries refused", drafts, refused, err)
	}
}

// The handoff note is read from the store's home.tar: the regular file directly in HOME, cut after the limit plus one
// byte so the host sees it is over; a symlink, a deeper file or no home.tar is no note, and as extraction would, the
// last entry of the name decides.
func TestReadHandoffFromTheStore(t *testing.T) {
	long := strings.Repeat("x", ghctx.MaxHandoffBytes+500)
	link := tarEntry{name: "./emu-handoff.md", link: "/Users/agent/.ssh/id_ed25519", typ: tar.TypeSymlink}
	for _, tc := range []struct {
		name string
		home string // "" for no home.tar
		want string
	}{
		{name: "no home.tar"},
		{name: "no note", home: tarOf(t, outboxDirEntry, reg("./.zshrc", "x"))},
		{name: "a note", home: tarOf(t, reg("./emu-handoff.md", "done: a.go\n")), want: "done: a.go\n"},
		{name: "over the limit", home: tarOf(t, reg("./emu-handoff.md", long)), want: long[:ghctx.MaxHandoffBytes+1]},
		{name: "symlink", home: tarOf(t, link)},
		{name: "deeper", home: tarOf(t, reg("./work/emu-handoff.md", "x"), reg("./emu-outbox/emu-handoff.md", "x"))},
		{name: "last entry wins", home: tarOf(t, reg("./emu-handoff.md", "old"), reg("./emu-handoff.md", "new")), want: "new"},
		{name: "a symlink after the file", home: tarOf(t, reg("./emu-handoff.md", "old"), link)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if tc.home != "" {
				writeFile(t, r.d.ws(r.slug).path(homeTar), tc.home)
			}
			got, err := r.d.readHandoff(r.slug)
			if err != nil || string(got) != tc.want {
				t.Errorf("readHandoff = %d bytes, %v; want %d bytes", len(got), err, len(tc.want))
			}
		})
	}
}

// HomeHolds reports a regular file of the stored HOME by its name alone. A link, such as the one an earlier session's
// staged login left, is none, and neither is a deeper file. macOS's volume folds case.
func TestHomeHolds(t *testing.T) {
	const rel = ".codex/auth.json"
	link := tarEntry{name: "./" + rel, link: "/private/var/emu-login/codex-auth.json", typ: tar.TypeSymlink}
	for _, tc := range []struct {
		name string
		home string // "" for no home.tar
		want bool
	}{
		{name: "no home.tar"},
		{name: "no login", home: tarOf(t, reg("./.zshrc", "x"), reg("./.codex/config.toml", "x"))},
		{name: "a login", home: tarOf(t, reg("./"+rel, "made-up")), want: true},
		{name: "another spelling", home: tarOf(t, reg("./.Codex/Auth.json", "made-up")), want: true},
		{name: "a link", home: tarOf(t, link)},
		{name: "a link after the file", home: tarOf(t, reg("./"+rel, "made-up"), link)},
		{name: "deeper", home: tarOf(t, reg("./work/"+rel, "made-up"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if tc.home != "" {
				writeFile(t, r.d.ws(r.slug).path(homeTar), tc.home)
			}
			if got, err := r.d.homeHolds(r.slug, rel); err != nil || got != tc.want {
				t.Errorf("homeHolds = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

// A killed session's note is in its leftover clone, not the store: refused, naming emu import, as the outbox is.
func TestReadHandoffAfterAKilledSession(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.leftoverClone(999)
	r.guestSeeded = true
	var ref sys.Refusal
	if _, err := r.d.readHandoff(r.slug); !errors.As(err, &ref) || ref.Try != "emu import" {
		t.Fatalf("leftover clone: %v", err)
	}
}

// The guest's context keeps a staged file's execute bit (emu-verify) and gives every other file read only.
func TestGhContextTarKeepsTheExecuteBit(t *testing.T) {
	dir := t.TempDir()
	for name, mode := range map[string]os.FileMode{"emu-verify": 0o555, "issue-1.md": 0o644} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
	}
	b, err := ghContextTar(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	r := tar.NewReader(bytes.NewReader(b))
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got[h.Name] = h.Mode
	}
	if want := map[string]int64{"emu-verify": 0o555, "issue-1.md": 0o444}; !maps.Equal(got, want) {
		t.Errorf("modes %v, want %v", got, want)
	}
}
