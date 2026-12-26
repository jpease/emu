package vm

import (
	"fmt"
	"os"
	"regexp"
	"strconv"

	"github.com/jpease/emu/internal/sys"
)

// scratchPattern matches images.scratchOf's output: setup-PID.bundle (a base image being set up, golden_setup.go),
// provision-PID.bundle, doctor-PID.bundle, verify-PID.bundle and
// linux-verify-PID.bundle (a verify run's clone, verify.go), open-PID.bundle (emu vm open's clone, open.go),
// linux-PID.bundle (a Linux golden until its first boot is done, linux_golden.go) or linux-builder-PID.bundle (a build
// VM, or a build bundle being cloned, build_vm.go).
var scratchPattern = regexp.MustCompile(`^(?:setup|provision|doctor|verify|open|linux|linux-verify|linux-builder)-([1-9][0-9]{0,8})\.bundle$`)

// scratches lists the scratch bundles in vm_dir by name. Only the process that made one deletes it, so one left by a
// provision, doctor, verify or open run that was killed (SIGKILL, a reboot) stays until sweepScratch finds it.
func (m images) scratches() ([]string, error) { return m.bundles(scratchPattern) }

// scratchOwner is the pid in a scratch bundle's name.
func scratchOwner(name string) int {
	pid, _ := strconv.Atoi(scratchPattern.FindStringSubmatch(name)[1])
	return pid
}

// pidAlive reports whether pid runs now; a zombie does not (sys.StartOf). This process's own pid never counts: a
// scratch bundle bearing it was left by an earlier process that had the pid, since the sweep runs before this one
// makes its own.
func pidAlive(pid int) (bool, error) {
	if pid == os.Getpid() {
		return false, nil
	}
	_, ok, err := sys.StartOf(pid)
	return ok, err
}

// scratchStatus classifies the scratch bundle name: stray when its owner is gone and its lock is free, otherwise
// kept, with why in either case. alive reports whether a pid runs; held reports a bundle's emu-vm lock (lockHeld). An
// unreadable pid or lock keeps the bundle: it is deleted only when both are known to be free.
func scratchStatus(m images, name string, alive func(pid int) (bool, error), held func(bundle string) (bool, error)) (stray bool, why string) {
	pid := scratchOwner(name)
	switch up, err := alive(pid); {
	case err != nil:
		return false, fmt.Sprintf("pid %d unreadable: %v", pid, err)
	case up:
		return false, fmt.Sprintf("in use by pid %d", pid)
	}
	switch on, err := held(m.golden(name)); {
	case err != nil:
		return false, "lock unreadable: " + err.Error()
	case on:
		return false, fmt.Sprintf("pid %d is gone but its VM still runs", pid)
	}
	return true, fmt.Sprintf("stray: pid %d is gone; the next emu reap, golden create, provision or doctor deletes it", pid)
}

// sweepScratch deletes the scratch bundles scratchStatus finds stray, saying what it did. A failure is reported, not
// returned: the command that sweeps goes on, and the bundle stays listed by `emu vm golden ls`.
func (m images) sweepScratch(alive func(pid int) (bool, error), held func(bundle string) (bool, error)) {
	names, err := m.scratches()
	if err != nil {
		sys.Warn("could not list stray scratch bundles in %s: %v", m.dir, err)
		return
	}
	for _, n := range names {
		if stray, _ := scratchStatus(m, n, alive, held); !stray {
			continue
		}
		if err := os.RemoveAll(m.golden(n)); err != nil {
			sys.Warn("could not delete %s: %v", m.golden(n), err)
			continue
		}
		sys.Info("deleted %s: pid %d, which made it, is gone", m.golden(n), scratchOwner(n))
	}
}
