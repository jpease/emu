package driver

import (
	"context"
	"errors"
	"io"
	"strconv"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// DiffJob asks for the work in the clone of a workspace's running session (emu diff).
type DiffJob struct {
	Slug repo.Slug
	// Synced is the host commit the clone was last seeded or synced at, "" when unknown.
	Synced string
	// Patterns are the build output and the context copies, which are not work.
	Patterns []string
}

// Diff is a running session's work against its seed, as wsscript.DiffScript printed it: the session's text.
type Diff struct {
	Text []byte
	Cut  bool // Text ends at DiffLimit
	Late bool // Text ends where DiffTime ran out
}

// ErrNoSession is Driver.Diff's answer when its backend runs no session of the slug.
var ErrNoSession = errors.New("no running session")

// The bounds of one emu diff. Both are proposals, not measured on a large repo.
const (
	DiffLimit = 8 * sys.MiB
	DiffTime  = time.Minute
	// diffGrace is how much longer than DiffTime the host waits for a script that should have ended itself.
	diffGrace = 15 * time.Second
)

// Args are wsscript.DiffScript's arguments for j. The script may print a byte over DiffLimit, which tells a cut diff
// from one that fits.
func (j DiffJob) Args() []string {
	return append([]string{strconv.FormatInt(int64(DiffLimit)+1, 10), strconv.Itoa(int(DiffTime / time.Second)), j.Synced}, j.Patterns...)
}

// ReadDiff is what run, which runs wsscript.DiffScript in the session and gives status its exit status, writes to its
// stdout. It holds at most DiffLimit bytes and ends run when more comes or the time is over: the session may have
// replaced what the script runs.
func ReadDiff(ctx context.Context, run func(ctx context.Context, stdout io.Writer) error, status func(error) int) (Diff, error) {
	ctx, cancel := context.WithTimeout(ctx, DiffTime+diffGrace)
	defer cancel()
	out := &firstBytes{left: int(DiffLimit), over: cancel}
	err := run(ctx, out)
	d := Diff{Text: out.kept, Cut: out.cut}
	switch rc := status(err); {
	case d.Cut || rc == 0:
		return d, nil
	case rc == wsscript.DiffLate || errors.Is(ctx.Err(), context.DeadlineExceeded):
		d.Late = true
		return d, nil
	case rc == wsscript.DiffNoClone:
		return Diff{}, sys.Errorf("the session's clone is gone or not finished")
	case rc == wsscript.DiffNoSeed:
		return Diff{}, sys.Errorf("the session's clone does not record the commit it was seeded at")
	default:
		return Diff{}, sys.Errorf("cannot read the session's work: exit status %d\n  the session may just have ended", rc)
	}
}

// firstBytes keeps the first left bytes written and calls over at the first write past them. Writes never fail.
type firstBytes struct {
	kept []byte
	left int
	cut  bool
	over func()
}

func (f *firstBytes) Write(p []byte) (int, error) {
	n := min(len(p), f.left)
	f.kept = append(f.kept, p[:n]...)
	f.left -= n
	if n < len(p) && !f.cut {
		f.cut = true
		f.over()
	}
	return len(p), nil
}
