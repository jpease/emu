package homeseed

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// The files Stage writes, which wsscript.HomeSeedScript reads from /in.
const (
	TarName  = "home.tar"  // the files and symlinks, named by their path in HOME
	NewName  = "home.new"  // the paths in the tar, one per line
	PrevName = "home.prev" // the host's record of what the last refresh placed, one per line
)

// Stage writes what wsscript.HomeSeedScript reads into dir, each readable by the session's user: the tar (only when
// s writes something), the paths s writes and prev, the host's record of what the last refresh placed.
func (s Seed) Stage(dir string, prev []string) error {
	if !s.Empty() {
		if err := s.writeTarFile(filepath.Join(dir, TarName)); err != nil {
			return err
		}
	}
	for _, f := range []struct {
		name  string
		paths []string
	}{{NewName, s.Files()}, {PrevName, prev}} {
		if err := writeReadable(filepath.Join(dir, f.name), []byte(lines(f.paths))); err != nil {
			return err
		}
	}
	return nil
}

func (s Seed) writeTarFile(file string) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if err := s.WriteTar(f); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chmod(file, 0o644)
}

func writeReadable(file string, b []byte) error {
	if err := os.WriteFile(file, b, 0o644); err != nil {
		return err
	}
	return os.Chmod(file, 0o644)
}

func lines(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	return strings.Join(paths, "\n") + "\n"
}

// WriteTar writes s's files and symlinks to w, each named by its path in HOME. Every one is checked again as it is
// read: a file must be the one Check saw (same device and inode, opened without following a symlink) and a symlink
// must still reach the same file, so a path swapped after the check is refused rather than copied. The MaxSize cap
// applies to what is read.
func (s Seed) WriteTar(w io.Writer) error {
	tw := tar.NewWriter(w)
	var total int64
	for _, it := range s.items {
		var err error
		if it.link != "" {
			err = writeLink(tw, it)
		} else {
			err = writeFile(tw, it, &total)
		}
		if err != nil {
			return err
		}
	}
	return tw.Close()
}

// drift is the error for a path that changed between Check and the copy.
func drift(it item) error {
	return sys.RefuseNoTry(fmt.Sprintf("%s: %s changed after it was checked; start the session again", it.label, it.src))
}

func writeLink(tw *tar.Writer, it item) error {
	if now, err := filepath.EvalSymlinks(it.src); err != nil || now != it.target {
		return drift(it)
	}
	return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: it.dest, Linkname: it.link, Mode: 0o777})
}

func writeFile(tw *tar.Writer, it item, total *int64) error {
	f, err := os.OpenFile(it.src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return drift(it)
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || idOf(fi) != it.id {
		return drift(it)
	}
	if *total += fi.Size(); *total > int64(MaxSize) {
		return sys.Errorf("%s: the files listed exceed %s (at %s); list fewer or smaller paths", it.label, maxSizeText, it.src)
	}
	hdr := &tar.Header{Typeflag: tar.TypeReg, Name: it.dest, Mode: int64(fi.Mode().Perm()), Size: fi.Size(), ModTime: fi.ModTime()}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = io.CopyN(tw, f, fi.Size())
	return err
}

// Record is what the host records after a refresh that asked for files: the paths the script reported placing (out,
// one per line) that are among files, in files' order. When the script failed (ok false), prev is kept too, since it
// may have stopped before deleting them. Nothing the script printed beyond files is ever recorded, so the session
// cannot steer what a later refresh deletes.
func Record(files []string, out string, prev []string, ok bool) []string {
	placed := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		placed[l] = true
	}
	var rec []string
	if !ok {
		rec = append(rec, prev...)
	}
	for _, p := range rec {
		delete(placed, p)
	}
	for _, f := range files {
		if placed[f] {
			rec = append(rec, f)
		}
	}
	return rec
}

// Unplaced is the paths among files that the script did not report placing (out, one per line), in files' order.
func Unplaced(files []string, out string) []string {
	placed := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		placed[l] = true
	}
	var miss []string
	for _, f := range files {
		if !placed[f] {
			miss = append(miss, f)
		}
	}
	return miss
}

// ReadRecord reads a host-side record of the paths a refresh placed in HOME, one per line; none when the file does
// not exist. A line that is not a valid destination is dropped: a record emu did not write must never name what a
// refresh deletes.
func ReadRecord(file string) ([]string, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l == "" {
			continue
		}
		if d, err := checkDest(l); err == nil && d == l {
			out = append(out, l)
		}
	}
	return out, nil
}

// WriteRecord replaces the record with paths, or removes it when there are none.
func WriteRecord(file string, paths []string) error {
	if len(paths) == 0 {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	return config.WriteAtomic(file, []byte(lines(paths)), 0o600)
}
