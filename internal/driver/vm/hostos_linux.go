package vm

import "github.com/jpease/emu/internal/sys"

// hostSupport refuses: the macOS VM route needs Virtualization.framework, APFS clones and pf.
func hostSupport() error {
	return sys.Refuse("the macOS VM route needs a macOS host, and this host runs linux", "emu run --force-linux (or route = \"container\" in the repo's policy)")
}
