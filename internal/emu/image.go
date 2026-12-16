package emu

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// checkSessionImage refuses a container session whose policy image extension is not built (or was not built by emu
// build NAME), and notes one built on an earlier base image. A Linux VM session runs the Linux golden's copy of the
// image, which its driver checks (DECISIONS D-412). The macOS routes run no image: they note the key and go on.
func checkSessionImage(ctx context.Context, c *config.Config, kind workspace.Kind, root string, n imageext.Name) error {
	if n == "" || kind == workspace.KindLinuxVM {
		return nil
	}
	if !kind.Linux() {
		sys.Info("note: the policy's image key applies on the container route only; this %s session does not use %s", kind, n.Tag())
		return nil
	}
	im := imageext.HostImages(c.HostStateDir)
	s := im.Check(ctx, c.ConfigDir, n, c.Image)
	if err := s.Err(n); err != nil {
		return err
	}
	if w := s.Warning(n, c.Image); w != "" {
		sys.Info("%s", w)
	}
	if s != imageext.Missing {
		warnPinDrift(ctx, im, root, n)
	}
	return nil
}

// imageRow is one container workspace whose repo's policy names an image extension, as emu ls lists it.
type imageRow struct {
	slug, tag, state string
}

// imagesText is emu ls's list of the image each container workspace's sessions run, for the repos whose policy names
// an extension; "" when none does.
func imagesText(c *config.Config, ws []workspace.Info) string {
	return renderImages(imageRows(c, ws))
}

// imageRows is one row per container workspace whose repo's policy names an image extension.
func imageRows(c *config.Config, ws []workspace.Info) []imageRow {
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		return nil // workStates already reported it
	}
	im := imageext.HostImages(c.HostStateDir)
	known := im.Answers(context.Background()) == nil
	var rows []imageRow
	for _, w := range ws {
		n := p.RepoImage(w.Repo)
		if !w.Kind.Linux() || w.Repo == "" || n == "" {
			continue
		}
		state := "unknown (Docker is not running)"
		if known {
			state = im.Check(context.Background(), c.ConfigDir, n, c.Image).Short(n)
		}
		rows = append(rows, imageRow{w.Slug.String(), n.Tag(), state})
	}
	return rows
}

// renderImages lays out imagesText's rows.
func renderImages(rows []imageRow) string {
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("session images (policy image key; others run the base image):\n")
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	for _, r := range rows {
		_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s\n", r.slug, r.tag, r.state)
	}
	_ = tw.Flush()
	return b.String()
}

// stagingNotes is one note per emu-NAME:building tag a killed `emu build NAME` left in the local store, naming the
// command that removes it; none when Docker is not running or there are none. A tag a running build holds is no
// leftover.
func stagingNotes(c *config.Config) []string {
	// A macOS host has no staging tags: its build VM tags an extension only once it checked out (D-512).
	if Drivers(c).Container == nil || docker.NeedDocker(context.Background()) != nil {
		return nil
	}
	refs, err := imageext.LeftoverStaging(imageext.LockDir(c.TmpDir))
	if err != nil {
		return nil
	}
	notes := make([]string, len(refs))
	for i, ref := range refs {
		notes[i] = "leftover build image " + ref + " (a killed extension build; emu build base or refresh removes it)"
	}
	return notes
}
