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
	homeSeedDone = "home-seed.applied" // the paths home_seed placed in the stored HOME (the host's record, see refreshRecords)
)

// noteChanges names the watched files in the store's home.tar and repo.tar (the HOME and clone the last session left when it
// stopped) that changed since the last session start, other than those home_seed placed, and records what both hold now.
// A clone the guest has yet to make has no repo.tar and is recorded as empty. It only informs: a failure is a warning.
func (d *Driver) noteChanges(w wsDir, slug repo.Slug) {
	seeded, err := homeseed.ReadRecord(w.path(homeSeedDone))
	name := workspace.NameOf(d.c, slug)
	d.noteTree(name, homewatch.Home, w.path(homeTar), workspace.HomeManifestPath(d.c, slug), seeded, err)
	d.noteTree(name, homewatch.Clone, w.path(repoTar), workspace.CloneManifestPath(d.c, slug), nil, nil)
}

// noteTree reports tree of the workspace name, archived in the tar archive, against the manifest in file, without the paths own. err is why
// that cannot be done; nil when it can.
func (d *Driver) noteTree(name repo.WorkspaceName, tree *homewatch.Tree, archive, file string, own []string, err error) {
	var m homewatch.Manifest
	if err == nil {
		m, err = tree.FromTar(archive, !d.plat.linux)
	}
	if err != nil {
		tree.Unchecked(os.Stderr, name, err)
		return
	}
	if err := tree.Report(os.Stderr, file, string(d.plat.kind), m, own); err != nil {
		sys.Warn("cannot record what changed since the last session start: %v", err)
	}
}

// homeSeedCommand applies the staged refresh, sent to the layout's in, to the agent's home (wsscript.HomeSeedScript).
// A refreshScript, for the admin's login: the agent's startup files cannot skip it or fake its report.
func (l layout) homeSeedCommand() string {
	return l.refreshScript(l.inGuest(wsscript.HomeSeedScript), l.home)
}

// queueHomeSeed stages the home_seed refresh for the session's start, replacing any staged before: s's files and the
// host's record of what home_seed placed in the HOME that session gets. With nothing to seed and no record it stages
// nothing.
func queueHomeSeed(w wsDir, s homeseed.Seed) error {
	dir := w.pending(homeSeedDir)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	prev, err := homeseed.ReadRecord(w.record(homeSeedDone))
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
// and the host's replace them. The host's record of what the clone's HOME holds is what the guest reports placing,
// limited to the staged paths.
func (s *session) refreshHomeSeed(ctx context.Context) error {
	dir := s.w.pending(homeSeedDir)
	if !s.w.has(filepath.Join(dir, homeseed.PrevName)) {
		return nil
	}
	files, err := homeseed.ReadRecord(filepath.Join(dir, homeseed.NewName))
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
	if err := s.push.ssh(ctx, s.p.admin, s.lay().homeSeedCommand(), cmdIO{stdout: &out}); err != nil {
		return sys.Errorf("the home_seed refresh failed in the guest: %v", err)
	}
	if miss := homeseed.Unplaced(files, out.String()); len(miss) > 0 {
		return sys.Errorf("home_seed: could not place ~/%s in the guest's HOME; remove it there or from home_seed", strings.Join(miss, ", ~/"))
	}
	s.noteRefreshed(homeSeedDone, files)
	if len(files) > 0 {
		sys.Info("queued %d home_seed path(s) for the session's HOME", len(files))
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
