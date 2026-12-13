package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// slotCount is Virtualization.framework's limit of macOS VMs per host (docs/design-vm-driver.md 4.5). The proxy has
// listeners of its own for each slot (D-188).
const slotCount = proxy.VMSlots

// slotsDir holds one lock file per slot under the host's VM state directory (config.VMStateDir), which every emu
// instance shares: the limit and the slots' MACs are the host's, not an instance's (D-189).
func slotsDir(vmState string) string { return filepath.Join(vmState, "slots") }

func slotPath(vmState string, n int) string { return filepath.Join(slotsDir(vmState), fmt.Sprint(n)) }

// slotMAC is the fixed locally administered MAC a slot's clone boots with (design 5.4), so the DHCP leases file holds
// one entry per slot rather than one per boot.
func slotMAC(n int) string { return fmt.Sprintf("02:65:6d:75:00:%02x", n+1) }

// slot is a taken VM slot. emu-vm run inherits file (--slot-fd), so the slot stays taken until the VM process has
// exited, even when emu dies first.
type slot struct {
	n    int
	file *os.File
}

func (s slot) release() { _ = s.file.Close() }

// trySlot takes the first free slot without waiting and writes who holds it, for the refusal another caller prints.
// With both taken it takes none and returns what their holders wrote.
func trySlot(vmState, purpose string) (slot, []string, error) {
	if err := os.MkdirAll(slotsDir(vmState), 0o700); err != nil {
		return slot{}, nil, err
	}
	var holders []string
	for n := range slotCount {
		f, ok, err := tryLock(slotPath(vmState, n))
		if err != nil {
			return slot{}, nil, err
		}
		if !ok {
			b, _ := os.ReadFile(slotPath(vmState, n)) // best effort: only words the refusal
			holders = append(holders, strings.TrimSpace(string(b)))
			continue
		}
		if err := writeHolder(f, holderText(purpose)); err != nil {
			_ = f.Close()
			return slot{}, nil, err
		}
		return slot{n: n, file: f}, nil, nil
	}
	return slot{}, holders, nil
}

// holderText is what a slot's holder writes: its purpose, its pid and, for a named instance, the instance, so a
// refusal names a VM of another instance as such.
func holderText(purpose string) string {
	text := fmt.Sprintf("%s, pid %d", purpose, os.Getpid())
	if name := instance.Name(); name != "" {
		text += ", instance " + name
	}
	return text
}

func slotsBusy(holders []string) string {
	return fmt.Sprintf("both macOS VM slots are in use (%s)", strings.Join(holders, "; "))
}

// HeldSlots is what the holders of the macOS VM slots in use wrote ("<slug> <purpose>, pid N" for a session), for the
// machine cap (docs/design-host-tasks.md section 4.7). Like othersIdle it takes each free slot for a moment. vmState
// is config.VMStateDir, so a VM of any instance counts.
func HeldSlots(vmState string) ([]string, error) {
	if err := os.MkdirAll(slotsDir(vmState), 0o700); err != nil {
		return nil, err
	}
	var held []string
	for n := range slotCount {
		f, ok, err := tryLock(slotPath(vmState, n))
		if err != nil {
			return nil, err
		}
		if ok {
			_ = f.Close()
			continue
		}
		b, _ := os.ReadFile(slotPath(vmState, n)) // best effort: a holder that wrote nothing yet still counts
		held = append(held, strings.TrimSpace(string(b)))
	}
	return held, nil
}

// takeSlot takes a slot without waiting, or refuses and names the holders.
func takeSlot(vmState, purpose string) (slot, error) {
	s, holders, err := trySlot(vmState, purpose)
	if err == nil && holders != nil {
		err = sys.Errorf("%s; run again when one ends", slotsBusy(holders))
	}
	return s, err
}

// sessionSlot is a session's slot (design 4.5): taken at once, else refused with the holders named, or with wait,
// queued until either slot frees, saying so once. The wait is the trace's slot.wait queue, one probe a try.
func sessionSlot(ctx context.Context, clk clock, vmState, purpose string, wait bool) (_ slot, err error) {
	_, poll := sys.StartPoll(ctx, "slot.wait", sys.WithKind(sys.KindQueue))
	defer func() { poll.End(err) }()
	said := false
	for {
		poll.Probe()
		s, holders, err := trySlot(vmState, purpose)
		poll.Probed(err == nil && holders == nil)
		if err != nil || holders == nil {
			return s, err
		}
		if !wait {
			return slot{}, sys.Errorf("%s; run again when one ends, or add --wait to queue", slotsBusy(holders))
		}
		if !said {
			sys.Info("%s; waiting for one to end", slotsBusy(holders))
			said = true
		}
		select {
		case <-ctx.Done():
			return slot{}, ctx.Err()
		case <-clk.after(time.Second):
		}
	}
}

// othersIdle reports whether every slot but mine (none when mine is -1) is free, so no other emu VM runs, of any
// instance. It takes each briefly and writes nothing into it.
func othersIdle(vmState string, mine int) (bool, error) {
	for n := range slotCount {
		if n == mine {
			continue
		}
		f, ok, err := tryLock(slotPath(vmState, n))
		if err != nil || !ok {
			return false, err
		}
		_ = f.Close()
	}
	return true, nil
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
