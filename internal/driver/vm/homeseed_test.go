package vm

import (
	"archive/tar"
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/repo"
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
	if slices.Contains(r.log(), "ssh receive home") {
		t.Errorf("events %q: want nothing copied", r.log())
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
