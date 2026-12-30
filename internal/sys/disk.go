package sys

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"syscall"
	"time"
)

// DefaultMinFree is the free space a session (--min-free) or an import must leave on the disk it writes to.
const DefaultMinFree = 10 * GiB

// DiskProbe measures the free space of the disk a session writes to. Probes run on the owner's side, out of the
// agent's reach, so the agent cannot stall or falsify them.
type DiskProbe struct {
	Where string // names the disk in messages
	Free  func() (Size, error)
}

// Check refuses a run whose disk is already below floor, or whose free space cannot be measured.
func (p DiskProbe) Check(floor Size) error {
	n, err := p.Free()
	if err != nil {
		return Errorf("cannot measure free space on %s: %v", p.Where, err)
	}
	if n < floor {
		return Errorf("%s has %s free, below --min-free %s; free some space or lower --min-free\n%s", p.Where, n, floor, TryLine("emu disk"))
	}
	return nil
}

// SessionHeadroom is the free space a start reserves beyond the floor for each session that shares the disk, so that
// their first writes do not take it below the floor that ends them all (D-602).
const SessionHeadroom = 4 * GiB

// CheckStart refuses a new session unless the disk holds floor plus SessionHeadroom for it and for each of the live
// sessions, or when its free space cannot be measured.
func (p DiskProbe) CheckStart(floor Size, live int) error {
	n, err := p.Free()
	if err != nil {
		return Errorf("cannot measure free space on %s: %v", p.Where, err)
	}
	need := floor + Size(live+1)*SessionHeadroom
	if n >= need {
		return nil
	}
	sessions := "no live session"
	switch {
	case live == 1:
		sessions = "1 live session"
	case live > 1:
		sessions = fmt.Sprintf("%d live sessions", live)
	}
	return Errorf("%s has %s free, a start needs %s with %s\n  --min-free %s, plus %s for each live session and the new one\n  free some space or lower --min-free\n%s",
		p.Where, n, need, sessions, floor, SessionHeadroom, TryLine("emu disk"))
}

// UnmeasuredBound is how long failed readings may run before FloorWatch counts them as a breach. Shorter outages
// (`emu reload` restarting the proxy, say) are warned about and skipped; a longer one must not leave a session
// running with no floor.
const UnmeasuredBound = 30 * time.Second

// FloorWatch takes one reading of Probe at a time against Floor, for a caller that drives its own clock.
type FloorWatch struct {
	Probe DiskProbe
	Floor Size
	// Now is the clock for the failure run; nil is time.Now.
	Now          func() time.Time
	failing      bool      // the last reading failed
	failingSince time.Time // when the current run of failures began
	unmeasured   bool      // the last breach was a run of failures past UnmeasuredBound
}

// Low measures once and reports whether the floor is breached: free space below it, or readings failing for
// UnmeasuredBound. A failure before the bound is reported once per run and skipped.
func (w *FloorWatch) Low() (Size, bool) {
	now := time.Now
	if w.Now != nil {
		now = w.Now
	}
	n, err := w.Probe.Free()
	if err != nil {
		if !w.failing {
			Warn("cannot measure free space on %s: %v", w.Probe.Where, err)
			w.failing, w.failingSince = true, now()
		}
		w.unmeasured = now().Sub(w.failingSince) >= UnmeasuredBound
		return 0, w.unmeasured
	}
	w.failing, w.unmeasured = false, false
	return n, n < w.Floor
}

// Reason says why the last Low reported a breach, given the free space it returned.
func (w *FloorWatch) Reason(free Size) string {
	if w.unmeasured {
		return fmt.Sprintf("free space unmeasured for %s", UnmeasuredBound)
	}
	return fmt.Sprintf("%s has %s free, below --min-free %s", w.Probe.Where, free, w.Floor)
}

// VolumeFree is the space unprivileged writers can still use on the volume holding path.
func VolumeFree(path string) (Size, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return Size(st.Bavail) * Size(st.Bsize), nil
}

// ImportBudget is the largest export bundle emu import accepts (0 or less: none). The bundle in the temp dir and the
// pack git fetches from it into the repo each take about its size, on one volume or two; neither volume may end up
// below floor.
func ImportBudget(tmpFree, repoFree, floor Size) Size {
	return (min(tmpFree, repoFree) - floor) / 2
}

// CappedWriter passes at most left bytes to w. A write past that fails and sets over.
type CappedWriter struct {
	W    io.Writer
	Left Size
	Over bool
}

func (c *CappedWriter) Write(p []byte) (int, error) {
	if Size(len(p)) > c.Left {
		c.Over = true
		return 0, Errorf("size cap reached")
	}
	c.Left -= Size(len(p))
	return c.W.Write(p)
}

// DiskBytes is the space the files under root occupy on disk; 0 when root does not exist. A file that goes while it is
// measured is not counted.
func DiskBytes(root string) (Size, error) {
	var n Size
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return gone(err)
		}
		fi, err := d.Info()
		if err != nil {
			return gone(err)
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			n += Size(st.Blocks) * 512
		}
		return nil
	})
	return n, err
}

// gone is err, or nil when it only says the file is no longer there.
func gone(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
