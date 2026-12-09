package docker

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/wsscript"
)

// The refresh container mounts the staged files read-only at /in, the files the script reads, and the repo's HOME
// volume where sessions mount it, with no network, hardened, as the agent user.
func TestHomeSeedArgs(t *testing.T) {
	slug := repo.Slug{S: "app-abc123"}
	a := homeSeedArgs("emu:latest", "/tmp/emu/home-seed-1", slug)
	for _, want := range [][]string{
		{"--network", "none"}, {"--user", "1000:1000"}, {"--cap-drop", "ALL"},
		{"-v", "/tmp/emu/home-seed-1:/in:ro"}, {"-v", homeVolume(slug) + ":/home/agent"},
		{"emu:latest", "bash", "-c", wsscript.HomeSeedScript, "emu", "/home/agent"},
	} {
		found := false
		for i := range a {
			if i+len(want) <= len(a) && slices.Equal(a[i:i+len(want)], want) {
				found = true
			}
		}
		if !found {
			t.Errorf("args %q lack %q", a, want)
		}
	}
	for _, f := range []string{homeseed.TarName, homeseed.NewName, homeseed.PrevName} {
		if !strings.Contains(wsscript.HomeSeedScript, "/in/"+f) {
			t.Errorf("HomeSeedScript does not read /in/%s, which homeseed.Stage writes", f)
		}
	}
}

// The record lives on the host, per repo, and is gone with the repo's HOME volume.
func TestHomeSeedRecordIsTheHosts(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	slug := repo.Slug{S: "app-abc123"}
	if got := homeSeedRecord(c, slug); got != filepath.Join(c.StateDir, "home-seed", "app-abc123") {
		t.Errorf("record at %s", got)
	}
	if err := homeseed.WriteRecord(homeSeedRecord(c, slug), []string{".claude/CLAUDE.md"}); err != nil {
		t.Fatal(err)
	}
	if got, err := homeseed.ReadRecord(homeSeedRecord(c, slug)); err != nil || !slices.Equal(got, []string{".claude/CLAUDE.md"}) {
		t.Errorf("record %q, %v", got, err)
	}
	if err := homeseed.WriteRecord(homeSeedRecord(c, slug), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(homeSeedRecord(c, slug)); !os.IsNotExist(err) {
		t.Errorf("record kept: %v", err)
	}
}

// Every helper container clears the image entrypoint, which seeds rustup state into HOME for a session only: the HOME
// helpers (size, clean, home_seed refresh, outbox) must not seed a HOME they touch first, and none may print its
// errors when HOME is read-only.
func TestHelperContainersClearEntrypoint(t *testing.T) {
	slug := repo.Slug{S: "app-abc123"}
	for name, a := range map[string][]string{
		"helperArgs": helperArgs(),
		"homeSeed":   homeSeedArgs("img", "/in", slug),
		"outbox":     outboxArgs("emu-home-x", "img"),
		"handoff":    handoffArgs("emu-home-x", "img"),
		"export":     dockerArgs(importer.ExportJob{Out: "/o", Limit: 1}, "emu-ws-s", "img"),
		"probe":      probeDockerArgs("img", ProbeJob{volume: "emu-ws-s"}),
	} {
		found := false
		for i := 0; i+1 < len(a); i++ {
			if a[i] == "--entrypoint" && a[i+1] == "" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no --entrypoint \"\" in %q", name, a)
		}
	}
}

// A refresh that did not report placing every path sent refuses the session start and names the path.
func TestCheckPlaced(t *testing.T) {
	if err := checkPlaced([]string{"a", ".claude/CLAUDE.md"}, "a\n.claude/CLAUDE.md\n"); err != nil {
		t.Errorf("all placed: %v", err)
	}
	err := checkPlaced([]string{"a", ".claude/CLAUDE.md"}, "a\n")
	if err == nil || !strings.Contains(err.Error(), "~/.claude/CLAUDE.md") {
		t.Errorf("a missing path: %v, want it refused and named", err)
	}
}
