package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// homeSeedGuest is the rig's runner with a guest that reports placing out when the home_seed refresh runs.
type homeSeedGuest struct {
	*rig
	out string
}

func (g *homeSeedGuest) run(ctx context.Context, name string, args []string, c cmdIO) error {
	if name != sshPath || args[len(args)-1] != macLayout.homeSeedCommand() {
		return g.rig.run(ctx, name, args, c)
	}
	if err := g.rig.run(ctx, name, args, cmdIO{stdin: c.stdin}); err != nil {
		return err
	}
	_, err := io.WriteString(c.stdout, g.out)
	return err
}

// tarEntries lists a tar's entries as "name: content".
func tarEntries(t *testing.T, s string) []string {
	t.Helper()
	tr := tar.NewReader(strings.NewReader(s))
	var out []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, h.Name+": "+string(b))
	}
}

// The home_seed refresh (#85) reaches the guest's HOME at every session start, after the workspace and before the
// tool, as the agent; the host records only the staged paths the guest reports placing, and the next start deletes
// what the record names when the policy drops it.
func TestHomeSeedRefreshedEverySession(t *testing.T) {
	r := newRig(t)
	g := &homeSeedGuest{rig: r}
	r.d.fx.r = g
	r.labels[macLayout.refreshExtract(macLayout.in)] = "receive home"
	r.labels[macLayout.homeSeedCommand()] = "home seed"
	host := t.TempDir()
	writeFile(t, filepath.Join(host, ".claude/CLAUDE.md"), "owner rules\n")
	e, err := homeseed.ParseEntry("~/.claude/CLAUDE.md", "")
	if err != nil {
		t.Fatal(err)
	}
	seed, err := homeseed.Check(host, nil, []homeseed.Entry{e})
	if err != nil {
		t.Fatal(err)
	}
	session := func(s homeseed.Seed) {
		t.Helper()
		if _, err := r.d.Seed(context.Background(), r.idle(), driver.SeedSpec{Root: repo.Path{Root: r.root}, Slug: r.slug, HomeSeed: s}); err != nil {
			t.Fatal(err)
		}
		if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
			t.Fatalf("rc %d, %v", rc, err)
		}
	}
	record := func() []string {
		got, err := homeseed.ReadRecord(r.d.ws(r.slug).path(homeSeedDone))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	g.out = ".claude/CLAUDE.md\n.ssh/id_rsa\n"
	session(seed)
	if !inOrder(r.log(), []string{"ssh seed", "ssh receive home", "ssh home seed",
		"ssh receive env", "start ssh tool"}) {
		t.Errorf("events %q: want the home_seed refresh after the seed and before the tool", r.log())
	}
	entries := tarEntries(t, r.stdins["receive home"])
	if len(entries) != 3 || entries[0] != homeseed.NewName+": .claude/CLAUDE.md\n" || !strings.HasPrefix(entries[2], homeseed.TarName+": ") || !strings.Contains(entries[2], "owner rules") {
		t.Errorf("staged files %q", entries)
	}
	// Over the admin's login, as the agent through sudo without startup files (#202): the agent cannot fake the report.
	for _, l := range []string{"receive home", "home seed"} {
		if got := r.users[l]; got != "admin" {
			t.Errorf("%s ran over %q's login; want the guest admin's", l, got)
		}
	}
	if got := record(); !slices.Equal(got, []string{".claude/CLAUDE.md"}) {
		t.Errorf("record %q: want the placed path only", got)
	}

	// A guest that did not place the path refuses the next start and names it.
	r.events, r.remotes, r.guestSeeded = nil, nil, false
	r.d.pid = 4242
	g.out = ""
	if _, err := r.d.Seed(context.Background(), r.idle(), driver.SeedSpec{Root: repo.Path{Root: r.root}, Slug: r.slug, HomeSeed: seed}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.runSession(r.opts()); err == nil || !strings.Contains(err.Error(), "~/.claude/CLAUDE.md") {
		t.Errorf("an unplaced path did not refuse the start: %v", err)
	}
	if slices.Contains(r.log(), "start ssh tool") {
		t.Errorf("the tool started: %q", r.log())
	}

	r.events, r.remotes, r.guestSeeded = nil, nil, false
	r.d.pid = 4343
	g.out = ""
	session(homeseed.Seed{})
	// The refused start's clone is gone: the stored HOME still holds the copy the first session was given.
	if entries := tarEntries(t, r.stdins["receive home"]); !slices.Contains(r.log(), "ssh home seed") ||
		!slices.Equal(entries, []string{homeseed.NewName + ": ", homeseed.PrevName + ": .claude/CLAUDE.md\n"}) {
		t.Errorf("events %q, staged %q: want the dropped copy deleted and nothing copied", r.log(), entries)
	}
	if len(record()) != 0 {
		t.Errorf("record %q: want it gone", record())
	}

	r.events, r.remotes, r.guestSeeded = nil, nil, false
	r.d.pid = 4444
	session(homeseed.Seed{})
	if slices.Contains(r.log(), "ssh home seed") {
		t.Errorf("a host without home_seed refreshed it: %q", r.log())
	}
}

// A home.tar emu cannot read (a session wrote what it holds) is said at every start to leave HOME to be treated as
// changed, and the stored manifest stays for the next comparison.
func TestWatchHomeUnreadableTarSaysSo(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	d, slug, w := New(c), repo.Slug{S: "app-abc123"}, wsDir(t.TempDir())
	if err := os.WriteFile(w.path(homeTar), []byte(strings.Repeat("not a tar", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := workspace.HomeManifestPath(c, slug)
	if err := os.MkdirAll(filepath.Dir(manifest), 0o700); err != nil {
		t.Fatal(err)
	}
	const stored = `{"macos":{".bashrc":"f a 1"}}`
	if err := os.WriteFile(manifest, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	out := captureStderr(t, func() {
		d.noteChanges(w, slug)
		d.noteChanges(w, slug)
	})
	if n := strings.Count(out, "note: HOME: could not check what changed; treat HOME as changed"); n != 2 {
		t.Errorf("%d notes in:\n%s", n, out)
	}
	if b, err := os.ReadFile(manifest); err != nil || string(b) != stored {
		t.Errorf("manifest %q, %v", b, err)
	}
}

// A hook the last session left in the clone is named at the next start. A new clone has none to compare with.
func TestWatchNamesAChangedHook(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	d, slug, w := New(c), repo.Slug{S: "app-abc123"}, wsDir(t.TempDir())
	store := func(hook string) {
		t.Helper()
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		for _, m := range [][2]string{{"repo/.git/config", "[core]"}, {"repo/.git/hooks/pre-commit", hook}, {"repo/a.go", hook}} {
			if err := tw.WriteHeader(&tar.Header{Name: m[0], Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(m[1]))}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte(m[1])); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(w.path(repoTar), b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	start := func() string { return captureStderr(t, func() { d.noteChanges(w, slug) }) }
	if out := start(); out != "" {
		t.Errorf("a clone not made yet:\n%s", out)
	}
	store("a")
	if out := start(); strings.Count(out, "changed since") != 2 {
		t.Errorf("the clone the first session's guest made:\n%s", out)
	}
	store("b")
	if out := start(); out != "note: workspace: .git/hooks/pre-commit changed since the last session start; this session's git loads it\n" {
		t.Errorf("a changed hook:\n%s", out)
	}
	if err := os.Remove(w.path(repoTar)); err != nil { // --fresh
		t.Fatal(err)
	}
	if out := start(); out != "" {
		t.Errorf("a new clone:\n%s", out)
	}
}

// The macOS guest's volume folds case, so its HOME is watched under any spelling; the Linux guest's is not.
func TestWatchHomeFoldsCaseOnMacOSOnly(t *testing.T) {
	var home bytes.Buffer
	tw := tar.NewWriter(&home)
	if err := tw.WriteHeader(&tar.Header{Name: "./.Claude/settings.json", Typeflag: tar.TypeReg, Mode: 0o600}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		newDriver func(*config.Config) *Driver
		want      bool
	}{{New, true}, {NewLinux, false}} {
		c := &config.Config{StateDir: t.TempDir()}
		d, slug, w := tc.newDriver(c), repo.Slug{S: "app-abc123"}, wsDir(t.TempDir())
		if err := os.WriteFile(w.path(homeTar), home.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		d.noteChanges(w, slug)
		b, err := os.ReadFile(workspace.HomeManifestPath(c, slug))
		if err != nil || strings.Contains(string(b), ".Claude/settings.json") != tc.want {
			t.Errorf("%s: manifest %s, %v; want the file recorded: %v", d.plat.name, b, err, tc.want)
		}
	}
}
