package homeseed

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Candidate is a host path that may be offered for home_seed.
type Candidate struct {
	Src  string // the absolute host path
	Dest string // where a session's tool reads it, relative to HOME, slash-separated
	// Each offers every child of the directory Src apart from hidden ones, for a directory the tool also writes to
	// itself: seeding it whole would land on the tool's own files in HOME.
	Each bool
}

// LeftOut is a candidate Offer leaves out and why Check would refuse it.
type LeftOut struct{ Path, Why string }

// Offer returns the candidates that exist, hold a file and pass Check together, as home_seed entries, and those Check
// would refuse. home and extra are Check's.
func Offer(home string, extra []string, cs []Candidate) ([]Entry, []LeftOut, error) {
	c, err := newChecker(home, extra)
	if err != nil {
		return nil, nil, err
	}
	var found []Entry
	var left []LeftOut
	for _, cand := range expand(cs) {
		if _, err := os.Stat(cand.Src); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		before := *c
		e, err := c.entryFor(cand)
		if err == nil {
			err = c.add(e)
		}
		switch {
		case err != nil:
			*c = before
			left = append(left, LeftOut{Path: c.fromText(cand.Src), Why: strings.TrimPrefix(err.Error(), Label+": ")})
		case len(c.seed.items) == len(before.seed.items): // an empty directory
			*c = before
		default:
			found = append(found, e)
		}
	}
	return found, left, nil
}

// expand replaces each Each candidate with its directory's children. A directory that cannot be read has none.
func expand(cs []Candidate) []Candidate {
	var out []Candidate
	for _, c := range cs {
		if !c.Each {
			out = append(out, c)
			continue
		}
		children, _ := os.ReadDir(c.Src)
		for _, d := range children {
			if !strings.HasPrefix(d.Name(), ".") {
				out = append(out, Candidate{Src: filepath.Join(c.Src, d.Name()), Dest: path.Join(c.Dest, d.Name())})
			}
		}
	}
	return out
}

// fromText is the host path src as a policy entry writes it.
func (c *checker) fromText(src string) string {
	if rel, ok := below(c.home, src); ok {
		return "~/" + filepath.ToSlash(rel)
	}
	return src
}

// entryFor is cand's entry, with a destination only where Check needs one: a source elsewhere in the owner's home, or
// outside it as written or resolved.
func (c *checker) entryFor(cand Candidate) (Entry, error) {
	from, to := c.fromText(cand.Src), cand.Dest
	resolved, err := filepath.EvalSymlinks(cand.Src)
	if err != nil {
		return Entry{}, err
	}
	if _, in := below(c.realHome, resolved); in && from == "~/"+cand.Dest {
		to = ""
	}
	return ParseEntry(from, to)
}
