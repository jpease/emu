package docker

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/sys"
)

// BaseBuildArgs is the docker build of the base image tag from the context directory dir: labelled emu=1 so prune
// filters can exclude it, emu.assets=assets so sessions can tell an image older than the binary (or than the agent CLI
// override), and a named instance's image with its name. A rebuild relabels an image built without them.
func BaseBuildArgs(tag, assets, dir string) []string {
	a := slices.Concat([]string{"build", "--label", "emu=1", "--label", LabelAssets + "=" + assets}, instance.Labels(), dockercli.BuildLoadArgs())
	return append(a, "-t", tag, dir)
}

// BaseContext is the build context directory of the base image for the image/clis a: the materialized image/ tree
// under c.Root without an override; with one, a copy of that tree with a's image/clis files in it, in a temp directory
// of its own (c.Root is rewritten to the embedded content on every load), which done removes.
func BaseContext(c *config.Config, a clipin.Active) (dir string, done func(), err error) {
	src := filepath.Join(c.Root, "image")
	if !a.Overridden() {
		return src, func() {}, nil
	}
	tmp, err := c.MkTemp(config.TempCLIs, 0o700)
	if err != nil {
		return "", nil, err
	}
	done = func() { _ = os.RemoveAll(tmp) }
	dir = filepath.Join(tmp, "image")
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		done()
		return "", nil, err
	}
	for name, body := range map[string][]byte{"package.json": a.Package, "package-lock.json": a.Lock} {
		if err := os.WriteFile(filepath.Join(dir, "clis", name), body, 0o644); err != nil {
			done()
			return "", nil, err
		}
	}
	return dir, done, nil
}

// MakeBase pulls the session image published for this binary's image/ assets and tags it c.Image (DECISIONS D-162),
// or builds c.Image from the assets a build on this host uses (EffectiveImageAssets) when local is set, none is
// published for them, or an agent CLI override is active, which no published image carries (D-556).
func MakeBase(ctx context.Context, c *config.Config, local bool) error {
	assets, a, err := EffectiveImageAssets(c.HostStateDir)
	if err != nil {
		return err
	}
	switch {
	case local:
	case a.Overridden():
		sys.Say(os.Stdout, sys.StepLine, "your agent CLI override (%s) is active and no published image carries it; building %s here", a.Summary(), c.Image)
	default:
		pulled, err := PullPublished(ctx, c.Image, "", assets, os.Getenv(RegistryEnv))
		if pulled || err != nil {
			return err
		}
		sys.Say(os.Stdout, sys.StepLine, "no published image for this binary's image/ assets (%s); building %s here", assets, c.Image)
	}
	return BuildBase(c, c.Image, a, assets)
}

// BuildBase builds the base image tag from a's image/ tree, labelled with its asset digest assets, its output on the
// terminal.
func BuildBase(c *config.Config, tag string, a clipin.Active, assets string) error {
	dir, done, err := BaseContext(c, a)
	if err != nil {
		return err
	}
	defer done()
	b := dockercli.Docker(BaseBuildArgs(tag, assets, dir)...)
	b.Stdout, b.Stderr = os.Stdout, os.Stderr
	return b.Run()
}
