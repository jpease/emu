package vm

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// slotPool is one pool of VM slots (docs/design/vm-driver.md 4.5): macSlots, Virtualization.framework's limit of two
// macOS VMs per host, and linuxSlots, the Linux VM route's session VMs, which do not count against that limit (D-402).
// Each pool's slots are lock files under the host state directory (config.HostStateDir), which every emu instance
// shares: the limits are the host's, not an instance's (D-189), and so are the macOS slots' MACs (mac). Each slot has
// proxy listeners of its own (D-188), at proxy slot proxyFirst plus its number.
type slotPool struct {
	sub        string // the pool's directory under $EMU_HOST_STATE/vm
	count      int
	proxyFirst int    // the proxy slot of the pool's slot 0
	what       string // "macOS VM", "Linux VM": in messages
}

var (
	macSlots   = slotPool{sub: "slots", count: proxy.MacVMSlots, what: "macOS VM"}
	linuxSlots = slotPool{sub: "linux-slots", count: proxy.LinuxVMSlots, proxyFirst: proxy.MacVMSlots, what: "Linux VM"}
	// proxySlots are the proxy VMs' (proxyvm.go, D-464): one per emu instance whose VM sessions run, up to four
	// instances at once. They have no proxy listeners.
	proxySlots = slotPool{sub: "proxy-slots", count: proxyVMSlots, proxyFirst: -1, what: "proxy VM"}
)

// proxyVMSlots is how many proxy VMs may run at once on the host, one per instance.
const proxyVMSlots = 4

// sessionPools are the slot pools of the VMs that run sessions.
var sessionPools = []*slotPool{&macSlots, &linuxSlots}

// memPools are the pools whose VMs share the Linux VMs' memory cap (D-402, D-464).
var memPools = []*slotPool{&linuxSlots, &proxySlots}

func (p *slotPool) dir(hostState string) string { return filepath.Join(hostState, "vm", p.sub) }

func (p *slotPool) path(hostState string, n int) string {
	return filepath.Join(p.dir(hostState), strconv.Itoa(n))
}

// mac is the fixed locally administered MAC macOS slot n's clone boots with (design 5.4), so the DHCP leases file holds
// one entry per slot rather than one per boot. A Linux VM has no network device and so no MAC (D-565).
func (p *slotPool) mac(n int) string { return fmt.Sprintf("02:65:6d:75:00:%02x", n+1) }

// slot is a taken VM slot. emu-vm run inherits file (--slot-fd), so the slot stays taken until the VM process has
// exited, even when emu dies first.
type slot struct {
	pool *slotPool
	n    int
	file *os.File
}

func (s slot) release() { _ = s.file.Close() }

// proxySlot is the proxy's number for the slot, which its listeners and repo hosts go by (D-188).
func (s slot) proxySlot() int { return s.pool.proxyFirst + s.n }

// path is the slot's lock file.
func (s slot) path(hostState string) string { return s.pool.path(hostState, s.n) }

// try takes the first free slot without waiting and writes who holds it, for the refusal another caller prints.
// With all taken it takes none and returns what their holders wrote.
func (p *slotPool) try(hostState, purpose string) (slot, []string, error) {
	if err := os.MkdirAll(p.dir(hostState), 0o700); err != nil {
		return slot{}, nil, err
	}
	var holders []string
	for n := range p.count {
		f, ok, err := tryLock(p.path(hostState, n))
		if err != nil {
			return slot{}, nil, err
		}
		if !ok {
			b, _ := os.ReadFile(p.path(hostState, n)) // best effort: only words the refusal
			holders = append(holders, strings.TrimSpace(string(b)))
			continue
		}
		if err := writeHolder(f, fmt.Sprintf("%s, pid %d%s", purpose, os.Getpid(), instance.HolderSuffix())); err != nil {
			_ = f.Close()
			return slot{}, nil, err
		}
		return slot{pool: p, n: n, file: f}, nil, nil
	}
	return slot{}, holders, nil
}

func (p *slotPool) busy(holders []string) string {
	if p.count == 2 {
		return fmt.Sprintf("both %s slots are in use (%s)", p.what, strings.Join(holders, "; "))
	}
	return fmt.Sprintf("all %d %s slots are in use (%s)", p.count, p.what, strings.Join(holders, "; "))
}

// held is what the holders of the pool's slots in use wrote. It takes each free slot for a moment.
func (p *slotPool) held(hostState string) ([]string, error) {
	if err := os.MkdirAll(p.dir(hostState), 0o700); err != nil {
		return nil, err
	}
	var held []string
	for n := range p.count {
		f, ok, err := tryLock(p.path(hostState, n))
		if err != nil {
			return nil, err
		}
		if ok {
			_ = f.Close()
			continue
		}
		b, _ := os.ReadFile(p.path(hostState, n)) // best effort: a holder that wrote nothing yet still counts
		held = append(held, strings.TrimSpace(string(b)))
	}
	return held, nil
}

// PoolUse is one pool of VM slots on the host and who holds them, over every emu instance.
type PoolUse struct {
	Slots   int
	Holders []SlotHolder
}

// SlotHolder is a held VM slot: what its holder wrote, and its VM's memory in GiB, 0 when the holder wrote none (yet).
type SlotHolder struct {
	Text   string
	MemGiB uint64
}

// SlotUse is the use of the three VM slot pools. The Linux and the proxy VMs share linux_vm_mem (memPools).
type SlotUse struct{ MacOS, Linux, Proxy PoolUse }

// ReadSlotUse reads who holds the host's VM slots, for emu ls and task_info. It takes no slot, creates no file and
// probes with shared locks (machinecap.Held), where held takes each free slot for a moment. hostState is
// config.HostStateDir.
func ReadSlotUse(hostState string) (SlotUse, error) {
	var u SlotUse
	for _, p := range []struct {
		pool *slotPool
		use  *PoolUse
	}{{&macSlots, &u.MacOS}, {&linuxSlots, &u.Linux}, {&proxySlots, &u.Proxy}} {
		held, err := machinecap.Held(p.pool.dir(hostState))
		if err != nil {
			return SlotUse{}, err
		}
		p.use.Slots = p.pool.count
		for _, h := range held {
			mem, _ := memOf(h)
			p.use.Holders = append(p.use.Holders, SlotHolder{Text: h, MemGiB: mem})
		}
	}
	return u, nil
}

// sizedHolder is a holder line's purpose with its VM's memory, as memOf reads it.
func sizedHolder(purpose string, memGB uint64) string {
	return fmt.Sprintf("%s, %d GiB", purpose, memGB)
}

// take takes a slot without waiting, or refuses and names the holders.
func (p *slotPool) take(hostState, purpose string) (slot, error) {
	s, holders, err := p.try(hostState, purpose)
	if err == nil && holders != nil {
		err = sys.Errorf("%s; run again when one ends", p.busy(holders))
	}
	return s, err
}

// memCap is the Linux VM route's memory cap (D-402): the GiB its session VMs may be given at once, over every emu
// instance, and the size of the VM that asks.
type memCap struct {
	limit, mine uint64
	// proxy is the GiB of the instance's proxy VM a Linux VM session needs beside it (D-464): counted in what can ever
	// fit, and, as reserve, in every start while that proxy VM holds no slot of its own, so a session never takes the
	// memory the proxy VM it depends on boots, or boots again, into.
	proxy, reserve uint64
}

// memMark is how a slot's holder line records the memory its VM gets (sizedHolder).
var memMark = regexp.MustCompile(`, ([0-9]+) GiB(?:,|$)`)

// memOf is the GiB a holder line records; ok is false for a line without it (a holder still writing it).
func memOf(holder string) (uint64, bool) {
	m := memMark.FindStringSubmatch(holder)
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseUint(m[1], 10, 32)
	return n, err == nil
}

// over is what the holders others say their VMs get, and whether this VM on top of it is over the cap. A holder that
// says nothing counts as mine: two takers racing each count the other, so both may refuse, never both pass.
func (c memCap) over(others []string) (uint64, bool) {
	var used uint64
	for _, h := range others {
		n, ok := memOf(h)
		if !ok {
			n = c.mine
		}
		used += n
	}
	return used, used+c.mine+c.reserve > c.limit
}

// tooBig refuses a VM that is bigger than the whole cap: it could never start, so it is never queued.
func (c memCap) tooBig() error {
	if c.mine+c.proxy > c.limit && c.mine <= c.limit {
		return sys.Errorf("this VM can never start: over linux_vm_mem's %[3]d GiB\n  it needs %[1]d GiB and its proxy VM %[2]d GiB; lower mem or raise linux_vm_mem",
			c.mine, c.proxy, c.limit)
	}
	if c.mine <= c.limit {
		return nil
	}
	return sys.Errorf("this VM can never start: it needs %d GiB, linux_vm_mem allows %d GiB\n  lower mem, or raise linux_vm_mem in policy.toml",
		c.mine, c.limit)
}

func (c memCap) full(used uint64, holders []string) string {
	proxyVM := ""
	if c.reserve > 0 {
		proxyVM = fmt.Sprintf(" and its proxy VM %d GiB", c.reserve)
	}
	return fmt.Sprintf("Linux VM memory cap reached (linux_vm_mem %d GiB)\n  %d GiB in use (%s); this VM needs %d GiB%s",
		c.limit, used, strings.Join(holders, "; "), c.mine, proxyVM)
}

// tryMem is try for a pool with a memory cap: a free slot whose holder line records mem GiB, held only while every
// held slot's VM of the capped pools (memPools) and this one fit under the cap. full is why none was taken ("" when one was).
func (p *slotPool) tryMem(hostState, purpose string, c memCap) (slot, string, error) {
	s, holders, err := p.try(hostState, sizedHolder(purpose, c.mine))
	if err != nil || holders != nil {
		if holders != nil {
			return slot{}, p.busy(holders), nil
		}
		return slot{}, "", err
	}
	others, err := p.othersHeld(hostState, s.n)
	for _, q := range memPools {
		if err != nil || q == p {
			continue
		}
		var h []string
		h, err = q.held(hostState)
		others = append(others, h...)
	}
	if err != nil {
		s.release()
		return slot{}, "", err
	}
	if used, over := c.over(others); over {
		s.release()
		return slot{}, c.full(used, others), nil
	}
	return s, "", nil
}

// othersHeld is what the holders of the pool's slots but mine wrote.
func (p *slotPool) othersHeld(hostState string, mine int) ([]string, error) {
	var held []string
	for n := range p.count {
		if n == mine {
			continue
		}
		f, ok, err := tryLock(p.path(hostState, n))
		if err != nil {
			return nil, err
		}
		if ok {
			_ = f.Close()
			continue
		}
		b, _ := os.ReadFile(p.path(hostState, n))
		held = append(held, strings.TrimSpace(string(b)))
	}
	return held, nil
}

// tryAdmitted takes a free slot without waiting, or says why none was taken and what ends that (until). With mem set
// (the Linux pool, D-402) it is taken only while the VMs fit under its cap. With admit set (effects.admit; nil for a
// proxy VM, which running sessions depend on) it is kept only when admit gives no reason against the VM.
func (p *slotPool) tryAdmitted(hostState, purpose string, mem *memCap, admit func() string) (s slot, why, until string, err error) {
	if mem != nil {
		s, why, err = p.tryMem(hostState, purpose, *mem)
	} else {
		var holders []string
		if s, holders, err = p.try(hostState, purpose); holders != nil {
			why = p.busy(holders)
		}
	}
	if err != nil || why != "" || admit == nil {
		return s, why, "one ends", err
	}
	if why = admit(); why != "" {
		s.release()
		return slot{}, why, "it eases", nil
	}
	return s, "", "", nil
}

// sessionSlot is a session's slot (design 4.5): taken at once, else refused with the holders named and hint after the
// refusal, or with wait, queued until one frees, saying so once. mem and admit are tryAdmitted's; a VM bigger than
// mem's cap is refused at once, even with wait. The wait is the trace's slot.wait queue, one probe a try, a jittered
// second apart so queued sessions do not retry in step.
func (p *slotPool) sessionSlot(ctx context.Context, clk clock, hostState, purpose string, wait bool, hint string, mem *memCap, admit func() string) (_ slot, err error) {
	if mem != nil {
		if err := mem.tooBig(); err != nil {
			return slot{}, err
		}
	}
	_, poll := sys.StartPoll(ctx, "slot.wait", sys.WithKind(sys.KindQueue))
	defer func() { poll.End(err) }()
	said := ""
	for {
		poll.Probe()
		s, why, until, err := p.tryAdmitted(hostState, purpose, mem, admit)
		poll.Probed(err == nil && why == "")
		if err != nil || why == "" {
			return s, err
		}
		if !wait {
			return slot{}, sys.Errorf("%s; run again when %s%s", why, until, hint)
		}
		if said != until {
			sys.Info("%s; waiting until %s", why, until)
			said = until
		}
		select {
		case <-ctx.Done():
			return slot{}, ctx.Err()
		case <-clk.after(time.Second + rand.N(slotJitter)):
		}
	}
}

// slotJitter is the most a queued session's retry is put off past its second.
const slotJitter = 500 * time.Millisecond

// othersIdle reports whether every macOS slot but mine (a slot's lock file; "" for none) is free, so no other macOS VM
// runs, of any instance: the vm-pf rules, which are the host's, confine those alone (D-565). It takes each briefly and
// writes nothing into it.
func othersIdle(hostState, mine string) (bool, error) {
	return idleIn([]*slotPool{&macSlots}, hostState, mine)
}

// sessionsIdle reports whether no VM holds a slot of the session pools: a proxy VM, which may run for hours, starts no
// clone.
func sessionsIdle(hostState string) (bool, error) { return idleIn(sessionPools, hostState, "") }

func idleIn(ps []*slotPool, hostState, mine string) (bool, error) {
	for _, p := range ps {
		if err := os.MkdirAll(p.dir(hostState), 0o700); err != nil {
			return false, err
		}
		for n := range p.count {
			if p.path(hostState, n) == mine {
				continue
			}
			f, ok, err := tryLock(p.path(hostState, n))
			if err != nil || !ok {
				return false, err
			}
			_ = f.Close()
		}
	}
	return true, nil
}

// proxySlotPath is the lock file of proxy slot n (D-188): a macOS slot's, then a Linux slot's.
func proxySlotPath(hostState string, n int) string {
	if proxy.IsLinuxVMSlot(n) {
		return linuxSlots.path(hostState, n-linuxSlots.proxyFirst)
	}
	return macSlots.path(hostState, n)
}

// lockGolden takes vm_dir's lock for the command that makes what (golden-WHAT.lock) without waiting, refusing with the
// holder named while another process holds it. The kernel drops it with its holder.
func (m images) lockGolden(what, command string) (release func(), err error) {
	path := filepath.Join(m.dir, "golden-"+what+".lock")
	f, ok, err := tryLock(path)
	if err != nil {
		return nil, err
	}
	if !ok {
		b, _ := os.ReadFile(path) // best effort: only words the refusal
		return nil, sys.Errorf("%s is running already (%s); run it again when that one ends", command, strings.TrimSpace(string(b)))
	}
	if err := writeHolder(f, fmt.Sprintf("pid %d", os.Getpid())); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// tryLock takes an exclusive flock on path, creating it, without waiting; ok is false while another holds it.
func tryLock(path string) (f *os.File, ok bool, err error) {
	f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		_ = f.Close()
		return nil, false, nil
	}
	if err != nil {
		_ = f.Close()
		return nil, false, fmt.Errorf("lock %s: %w", path, err)
	}
	return f, true, nil
}

func writeHolder(f *os.File, text string) error {
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err := f.WriteAt([]byte(text+"\n"), 0)
	return err
}
