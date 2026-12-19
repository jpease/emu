package cli

import (
	"fmt"
	"runtime/debug"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/config"
)

const versionUsage = `usage: emu version

Print the module version, the commit the binary was built from (-dirty when the tree had uncommitted changes), and
the digest of its embedded assets.

Docs: {docs}/reference/environment.md#implementation-and-environment
`

type versionCommand struct{}

func (versionCommand) standalone() {}

func (versionCommand) Exec(*config.Config) error {
	sum, err := config.AssetDigest(shipped.Assets)
	if err != nil {
		return err
	}
	fmt.Println(versionLine(buildInfo(), sum))
	return nil
}

func buildInfo() *debug.BuildInfo {
	if bi, ok := debug.ReadBuildInfo(); ok {
		return bi
	}
	return &debug.BuildInfo{}
}

// versionLine formats `emu <version> <commit>[-dirty] assets <digest>` from the Go toolchain's build stamp: the module
// version for `go install ...@vX`, "(devel)" for a checkout build, whose commit comes from the vcs settings.
func versionLine(bi *debug.BuildInfo, assets string) string {
	version, commit, dirty := bi.Main.Version, "unknown", false
	if version == "" {
		version = "(devel)"
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
			if len(commit) > 12 {
				commit = commit[:12]
			}
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if dirty {
		commit += "-dirty"
	}
	return fmt.Sprintf("emu %s %s assets %s", version, commit, assets)
}
