package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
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

// noteChanges names the watched files in the store's home.tar and repo.tar (the HOME and clone the last session left
// when it stopped) that differ from what they held when that session's tool started, other than those home_seed placed,
// and records what both hold now, until recordWatched replaces it. It runs once a killed session's clone has been
// exported. A clone the guest has yet to make has no repo.tar and is recorded as empty. It only informs: a failure is a
// warning.
func (d *Driver) noteChanges(w wsDir, slug repo.Slug) {
	seeded, err := homeseed.ReadRecord(w.path(homeSeedDone))
	d.noteTree(homewatch.Home, workspace.DropHomeCommand(d.c, slug), w.path(homeTar), workspace.HomeManifestPath(d.c, slug), seeded, err)
	d.noteTree(homewatch.Clone, workspace.DropCloneCommand(d.c, slug), w.path(repoTar), workspace.CloneManifestPath(d.c, slug), nil, nil)
}

// noteTree reports tree, archived in the tar archive, against the manifest in file, without the paths own. reset is the
// command that makes a new tree. err is why that cannot be done; nil when it can.
func (d *Driver) noteTree(tree *homewatch.Tree, reset, archive, file string, own []string, err error) {
	var m homewatch.Manifest
	if err == nil {
		m, err = tree.FromTar(archive, !d.plat.linux)
	}
	if err != nil {
		err = tree.Unchecked(os.Stderr, file, string(d.plat.kind), reset, err)
	} else {
		err = tree.Report(os.Stderr, file, string(d.plat.kind), m, own)
	}
	if err != nil {
		sys.Warn("cannot record what changed since the last session start: %v", err)
	}
}

// watchedTree is what a guest's tree holds of its watched files, and the host's file for it.
type watchedTree struct {
	file     string
	manifest homewatch.Manifest
}

// watchedLimit bounds the tar of one tree's watched files. A session may have filled a watched directory.
const watchedLimit = 256 * sys.MiB

// watchedCommand writes a tar of tree's watched files (wsscript.WatchTarScript). A refreshScript, for the admin's login:
// the agent's startup files cannot change what it lists.
func (l layout) watchedCommand(tree *homewatch.Tree) string {
	dir := l.home
	if tree == homewatch.Clone {
		dir = l.repo
	}
	return l.refreshScript(wsscript.WatchTarScript, append([]string{dir}, tree.Watched...)...)
}

// listWatched reads what the guest's HOME and clone hold of their watched files, after every write of emu's, the
// image's and the seed's and before the tool runs. A Linux guest's image writes when its container starts (the
// entrypoint's block in each tool's context file), so a container that does nothing else runs first. It only informs: a
// failure is a warning, and the next start then also names what emu wrote.
func (s *session) listWatched(ctx context.Context) error {
	if err := s.takeWatched(ctx); err != nil && ctx.Err() == nil {
		s.configs = nil
		sys.Warn("cannot list the config files in HOME and the clone: %v\n  the next session start may name files emu wrote", err)
	}
	return nil
}

func (s *session) takeWatched(ctx context.Context) error {
	if c := s.p.container(); c.image != "" && c.context {
		c.tty, c.docker = false, false
		if err := s.push.ssh(ctx, s.p.admin, s.lay().containerCommand(c, []string{"/bin/true"}), cmdIO{stdout: io.Discard}); err != nil {
			return err
		}
	}
	dir, err := s.d.c.MkTemp(config.TempWatched, 0o700)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	for _, t := range []struct {
		tree *homewatch.Tree
		file string
	}{{homewatch.Home, workspace.HomeManifestPath(s.d.c, s.p.slug)}, {homewatch.Clone, workspace.CloneManifestPath(s.d.c, s.p.slug)}} {
		archive := filepath.Join(dir, "watched.tar")
		f, err := os.Create(archive)
		if err != nil {
			return err
		}
		err = s.push.ssh(ctx, s.p.admin, s.lay().watchedCommand(t.tree), cmdIO{stdout: &sys.CappedWriter{W: f, Left: watchedLimit}})
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
		m, err := t.tree.FromTar(archive, !s.d.plat.linux)
		if err != nil {
			return err
		}
		s.configs = append(s.configs, watchedTree{t.file, m})
	}
	return nil
}

// recordWatched makes what listWatched read the manifests the next start compares with. It runs once the store counts
// the clone as started: until then the next session starts from the stored HOME and clone, which noteChanges recorded.
func (s *session) recordWatched() {
	for _, t := range s.configs {
		if err := homewatch.Record(t.file, string(s.d.plat.kind), t.manifest); err != nil {
			sys.Warn("cannot record the config files in HOME and the clone: %v", err)
		}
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
