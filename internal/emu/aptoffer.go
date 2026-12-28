package emu

import (
	"context"
	"fmt"
	"strings"

	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// aptOffer asks an attended run whether to build the image of the repo's apt list (D-740) when its route lacks it.
type aptOffer struct {
	con   sys.Console
	has   func(context.Context) bool
	build func(context.Context) error
	cost  string // what the build takes, for the question
}

// run makes the offer for the image n of packages. After a no the session's own check refuses it with the command; a
// failed build is an error, so no session starts without the packages.
func (a aptOffer) run(ctx context.Context, n imageext.Name, packages []string) error {
	if !n.IsApt() || !a.con.CanAsk() || a.has(ctx) {
		return nil
	}
	_, _ = fmt.Fprintf(a.con.Out, "No image has the apt packages this repo's policy lists:\n\n  %s\n\n", strings.Join(packages, " "))
	con := a.con
	con.In = byteReader{a.con.In}
	yes, err := con.Ask("Build it now (" + a.cost + ")?")
	if err != nil || !yes {
		return err
	}
	if err := a.build(ctx); err != nil {
		return fmt.Errorf("the image with this repo's apt packages was not built, and no session has started: %w", err)
	}
	return nil
}

// offerApt makes the aptOffer for a run of the repo at root on kind's route, whose policy image is n. The macOS VM
// route runs no image. Tests replace it.
var offerApt = func(ctx context.Context, c *config.Config, kind workspace.Kind, root string, n imageext.Name) error {
	if !n.IsApt() || !kind.Linux() {
		return nil
	}
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	a := aptOffer{con: console(), cost: "a few minutes",
		has: func(ctx context.Context) bool {
			return imageext.HostImages(c.HostStateDir).Check(ctx, c.ConfigDir, n, c.Image).Err(n) == nil
		},
		build: func(context.Context) error { return dockerdriver.BuildExtension(c, n) }}
	if kind == workspace.KindLinuxVM {
		a.cost = "many minutes: it also makes the Linux golden again"
		a.has = func(context.Context) bool { return vmdriver.LinuxGoldenRuns(c, n) }
		a.build = func(ctx context.Context) error { return vmdriver.BuildApt(ctx, c, n) }
	}
	return a.run(ctx, n, p.RepoApt(root))
}
