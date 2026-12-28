package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// The manifest the next start compares with is taken after emu's own writes: the image's files, the seeds and the block
// the entrypoint puts into each tool's context file, which the listing's container runs first. So a first session's
// next start names what its tool changed, and that alone.
func TestSecondStartNamesTheToolsChangesOnly(t *testing.T) {
	dir, child := inFakeDocker(t, `[ "$1" = run ] || exit 0
case "$*" in
*emu-entrypoint*:/home/agent*|*:/home/agent*emu-entrypoint*) echo guide > "$dir/guide" ;;
esac
case "$*" in
*:/home/agent*)
  [ -f "$dir/guide" ] && printf 'f\tguide\t1\t.claude/CLAUDE.md\0'
  [ -f "$dir/tool" ] && printf 'f\ttool\t1\t.bashrc\0' || printf 'f\timage\t1\t.bashrc\0' ;;
*) printf 'f\tseed\t1\t.git/config\0' ;;
esac
exit 0
`)
	if !child {
		return
	}
	stderr, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = stderr
	defer func() { os.Stderr = old }()
	c, slug := &config.Config{Image: "img", StateDir: filepath.Join(dir, "state")}, repo.Slug{S: "app-abc123"}
	noteChanges(c, context.Background(), slug, true)
	recordWatched(context.Background(), c, slug, "img", "/ctx")
	if err := os.WriteFile(filepath.Join(dir, "tool"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	noteChanges(c, context.Background(), slug, false)
	b, err := os.ReadFile(stderr.Name())
	if want := "note: HOME: ~/.bashrc changed since the last session start; this session loads it\n"; err != nil || string(b) != want {
		t.Errorf("%q, %v; want %q", b, err, want)
	}
}

// What a sync changes in the clone's git config is no session's change.
func TestSyncsConfigChangeIsNotNamed(t *testing.T) {
	dir, child := inFakeDocker(t, `[ "$1" = run ] || exit 0
case "$*" in *:/work*) printf 'f\t%s\t1\t.git/config\0' "$(cat "$dir/config")" ;; esac
`)
	if !child {
		return
	}
	set := func(s string) error { return os.WriteFile(filepath.Join(dir, "config"), []byte(s), 0o600) }
	c, slug := &config.Config{Image: "img", StateDir: filepath.Join(dir, "state")}, repo.Slug{S: "app-abc123"}
	if err := set("seed"); err != nil {
		t.Fatal(err)
	}
	recordWatched(context.Background(), c, slug, "img", "")
	if err := adoptSync(context.Background(), c, slug, func() error { return set("lfs") }); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(workspace.CloneManifestPath(c, slug)); err != nil || !strings.Contains(string(b), `".git/config":"f lfs 1"`) {
		t.Errorf("manifest %s, %v", b, err)
	}
}

// A session can make the listing of HOME or of the clone's hooks fail, by naming enough long paths to overrun the output
// limit. Every start then says that nothing was checked and to treat it as changed.
func TestNoteChangesUnreadableListingSaysSo(t *testing.T) {
	dir, child := inFakeDocker(t, "[ \"$1\" = run ] && head -c 5000000 /dev/zero\nexit 0\n")
	if !child {
		return
	}
	stderr, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = stderr
	defer func() { os.Stderr = old }()
	c := &config.Config{Image: "img", StateDir: filepath.Join(dir, "state")}
	for range 2 {
		noteChanges(c, context.Background(), repo.Slug{S: "app-abc123"}, false)
	}
	// Each overrun stops its helper in the background; the fake docker writes to dir until both have.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if calls, _ := os.ReadFile(filepath.Join(dir, "calls")); strings.Count(string(calls), "stop ") == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the helpers were not stopped")
		}
	}
	b, err := os.ReadFile(stderr.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, note := range []string{"note: HOME: could not check what changed; treat HOME as changed",
		"note: workspace: could not check .git/config, .git/hooks and .git/info; treat them as changed\n  try: emu run --fresh"} {
		if n := strings.Count(string(b), note); n != 2 {
			t.Errorf("%d times %q in:\n%s", n, note, b)
		}
	}
}
