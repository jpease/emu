package docker

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
)

// An 8 GB host, whose kernel keeps part of its memory, still holds one session of the default size, and CI's 16 GB
// runner two beside each other.
func TestBudgetGiB(t *testing.T) {
	for _, tc := range []struct {
		name string
		mem  uint64
		want uint64
	}{{"8 GB host", 8_132_894_720, 6}, {"16 GB runner", 16_766_414_848, 14}, {"exactly 16 GiB", 16 * uint64(sys.GiB), 14}, {"2 GB host", 2_013_265_920, 0}, {"1 GB host", uint64(sys.GiB), 0}} {
		if got := budgetGiB(tc.mem); got != tc.want {
			t.Errorf("%s: %d GiB, want %d", tc.name, got, tc.want)
		}
	}
}

// A container over the budget is refused, naming the holders. --wait queues a session until one ends. One larger than
// the whole budget is refused even with --wait. A session handed its memory (Room) takes none of its own.
func TestContainerMemoryBudget(t *testing.T) {
	if _, child := inFakeDocker(t, `echo "4 16766414848"`); !child {
		return
	}
	d := Driver{Config: &config.Config{HostStateDir: t.TempDir()}}
	ctx := context.Background()
	slug, err := repo.SlugOf(repo.Path{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	session := func(mem sys.Mem, wait bool, held *slotfile.Held) (*slotfile.Held, error) {
		return d.sessionMem(ctx, slug, &driver.RunOptions{Mem: &mem, Wait: wait, Held: held})
	}
	first, err := session(6*sys.Mem(sys.GiB), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	room, err := d.Room(driver.RunOptions{}, "", "web-4d5e6f task fix") // the default 6 GiB
	if err != nil {
		t.Fatal(err)
	}
	handed, why, err := room()
	if err != nil || why != "" {
		t.Fatal(why, err)
	}
	// The third is one of the same repo in a workspace of its own (D-725), which counts like any other.
	name, err := repo.ParseWorkspaceName("two")
	if err != nil {
		t.Fatal(err)
	}
	three := 3 * sys.Mem(sys.GiB)
	_, err = d.sessionMem(ctx, repo.NamedSlug(slug, name), &driver.RunOptions{Mem: &three})
	for _, want := range []string{"container memory budget reached (14 GiB)", "12 GiB in use", slug.String() + " session, 6 GiB, pid ",
		"web-4d5e6f task fix, 6 GiB, pid ", "needs 3 GiB", "--wait"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a third session: %v; want it refused, saying %q", err, want)
		}
	}
	if _, why, err := room(); err != nil || !strings.Contains(why, "budget reached") {
		t.Errorf("room for a task: %q, %v; want none", why, err)
	}
	if _, err := session(15*sys.Mem(sys.GiB), true, nil); err == nil || !strings.Contains(err.Error(), "can never start") {
		t.Errorf("a session larger than the budget with --wait: %v; want it refused", err)
	}
	ran, err := session(6*sys.Mem(sys.GiB), false, handed)
	if err != nil || ran == nil || handed.File() != nil {
		t.Fatalf("a session handed its memory: %v; want it to use that", err)
	}
	queued := make(chan error, 1)
	go func() {
		h, err := session(3*sys.Mem(sys.GiB), true, nil)
		h.Unlock()
		queued <- err
	}()
	select {
	case err := <-queued:
		t.Fatalf("--wait returned while the budget was reached: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	first.Unlock()
	select {
	case err := <-queued:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("--wait did not take the freed memory")
	}
	ran.Unlock()
	if _, held, err := MemUse(ctx, d.Config); err != nil || len(held) != 0 {
		t.Errorf("once all ended the budget is held by %q, %v", held, err)
	}
}
