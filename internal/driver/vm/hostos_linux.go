package vm

import (
	"errors"

	"github.com/jpease/emu/internal/sys"
)

// hostSupport refuses: the VM routes need Virtualization.framework, APFS clones and pf. A Linux host runs the Linux
// route in containers (D-512), so only a VM command reaches the Linux VM refusal.
func hostSupport(linux bool) error {
	if linux {
		return sys.Refuse("Linux VMs need a macOS host; on linux, sessions run in containers",
			"emu run")
	}
	return sys.Refuse("the macOS VM route needs a macOS host, and this host runs linux\n  fix: route = \"container\" in the repo's [repo] table of policy.toml",
		"emu run --force-linux")
}

// hostMemory has no answer here: no VM route runs on a Linux host.
func hostMemory() (uint64, error) { return 0, errors.New("no VM route on a Linux host") }

// hostPressure has no answer here either.
func hostPressure() (memPressure, error) { return 0, errors.New("no VM route on a Linux host") }
