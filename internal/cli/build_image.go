package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/sys"
)

const buildUsage = `usage: emu build [--local] TARGET...

  refresh   rebuild what emu built before and is out of date: the base image, the helper images, the extensions
  all       the base image and helper images, then every image extension defined under ~/.config/emu/images/
  base      the base image (emu:latest) and the helper images only
  NAME      the image extension NAME; several may be named, and base beside them

  --local   build the base and helper images from the embedded assets instead of pulling the published ones

There is no default target. After an emu update or a pin edit, run emu build refresh.

On macOS emu build needs no Docker: images go into emu's image cache (the host state directory's images/), pulled by
emu's registry client, or built in a build VM, a throwaway Linux VM cloned from the build bundle emu vm golden linux
keeps. It builds the helper images first with no network (from the Go image the host pulls), then gets its network:
the proxy VM's dev allowlists and deb.debian.org and security.debian.org. The host pulls every FROM image by digest.
Any emu build makes a missing helper. Run emu vm golden linux afterwards so the golden holds the new images. On a
Linux host emu build pulls and builds in the host's Docker.

base pulls the Linux agent image published for this binary's image/ assets (image.pin among emu's sources: a
repository and a sha256 manifest digest per image) by digest from the registry, $EMU_REGISTRY
in place of the pinned repository when set, refuses it unless its emu.assets label is this binary's digest of the
files the base Dockerfile reads (the image inputs), and tags it emu:latest. It pulls the three helper images the same
way: the provider key forwarder
(emu-keyproxy:<digest of its sources>), the MCP gateway (emu-mcpgw:<digest of its sources>) and the Go module proxy
(emu-goproxy:<digest of its sources>), each checked against the digest of its own sources. With --local, or for an
image with no line for these sources (a development build that changed them), it builds that image from the embedded
assets instead: emu:latest from image/Dockerfile, the helpers from image/keyproxy/Dockerfile, image/mcpgw/Dockerfile
and image/goproxy/Dockerfile. It removes the forwarder, gateway and Go module proxy images of earlier emu versions
(the other emu-keyproxy:*, emu-mcpgw:* and emu-goproxy:* tags labelled emu=1) and the emu-NAME:building tags killed
builds left. It then names the extensions it left on the earlier base.

all does base, then rebuilds every extension defined under ~/.config/emu/images/ ($EMU_CONFIG/images/) in name
order, built before or not.

refresh pulls (with --local, builds) emu:latest only when it was not built from this binary's image/ assets, pulls
(with --local, builds) a helper image only when its tag is missing, and rebuilds only the extensions emu built before
that are on an earlier base or whose Dockerfile, pins or context files changed since. An extension never built, or
whose image emu did not build, is left alone.

NAME builds emu-NAME:latest on the local emu:latest from ~/.config/emu/images/NAME/: its Dockerfile (ARG BASE,
final stage FROM ${BASE}) and its pins file (NAME=VALUE build arguments, recorded on the image as emu.pin.* labels).
emu checks both before building, builds it (on a Linux host to emu-NAME:building, on macOS in the build VM) and tags
it :latest only when the image sits on the current emu:latest with its ENTRYPOINT; a failed build leaves
emu-NAME:latest as it was; a second emu build NAME refuses while one runs. A
Dockerfile may declare ARG npm_config_registry, UV_DEFAULT_INDEX, GOPROXY or another dev session registry setting
without a default; on macOS the build VM passes emu's registry proxy for it. A repo's sessions run it
when its [repo] table in policy.toml says image = "NAME". Templates: image/extensions/ among emu's assets (path in
the error when NAME is undefined).

Extensions build after the base, in the order named. One that fails keeps its previous image; the rest still build,
and emu build exits non-zero naming each that failed.
`

func parseBuildCommand(args []string) (Command, error) {
	var o buildCommand
	seen := map[string]bool{}
	for _, a := range args {
		switch {
		case sys.IsHelp(a):
			return nil, sys.UsageError{Help: true}
		case seen[a]:
			return nil, sys.UsageError{Msg: a + " is named twice"}
		case a == "--local":
			seen[a], o.local = true, true
			continue
		case strings.HasPrefix(a, "-"):
			return nil, sys.UsageError{Msg: "unknown option: " + a}
		}
		seen[a] = true
		switch a {
		case imageext.TargetAll:
			o.all = true
		case imageext.TargetRefresh:
			o.refresh = true
		case imageext.TargetBase:
			o.base = true
		default:
			if _, err := imageext.ParseName(a); err != nil {
				return nil, sys.UsageError{Msg: err.Error()}
			}
			o.names = append(o.names, a)
		}
	}
	if err := o.check(); err != nil {
		return nil, err
	}
	return o, nil
}

// check refuses targets that do not combine: all or refresh beside another target, and --local without the base.
func (o buildCommand) check() error {
	if (o.all || o.refresh) && (o.base || len(o.names) > 0 || o.all && o.refresh) {
		return sys.UsageError{Msg: "all and refresh each choose everything they build: name one alone"}
	}
	if o.local && !o.all && !o.refresh && !o.base {
		return sys.UsageError{Msg: "--local applies to the base image: name refresh, all or base with it"}
	}
	return nil
}

// noTarget is bare emu build's usage error: it names the targets, the extensions defined here among them.
func noTarget(c *config.Config) error {
	msg := "name what to build: refresh, all, base or an image extension"
	if names, err := imageext.Defined(c.ConfigDir); err == nil && len(names) > 0 {
		msg += " (defined: " + strings.Join(names, ", ") + ")"
	}
	return sys.UsageError{Msg: msg, Usage: briefUsage([]string{"build"}, buildUsage)}
}

// buildExtension builds the image extension n on the local base image to a staging tag and tags it :latest once the
// result checks out (see imageext.Extension.Build).
func buildExtension(c *config.Config, n imageext.Name) error {
	e, err := imageext.Load(c.ConfigDir, n, imageext.TemplatesDir(c.Root))
	if err != nil {
		return err
	}
	baseID, ok := imageext.Images{}.ImageID(context.Background(), c.Image)
	if !ok {
		return sys.Refuse(fmt.Sprintf("base image %s not found", c.Image), "emu build base")
	}
	if err := e.Build(imageext.LockDir(c.TmpDir), c.Image, baseID, os.Stdout); err != nil {
		return err
	}
	fmt.Printf("built %s on %s (%d pins)\n", n.Tag(), c.Image, len(e.Pins))
	return nil
}

// buildBase makes the base image (makeBase) and builds the helper images, removes the helper images of earlier emu
// versions and the staging tags killed extension builds left. With refresh it makes the base only when it was not
// built from this binary's assets, and builds a helper image only when its tag is missing.
func buildBase(c *config.Config, refresh, local bool) error {
	current := false
	if refresh {
		var err error
		if current, err = dockerdriver.BaseCurrent(c.Image); err != nil {
			return err
		}
	}
	if current {
		fmt.Printf("%s is up to date\n", c.Image)
	} else if err := makeBase(c, local); err != nil {
		return err
	}
	for _, h := range dockerdriver.HelperImages {
		image, err := h.Make(context.Background(), local, os.Getenv(dockerdriver.RegistryEnv), refresh)
		if err != nil {
			return err
		}
		if err := h.Prune(image); err != nil {
			return err
		}
	}
	return imageext.PruneStaging(imageext.LockDir(c.TmpDir), os.Stdout)
}

// makeBase pulls the session image published for this binary's image/ assets and tags it c.Image (DECISIONS D-162),
// or builds c.Image from those assets when local is set or none is published for them.
func makeBase(c *config.Config, local bool) error {
	assets, err := dockerdriver.ImageAssets()
	if err != nil {
		return err
	}
	if !local {
		pulled, err := dockerdriver.PullPublished(context.Background(), c.Image, "", assets, os.Getenv(dockerdriver.RegistryEnv))
		if pulled || err != nil {
			return err
		}
		fmt.Printf("no published image for this binary's image/ assets (%s); building %s here\n", assets, c.Image)
	}
	b := docker.Docker(buildArgs(c, assets)...)
	b.Stdout, b.Stderr = os.Stdout, os.Stderr
	return b.Run()
}

// outdated picks from names the extensions emu built before that are now out of date (on an earlier base, or edited
// since): what refresh rebuilds and what base names as left behind. A name that is not an extension's, one never
// built and one whose image emu did not build are skipped.
func outdated(names []string, state func(imageext.Name) imageext.State) []string {
	var picked []string
	for _, s := range names {
		n, err := imageext.ParseName(s)
		if err != nil {
			continue
		}
		if st := state(n); st == imageext.Stale || st == imageext.Edited {
			picked = append(picked, s)
		}
	}
	return picked
}

// outdatedDefined is outdated over the extensions defined under the config directory, against the base in im. With
// baseChanges (the run is about to give the base tag another image) one on the current base is out of date too.
func outdatedDefined(c *config.Config, im imageext.Images, baseChanges bool) ([]string, error) {
	names, err := imageext.Defined(c.ConfigDir)
	if err != nil {
		return nil, err
	}
	return outdated(names, func(n imageext.Name) imageext.State {
		s := im.Check(context.Background(), c.ConfigDir, n, c.Image)
		if baseChanges && s == imageext.Current {
			return imageext.Stale
		}
		return s
	}), nil
}

// buildEach builds each named extension in turn. A failure, a bad name included, is reported when it happens and does
// not stop the others; the error names every extension that failed, each of which keeps its previous :latest.
func buildEach(names []string, build func(imageext.Name) error) error {
	var failed []string
	for _, s := range names {
		fmt.Printf("building image extension %s\n", s)
		n, err := imageext.ParseName(s)
		if err == nil {
			err = build(n)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "image extension %s not rebuilt: %v\n", s, err)
			failed = append(failed, s)
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return fmt.Errorf("image extensions not rebuilt, each keeps its previous image: %s", strings.Join(failed, ", "))
}
