package emu

import (
	"context"
	"errors"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// onRoutes runs f on each backend that may hold slug's workspace of the repo at root, the repo's own route's first,
// once the backend proves it idle under lock (DECISIONS D-680). A backend f answers driver.ErrNoClone for holds none
// and is passed over; when all do, that is the error. A failure on one route does not keep f from the others: every
// failure is returned, and a note names the routes that were done (did says what) and those that were not. An
// interrupt ends it at once.
func onRoutes(ctx context.Context, c *config.Config, root repopkg.Path, slug repopkg.Slug, lock *workspace.Lock, did string,
	f func(d driver.Driver, idle workspace.Idle, own bool) error) error {
	order, err := Drivers(c).OwnFirst(root)
	if err != nil {
		return err
	}
	var done, failed []string
	var errs []error
	for i, d := range order {
		err := onRoute(ctx, d, slug, lock, i == 0, f)
		var exit sys.ExitError
		switch {
		case errors.As(err, &exit):
			return err
		case errors.Is(err, driver.ErrNoClone):
		case err != nil:
			failed, errs = append(failed, string(d.Kind())), append(errs, err)
		default:
			done = append(done, string(d.Kind()))
		}
	}
	switch {
	case len(done)+len(failed) == 0:
		return driver.ErrNoClone
	case len(errs) == 1 && len(done) == 0:
		return errs[0]
	case len(failed) > 0 && len(done) > 0:
		sys.Note("%s: the %s workspace; not %s: the %s workspace", did, strings.Join(done, " and "), did, strings.Join(failed, " and "))
	}
	return errors.Join(errs...)
}

func onRoute(ctx context.Context, d driver.Driver, slug repopkg.Slug, lock *workspace.Lock, own bool,
	f func(d driver.Driver, idle workspace.Idle, own bool) error) error {
	live, err := d.Live(ctx, slug)
	if err != nil {
		return err
	}
	idle, err := workspace.ProveIdle(lock, live)
	if err != nil {
		return err
	}
	return f(d, idle, own)
}
