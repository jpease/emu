package homeseed

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/jpease/emu/internal/sys"
)

// Seed is a checked home_seed: the files and symlinks one session start writes into HOME, in order. The zero value
// seeds nothing.
type Seed struct {
	entries []Entry
	items   []item
}

// item is one file or symlink a refresh writes.
type item struct {
	src    string // the host path read, inside the resolved source; never through a symlink below it
	dest   string // relative to the session's HOME, slash-separated
	link   string // a symlink's target relative to its own directory; "" for a file
	target string // a symlink's resolved host path when checked
	id     fileID // a file's identity when checked
	label  string // the key the file belongs to, for errors
}

// fileID identifies a file by device and inode: two lookups that return different IDs reached different files.
type fileID struct{ dev, ino uint64 }

func idOf(fi fs.FileInfo) fileID {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}
	}
	return fileID{dev: uint64(st.Dev), ino: st.Ino}
}

// Empty reports whether s writes nothing.
func (s Seed) Empty() bool { return len(s.items) == 0 }

// Files are the paths in HOME s writes, in order: what the host's record lists once they are placed.
func (s Seed) Files() []string {
	out := make([]string, len(s.items))
	for i, it := range s.items {
		out[i] = it.dest
	}
	return out
}

// Source is a host file a Seed copies.
type Source struct {
	Label string // the policy key it belongs to
	Path  string // on the host
	Dest  string // as Files names it
}

// Sources are the files s copies. A symlink is left out: the file it reaches is copied under its own name, or not at
// all.
func (s Seed) Sources() []Source {
	var out []Source
	for _, it := range s.items {
		if it.link == "" {
			out = append(out, Source{Label: it.label, Path: it.src, Dest: it.dest})
		}
	}
	return out
}

// String lists the entries, as the start message prints them.
func (s Seed) String() string {
	out := make([]string, len(s.entries))
	for i, e := range s.entries {
		out[i] = e.String()
	}
	return strings.Join(out, ", ")
}

// guard is the deny list against one host: the owner's home as given and resolved, and the absolute paths never
// seeded (the well-known stores below either form of home, and emu's own config, state and temp directories).
type guard struct {
	homes []string
	paths []string // compared case-insensitively, as on APFS
}

func newGuard(home, realHome string, extra []string) guard {
	g := guard{homes: []string{home, realHome}}
	for _, h := range g.homes {
		for _, d := range deniedHomePaths {
			g.paths = append(g.paths, filepath.Join(h, d))
		}
	}
	for _, e := range extra {
		if e == "" {
			continue
		}
		g.paths = append(g.paths, filepath.Clean(e))
		if r, err := filepath.EvalSymlinks(e); err == nil {
			g.paths = append(g.paths, r)
		}
	}
	return g
}

// why is the reason the absolute host path p may not be seeded, or "". Names are checked below the owner's home
// (its own name and its parents' never count), and every component of a path outside it.
func (g guard) why(p string) string {
	names := p
	for _, h := range g.homes {
		if r, ok := below(h, p); ok {
			names = r
			break
		}
	}
	if w := DeniedName(names); w != "" {
		return w
	}
	return g.pathWhy(p)
}

// pathWhy is why p is or lies below a path that is never seeded, or "".
func (g guard) pathWhy(p string) string {
	lp := strings.ToLower(p)
	for _, d := range g.paths {
		if ld := strings.ToLower(d); lp == ld || strings.HasPrefix(lp, ld+"/") {
			return "it is or lies below " + d + ", which is never seeded"
		}
	}
	return ""
}

// Check resolves and checks every entry against the host, before anything is copied: each source exists, is not
// and holds nothing on the deny list, has no symlink that leaves it, lies inside the owner's home unless the entry
// names its destination, and lands below HOME clear of emu's paths and of the other entries; the files total at most
// MaxSize. home is the owner's home; extra are more host paths never seeded (emu's config, state and temp
// directories). The first problem found is the error, naming the path.
func Check(home string, extra []string, entries []Entry) (Seed, error) {
	if len(entries) == 0 {
		return Seed{}, nil
	}
	c, err := newChecker(home, extra)
	if err != nil {
		return Seed{}, err
	}
	for _, e := range entries {
		if err := c.add(e); err != nil {
			return Seed{}, err
		}
	}
	c.seed.entries = entries
	return c.seed, nil
}

// newChecker is Check's checker before any entry.
func newChecker(home string, extra []string) (*checker, error) {
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil, sys.Errorf("%s: cannot resolve your home %s: %v", Label, home, err)
	}
	return &checker{g: newGuard(home, realHome, extra), home: home, realHome: realHome, label: Label}, nil
}

// checker accumulates a Seed across entries.
type checker struct {
	g              guard
	home, realHome string
	seed           Seed
	roots          []string // where the entries added so far land
	size           int64
	label          string // the key errors name
	treeNames      bool   // the deny list's names apply below each walked root only (CheckTrees)
	lex            string // the walked root as written, before symlinks were followed
}

// add checks e, clear of the entries before it, and adds its items.
func (c *checker) add(e Entry) error {
	dest, err := c.entry(e)
	if err != nil {
		return err
	}
	for _, r := range c.roots {
		if overlaps(r, dest) {
			return sys.Errorf("%s %s: lands on ~/%s, which another entry already seeds (~/%s)", Label, e, dest, r)
		}
	}
	c.roots = append(c.roots, dest)
	return nil
}

// entry checks one entry, adds its items and returns its destination.
func (c *checker) entry(e Entry) (string, error) {
	src := e.From
	if rest, ok := strings.CutPrefix(e.From, "~/"); ok {
		src = filepath.Join(c.home, rest)
	}
	src = filepath.Clean(src)
	if w := c.g.why(src); w != "" {
		return "", sys.Errorf("%s %s: %s", Label, src, w)
	}
	resolved, err := filepath.EvalSymlinks(src)
	if err != nil {
		return "", sys.Errorf("%s: %s does not exist", Label, src)
	}
	if w := c.g.why(resolved); w != "" {
		return "", sys.Errorf("%s %s (%s): %s", Label, src, resolved, w)
	}
	if resolved == "/" || resolved == c.realHome || strings.HasPrefix(c.realHome, resolved+"/") {
		return "", sys.Errorf("%s %s: holds your whole home; list the files or directories you need", Label, src)
	}
	dest, err := c.destOf(e, src, resolved)
	if err != nil {
		return "", err
	}
	fi, err := os.Lstat(resolved)
	if err != nil {
		return "", err
	}
	switch {
	case fi.Mode().IsRegular():
		return dest, c.addFile(resolved, dest, fi)
	case fi.IsDir():
		c.lex = src
		return dest, c.walk(resolved, dest)
	}
	return "", sys.Errorf("%s %s: neither a file nor a directory", Label, src)
}

// destOf is where e lands in HOME: its To, else src's path below the owner's home, which src must then lie in as
// written and as resolved.
func (c *checker) destOf(e Entry, src, resolved string) (string, error) {
	if e.To != "" {
		return e.To, nil
	}
	rel, ok := below(c.home, src)
	_, rok := below(c.realHome, resolved)
	if !ok || !rok {
		return "", sys.Errorf("%s %s: lies outside your home %s (resolved: %s)\n  fix: give the entry to = \"PATH\" below the session's HOME",
			Label, src, c.home, resolved)
	}
	return checkDest(rel)
}

// walk adds every file and symlink below the directory root, landing at dest, and refuses the first denied name,
// symlink that leaves root, or special file.
func (c *checker) walk(root, dest string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if strings.EqualFold(d.Name(), ".git") {
			// A tree's version-control metadata is no part of its files: it can hold sockets (fsmonitor), hooks and
			// remotes with tokens, and a session needs none of it.
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if hasControl(rel) {
			return sys.Errorf("%s: %q has a control character in its name and cannot be seeded", c.label, p)
		}
		if w := c.whyIn(root, p); w != "" {
			return sys.Errorf("%s: %s: %s; list narrower paths", c.label, p, w)
		}
		if w := c.g.pathWhy(filepath.Join(c.lex, rel)); w != "" {
			return sys.Errorf("%s: %s (as %s): %s; list narrower paths", c.label, p, filepath.Join(c.lex, rel), w)
		}
		to := path.Join(dest, filepath.ToSlash(rel))
		switch t := d.Type(); {
		case t.IsDir():
			return nil
		case t&fs.ModeSymlink != 0:
			return c.addLink(root, p, to)
		case t.IsRegular():
			fi, err := d.Info()
			if err != nil {
				return err
			}
			return c.addFile(p, to, fi)
		}
		return sys.Errorf("%s: %s is neither a file, a directory nor a symlink", c.label, p)
	})
}

// addLink adds the symlink p below root when what it reaches is also below root, as a link relative to its own
// directory.
func (c *checker) addLink(root, p, dest string) error {
	target, err := filepath.EvalSymlinks(p)
	if err != nil {
		return sys.Errorf("%s: %s is a symlink to nothing", c.label, p)
	}
	in, ok := below(root, target)
	if !ok {
		return sys.Errorf("%s: %s is a symlink that leaves %s (to %s)", c.label, p, root, target)
	}
	if w := c.whyIn(root, target); w != "" {
		return sys.Errorf("%s: %s reaches %s: %s", c.label, p, target, w)
	}
	rel, _ := filepath.Rel(root, p)
	link, err := filepath.Rel(filepath.Dir(rel), in)
	if err != nil {
		return err
	}
	c.seed.items = append(c.seed.items, item{src: p, dest: dest, link: filepath.ToSlash(link), target: target, label: c.label})
	return nil
}

// addFile adds the regular file p, refusing a seed that grows past MaxSize.
func (c *checker) addFile(p, dest string, fi fs.FileInfo) error {
	c.size += fi.Size()
	if c.size > int64(MaxSize) {
		return sys.Errorf("%s: the files listed exceed %s (at %s); list fewer or smaller paths", c.label, maxSizeText, p)
	}
	c.seed.items = append(c.seed.items, item{src: p, dest: dest, id: idOf(fi), label: c.label})
	return nil
}

// maxSizeText is MaxSize as errors state it.
var maxSizeText = strconv.FormatInt(int64(MaxSize/sys.MiB), 10) + " MiB"

// overlaps reports whether two destinations are the same path or one lies below the other, case-insensitively.
func overlaps(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}
