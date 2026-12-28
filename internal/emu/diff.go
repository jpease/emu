package emu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// DiffOptions is the parsed emu diff command line.
type DiffOptions struct {
	RepoArg   string
	Workspace repopkg.WorkspaceName // --workspace: the session of this named workspace
	Task      *repopkg.TaskName     // --task: the session of this task; nil for the repo's own
}

// ShowDiff prints the commits and uncommitted changes of the workspace's running session against its seed, sanitized
// as emu review's diff is. The backend reads them inside the session. It takes no lock and writes no file or ref on the
// host.
func ShowDiff(c *config.Config, o DiffOptions) error {
	ctx := context.Background()
	root, err := repopkg.ResolveRepo(ctx, o.RepoArg)
	if err != nil {
		return err
	}
	slug, err := workspace.SlugOf(c, root, o.Workspace)
	flag := o.Workspace.Flag()
	if o.Task != nil {
		var t workspace.Task
		t, root, err = FindTask(c, root, *o.Task)
		slug, flag = t.Slug, " --task "+o.Task.String()
	}
	if err != nil {
		return err
	}
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	order, err := Drivers(c).OwnFirst(root)
	if err != nil {
		return err
	}
	patterns := notWork(root.String(), p.Repo(root.String()))
	var errs []error
	for _, d := range order {
		diff, err := d.Diff(ctx, driver.DiffJob{Slug: slug, Synced: workspace.HostHead(c, slug, d.Kind()), Patterns: patterns})
		switch {
		case err == nil:
			return printDiff(root.String(), slug, d.Kind(), diff)
		case !errors.Is(err, driver.ErrNoSession):
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return sys.Refuse(fmt.Sprintf("no session is running in workspace %s\n  the work of an ended one is read after its import", slug),
		"emu review"+flag+" "+sys.ShellQuote(root.String()))
}

// printDiff writes d, of the session in workspace slug on route k, through the pager at a terminal, then what d lacks.
func printDiff(root string, slug repopkg.Slug, k workspace.Kind, d driver.Diff) error {
	err := importer.PageStream(root, func(w io.Writer) error {
		if _, err := fmt.Fprintf(w, "running session in %s workspace %s: work not imported, and unchecked\n\n", k, slug); err != nil {
			return err
		}
		return importer.SanitizeStream(w, sys.OutputFence(), bytes.NewReader(d.Text))
	})
	if err != nil {
		return err
	}
	switch {
	case d.Cut:
		sys.Warn("the diff is cut at %s", driver.DiffLimit)
	case d.Late:
		sys.Warn("the diff is not complete: reading it took over %s", driver.DiffTime)
	}
	return nil
}
