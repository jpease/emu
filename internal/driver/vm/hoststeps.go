package vm

import (
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
)

// What emu setup and emu upgrade ask of the VM routes to choose their steps, beyond emu doctor's checks.

// HasBuildBundle reports whether vm_dir holds a build bundle that a build VM of this emu can clone. Without one, emu vm
// golden linux comes before emu build.
func HasBuildBundle(c *config.Config) bool {
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil {
		return false
	}
	b, err := newestBuildBundle(images{dir: p.VMDir})
	return err == nil && b != "" && checkVsock(b) == nil
}
