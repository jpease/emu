package emu

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"text/tabwriter"

	"github.com/jpease/emu/internal/config"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/proxy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/transcripts"
	"github.com/jpease/emu/internal/workspace"
)

// Disk is emu disk: what emu keeps on disk, its size, and the command that frees it. It deletes nothing and probes no
// workspace for work, so it boots nothing. What cannot be measured fails the command after the rest is printed.
func Disk(c *config.Config) error {
	inv := inventory(c, true)
	printNotes(inv.Notes)
	var failed []error
	if !inv.Complete {
		failed = append(failed, sys.Errorf("not every workspace was listed, so the report is incomplete"))
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "WHAT\tSIZE\tNOTE\tTO FREE")
	diskWorkspaces(tw, inv.WS)
	backends := Drivers(c).All()
	vm := false
	for _, d := range backends {
		vm = vm || d.Kind().VM()
	}
	if vm {
		ims, err := vmdriver.DiskImages(c)
		failed = append(failed, err)
		for _, im := range ims {
			diskRow(tw, im.Name, im.Size.Short(), im.Note, im.Try)
		}
	}
	mods, err := sys.DiskBytes(proxy.GoModCacheDir(c))
	if err != nil {
		failed = append(failed, sys.Errorf("cannot measure the Go module cache: %v", err))
	} else {
		diskRow(tw, "Go module cache", mods.Short(), "emu keeps it under "+sys.Size(goproxy.DefaultCap).Short(), "")
	}
	profiles, err := sys.DiskBytes(filepath.Join(c.StateDir, "host", "profile"))
	if err != nil {
		failed = append(failed, sys.Errorf("cannot measure the lead tool profiles: %v", err))
	} else if profiles > 0 {
		diskRow(tw, "lead tool profiles", profiles.Short(), "written by emu host setup and emu lead", "")
	}
	failed = append(failed, diskTranscripts(tw, c), tw.Flush())
	fmt.Println("emu clean <repo> deletes a repo's build output and keeps its workspace.")
	fmt.Println("Sizes are allocated blocks; APFS and reflink clones share them, so deleting can free less.")
	if Drivers(c).Container != nil {
		fmt.Println("Not listed: Docker images and build cache (docker system df).")
	}
	return errors.Join(failed...)
}

// diskRow writes one row; an empty try is nothing to run.
func diskRow(w io.Writer, what, size, note, try string) {
	if try == "" {
		try = "-"
	}
	_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", what, size, sys.SanitizeLine(note), try)
}

// diskWorkspaces writes the total of ws, then each one whose source repo is gone: gc keeps those, since their work
// cannot be compared with anything.
func diskWorkspaces(w io.Writer, ws []workspace.Info) {
	diskRow(w, "workspaces", workspace.Reclaimed(ws), fmt.Sprintf("%d workspaces (emu ls)", len(ws)), "emu gc --older-than 30d")
	var orphans []repopkg.Slug
	why := map[repopkg.Slug]string{}
	routes := map[repopkg.Slug][]workspace.Info{}
	for _, i := range ws {
		if _, gone := sourceOf(i, nil); gone != "" {
			if !slices.Contains(orphans, i.Slug) {
				orphans = append(orphans, i.Slug)
			}
			why[i.Slug] = gone
			routes[i.Slug] = append(routes[i.Slug], i)
		}
	}
	for _, s := range orphans {
		diskRow(w, "  "+s.String(), workspace.Reclaimed(routes[s]), why[s], removeOrphan(s))
	}
}

// removeOrphan is the command that saves the commits of an orphaned workspace and removes it.
func removeOrphan(s repopkg.Slug) string { return "emu rm --archive '<dir>' " + s.String() }

// diskTranscripts writes a row for each repo's transcript archive.
func diskTranscripts(w io.Writer, c *config.Config) error {
	owners, err := transcripts.Owners(c)
	if err != nil {
		return sys.Errorf("cannot list the transcript archives: %v", err)
	}
	var failed []error
	for _, o := range owners {
		u, err := transcripts.UsageOf(c, o)
		if err != nil {
			failed = append(failed, sys.Errorf("cannot measure the transcripts of %s: %v", o, err))
			continue
		}
		if u.Entries == 0 {
			continue
		}
		noun := "snapshots"
		if u.Snapshots == 1 {
			noun = "snapshot"
		}
		diskRow(w, "transcripts "+o.String(), u.Size.Short(), fmt.Sprintf("%d %s", u.Snapshots, noun), "emu transcripts rm "+o.String())
	}
	return errors.Join(failed...)
}
