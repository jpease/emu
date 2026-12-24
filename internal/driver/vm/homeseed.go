package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/homewatch"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// The store's home_seed files.
const (
	homeSeedDir  = "home-seed"         // pending: the staged refresh (homeseed.Stage); due when it holds the prev list
	homeSeedDone = "home-seed.applied" // the paths the last refresh placed in the guest's HOME (the host's record)
)

// watchHome names the watched files in the store's home.tar (the HOME the last session left when it stopped) that
// changed since the last session start, other than those home_seed placed, and records what it holds now. It only
// informs: a failure is a warning.
func (d *Driver) watchHome(w wsDir, slug repo.Slug) {
	m, err := homewatch.FromTar(w.path(homeTar), !d.plat.linux)
	var seeded []string
	if err == nil {
		seeded, err = homeseed.ReadRecord(w.path(homeSeedDone))
	}
	if err != nil {
		homewatch.Unchecked(os.Stderr, err)
		return
	}
	if err := homewatch.Report(os.Stderr, workspace.HomeManifestPath(d.c, slug), string(d.plat.kind), m, seeded); err != nil {
		fmt.Fprintf(os.Stderr, "warning: HOME manifest: %v\n", err)
	}
}

// homeSeedCommand applies the staged refresh, sent to the layout's in, to the agent's home (wsscript.HomeSeedScript).
// A refreshScript, for the admin's login: the agent's startup files cannot skip it or fake its report.
func (l layout) homeSeedCommand() string {
	return l.refreshScript(l.inGuest(wsscript.HomeSeedScript), l.home)
}

// queueHomeSeed stages the home_seed refresh for the session's start, replacing any staged before: s's files and the
// host's record of what the last refresh placed. With nothing to seed and no record it stages nothing.
func queueHomeSeed(w wsDir, s homeseed.Seed) error {
	dir := w.pending(homeSeedDir)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	prev, err := homeseed.ReadRecord(w.path(homeSeedDone))
	if err != nil {
		return err
	}
	if s.Empty() && len(prev) == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := s.Stage(dir, prev); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	return nil
}

// refreshHomeSeed applies the staged home_seed refresh in the guest: the copies the last refresh placed are deleted
// and the host's replace them. The host's record of what the guest's HOME holds is written from what the guest
// reports placing, limited to the staged paths.
func (s *session) refreshHomeSeed(ctx context.Context) error {
	dir := s.w.pending(homeSeedDir)
	if !s.w.has(filepath.Join(dir, homeseed.PrevName)) {
		return nil
	}
	files, err := homeseed.ReadRecord(filepath.Join(dir, homeseed.NewName))
	if err != nil {
		return err
	}
	prev, err := homeseed.ReadRecord(filepath.Join(dir, homeseed.PrevName))
	if err != nil {
		return err
	}
	staged := []string{homeseed.NewName, homeseed.PrevName}
	if len(files) > 0 {
		staged = append(staged, homeseed.TarName)
	}
	pack, err := tarStaged(dir, staged)
	if err != nil {
		return err
	}
	if err := s.push.ssh(ctx, s.p.admin, s.lay().refreshExtract(s.lay().in), cmdIO{stdin: pack}); err != nil {
		return fmt.Errorf("copy the home_seed files into the guest: %w", err)
	}
	var out strings.Builder
	runErr := s.push.ssh(ctx, s.p.admin, s.lay().homeSeedCommand(), cmdIO{stdout: &out})
	if err := homeseed.WriteRecord(s.w.path(homeSeedDone), homeseed.Record(files, out.String(), prev, runErr == nil)); err != nil {
		return err
	}
	if runErr != nil {
		return sys.Errorf("the home_seed refresh failed in the guest: %v", runErr)
	}
	if miss := homeseed.Unplaced(files, out.String()); len(miss) > 0 {
		return sys.Errorf("home_seed: could not place ~/%s in the guest's HOME; remove it there or from home_seed", strings.Join(miss, ", ~/"))
	}
	if len(files) > 0 {
		sys.Info("seeded HOME from home_seed at the session's start: %d path(s)", len(files))
	}
	return nil
}

// tarStaged packs the named files of dir into one tar, so the guest receives them over a single ssh call. They are
// small (the record files and the home_seed paths' copies), and each is private to the agent as receiveScript's umask
// made it.
func tarStaged(dir string, names []string) (io.Reader, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o600, Size: int64(len(b))}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(b); err != nil {
			return nil, err
		}
	}
	return &buf, tw.Close()
}
