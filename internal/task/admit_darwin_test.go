package task

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/workspace"
)

// With vm_mem full and the machine cap free, start is refused naming the holder and opens no task, and start --wait
// records the task queued. Neither holds a machine slot. A session larger than vm_mem is refused even with --wait.
func TestStartWithVMMemFull(t *testing.T) {
	f := newFixture(t, 2)
	setMem := func(gib int) {
		f.policy(t, fmt.Sprintf("machine_cap = 2\nvm_mem = \"%dg\"\n[repo.%q]\ntool = \"claude\"\nmem = \"4g\"\n", gib, f.root))
	}
	setMem(10)
	testinstance.HoldSlot(t, f.c.HostStateDir, "vm/linux-slots", "0", "web-4d5e6f session, 6 GiB, pid 2")
	var out bytes.Buffer
	h := testHost(f.c)
	h.Out = &out
	h.Room = func(root repo.Path, holder string) (driver.Room, error) { return emu.TaskRoom(f.c, root, holder) }
	h.Spawn = func(sys.Detached) (int, error) { return os.Getpid(), nil }
	start := func(name string, wait bool) error {
		return Start(h, StartOptions{Name: taskName(t, name), RepoArg: f.root, Prompt: "p", Wait: wait})
	}
	free := func(when string) {
		t.Helper()
		if held, err := machinecap.Holders(f.c.HostStateDir); err != nil || len(held) != 0 {
			t.Errorf("%s holds the machine slots %q, %v", when, held, err)
		}
	}
	err := start("refused", false)
	if err == nil || !strings.Contains(err.Error(), "vm_mem 10 GiB") || !strings.Contains(err.Error(), "web-4d5e6f session") ||
		!strings.Contains(err.Error(), "not started") || f.hasTask(t, "refused") {
		t.Errorf("start with vm_mem full: %v; want it refused, naming the holder", err)
	}
	free("the refused start")
	if err := start("queued", true); err != nil {
		t.Fatal(err)
	}
	if s := f.task(t, "queued").Status; s.State != workspace.TaskQueued || strings.Contains(s.Detail, "web-") {
		t.Errorf("start --wait with vm_mem full: %+v; want queued, with no other repo's workspace in the record", s)
	}
	if !strings.Contains(out.String(), "task queued: queued\n") || !strings.Contains(out.String(), "vm_mem 10 GiB") {
		t.Errorf("start --wait printed %q", out.String())
	}
	free("the queued task")
	setMem(5)
	if err := start("never", true); err == nil || !strings.Contains(err.Error(), "can never start") || f.hasTask(t, "never") {
		t.Errorf("start --wait of a VM larger than vm_mem: %v; want it refused", err)
	}
	free("the start that can never run")
}
