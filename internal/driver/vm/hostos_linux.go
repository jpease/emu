package vm

import (
	"errors"

	"github.com/jpease/emu/internal/sys"
)

// hostSupport refuses: the VM routes need Virtualization.framework, APFS clones and pf. A Linux host runs the Linux
// route in containers (D-512), so only a VM command reaches the Linux VM refusal.
func hostSupport(linux bool) error {
	if linux {
		return sys.Refuse("Linux VMs need a macOS host, and this host runs linux, whose Linux route runs in containers",
			"emu run (the container route)")
	}
	return sys.Refuse("the macOS VM route needs a macOS host, and this host runs linux", "emu run --force-linux (or route = \"container\" in the repo's policy)")
}

// hostMemory has no answer here: no VM route runs on a Linux host.
func hostMemory() (uint64, error) { return 0, errors.New("no VM route on a Linux host") }
