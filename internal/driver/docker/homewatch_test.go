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
)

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
		"note: workspace: could not check .git/config and .git/hooks; treat them as changed\n  try: emu run --fresh"} {
		if n := strings.Count(string(b), note); n != 2 {
			t.Errorf("%d times %q in:\n%s", n, note, b)
		}
	}
}
