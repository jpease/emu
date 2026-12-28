package importer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// A session seeded with the owner's uncommitted changes lands into a work tree that still has them (DECISIONS D-731).
// git merge refuses there, so emu does the merge's steps itself. Files the landing leaves alone keep their changes
// untouched, in the work tree and the index. In a file it changes too, the owner's change is worked out on top of the
// landed version before anything is written, and a conflict refuses the landing.

// LandEdit is an uncommitted change of the owner's to a file a landing changes. Index and File are what an undo puts
// back.
type LandEdit struct {
	Path  string      `json:"path"`
	Index string      `json:"index,omitempty"` // the index's entry, "mode id"; "" for none
	File  string      `json:"file,omitempty"`  // the file's own bytes as a blob, "mode id"; "" for no file
	Perm  fs.FileMode `json:"perm,omitempty"`  // the file's permission bits

	newIndex, newFile string // the same once landed, as git stores them
}

// landEntry is an index or tree entry: "mode id", or "" for none.
var landEntry = regexp.MustCompile(`^$|^(100644|100755|120000) ([0-9a-f]{40}|[0-9a-f]{64})$`)

// seeded is the commits the session has where the import of t took the owner's uncommitted changes out: its tip and
// the temporary commit; ok is false for a branch without them.
func (t LandTarget) seeded() (tip, seed string, ok bool) {
	tip = resolve(t.Root, workspace.SessionTips(t.Slug)+"/"+t.Branch)
	seed = resolve(t.Root, workspace.SessionSeeds(t.Slug)+"/"+t.Branch)
	return tip, seed, tip != "" && seed != ""
}

// landsOverEdits reports whether ts may land into a work tree with uncommitted changes: each merges, and comes from a
// session seeded with such changes.
func landsOverEdits(ts []LandTarget) bool {
	return !slices.ContainsFunc(ts, func(t LandTarget) bool {
		_, _, ok := t.seeded()
		return t.Apply || !ok
	})
}

// ownerEdits is the owner's uncommitted changes to files the landing of tree on commit head changes, each worked out on
// top of the landed version, and whether the work tree of t's repo has uncommitted changes at all. It writes objects
// only. It refuses a change that does not go on top.
func ownerEdits(t LandTarget, head, tree string) (edits []LandEdit, dirty bool, err error) {
	repo := t.Root
	status, err := reviewOutput(repo, "status", "--porcelain=v1", "-z", "--untracked-files=no", ignoreSubmodules)
	if err != nil {
		return nil, false, sys.Errorf("git status %s: %v", repo, err)
	}
	if len(status) == 0 {
		return nil, false, nil
	}
	drivers, err := repopkg.DriversOff(repo)
	if err != nil {
		return nil, true, err
	}
	landed, _, _, err := landedPaths(repo, head, tree)
	if err != nil {
		return nil, true, err
	}
	own := make(map[string]bool, len(landed))
	for _, p := range landed {
		own[p] = true
	}
	staged, err := changedAmong(repo, own, "--cached", ignoreSubmodules)
	if err != nil {
		return nil, true, err
	}
	edited, err := changedAmong(repo, own, ignoreSubmodules)
	if err != nil {
		return nil, true, err
	}
	paths := append(staged, edited...)
	slices.Sort(paths)
	if paths = slices.Compact(paths); len(paths) == 0 {
		return nil, true, nil
	}
	c := carrier{repo: repo, drivers: drivers}
	if err := c.read(t, head, tree); err != nil {
		return nil, true, err
	}
	var bad []string
	for _, p := range paths {
		e, ok, err := c.edit(p)
		if err != nil {
			return nil, true, err
		}
		if !ok {
			bad = append(bad, sys.SanitizeLine(p))
		}
		edits = append(edits, e)
	}
	if len(bad) > 0 {
		return nil, true, sys.Refuse(fmt.Sprintf("your uncommitted changes to %s conflict with %s (%s); nothing landed\n  commit or stash them first",
			strings.Join(bad[:min(10, len(bad))], ", "), sys.SanitizeLine(t.Branch), short12(tree)), "git -C "+sys.ShellQuote(repo)+" status")
	}
	return edits, true, nil
}

// carrier works out the owner's uncommitted changes on top of a landing. The maps are entries by path: the commit
// landed on, the landing's tree, the index, and the session's tip and temporary commit.
type carrier struct {
	repo                             string
	drivers                          []string
	head, landed, index, tip, seeded map[string]string
}

func (c *carrier) read(t LandTarget, head, tree string) error {
	tip, seed, _ := t.seeded()
	for _, m := range []struct {
		to  *map[string]string
		rev string
	}{{&c.head, head}, {&c.landed, tree}, {&c.tip, tip}, {&c.seeded, seed}} {
		var err error
		if *m.to, err = treeEntries(c.repo, m.rev); err != nil {
			return err
		}
	}
	out, err := reviewOutput(c.repo, "ls-files", "-s", "-z")
	if err != nil {
		return sys.Errorf("git ls-files %s: %v", c.repo, err)
	}
	c.index = map[string]string{}
	for _, e := range strings.Split(string(out), "\x00") {
		meta, p, ok := strings.Cut(e, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 {
			continue
		}
		if f[2] != "0" {
			return sys.RefuseNoTry(fmt.Sprintf("%s in %s has an unresolved merge conflict; nothing landed", sys.SanitizeLine(p), c.repo))
		}
		c.index[p] = f[0] + " " + f[1]
	}
	return nil
}

// edit is the owner's change to path p; ok is false when it does not go on top of the landing.
func (c *carrier) edit(p string) (e LandEdit, ok bool, err error) {
	e = LandEdit{Path: p, Index: c.index[p]}
	file, ok, err := c.file(&e)
	if err != nil || !ok {
		return e, false, err
	}
	for _, entry := range []string{e.Index, c.head[p], c.landed[p]} {
		if !landEntry.MatchString(entry) {
			return e, false, nil // a submodule
		}
	}
	filtered, err := c.filtered(p)
	if err != nil || filtered {
		return e, false, err
	}
	if e.newFile, ok, err = c.carry(p, file); err != nil || !ok {
		return e, false, err
	}
	if e.Index == file {
		e.newIndex = e.newFile
		return e, true, nil
	}
	e.newIndex, ok, err = c.carry(p, e.Index)
	return e, ok, err
}

// file stores the bytes of e's file in e, and returns the file's entry as git add would make it, "" for no file. ok is
// false for what is neither a file nor a symlink.
func (c *carrier) file(e *LandEdit) (entry string, ok bool, err error) {
	full := filepath.Join(c.repo, e.Path)
	st, err := os.Lstat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return "", true, nil
	}
	if err != nil {
		return "", false, err
	}
	if st.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(full)
		if err != nil {
			return "", false, err
		}
		oid, err := c.store([]byte(target), "--no-filters")
		e.File = "120000 " + oid
		return e.File, true, err
	}
	if !st.Mode().IsRegular() {
		return "", false, nil
	}
	body, err := os.ReadFile(full)
	if err != nil {
		return "", false, err
	}
	raw, err := c.store(body, "--no-filters")
	if err != nil {
		return "", false, err
	}
	stored, err := c.store(body, "--path="+e.Path)
	mode := "100644 "
	if e.Perm = st.Mode().Perm(); e.Perm&0o100 != 0 {
		mode = "100755 "
	}
	e.File = mode + raw
	return mode + stored, true, err
}

// filtered reports whether p has a git filter. The landing runs none, so what one would make of the file is unknown.
func (c *carrier) filtered(p string) (bool, error) {
	out, err := reviewOutput(c.repo, "check-attr", "-z", "filter", "--", p)
	f := strings.Split(string(out), "\x00")
	if err != nil || len(f) < 3 {
		return false, sys.Errorf("git check-attr %s: %v", sys.SanitizeLine(p), err)
	}
	return f[2] != "unspecified" && f[2] != "unset", nil
}

func (c *carrier) store(body []byte, how string) (string, error) {
	out, err := gitOutput(c.repo, strings.NewReader(string(body)), append(configArgs(c.drivers), "hash-object", "-w", "--stdin", how), "hash-object")
	if err != nil {
		return "", sys.Errorf("git hash-object: %v", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// validate refuses an edit no landing writes (LandJournal.validate).
func (e LandEdit) validate() error {
	if e.Path == "." || !fs.ValidPath(e.Path) {
		return fmt.Errorf("its path %q is not inside the work tree", e.Path)
	}
	if !landEntry.MatchString(e.Index) || !landEntry.MatchString(e.File) || e.Perm&^fs.ModePerm != 0 {
		return fmt.Errorf("its uncommitted change to %q is not a file", e.Path)
	}
	return nil
}

// carry is mine, the owner's entry for p, on top of the landing. The session saw the file as the seed had it. So where
// the owner has not touched it since and the landing holds the session's file, that file is the answer: it already has
// what the session made of the owner's change.
func (c *carrier) carry(p, mine string) (entry string, ok bool, err error) {
	was, landed := c.head[p], c.landed[p]
	switch {
	case mine == was, mine == landed, mine == c.seeded[p] && landed == c.tip[p]:
		return landed, true, nil
	case slices.ContainsFunc([]string{mine, was, landed}, func(e string) bool { return e == "" || strings.HasPrefix(e, "120000") }):
		return "", false, nil // only two regular files merge
	}
	mode := mine[:6]
	if mode == was[:6] {
		mode = landed[:6]
	}
	oid, ok, err := c.mergeFile(mine[7:], was[7:], landed[7:])
	return mode + " " + oid, ok, err
}

// mergeFile is the three-way merge of blobs mine and theirs, which both come from base; ok is false for a conflict
// and for files that are not text.
func (c *carrier) mergeFile(mine, base, theirs string) (oid string, ok bool, err error) {
	dir, err := os.MkdirTemp("", "emu-merge-")
	if err != nil {
		return "", false, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	args := []string{"merge-file", "-p", "-q"}
	for i, id := range []string{mine, base, theirs} {
		b, err := reviewOutput(c.repo, "cat-file", "blob", id)
		if err != nil {
			return "", false, sys.Errorf("git cat-file %s: %v", short12(id), err)
		}
		f := filepath.Join(dir, string(rune('0'+i)))
		if err := os.WriteFile(f, b, 0o600); err != nil {
			return "", false, err
		}
		args = append(args, f)
	}
	out, err := reviewOutput(c.repo, args...)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	oid, err = c.store(out, "--no-filters")
	return oid, err == nil, err
}

// landOverEdits is applyLanding's merge for a work tree with uncommitted changes: it sets j's edits aside, moves the
// index, the work tree and the branch to the landing, and writes the edits back on top of it.
func landOverEdits(j LandJournal, drivers []string) error {
	fail := func(err error) error { return sys.Errorf("%v; nothing landed", err) }
	if err := setAside(j, drivers); err != nil {
		return fail(err)
	}
	commit, err := landingCommit(j)
	if err != nil {
		return fail(err)
	}
	if err := gitRun(j.Root, drivers, "read-tree", "-m", "-u", j.Head, j.Tree); err != nil {
		return sys.Errorf("git read-tree %s: %w; nothing landed", short12(j.Tree), err)
	}
	if err := checkLandedFiles(j, drivers); err != nil {
		return err
	}
	if err := gitRun(j.Root, nil, "update-ref", "-m", "emu land: "+short12(j.Commit), j.Ref, commit, j.Head); err != nil {
		return fail(sys.Errorf("cannot move %s to %s: %v", j.Ref, short12(commit), err))
	}
	if err := putOnTop(j, drivers); err != nil {
		return fail(err)
	}
	return nil
}

// setAside puts the files of j's edits back to j.Head, in the index and the work tree. j holds what they were.
func setAside(j LandJournal, drivers []string) error {
	if len(j.Edits) == 0 {
		return nil
	}
	head, err := treeEntries(j.Root, j.Head)
	if err != nil {
		return err
	}
	only := LandJournal{Root: j.Root, Head: j.Head}
	for _, e := range j.Edits {
		only.Paths = append(only.Paths, e.Path)
	}
	if err := resetPaths(only, only.pathSet(), head); err != nil {
		return err
	}
	return restorePaths(only, head, drivers)
}

// landingCommit is the commit j's branch moves to: j.Commit when that builds on j.Head, else a merge commit of the two
// as git merge makes it.
func landingCommit(j LandJournal) (string, error) {
	ff, _ := reviewOutput(j.Root, "config", "--get", "merge.ff")
	if isAncestor(j.Root, j.Head, j.Commit) && strings.TrimSpace(string(ff)) != "false" {
		return j.Commit, nil
	}
	msg, err := gitOutput(j.Root, strings.NewReader(j.Commit+"\t\tcommit '"+j.Commit+"'\n"), []string{"fmt-merge-msg"}, "fmt-merge-msg")
	if err != nil {
		return "", sys.Errorf("git fmt-merge-msg: %v", err)
	}
	args := []string{"commit-tree", "-p", j.Head, "-p", j.Commit, "-F", "-"}
	if sign, _ := reviewOutput(j.Root, "config", "--type=bool", "--get", "commit.gpgsign"); strings.TrimSpace(string(sign)) == "true" {
		args = append(args, "-S")
	}
	cmd, ctx, cancel := repopkg.GitBounded(j.Root, append(args, j.Tree)...)
	defer cancel()
	cmd.Stdin = strings.NewReader(string(msg))
	out, err := cmd.Output()
	if err := repopkg.Bounded(ctx, err, "git commit-tree"); err != nil {
		return "", sys.Errorf("git commit-tree: %v", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// putOnTop writes j's edits as they were worked out on top of the landing.
func putOnTop(j LandJournal, drivers []string) error {
	files, index := make([]string, len(j.Edits)), make([]string, len(j.Edits))
	var write []string
	for i, e := range j.Edits {
		files[i], index[i] = indexLine(j, e.newFile, e.Path), indexLine(j, e.newIndex, e.Path)
		if e.newFile != "" {
			write = append(write, e.Path)
		} else if err := os.Remove(filepath.Join(j.Root, e.Path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	// checkout-index writes from the index, so that holds the files' entries first.
	if err := gitFeed(j.Root, nil, files, "update-index", "-z", "--index-info"); err != nil {
		return sys.Errorf("cannot stage your uncommitted changes: %v", err)
	}
	if err := gitFeed(j.Root, drivers, write, "checkout-index", "-f", "-u", "-z", "--stdin"); err != nil {
		return sys.Errorf("cannot write your uncommitted changes: %v", err)
	}
	for i, e := range j.Edits {
		if e.newIndex == e.newFile {
			index[i] = ""
		}
	}
	index = slices.DeleteFunc(index, func(l string) bool { return l == "" })
	if err := gitFeed(j.Root, nil, index, "update-index", "-z", "--index-info"); err != nil {
		return sys.Errorf("cannot stage your uncommitted changes: %v", err)
	}
	return nil
}

// indexLine is entry for path p as git update-index --index-info reads it; "" removes p.
func indexLine(j LandJournal, entry, p string) string {
	if entry == "" {
		entry = "0 " + strings.Repeat("0", len(j.Head))
	}
	return entry + "\t" + p
}

// putBack writes j's edits as they were before the landing: the index entries, and the files byte for byte.
func putBack(j LandJournal) error {
	index := make([]string, len(j.Edits))
	for i, e := range j.Edits {
		index[i] = indexLine(j, e.Index, e.Path)
		if err := putFile(j.Root, e); err != nil {
			return sys.Errorf("cannot put your uncommitted %s back: %v", sys.SanitizeLine(e.Path), err)
		}
	}
	if err := gitFeed(j.Root, nil, index, "update-index", "-z", "--index-info"); err != nil {
		return sys.Errorf("cannot put your staged changes back: %v", err)
	}
	return nil
}

func putFile(root string, e LandEdit) error {
	full := filepath.Join(root, e.Path)
	if err := os.Remove(full); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if e.File == "" {
		return nil
	}
	body, err := reviewOutput(root, "cat-file", "blob", e.File[7:])
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	if strings.HasPrefix(e.File, "120000") {
		return os.Symlink(string(body), full)
	}
	if err := os.WriteFile(full, body, e.Perm); err != nil {
		return err
	}
	return os.Chmod(full, e.Perm) // whatever the umask
}

// editsText names the blobs that hold j's edits, for a journal dropped without an undo; "" for none.
func editsText(j LandJournal) string {
	var b strings.Builder
	for _, e := range j.Edits {
		if e.File != "" {
			fmt.Fprintf(&b, "  your uncommitted %s is git blob %s\n", sys.SanitizeLine(e.Path), e.File[7:])
		}
	}
	return b.String()
}
