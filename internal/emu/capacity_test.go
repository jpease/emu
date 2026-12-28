package emu

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/workspace"
)

// capacityConfig is a config of empty directories whose policy.toml is text.
func capacityConfig(t *testing.T, text string) (*config.Config, *policy.Policy) {
	t.Helper()
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), HostStateDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	return c, p
}

func disk(name string, free sys.Size, err error) sys.DiskProbe {
	return sys.DiskProbe{Where: name, Free: func() (sys.Size, error) { return free, err }}
}

// With two Linux VM sessions, their proxy VM, a macOS VM and a task live, ls shows each limit's use, the Linux VMs'
// memory with the proxy VM's, the free disk against min_free, and every holder with its size.
func TestCapacityOfLiveSessions(t *testing.T) {
	c, p := capacityConfig(t, "machine_cap = 3\nlinux_vm_mem = \"32g\"\nmin_free = \"20g\"\n")
	testinstance.HoldSlot(t, c.HostStateDir, "vm/linux-slots", "0", "app-1a2b3c session, 6 GiB, pid 11")
	testinstance.HoldSlot(t, c.HostStateDir, "vm/linux-slots", "2", "web-4d5e6f session, 4 GiB, pid 12")
	testinstance.HoldSlot(t, c.HostStateDir, "vm/proxy-slots", "0", "proxy VM of the default instance, 2 GiB, pid 13")
	testinstance.HoldSlot(t, c.HostStateDir, "vm/slots", "0", "ios-7a8b9c session, 16 GiB, pid 14")
	testinstance.HoldSlot(t, c.HostStateDir, "machine/slots", "0", "app-1a2b3c task fix-login")
	doc, notes := ReadCapacity(c, p, "", true, []sys.DiskProbe{disk("vm_dir", 152*sys.GiB, nil)})
	if len(notes) != 0 {
		t.Errorf("notes %q", notes)
	}
	want := `capacity:
  machine_cap       1 of 3 tasks and ticks
  macos_vm_slots    1 of 2 slots
  linux_vm_slots    2 of 4 slots
  linux_vm_mem      12 of 32 GiB, proxy VMs included
  disk              152g free on vm_dir, min_free 20g
held by:
  machine_cap       app-1a2b3c task fix-login
  macos_vm_slots    ios-7a8b9c session, 16 GiB, pid 14
  linux_vm_slots    app-1a2b3c session, 6 GiB, pid 11
  linux_vm_slots    web-4d5e6f session, 4 GiB, pid 12
  linux_vm_mem      proxy VM of the default instance, 2 GiB, pid 13
`
	if got := capacityText(doc); got != want {
		t.Errorf("text:\n%s\nwant:\n%s", got, want)
	}
	list := buildListDoc(workspace.Inventory{Complete: true}, nil, nil, nil, nil)
	list.Capacity = &doc
	got := decodeList(t, list).Capacity
	if *got.LinuxVMSlots != (CountUse{Limit: 4, InUse: 2}) || *got.LinuxVMMem != (MemUse{LimitGiB: 32, InUseGiB: 12}) ||
		*got.MachineCap != (CountUse{Limit: 3, InUse: 1}) || *got.Disks[0].FreeBytes != int64(152*sys.GiB) || got.Disks[0].MinFreeBytes != int64(20*sys.GiB) {
		t.Errorf("--json totals %+v", got.CapacityTotals)
	}
	i := slices.IndexFunc(got.Holders, func(h CapacityHolder) bool { return strings.HasPrefix(h.Holder, "web-") })
	if len(got.Holders) != 5 || i < 0 || got.Holders[i].Limit != "linux_vm_slots" || got.Holders[i].MemGiB == nil || *got.Holders[i].MemGiB != 4 || got.Holders[0].MemGiB != nil {
		t.Errorf("--json holders %+v", got.Holders)
	}
}

// A host whose sessions run in containers has no VM limits, and a disk that cannot be measured is null with a note. A
// repo's own min_free is the floor its reading names.
func TestCapacityWithoutVMs(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c, p := capacityConfig(t, fmt.Sprintf("[repo.%q]\nmin_free = \"15g\"\n", root))
	doc, notes := ReadCapacity(c, p, root, false, []sys.DiskProbe{disk("Docker's disk", 0, errors.New("no proxy"))})
	if doc.MacOSVMSlots != nil || doc.LinuxVMSlots != nil || doc.LinuxVMMem != nil {
		t.Errorf("VM limits on a container host: %+v", doc.CapacityTotals)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "Docker's disk not read: no proxy") {
		t.Errorf("notes %q", notes)
	}
	want := "capacity:\n  machine_cap       0 of 2 tasks and ticks\n  disk              unknown free on Docker's disk, min_free 15g\n"
	if got := capacityText(doc); got != want {
		t.Errorf("text %q; want %q", got, want)
	}
}
