package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

const buildUsage = `usage: emu build [--local] TARGET...
       emu build --print NAME

Builds or refreshes the agent image (emu:latest), its helper images and the image extensions. There is no default
target; after an emu update or a pin edit, run emu build refresh.

  refresh   rebuild what emu built before and is out of date: the base image, the helper images, the extensions
  all       the base image and helper images, then every image extension: those under ~/.config/emu/images/ and one
            for each apt list in policy.toml
  base      the base image (emu:latest) and the helper images only
  NAME      the image extension NAME; several may be named, and base beside them. An apt list's NAME is apt- and a
            digest of the list (emu policy show); on macOS building it also makes the Linux golden

  --local   build the base and helper images from the embedded assets instead of pulling the published ones
  --print   print the Dockerfile of the image extension NAME and build nothing

Docs: {docs}/reference/images.md#building-images-emu-build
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
		case a == "--print":
			seen[a], o.print = true, true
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

// check refuses targets that do not combine: all or refresh beside another target, --local without the base, and
// --print with anything but one extension.
func (o buildCommand) check() error {
	if o.print && (o.makesBase() || o.local || len(o.names) != 1) {
		return sys.UsageError{Msg: "--print takes the name of one image extension"}
	}
	if (o.all || o.refresh) && (o.base || len(o.names) > 0 || o.all && o.refresh) {
		return sys.UsageError{Msg: "name all or refresh alone"}
	}
	if o.local && !o.makesBase() {
		return sys.UsageError{Msg: "--local applies to the base image: name refresh, all or base with it"}
	}
	return nil
}

// noTarget is bare emu build's usage error: it names the targets, the extensions defined here among them.
func noTarget(c *config.Config) error {
	msg := "name what to build: refresh, all, base or an image extension"
	if names, err := policy.DefinedExtensions(c); err == nil && len(names) > 0 {
		msg += " (defined: " + strings.Join(names, ", ") + ")"
	}
	return sys.UsageError{Msg: msg, Usage: briefUsage([]string{"build"}, buildUsage)}
}

// makesBase reports whether a target of o is the base image: all, refresh or base.
func (o buildCommand) makesBase() bool { return o.all || o.refresh || o.base }

// buildsApt reports whether o names an apt extension.
func (o buildCommand) buildsApt() bool {
	return slices.ContainsFunc(o.names, func(n string) bool { return imageext.Name(n).IsApt() })
}

// printExtension prints the Dockerfile of o's one extension.
func (o buildCommand) printExtension(c *config.Config, w io.Writer) error {
	e, err := policy.LoadExtension(c, imageext.Name(o.names[0]))
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, e.Dockerfile)
	return err
}

// buildBase makes the base image (makeBase) and builds the helper images, removes the helper images of earlier emu
// versions and the staging tags killed extension builds left. With refresh it makes the base only when it was not
// built from this binary's assets, and builds a helper image only when its tag is missing.
func buildBase(c *config.Config, refresh, local bool) error {
	current := false
	if refresh {
		var err error
		if current, err = dockerdriver.BaseCurrent(c); err != nil {
			return err
		}
	}
	if current {
		sys.Say(os.Stdout, sys.NoteLine, "%s is up to date", c.Image)
	} else if err := dockerdriver.MakeBase(context.Background(), c, local); err != nil {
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

// outdatedDefined is outdated over the extensions of this host (policy.DefinedExtensions), against the base in im. With
// baseChanges (the run is about to give the base tag another image) one on the current base is out of date too.
func outdatedDefined(c *config.Config, im imageext.Images, baseChanges bool) ([]string, error) {
	names, err := policy.DefinedExtensions(c)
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

// outdatedInGolden is behind and each other extension of this host that is built and that the Linux golden cannot run: it
// holds an older copy, or none.
func outdatedInGolden(c *config.Config, im imageext.Images, behind []string) ([]string, error) {
	names, err := policy.DefinedExtensions(c)
	if err != nil {
		return nil, err
	}
	for _, s := range names {
		n, err := imageext.ParseName(s)
		if err != nil || slices.Contains(behind, s) {
			continue
		}
		if im.Check(context.Background(), c.ConfigDir, n, c.Image) == imageext.Current && !vmdriver.LinuxGoldenRuns(c, n) {
			behind = append(behind, s)
		}
	}
	return behind, nil
}

// buildEach builds each named extension in turn. A failure, a bad name included, is reported when it happens and does
// not stop the others; the error names every extension that failed, each of which keeps its previous :latest.
func buildEach(names []string, build func(imageext.Name) error) error {
	var failed []string
	for _, s := range names {
		sys.Say(os.Stdout, sys.StepLine, "building image extension %s", s)
		n, err := imageext.ParseName(s)
		if err == nil {
			err = build(n)
		}
		if err != nil {
			sys.Say(os.Stderr, sys.ErrorLine, "image extension %s not rebuilt: %v", s, err)
			failed = append(failed, s)
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return fmt.Errorf("image extensions not rebuilt, each keeps its previous image: %s", strings.Join(failed, ", "))
}
