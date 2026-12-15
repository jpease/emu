package vm

import (
	"errors"

	"github.com/jpease/emu/internal/sys"
)

// hostSupport refuses: the VM routes need Virtualization.framework, APFS clones and pf.
func hostSupport() error {
	return sys.Refuse("the macOS VM route needs a macOS host, and this host runs linux", "emu run --force-linux (or route = \"container\" in the repo's policy)")
}

// hostMemory has no answer here: no VM route runs on a Linux host.
func hostMemory() (uint64, error) { return 0, errors.New("no VM route on a Linux host") }
