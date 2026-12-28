package emu

import (
	"context"
	"fmt"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

// CapacityTotals is what is in use now of each limit on how much runs on the host, over every emu instance (D-603). A
// limit is null when it does not exist on this host (the VM ones on a Linux host) or could not be read.
type CapacityTotals struct {
	MachineCap   *CountUse `json:"machine_cap"`    // task sessions and schedule ticks
	MacOSVMSlots *CountUse `json:"macos_vm_slots"` // sessions, verify runs and golden commands
	LinuxVMSlots *CountUse `json:"linux_vm_slots"` // sessions, verify runs and builds
	LinuxVMMem   *MemUse   `json:"linux_vm_mem"`   // the Linux VMs' and the proxy VMs' memory
	Disks        []DiskUse `json:"disks"`
}

// CountUse is a limit that counts holders.
type CountUse struct {
	Limit int `json:"limit"`
	InUse int `json:"in_use"`
}

// MemUse is linux_vm_mem in GiB.
type MemUse struct {
	LimitGiB uint64 `json:"limit_gib"`
	InUseGiB uint64 `json:"in_use_gib"`
}

// DiskUse is the free space of a disk sessions write to, null when it was not measured, and the floor min_free.
type DiskUse struct {
	Name         string `json:"name"`
	FreeBytes    *int64 `json:"free_bytes"`
	MinFreeBytes int64  `json:"min_free_bytes"`
}

// CapacityDoc is emu ls's capacity: the totals and who holds what.
type CapacityDoc struct {
	CapacityTotals
	Holders []CapacityHolder `json:"holders"`
}

// CapacityHolder is one held slot. Limit is the field of CapacityTotals it counts against; a Linux VM's and a proxy
// VM's memory also counts under linux_vm_mem. MemGiB is null for a task or tick, whose VM has a slot of its own, and
// for a holder that recorded no size.
type CapacityHolder struct {
	Limit  string  `json:"limit"`
	Holder string  `json:"holder"`
	MemGiB *uint64 `json:"mem_gib"`
}

// Capacity is the use of every limit now, for emu ls and task_info. min_free is the one of the repo at root, or the
// global one for "". Notes say what could not be read. It takes no slot, so it refuses no start (D-557).
func Capacity(c *config.Config, p *policy.Policy, root string) (CapacityDoc, []string) {
	if Drivers(c).Container != nil {
		return ReadCapacity(c, p, root, false, []sys.DiskProbe{dockerdriver.ProxyDisk(context.Background())})
	}
	disks, err := vmdriver.New(c).Disks()
	doc, notes := ReadCapacity(c, p, root, true, disks)
	if err != nil {
		notes = append(notes, fmt.Sprintf("free disk not read: %v", err))
	}
	return doc, notes
}

// ReadCapacity is Capacity on a host that runs its sessions in VMs or, with vms false, in containers, writing to disks.
func ReadCapacity(c *config.Config, p *policy.Policy, root string, vms bool, disks []sys.DiskProbe) (CapacityDoc, []string) {
	d := CapacityDoc{CapacityTotals: CapacityTotals{Disks: []DiskUse{}}, Holders: []CapacityHolder{}}
	var notes []string
	if held, err := machinecap.Holders(c.HostStateDir); err != nil {
		notes = append(notes, fmt.Sprintf("machine_cap's use not read: %v", err))
	} else {
		d.MachineCap = &CountUse{Limit: p.MachineCap(), InUse: len(held)}
		for _, h := range held {
			d.Holders = append(d.Holders, CapacityHolder{Limit: "machine_cap", Holder: h})
		}
	}
	if vms {
		notes = append(notes, d.readVMs(c)...)
	}
	o := driver.RunOptions{MinFree: sys.DefaultMinFree}
	p.Apply(&o, root, driver.Defaults{})
	for _, disk := range disks {
		u := DiskUse{Name: disk.Where, MinFreeBytes: int64(o.MinFree)}
		if free, err := disk.Free(); err != nil {
			notes = append(notes, fmt.Sprintf("free space of %s not read: %v", disk.Where, err))
		} else {
			n := int64(free)
			u.FreeBytes = &n
		}
		d.Disks = append(d.Disks, u)
	}
	return d, notes
}

// readVMs adds the VM slots' and linux_vm_mem's use to d.
func (d *CapacityDoc) readVMs(c *config.Config) (notes []string) {
	u, err := vmdriver.ReadSlotUse(c.HostStateDir)
	if err != nil {
		return []string{fmt.Sprintf("the VM slots' use not read: %v", err)}
	}
	d.MacOSVMSlots = &CountUse{Limit: u.MacOS.Slots, InUse: len(u.MacOS.Holders)}
	d.LinuxVMSlots = &CountUse{Limit: u.Linux.Slots, InUse: len(u.Linux.Holders)}
	d.addVMs("macos_vm_slots", u.MacOS.Holders)
	used := d.addVMs("linux_vm_slots", u.Linux.Holders) + d.addVMs("linux_vm_mem", u.Proxy.Holders)
	limit, _, err := vmdriver.LinuxVMMemCapGB(c.ConfigDir)
	if err != nil {
		return []string{fmt.Sprintf("linux_vm_mem not read: %v", err)}
	}
	d.LinuxVMMem = &MemUse{LimitGiB: limit, InUseGiB: used}
	return nil
}

// addVMs lists held as counting against limit and returns the memory they recorded in GiB.
func (d *CapacityDoc) addVMs(limit string, held []vmdriver.SlotHolder) (gib uint64) {
	for _, h := range held {
		row := CapacityHolder{Limit: limit, Holder: h.Text}
		if h.MemGiB > 0 {
			row.MemGiB = &h.MemGiB
		}
		gib += h.MemGiB
		d.Holders = append(d.Holders, row)
	}
	return gib
}

// capacityText is emu ls's capacity block. A limit that is null has no line.
func capacityText(d CapacityDoc) string {
	var b strings.Builder
	b.WriteString("capacity:\n")
	line := func(name, use string) { fmt.Fprintf(&b, "  %-16s  %s\n", name, use) }
	count := func(name string, u *CountUse, unit string) {
		if u != nil {
			line(name, fmt.Sprintf("%d of %d %s", u.InUse, u.Limit, unit))
		}
	}
	count("machine_cap", d.MachineCap, "tasks and ticks")
	count("macos_vm_slots", d.MacOSVMSlots, "slots")
	count("linux_vm_slots", d.LinuxVMSlots, "slots")
	if m := d.LinuxVMMem; m != nil {
		line("linux_vm_mem", fmt.Sprintf("%d of %d GiB, proxy VMs included", m.InUseGiB, m.LimitGiB))
	}
	for _, k := range d.Disks {
		free := "unknown"
		if k.FreeBytes != nil {
			free = sys.Size(*k.FreeBytes).String()
		}
		line("disk", fmt.Sprintf("%s free on %s, min_free %s", free, k.Name, sys.Size(k.MinFreeBytes)))
	}
	for i, h := range d.Holders {
		if i == 0 {
			b.WriteString("held by:\n")
		}
		line(h.Limit, sys.SanitizeLine(h.Holder))
	}
	return b.String()
}
