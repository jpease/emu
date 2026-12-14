package emu

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// ExitArchiveIncomplete is emu rm --archive's exit status when it archived and removed every workspace but a bundle
// needs commits it does not hold, so git fetch reads it only in a clone that holds them (D-320).
const ExitArchiveIncomplete = 5

// archiveWorkspaces is emu rm --archive's export (D-320): each of mine, idle as idle says, and each workspace of the
// plan's tasks gets its branches written into dir as a bundle, imported nowhere. The bundles are made in a directory of
// dir's own and placed in dir only once every export is done, so a failure leaves dir as it was and removes nothing.
// target is rm's operand, for a refusal's try line. incomplete is the note for each bundle that needs commits it does
// not hold.
func archiveWorkspaces(c *config.Config, dir, target string, mine []workspace.Info, idle []workspace.Idle, plan *workspace.TaskRemoval) (incomplete []string, err error) {
	todo, err := archiveJobs(c, mine, idle, plan)
	if err != nil {
		return nil, err
	}
	a, err := newArchiver(c, dir, target)
	if err != nil {
		return nil, err
	}
	defer a.discard()
	for _, j := range todo {
		if err := a.add(j.w, j.idle); err != nil {
			return nil, err
		}
	}
	return a.commit()
}

// archiveIncomplete ends emu rm --archive once everything is removed: nil when every bundle is complete, else the notes
// again, after the last line, and ExitArchiveIncomplete.
func archiveIncomplete(notes []string) error {
	if len(notes) == 0 {
		return nil
	}
	for _, n := range notes {
		fmt.Fprintln(os.Stderr, "note: "+n)
	}
	fmt.Fprintf(os.Stderr, "emu rm --archive: %d of the bundles need commits they do not hold (exit status %d)\n", len(notes), ExitArchiveIncomplete)
	return sys.ExitError{Code: ExitArchiveIncomplete}
}

// archiveJob is one workspace emu rm --archive exports, with the proof that it is idle.
type archiveJob struct {
	w    workspace.Info
	idle workspace.Idle
}

// archiveJobs lists mine, then every workspace of each planned task on every backend. A quarantined workspace refuses
// the whole archive: exporting from it runs its git, which the quarantine forbids (emu rm --force discards it).
func archiveJobs(c *config.Config, mine []workspace.Info, idle []workspace.Idle, plan *workspace.TaskRemoval) ([]archiveJob, error) {
	var todo []archiveJob
	for i, w := range mine {
		todo = append(todo, archiveJob{w: w, idle: idle[i]})
	}
	d := taskDrivers{c: c}
	for i, t := range plan.Tasks() {
		ws, err := d.held(t.Slug)
		if err != nil {
			return nil, err
		}
		for _, w := range ws {
			todo = append(todo, archiveJob{w: w, idle: plan.Idles()[i]})
		}
	}
	for _, j := range todo {
		if err := workspace.RefuseQuarantined(c, j.w.Slug); err != nil {
			return nil, err
		}
	}
	return todo, nil
}

// archiver writes the bundles of emu rm --archive.
type archiver struct {
	reg    driver.Registry // the backends the workspaces are exported from
	dir    string          // the archive directory, absolute
	tmp    string          // the bundles until commit: a directory inside dir, so commit only links
	target string
	p      *policy.Policy
	done   []archived
}

// archived is one bundle made and the name commit gives it.
type archived struct {
	w        workspace.Info
	from, to string
	thin     string // why the bundle names commits it does not hold; "" for one git fetch reads in any repository
}

// note says that b needs commits it does not hold, and why.
func (b archived) note() string {
	return fmt.Sprintf("%s needs commits it does not hold: %s; git fetch reads it only in a clone that holds them (git bundle verify lists them)", b.to, b.thin)
}

func newArchiver(c *config.Config, dir, target string) (*archiver, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, sys.Errorf("cannot make the archive directory: %v", err)
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(abs, ".emu-archive-")
	if err != nil {
		return nil, sys.Errorf("cannot write into the archive directory: %v", err)
	}
	return &archiver{reg: Drivers(c), dir: abs, tmp: tmp, target: target, p: p}, nil
}

// volumeFree is the free space on a path's volume, as emu rm --archive measures it; a test of the whole command
// replaces it.
var volumeFree = sys.VolumeFree

// archiveName is the file w's bundle gets in the archive directory: the workspace name and its route, so a repo with
// a workspace on each route gets two.
func archiveName(w workspace.Info) string {
	return w.Slug.String() + "." + string(w.Kind) + ".bundle"
}

// limit is what one more file in the archive directory may take now: half its free space above the floor, as an
// import's bundle may (sys.ImportBudget).
func (a *archiver) limit() (sys.Size, error) {
	free, err := volumeFree(a.dir)
	if err != nil {
		return 0, err
	}
	return sys.ImportBudget(free, free, sys.DefaultMinFree), nil
}

// add exports w's branches into a bundle, capped at limit, and makes it one that names no prerequisite when it can
// (selfContained), under the limit then. A workspace with no clone (a HOME alone) has none.
func (a *archiver) add(w workspace.Info, idle workspace.Idle) error {
	to := filepath.Join(a.dir, archiveName(w))
	if _, err := os.Lstat(to); err == nil {
		return sys.Refuse(fmt.Sprintf("%s already exists; nothing archived or removed", to),
			"emu rm --archive '<another dir>' "+sys.ShellQuote(a.target))
	}
	out, err := os.MkdirTemp(a.tmp, "")
	if err != nil {
		return err
	}
	limit, err := a.limit()
	if err != nil {
		return err
	}
	if limit <= 0 {
		return sys.Errorf("not enough free space to archive %s: %s must keep %s free", w, a.dir, sys.DefaultMinFree)
	}
	job := importer.ExportJob{Repo: w.Repo, Slug: w.Slug, Out: out, Patterns: a.patterns(w.Repo), Limit: limit, Archive: a.dir}
	ctx := context.Background()
	err = a.reg.Of(w.Kind).Export(ctx, idle, job)
	if errors.Is(err, driver.ErrNoClone) {
		fmt.Printf("%s holds no clone; nothing to archive\n", w)
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot archive %s, so nothing was removed: %w", w, err)
	}
	if limit, err = a.limit(); err != nil {
		return err
	}
	from, thin, err := selfContained(ctx, job.Bundle(), w.Repo, limit)
	if err != nil {
		return fmt.Errorf("cannot archive %s, so nothing was removed: %w", w, err)
	}
	a.done = append(a.done, archived{w: w, from: from, to: to, thin: thin})
	return nil
}

// patterns is what the export leaves out of the commit of uncommitted work, as an import's does; none when the
// workspace's repo is not recorded.
func (a *archiver) patterns(repo string) []string {
	if repo == "" {
		return nil
	}
	return notWork(repo, a.p.Repo(repo))
}

// commit puts every bundle in the archive directory under its name, each and then the directory written to disk
// first, since the workspaces go next, and says where each went. It never replaces a file. A bundle it cannot place
// takes back the ones placed before it, so a failure leaves the directory as it was. It returns the note of each
// bundle that needs commits it does not hold, which it also prints.
func (a *archiver) commit() ([]string, error) {
	for _, b := range a.done {
		if err := syncPath(b.from); err != nil {
			return nil, sys.Errorf("cannot write %s to disk, so nothing was removed: %v", b.from, err)
		}
	}
	var placed []string
	undo := func() {
		for _, p := range placed {
			_ = os.Remove(p)
		}
	}
	for _, b := range a.done {
		if err := placeNew(b.from, b.to); err != nil {
			undo()
			if errors.Is(err, fs.ErrExist) {
				return nil, sys.Refuse(fmt.Sprintf("%s appeared while archiving; nothing archived or removed", b.to),
					"emu rm --archive '<another dir>' "+sys.ShellQuote(a.target))
			}
			return nil, sys.Errorf("cannot write %s, so nothing was archived or removed: %v", b.to, err)
		}
		placed = append(placed, b.to)
	}
	if err := syncPath(a.dir); err != nil {
		undo()
		return nil, sys.Errorf("cannot write %s to disk, so nothing was archived or removed: %v", a.dir, err)
	}
	var notes []string
	for _, b := range a.done {
		fmt.Printf("archived %s to %s\n", b.w, b.to)
		if b.thin != "" {
			notes = append(notes, b.note())
			fmt.Fprintln(os.Stderr, "note: "+b.note())
		}
	}
	return notes, nil
}

// discard removes the directory the bundles were made in, with whatever commit did not place.
func (a *archiver) discard() { _ = os.RemoveAll(a.tmp) }

// syncPath flushes the file or directory at path to disk.
func syncPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	err = f.Sync()
	return errors.Join(err, f.Close())
}

// placeNew gives the file from the name to, failing with fs.ErrExist rather than replace a file there: a hard link,
// or, on a volume without them, a copy made with O_EXCL and flushed to disk.
func placeNew(from, to string) error {
	err := os.Link(from, to)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	return copyNew(from, to)
}

// copyNew copies from to a new file to, removed again when the copy fails.
func copyNew(from, to string) (err error) {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err == nil {
		err = dst.Sync()
	}
	if err = errors.Join(err, dst.Close()); err != nil {
		_ = os.Remove(to)
	}
	return err
}

// selfContained is the bundle at path, or a copy of it that names no prerequisite, which git fetch reads in any
// repository; thin says why the bundle at path is kept although it names some. A container export is made with no
// haves and names none. The macOS VM store's bundle was made when its session ended, with the host's haves then, so it
// names the host commits it builds on. When the repo at host still holds them all, they are added from there: the
// bundle is fetched, hooks off and fsck on, into a scratch repository borrowing host's objects, which is then bundled
// whole, its output cut off at limit. A completed bundle over limit is dropped for the one at path.
func selfContained(ctx context.Context, path, host string, limit sys.Size) (out, thin string, err error) {
	n, err := bundlePrerequisites(path)
	if err != nil {
		return "", "", err
	}
	if n == 0 {
		return path, "", nil
	}
	if host == "" {
		return path, fmt.Sprintf("it builds on %d commits, and no repo is recorded to take them from", n), nil
	}
	common, err := repopkg.Git(ctx, host, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return path, fmt.Sprintf("it builds on %d commits, and %s is no repo to take them from", n, host), nil
	}
	scratch, err := os.MkdirTemp(filepath.Dir(path), "complete-")
	if err != nil {
		return "", "", err
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	if _, err := repopkg.Git(ctx, scratch, "init", "--quiet", "--bare"); err != nil {
		return "", "", sys.Errorf("cannot make a scratch repository: %v", err)
	}
	alt := filepath.Join(strings.TrimSpace(common), "objects") + "\n"
	if err := os.WriteFile(filepath.Join(scratch, "objects", "info", "alternates"), []byte(alt), 0o600); err != nil {
		return "", "", err
	}
	if err := bundleGit(scratch, "bundle", "verify", "--quiet", path); err != nil {
		return path, fmt.Sprintf("it builds on %d commits that %s lacks", n, host), nil
	}
	cmd, gctx, cancel := repopkg.GitBounded(scratch, "-c", "transfer.fsckObjects=true", "fetch", "--quiet", "--no-tags",
		"--no-recurse-submodules", "--no-write-fetch-head", path, "+refs/heads/*:refs/heads/*")
	err = repopkg.Bounded(gctx, cmd.Run(), "git fetch")
	cancel()
	if err != nil {
		return "", "", sys.Errorf("fetching the bundle into a scratch repository failed: %v", err)
	}
	out = filepath.Join(filepath.Dir(path), "complete.bundle")
	over, err := bundleCapped(scratch, out, limit)
	if over {
		_ = os.Remove(out)
		return path, fmt.Sprintf("it builds on %d commits; with them from %s it would be over %s, the limit at the archive directory's free space", n, host, limit), nil
	}
	if err != nil {
		_ = os.Remove(out)
		return "", "", sys.Errorf("cannot bundle the scratch repository: %v", err)
	}
	return out, "", nil
}

// bundleGit runs git in repo with hooks and fsmonitor off, bounded by GitTimeout, its stderr dropped: the caller
// expects the failure and says what it means.
func bundleGit(repo string, args ...string) error {
	cmd, ctx, cancel := repopkg.GitBounded(repo, args...)
	defer cancel()
	cmd.Stderr = nil
	return repopkg.Bounded(ctx, cmd.Run(), "git "+args[0])
}

// bundleCapped writes a bundle of every branch of repo to the new file out, as git writes it on its stdout, and stops
// at limit bytes: over reports that, and out is then partial. The host's whole history can be in it, so it would
// otherwise grow past the free space the floor keeps.
func bundleCapped(repo, out string, limit sys.Size) (over bool, err error) {
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false, err
	}
	w := &sys.CappedWriter{W: f, Left: limit}
	cmd, ctx, cancel := repopkg.GitBounded(repo, "bundle", "create", "--quiet", "-", "--branches")
	defer cancel()
	cmd.Stdout = w
	runErr := cmd.Run()
	closeErr := f.Close()
	if w.Over {
		return true, nil
	}
	if runErr != nil {
		return false, repopkg.Bounded(ctx, runErr, "git bundle create")
	}
	return false, closeErr
}

// maxBundleHeaderLine bounds one line of a bundle's header as bundlePrerequisites reads it: a prerequisite or a
// branch line is an object id and a ref name.
const maxBundleHeaderLine = 64 << 10

// bundlePrerequisites counts the prerequisites the header of the bundle at path names (v2 or v3 format): the commits
// it builds on and does not hold.
func bundlePrerequisites(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 0, 4096), maxBundleHeaderLine)
	if !s.Scan() || (s.Text() != "# v2 git bundle" && s.Text() != "# v3 git bundle") {
		return 0, sys.Errorf("%s is not a git bundle", path)
	}
	n := 0
	for s.Scan() {
		line := s.Text()
		switch {
		case strings.HasPrefix(line, "@"): // a v3 capability
		case strings.HasPrefix(line, "-"):
			n++
		default:
			return n, nil
		}
	}
	if err := s.Err(); err != nil {
		return 0, sys.Errorf("cannot read the header of %s: %v", path, err)
	}
	return n, nil
}
