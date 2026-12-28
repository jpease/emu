package repo

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/sys"
)

// workCommit is the temporary commit of a seed with the host's uncommitted changes (#451, DECISIONS D-730), and the
// bare repository that holds it and borrows the host's objects. Its refs are the ones the seed bundles.
type workCommit struct{ commit, gitDir string }

// Uncommitted is what a seed took of the host repo's uncommitted changes. The lists hold paths from the repo's root.
type Uncommitted struct {
	Commit    string   // the temporary commit; "" when no tracked file differs from the branch's tip
	Files     int      // how many tracked files it changes
	Staged    []string // changed files with a git filter: seeded as the index has them
	Untracked []string // files and directories git does not track, which stay out; ignored ones are not listed
}

// WorkCommitMessage is the message of the temporary commit, which the session reads.
const WorkCommitMessage = `Uncommitted changes of the host repo

emu made this commit for the session. emu import takes it out again.
Commit on top of it: a rewrite of it reads as your own work.
`

// gitDir is where git reads s's refs: the repository of its temporary commit, else repo.
func (s SeedSource) gitDir(repo string) string {
	if s.work != nil {
		return s.work.gitDir
	}
	return repo
}

// WithUncommitted is s, repo's checked-out branch or detached HEAD, with a temporary commit of the uncommitted changes
// to tracked files on top. dir, an empty directory, holds that commit until the seed is bundled. Nothing in repo
// changes: its files, index, refs, reflogs and objects stay as they are.
//
// A changed file with a name on homeseed's deny list is a refusal. No clean filter runs, since those are programs the
// repo's configuration names: a changed file with a filter attribute is seeded as the index has it. git's own
// conversions (end of line, encoding) apply. Submodules are seeded at the commit the index has.
func (s SeedSource) WithUncommitted(ctx context.Context, repo, dir string) (SeedSource, Uncommitted, error) {
	fail := func(err error) (SeedSource, Uncommitted, error) { return SeedSource{}, Uncommitted{}, err }
	if err := InitBorrowing(ctx, repo, dir); err != nil {
		return fail(err)
	}
	drivers, err := DriversOff(repo)
	if err != nil {
		return fail(err)
	}
	w := workTree{ctx: ctx, repo: repo, dir: dir}
	// git diff-files runs a clean filter on a file staged in the second it was written, so the filters are off for it too.
	for _, c := range append(drivers, "core.hooksPath=/dev/null", "core.fsmonitor=false", "core.safecrlf=false") {
		w.config = append(w.config, "-c", c)
	}
	entries, u, err := w.changes()
	if err != nil {
		return fail(err)
	}
	if u.Untracked, err = w.list("ls-files", "-z", "--others", "--exclude-standard", "--directory", "--no-empty-directory"); err != nil {
		return fail(err)
	}
	if len(entries) == 0 {
		return s, u, nil
	}
	tip, err := w.one(repo, "rev-parse", "--verify", s.BundleRef()+"^{commit}")
	if err != nil {
		return fail(err)
	}
	if u.Commit, err = w.commit(tip, entries); err != nil || u.Commit == "" {
		return s, u, err
	}
	changed, err := gitWith(ctx, dir, nil, nil, "diff-tree", "-r", "-z", "--no-renames", "--name-only", tip, u.Commit)
	if err != nil {
		return fail(w.explain(err, []string{"diff-tree"}))
	}
	u.Files = bytes.Count(changed, []byte{0})
	s.work = &workCommit{commit: u.Commit, gitDir: dir}
	return s, u, w.writeRefs(s)
}

// workEntry is a file of the work tree or the index as git lists it; mode "" is an absent one.
type workEntry struct{ mode, oid string }

// workTree reads the work tree of repo for a seed, with new objects going to the bare repository dir.
type workTree struct {
	ctx       context.Context
	repo, dir string
	config    []string // git's -c arguments for every command that reads the work tree
}

// git runs git on repo with w.config and without its optional index refresh. New objects go to w.dir, whose
// store borrows repo's.
func (w workTree) git(stdin io.Reader, args ...string) (string, error) {
	env := append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_OBJECT_DIRECTORY="+filepath.Join(w.dir, "objects"))
	out, err := gitWith(w.ctx, w.repo, env, stdin, slices.Concat(w.config, args)...)
	return string(out), w.explain(err, args)
}

// explain is err naming the git command and what it said.
func (w workTree) explain(err error, args []string) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return sys.Errorf("cannot read the uncommitted changes of %s: git %s: %s", w.repo, args[0], strings.TrimSpace(string(exit.Stderr)))
	}
	return err
}

// one is the one line git prints for args on repository at.
func (w workTree) one(at string, args ...string) (string, error) {
	out, err := gitWith(w.ctx, at, nil, nil, args...)
	return strings.TrimSpace(string(out)), w.explain(err, args)
}

// list is the NUL-terminated names git prints for args.
func (w workTree) list(args ...string) ([]string, error) {
	out, err := w.git(nil, args...)
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}

// rawEntry is one path of git diff-index or diff-files --raw.
type rawEntry struct {
	path     string
	old, new workEntry
	status   string
}

// raw reads a raw diff that git prints for args.
func (w workTree) raw(args ...string) ([]rawEntry, error) {
	f, err := w.list(append(args, "--raw", "-z", "--no-renames", "--no-ext-diff")...)
	if err != nil {
		return nil, err
	}
	var es []rawEntry
	for i := 0; i+1 < len(f); i += 2 {
		m := strings.Fields(strings.TrimPrefix(f[i], ":"))
		if len(m) != 5 {
			return nil, sys.Errorf("unexpected git %s output: %q", args[0], f[i])
		}
		es = append(es, rawEntry{path: f[i+1], old: workEntry{m[0], m[2]}, new: workEntry{m[1], m[3]}, status: m[4]})
	}
	return es, nil
}

// changes is each tracked file that is staged or edited, as the temporary commit holds it: the work tree's version, or
// the index's for a file with a git filter. A file git only thinks was touched can be among them, unchanged.
func (w workTree) changes() (map[string]workEntry, Uncommitted, error) {
	var u Uncommitted
	staged, err := w.raw("diff-index", "--cached", "--ignore-submodules=none", "HEAD")
	if err != nil {
		return nil, u, err
	}
	edited, err := w.raw("diff-files", "--ignore-submodules=all")
	if err != nil {
		return nil, u, err
	}
	entries := map[string]workEntry{}
	for _, e := range slices.Concat(staged, edited) {
		if e.status == "U" {
			return nil, u, sys.Refuse(fmt.Sprintf("%s has an unresolved merge conflict in %s\n  uncommitted changes cannot be seeded until it is resolved",
				w.repo, sys.SanitizeLine(e.path)), "git -C "+sys.ShellQuote(w.repo)+" status")
		}
		if e.status == "D" {
			e.new = workEntry{}
		}
		entries[e.path] = e.new // an edited file's has no id yet
	}
	if err := w.refuseDenied(staged, edited, entries); err != nil {
		return nil, u, err
	}
	filtered, err := w.filtered(edited)
	if err != nil {
		return nil, u, err
	}
	var hash []rawEntry
	for _, e := range edited {
		switch {
		case e.status == "D":
		case filtered[e.path]:
			u.Staged = append(u.Staged, e.path)
			entries[e.path] = e.old
		default:
			hash = append(hash, e)
		}
	}
	oids, err := w.hash(true, hash...)
	if err != nil {
		return nil, u, err
	}
	for i, e := range hash {
		entries[e.path] = workEntry{e.new.mode, oids[i]}
	}
	return entries, u, nil
}

// refuseDenied refuses when a file of entries, the staged and edited ones, has a name on the deny list, naming each
// with why. A deleted file is none, and neither is one git only thinks was edited: that is hashed here, without a copy.
func (w workTree) refuseDenied(staged, edited []rawEntry, entries map[string]workEntry) error {
	denied := map[string]string{}
	note := func(e rawEntry) {
		if why := homeseed.DeniedName(e.path); why != "" && entries[e.path].mode != "" {
			denied[e.path] = why
		}
	}
	for _, e := range staged {
		note(e)
	}
	for _, e := range edited {
		if homeseed.DeniedName(e.path) == "" || e.status == "D" {
			continue
		}
		oid, err := w.hash(false, e)
		if err != nil {
			return err
		}
		if oid[0] != e.old.oid || e.new.mode != e.old.mode {
			note(e)
		}
	}
	if len(denied) == 0 {
		return nil
	}
	lines := make([]string, 0, len(denied))
	for p, why := range denied {
		lines = append(lines, "  "+sys.SanitizeLine(p)+": "+why)
	}
	slices.Sort(lines)
	return sys.RefuseNoTry("the uncommitted changes of " + w.repo + " have files that can hold credentials; nothing is seeded\n" +
		strings.Join(lines, "\n") + "\n  fix: unstage or revert them, or seed commits only")
}

// filtered is those of es whose filter attribute names a filter.
func (w workTree) filtered(es []rawEntry) (map[string]bool, error) {
	if len(es) == 0 {
		return nil, nil
	}
	var in strings.Builder
	for _, e := range es {
		in.WriteString(e.path + "\x00")
	}
	out, err := w.git(strings.NewReader(in.String()), "check-attr", "-z", "--stdin", "filter")
	if err != nil {
		return nil, err
	}
	named := map[string]bool{}
	f := strings.Split(out, "\x00")
	for i := 0; i+2 < len(f); i += 3 {
		named[f[i]] = !slices.Contains([]string{"unspecified", "unset", "set", ""}, f[i+2])
	}
	return named, nil
}

// hash is the blob id of each of es, files or symlinks of the work tree with no git filter, as git add would store it;
// with write the blobs are kept in w.dir.
func (w workTree) hash(write bool, es ...rawEntry) ([]string, error) {
	oids := make([]string, len(es))
	args := []string{"hash-object"}
	if write {
		args = append(args, "-w")
	}
	var in strings.Builder
	var files []int
	for i, e := range es {
		if e.new.mode != "120000" {
			in.WriteString(CQuote(e.path) + "\n")
			files = append(files, i)
			continue
		}
		target, err := os.Readlink(filepath.Join(w.repo, e.path))
		if err != nil {
			return nil, err
		}
		out, err := w.git(strings.NewReader(target), append(args, "--stdin")...)
		if err != nil {
			return nil, err
		}
		oids[i] = strings.TrimSpace(out)
	}
	if len(files) == 0 {
		return oids, nil
	}
	out, err := w.git(strings.NewReader(in.String()), append(args, "--stdin-paths")...)
	if err != nil {
		return nil, err
	}
	got := strings.Fields(out)
	if len(got) != len(files) {
		return nil, sys.Errorf("git hash-object named %d of %d files", len(got), len(files))
	}
	for i, f := range files {
		oids[f] = got[i]
	}
	return oids, nil
}

// commit makes the temporary commit in w.dir: tip's tree with entries, on tip. It is "" when that is tip's own tree.
func (w workTree) commit(tip string, entries map[string]workEntry) (string, error) {
	env := append(os.Environ(), "GIT_AUTHOR_NAME=emu", "GIT_AUTHOR_EMAIL=emu@localhost", "GIT_COMMITTER_NAME=emu",
		"GIT_COMMITTER_EMAIL=emu@localhost", "GIT_INDEX_FILE="+filepath.Join(w.dir, "index"))
	run := func(stdin string, args ...string) (string, error) {
		out, err := gitWith(w.ctx, w.dir, env, strings.NewReader(stdin), args...)
		return strings.TrimSpace(string(out)), w.explain(err, args)
	}
	if _, err := run("", "read-tree", tip); err != nil {
		return "", err
	}
	paths := make([]string, 0, len(entries))
	for p := range entries {
		paths = append(paths, p)
	}
	// Removals come first: a file can take the place of a removed directory, and the reverse.
	slices.SortFunc(paths, func(a, b string) int { return cmp.Or(cmp.Compare(entries[a].mode, entries[b].mode), cmp.Compare(a, b)) })
	var in strings.Builder
	for _, p := range paths {
		e := entries[p]
		if e.mode == "" {
			e = workEntry{"0", strings.Repeat("0", len(tip))}
		}
		in.WriteString(e.mode + " " + e.oid + "\t" + p + "\x00")
	}
	if _, err := run(in.String(), "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	tree, err := run("", "write-tree")
	if err != nil {
		return "", err
	}
	if was, err := run("", "rev-parse", tip+"^{tree}"); err != nil || was == tree {
		return "", err
	}
	return run(WorkCommitMessage, "commit-tree", "--no-gpg-sign", "-p", tip, "-F", "-", tree)
}

// writeRefs gives w.dir the refs a bundle of s holds: its source at the temporary commit, its base, and the tags on
// their history.
func (w workTree) writeRefs(s SeedSource) error {
	host := s
	host.work = nil
	tags, err := TagsMergedInto(w.ctx, w.repo, host.Tips())
	if err != nil {
		return err
	}
	var in strings.Builder
	fmt.Fprintf(&in, "option no-deref\nupdate %s %s\n", s.BundleRef(), s.work.commit)
	for _, ref := range s.Tips()[1:] {
		oid, err := w.one(w.repo, "rev-parse", "--verify", ref+"^{commit}")
		if err != nil {
			return err
		}
		fmt.Fprintf(&in, "create %s %s\n", ref, oid)
	}
	for _, t := range tags {
		fmt.Fprintf(&in, "create %s %s\n", t.Ref, t.Object)
	}
	args := []string{"update-ref", "--stdin"}
	_, err = gitWith(w.ctx, w.dir, nil, strings.NewReader(in.String()), args...)
	return w.explain(err, args)
}

// CQuote is p quoted as git's --stdin-paths unquotes a line starting with '"', so any byte of a path survives.
func CQuote(p string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := range len(p) {
		switch c := p[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20 || c >= 0x7f:
			fmt.Fprintf(&b, `\%03o`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
