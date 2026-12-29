package docker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
)

// The diff runs in the slug's session container, as its user and with none of its environment. A verify run's
// container, which carries the slug and no session label, is not asked for.
func TestDiffRunsInTheSessionContainer(t *testing.T) {
	dir, child := inFakeDocker(t, `case "$1" in
ps) echo "$*" >> "$dir/ps"; [ -e "$dir/none" ] || echo emu-shell-app-1 ;;
exec) shift; for a in "$@"; do printf '%s\n' "$a"; done | head -n 11 > "$dir/exec"; printf 'the diff\n' ;;
esac
`)
	if !child {
		return
	}
	job := driver.DiffJob{Slug: repo.Slug{S: "app-1a2b3c"}, Synced: "abc", Patterns: []string{"target/"}}
	d, err := Driver{}.Diff(context.Background(), job)
	if err != nil || string(d.Text) != "the diff\n" {
		t.Fatalf("%q, %v", d.Text, err)
	}
	ps, _ := os.ReadFile(filepath.Join(dir, "ps"))
	for _, want := range []string{"label=emu.slug=app-1a2b3c", "label=" + sessionLabel} {
		if !slices.Contains(strings.Fields(string(ps)), want) {
			t.Errorf("docker ps %q lacks %s", ps, want)
		}
	}
	got, _ := os.ReadFile(filepath.Join(dir, "exec"))
	if want := "--user\n1000:1000\n--workdir\n/\nemu-shell-app-1\n/usr/bin/env\n-i\n"; !strings.HasPrefix(string(got), want) {
		t.Errorf("docker exec %q, want %q first", got, want)
	}
	if err := os.WriteFile(filepath.Join(dir, "none"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Driver{}).Diff(context.Background(), job); !errors.Is(err, driver.ErrNoSession) {
		t.Errorf("no container: %v; want ErrNoSession", err)
	}
}
