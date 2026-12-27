package homeseed

import (
	"archive/tar"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// CheckTrees is Check for whole directories under another key (label names it in errors): each root is an existing
// host directory, already resolved, whose files and symlinks are written below "<index>/" in order. The deny list's
// names apply below each root, a symlink that leaves its root is refused, nothing emu keeps private may lie below a
// root, and the files of all roots total at most MaxSize. home is the owner's home; extra are more host paths never
// copied (emu's config, state and temp directories). The first problem found is the error, naming the path.
func CheckTrees(label, home string, extra, roots []string) (Seed, error) {
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return Seed{}, sys.Errorf("%s: cannot resolve your home %s: %v", label, home, err)
	}
	c := checker{g: newGuard(home, realHome, extra), home: home, realHome: realHome, label: label, treeNames: true}
	for i, root := range roots {
		if w := c.g.pathWhy(root); w != "" {
			return Seed{}, sys.Errorf("%s %s: %s", label, root, w)
		}
		if fi, err := os.Lstat(root); err != nil || !fi.IsDir() {
			return Seed{}, sys.Errorf("%s: %s is not a directory", label, root)
		}
		if w := DeniedName(filepath.Base(root)); w != "" {
			return Seed{}, sys.Errorf("%s %s: %s", label, root, w)
		}
		c.lex = root
		if err := c.walk(root, strconv.Itoa(i)); err != nil {
			return Seed{}, err
		}
	}
	return c.seed, nil
}

// whyIn is the reason p, below the walked root, may not be copied, or "".
func (c *checker) whyIn(root, p string) string {
	if !c.treeNames {
		return c.g.why(p)
	}
	if rel, ok := below(root, p); ok {
		if w := DeniedName(rel); w != "" {
			return w
		}
	}
	return c.g.pathWhy(p)
}

// Extract writes s's files and symlinks below dir, named by their dest, with the checks of WriteTar: files are
// readable by every user and keep their execute bits, directories are 0755. Only names WriteTar wrote are
// created, each through an os.Root on dir, so none leaves it, not even through a symlink extracted before it (#416).
func (s Seed) Extract(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	pr, pw := io.Pipe()
	defer func() { _ = pr.Close() }()
	go func() { pw.CloseWithError(s.WriteTar(pw)) }()
	tr := tar.NewReader(pr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		to := filepath.FromSlash(h.Name)
		if err := root.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeSymlink:
			err = root.Symlink(h.Linkname, to)
		default:
			err = extractFile(tr, root, to, os.FileMode(h.Mode)&0o111|0o444)
		}
		if err != nil {
			return err
		}
	}
}

func extractFile(r io.Reader, root *os.Root, to string, mode os.FileMode) error {
	f, err := root.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if err == nil {
		err = f.Chmod(mode)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// DeniedBelow walks the directory root without following symlinks and returns the first path below it, relative to
// root, that a copy must not carry, with why: a name on the deny list or a .git entry. It returns "" when there is
// none, or when root is no directory. It is the walk include and context use; their callers decide whether a hit
// refuses or warns.
func DeniedBelow(root string) (rel, why string, err error) {
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		r, _ := filepath.Rel(root, p)
		switch w := DeniedName(d.Name()); {
		case w != "":
			rel, why = r, w
		case strings.EqualFold(d.Name(), ".git"):
			rel, why = r, "a nested .git holds remotes, hooks and history"
		default:
			return nil
		}
		return fs.SkipAll
	})
	return rel, why, err
}
