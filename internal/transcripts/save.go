package transcripts

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// maxPath and maxDepth bound a transcript's HOME-relative path. The CLIs' own are under 300 bytes and 10 levels.
const (
	maxPath  = 1024
	maxDepth = 32
)

// Save adds a snapshot of the transcripts among the entries of the tar r, a session's HOME or part of it, to the
// archive of the repo src's workspace belongs to. The snapshot appears whole, under a new name, and no snapshot is
// ever opened for writing again. A HOME with no transcript an earlier snapshot lacks adds none (the zero Dir). r is
// untrusted: only regular files at a transcript's path are read out of it, and a tar that breaks off keeps the files
// before the break.
func Save(c *config.Config, src Source, l Limits, now time.Time, r io.Reader) (Snapshot, error) {
	slug, err := repo.ParseSlug(src.Slug)
	if err != nil {
		return Snapshot{}, err
	}
	if l.Snapshot <= 0 {
		return Snapshot{}, sys.Errorf("%s must keep %s free", c.StateDir, sys.DefaultMinFree)
	}
	owner := OwnerOf(c, slug)
	unlock, err := lock(c, owner)
	if err != nil {
		return Snapshot{}, err
	}
	defer unlock()
	used, err := roomIn(c, owner, l)
	if err != nil {
		return Snapshot{}, err
	}
	k, err := newCollector(c, owner, l)
	if err != nil {
		return Snapshot{}, err
	}
	defer k.close()
	k.snap.Source, k.snap.Taken, k.snap.Untrusted = src, now.UTC().Truncate(time.Second), true
	if err := k.collect(tar.NewReader(r)); err != nil {
		if len(k.snap.Files) == 0 {
			return Snapshot{}, err
		}
		k.snap.Stopped = err.Error()
	}
	if len(k.snap.Files) == 0 && k.snap.LeftOutCount == 0 {
		return k.snap, nil
	}
	b, err := json.MarshalIndent(k.snap, "", " ")
	if err != nil {
		return Snapshot{}, err
	}
	if used.Size+k.snap.Size()+sys.Size(len(b)) > l.Repo || used.Entries+k.entries > l.RepoAll {
		return Snapshot{}, FullError{Owner: owner, Used: used, Limit: l.Repo}
	}
	return k.commit(Dir(c, owner), b)
}

// roomIn is what owner's archive takes, its staging swept; a FullError when it is at its limit already.
func roomIn(c *config.Config, owner repo.Slug, l Limits) (Usage, error) {
	if err := sweepStaging(c, owner); err != nil {
		return Usage{}, err
	}
	used, err := UsageOf(c, owner)
	if err == nil && (used.Size >= l.Repo || used.Entries >= l.RepoAll) {
		err = FullError{Owner: owner, Used: used, Limit: l.Repo}
	}
	return used, err
}

// sweepStaging removes what a killed emu left half made; the archive's lock is held, so nothing else is making one.
func sweepStaging(c *config.Config, owner repo.Slug) error {
	old, err := filepath.Glob(filepath.Join(Dir(c, owner), stagePrefix+"*"))
	if err != nil {
		return err
	}
	for _, d := range old {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	return nil
}

// collector makes one snapshot in a staging directory of the archive.
type collector struct {
	stage   string
	root    *os.Root                   // stage: every file is made through it, so no name leaves it
	held    map[string]map[string]bool // path to the contents (SHA-256) earlier snapshots hold of it
	sizes   map[string]map[int64]bool  // path to those contents' sizes
	left    sys.Size
	entries int // files and directories made
	max     int
	seen    map[string]bool
	dirs    map[string]bool
	snap    Snapshot
}

func newCollector(c *config.Config, owner repo.Slug, l Limits) (*collector, error) {
	prev, err := List(c, owner)
	if err != nil {
		return nil, err
	}
	dir := Dir(c, owner)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(dir, stagePrefix)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(stage)
	if err != nil {
		_ = os.RemoveAll(stage)
		return nil, err
	}
	k := &collector{stage: stage, root: root, held: map[string]map[string]bool{}, sizes: map[string]map[int64]bool{},
		left: l.Snapshot, max: l.Entries, seen: map[string]bool{}, dirs: map[string]bool{}, snap: Snapshot{Files: []File{}}}
	for _, s := range prev {
		for _, f := range s.Files {
			if k.held[f.Path] == nil {
				k.held[f.Path], k.sizes[f.Path] = map[string]bool{}, map[int64]bool{}
			}
			k.held[f.Path][f.SHA256], k.sizes[f.Path][f.Size] = true, true
		}
	}
	return k, nil
}

func (k *collector) close() {
	_ = k.root.Close()
	_ = os.RemoveAll(k.stage) // gone already once committed
}

func (k *collector) collect(tr *tar.Reader) error {
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) { // entryPath judges the name itself
			return err
		}
		if err := k.add(h, tr); err != nil {
			return err
		}
	}
}

func (k *collector) leaveOut(p, reason string) {
	k.snap.LeftOutCount++
	if len(k.snap.LeftOut) < maxLeftOut {
		k.snap.LeftOut = append(k.snap.LeftOut, LeftOut{Path: strings.ToValidUTF8(p[:min(len(p), 200)], "?"), Reason: reason})
	}
}

// refuseEntry is why the entry h, whose clean path rel names a transcript, is not copied whatever room there is.
func refuseEntry(h *tar.Header, rel string) string {
	switch {
	case path.IsAbs(h.Name) || slices.Contains(strings.Split(h.Name, "/"), ".."):
		return "its path leads out of HOME"
	case h.Typeflag == tar.TypeSymlink:
		return "a symbolic link"
	case h.Typeflag == tar.TypeLink:
		return "a hard link"
	case h.Typeflag != tar.TypeReg:
		return "not a regular file"
	case len(rel) > maxPath || strings.Count(rel, "/") >= maxDepth:
		return "its path is too long"
	case !utf8.ValidString(rel):
		return "its path is not UTF-8"
	}
	for key := range h.PAXRecords {
		if strings.HasPrefix(key, "GNU.sparse.") {
			return "a sparse file"
		}
	}
	return ""
}

// add copies the entry h, whose content r is at, when it is a transcript. Its error ends the copy: the tar broke off,
// or the state volume takes no more.
func (k *collector) add(h *tar.Header, r io.Reader) error {
	rel := strings.TrimPrefix(path.Clean("/"+h.Name), "/")
	tool := toolOf(rel)
	switch {
	case h.Typeflag == tar.TypeDir:
		return nil
	case tool == "":
		if h.Typeflag == tar.TypeSymlink && holdsTranscripts(rel) && !k.seen[rel] { // the container's helper names it once per path below it
			k.seen[rel] = true
			k.leaveOut(rel, "a symbolic link")
		}
		return nil
	}
	if why := refuseEntry(h, rel); why != "" {
		k.leaveOut(rel, why)
		return nil
	}
	if h.Size == 0 {
		return nil
	}
	if k.seen[rel] {
		k.leaveOut(rel, "a second entry of its name")
		return nil
	}
	// A file an earlier snapshot may hold takes no room if it does, which only its content tells.
	over := k.over(rel, h.Size)
	if over != "" && !k.sizes[rel][h.Size] {
		k.leaveOut(rel, over)
		return nil
	}
	k.seen[rel] = true
	sum, err := k.receive(r)
	if err != nil {
		return err
	}
	switch {
	case k.held[rel][sum]:
		k.snap.Unchanged++
		return k.root.Remove(incoming)
	case over != "":
		k.leaveOut(rel, over)
		return k.root.Remove(incoming)
	}
	if err := k.place(rel); err != nil {
		k.entries++ // counted, so the file limit also bounds names no file can have
		k.leaveOut(rel, "no file can be made under its name")
		return k.root.Remove(incoming)
	}
	k.left -= sys.Size(h.Size)
	k.snap.Files = append(k.snap.Files, File{Path: rel, Tool: tool, Size: h.Size, SHA256: sum})
	return nil
}

// over is the snapshot limit a file of size bytes at rel would pass, "" for none.
func (k *collector) over(rel string, size int64) string {
	if sys.Size(size) > k.left {
		return "over the snapshot's size limit"
	}
	if k.entries+1+len(k.newDirs(rel)) > k.max {
		return "over the snapshot's file limit"
	}
	return ""
}

// newDirs are the directories a file at rel needs that the snapshot has not made.
func (k *collector) newDirs(rel string) []string {
	var out []string
	for d := path.Dir(rel); d != "." && !k.dirs[d]; d = path.Dir(d) {
		out = append(out, d)
	}
	return out
}

// incoming is the staged file a transcript is written to until its content says whether it is kept.
const incoming = "incoming"

// receive writes r to the incoming file and returns its SHA-256.
func (k *collector) receive(r io.Reader) (string, error) {
	f, err := k.root.OpenFile(incoming, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, sum), r)
	if err := errors.Join(err, f.Close()); err != nil {
		_ = k.root.Remove(incoming)
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// place moves the incoming file to rel below the snapshot's home. It replaces nothing: on a host file system that
// ignores case or normalizes Unicode, two of the session's names can be one.
func (k *collector) place(rel string) error {
	to := path.Join(homeDir, rel)
	made := k.newDirs(rel)
	if err := k.root.MkdirAll(path.Dir(to), 0o700); err != nil {
		return err
	}
	for _, d := range made {
		k.dirs[d] = true
	}
	k.entries += len(made)
	if _, err := k.root.Lstat(to); !errors.Is(err, os.ErrNotExist) {
		return errors.Join(os.ErrExist, err)
	}
	if err := k.root.Rename(incoming, to); err != nil {
		return err
	}
	k.entries++
	return nil
}

// commit writes the manifest and gives the snapshot its name in dir, which must be new.
func (k *collector) commit(dir string, manifest []byte) (Snapshot, error) {
	f, err := k.root.OpenFile(manifestFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Snapshot{}, err
	}
	_, err = f.Write(append(manifest, '\n'))
	if err := errors.Join(err, f.Close()); err != nil {
		return Snapshot{}, err
	}
	to := filepath.Join(dir, k.snap.Taken.Format("20060102T150405Z")+"-"+strings.TrimSuffix(filepath.Base(k.snap.Session), ".bundle"))
	if _, err := os.Lstat(to); !errors.Is(err, os.ErrNotExist) {
		return Snapshot{}, sys.Errorf("%s already exists", to)
	}
	if err := os.Rename(k.stage, to); err != nil {
		return Snapshot{}, err
	}
	k.snap.Dir = to
	return k.snap, nil
}
