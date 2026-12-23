package vm

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// pfCtl runs the installed vm-pf for a macOS session, a provisioning or a doctor guest: the same lock and the same slot
// accounting for all of them. Its run is the only place that builds `sudo -n vm-pf VERB`. A Linux VM, which has no
// network device, needs none of it (D-565).
type pfCtl struct {
	c      *config.Config
	r      runner
	helper string
}

func (d *Driver) pfc() pfCtl { return pfCtl{c: d.c, r: d.fx.r, helper: d.pfHelper} }

// hostPf is the installed vm-pf run directly, for the calls that need neither the lock nor the slot accounting.
func hostPf() pfCtl { return pfCtl{r: execRunner{}, helper: helperPath} }

// run runs `sudo -n vm-pf VERB` and returns its exit status and output.
func (p pfCtl) run(ctx context.Context, verb string) (int, string) {
	var b strings.Builder
	err := p.r.run(ctx, "/usr/bin/sudo", []string{"-n", p.helper, verb}, cmdIO{stdout: &b, stderr: &b})
	return statusOf(err), b.String()
}

// pfGrants is what `sudo -n -l` lists for this user, the grants the sudoers rule gives vm-pf among them.
func pfGrants(ctx context.Context, r runner) (string, error) {
	var b strings.Builder
	if err := r.run(ctx, "/usr/bin/sudo", []string{"-n", "-l"}, cmdIO{stdout: &b, stderr: &b}); err != nil {
		return "", fmt.Errorf("sudo -n -l: %v: %s", err, strings.TrimSpace(b.String()))
	}
	return b.String(), nil
}

// pfLockPath is the lock that serialises vm-pf up against down host-wide (design 5.3), in the host state directory
// every instance shares: the anchor is the host's.
func pfLockPath(hostState string) string { return filepath.Join(hostState, "vm", "vm-pf.lock") }

// lock takes the pf lock, waiting for it.
func (p pfCtl) lock() (func(), error) {
	path := pfLockPath(p.c.HostStateDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return func() { _ = f.Close() }, nil
}

// up loads the anchor. It needs the vmnet bridge, which exists once a VM runs, so it comes after emu-vm has
// started and before the first ssh. The marker is written before vm-pf runs, under the pf lock: a failed up rolls
// nothing back, so rules may be loaded even when it fails.
func (p pfCtl) up(ctx context.Context) (err error) {
	ctx, span := sys.StartSpan(ctx, "pf.up")
	defer func() { span.End(err) }()
	_, wait := sys.StartSpan(ctx, "pf.lock", sys.WithKind(sys.KindQueue))
	release, err := p.lock()
	wait.End(err)
	if err != nil {
		return err
	}
	defer release()
	if err := markPF(p.c.HostStateDir); err != nil {
		return sys.Errorf("cannot record that the vm-pf rules may be loaded, so emu reap would not unload them: %v", err)
	}
	if rc, out := p.run(ctx, "up"); rc != 0 {
		return sys.Errorf("sudo -n %s up exited %d: %s", p.helper, rc, strings.TrimSpace(out))
	}
	return nil
}

// end unloads the anchor when no other macOS VM holds a slot (mine is the caller's slot's lock file), else checks that
// it is still loaded for that one. Failures are reported, not returned: the VM's run is over either
// way, so a cancelled ctx does not stop it either.
func (p pfCtl) end(ctx context.Context, mine string) {
	ctx = context.WithoutCancel(ctx)
	release, err := p.lock()
	if err != nil {
		_, _ = fmt.Fprintf(sys.Stderr(), "emu: vm-pf: %v\n", err)
		return
	}
	defer release()
	idle, err := othersIdle(p.c.HostStateDir, mine)
	if err != nil {
		_, _ = fmt.Fprintf(sys.Stderr(), "emu: vm-pf: %v\n", err)
		return
	}
	verb := "check"
	if idle {
		verb = "down"
	}
	rc, out := p.run(ctx, verb)
	switch {
	case rc != 0:
		_, _ = fmt.Fprintf(sys.Stderr(), "emu: sudo -n %s %s exited %d: %s\n", p.helper, verb, rc, strings.TrimSpace(out))
	case verb == "down":
		if err := unmarkPF(p.c.HostStateDir); err != nil {
			_, _ = fmt.Fprintf(sys.Stderr(), "emu: vm-pf: %v\n", err)
		}
	}
}

// pfMarker is the owner-readable file that says vm-pf's rules may be loaded. up writes it before it runs vm-pf, and
// a down that succeeded, or a check that found nothing loaded, removes it, all under the pf lock, which up holds
// until vm-pf returns. So a reap that finds neither the marker nor vm-pf's token may skip asking vm-pf.
func pfMarker(hostState string) string { return filepath.Join(hostState, "vm", "pf.loaded") }

// pfStamp is dated by the last reap that asked vm-pf (reapPF). A day later it asks again, marker or not.
func pfStamp(hostState string) string { return filepath.Join(hostState, "vm", "pf.checked") }

func markPF(hostState string) error {
	path := pfMarker(hostState)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, nil, 0o600)
}

func unmarkPF(hostState string) error {
	if err := os.Remove(pfMarker(hostState)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
