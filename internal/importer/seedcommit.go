package importer

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// A session seeded with the host's uncommitted changes builds on a temporary commit of them
// (repo.SeedSource.WithUncommitted, DECISIONS D-730). An import takes that commit out again: each commit on top of it is
// made anew without the owner's changes, on the commit the seed branched from. refs/agent/<slug>/ then holds the
// session's work alone, and every later step reads it as any other import's. workspace.SessionTips keeps the commits
// the session itself has, which the haves and the unimported-work check need.

// maxSeedCommits is how many commits an import makes anew. The session chooses the number, and each costs a merge.
const maxSeedCommits = 5000

// seedRewrite makes the commits on top of a temporary commit anew.
type seedRewrite struct {
	repo   string
	config []string            // git's settings for a merge: no filter, no merge driver, no rename detection
	at     map[string]string   // each commit made anew, and the seed, with its replacement
	held   map[string][]string // by commit of the session: the files of its replacement that hold the owner's changes
}

// withoutSeed is heads without the temporary commit seed ("" for a workspace seeded from commits): a head on top of it
// gets the replacement of its commit, with its own as session. Heads that do not hold seed stay as they are. Where a
// commit changes the lines the owner had changed too, the two cannot be told apart, and that file's replacement holds
// both; a note names it.
func withoutSeed(repo string, heads []head, seed string) ([]head, error) {
	if seed == "" || resolve(repo, seed) != seed {
		return heads, nil
	}
	parent := resolve(repo, seed+"^")
	if parent == "" {
		return nil, sys.Errorf("the temporary commit %s of the seed has no parent", short12(seed))
	}
	var revs strings.Builder
	for _, h := range heads {
		revs.WriteString(h.sha + "\n")
	}
	revs.WriteString("^" + seed + "\n")
	out, err := gitOutput(repo, strings.NewReader(revs.String()), []string{"rev-list", "--topo-order", "--reverse", "--parents", "--stdin"}, "rev-list")
	if err != nil {
		return nil, sys.Errorf("cannot list the commits on top of the uncommitted changes: %v", err)
	}
	drivers, err := repopkg.DriversOff(repo)
	if err != nil {
		return nil, err
	}
	r := seedRewrite{repo: repo, config: append(drivers, "merge.renames=false"), at: map[string]string{seed: parent}, held: map[string][]string{}}
	for l := range strings.Lines(string(out)) {
		if f := strings.Fields(l); slices.ContainsFunc(f[1:], func(p string) bool { return r.at[p] != "" }) {
			if len(r.at) > maxSeedCommits {
				return nil, sys.RefuseNoTry(fmt.Sprintf("the session has over %d commits on top of your uncommitted changes\n  fix: squash them in the session", maxSeedCommits))
			}
			if err := r.replace(f[0], f[1:]); err != nil {
				return nil, sys.Errorf("cannot take your uncommitted changes out of commit %s: %v", short12(f[0]), err)
			}
		}
	}
	heads = slices.Clone(heads)
	for i, h := range heads {
		if to := r.at[h.sha]; to != "" {
			heads[i].session, heads[i].sha = h.sha, to
			if held := r.held[h.sha]; len(held) > 0 {
				noteHeld(h.branch, held)
			}
		}
	}
	return heads, nil
}

// noteHeld says that the import of branch brings the owner's uncommitted changes to files.
func noteHeld(branch string, files []string) {
	shown := make([]string, min(len(files), 10))
	for i := range shown {
		shown[i] = sys.SanitizeLine(files[i])
	}
	more := ""
	if n := len(files) - len(shown); n > 0 {
		more = fmt.Sprintf("\n  and %d more", n)
	}
	sys.Note("%s also holds your uncommitted changes to these files; it changes the same lines\n  %s%s",
		sys.SanitizeLine(branch), strings.Join(shown, "\n  "), more)
}

// replace makes commit c, with parents, anew: its change to the first parent that has a replacement, applied to that
// replacement.
func (r *seedRewrite) replace(c string, parents []string) error {
	var held []string
	from := ""
	to := make([]string, len(parents))
	for i, p := range parents {
		to[i] = p
		if n := r.at[p]; n != "" {
			to[i], held = n, append(held, r.held[p]...)
			if from == "" {
				from = p
			}
		}
	}
	m, err := mergeTree(r.repo, r.config, from, r.at[from], c)
	if err != nil {
		return err
	}
	if m.conflicted {
		var files []string
		if m.tree, files, err = r.hold(m, from, c); err != nil {
			return err
		}
		held = append(held, files...)
	}
	slices.Sort(held)
	r.held[c] = slices.Compact(held)
	r.at[c], err = copyCommit(r.repo, c, m.tree, to)
	return err
}

// hold is the tree of c's replacement when the merge m of c's change from its parent from conflicts, with each
// conflicting file as c has it, and those files. Where a file and a directory meet at one path, no single file settles
// it, so the tree is c's own.
func (r *seedRewrite) hold(m merged, from, c string) (tree string, files []string, err error) {
	theirs, err := treeEntries(r.repo, c)
	if err != nil {
		return "", nil, err
	}
	base, err := treeEntries(r.repo, from)
	if err != nil {
		return "", nil, err
	}
	in, err := treeEntries(r.repo, m.tree)
	if err != nil {
		return "", nil, err
	}
	lines := make([]string, len(m.paths))
	for i, p := range m.paths {
		_, known := base[p]
		entry, kept := theirs[p]
		if !kept {
			entry = "0 " + strings.Repeat("0", len(c))
		}
		if !known && !kept || kept && standsOnAFile(p, in) {
			return r.holdAll(from, c)
		}
		lines[i] = entry + "\t" + p
	}
	for p := range in {
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			if _, kept := theirs[d]; kept && slices.Contains(m.paths, d) {
				return r.holdAll(from, c)
			}
		}
	}
	tree, err = editTree(r.repo, m.tree, lines)
	return tree, m.paths, err
}

// standsOnAFile reports whether a directory of p is a file of the tree entries.
func standsOnAFile(p string, entries map[string]string) bool {
	for d := path.Dir(p); d != "."; d = path.Dir(d) {
		if _, ok := entries[d]; ok {
			return true
		}
	}
	return false
}

// holdAll is c's own tree, and every file in which from differs from its replacement.
func (r *seedRewrite) holdAll(from, c string) (string, []string, error) {
	files, _, _, err := landedPaths(r.repo, r.at[from], from)
	return treeOf(r.repo, c), files, err
}

// editTree is tree with lines, git update-index --index-info entries, applied in an index of its own.
func editTree(repo, tree string, lines []string) (string, error) {
	dir, err := os.MkdirTemp("", "emu-tree-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	run := func(stdin string, args ...string) (string, error) {
		cmd, ctx, cancel := repopkg.GitBounded(repo, args...)
		defer cancel()
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+filepath.Join(dir, "index"))
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), repopkg.Bounded(ctx, err, "git "+args[0])
	}
	if _, err := run("", "read-tree", tree); err != nil {
		return "", err
	}
	if _, err := run(strings.Join(lines, "\x00")+"\x00", "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	return run("", "write-tree")
}

// copyCommit writes c with tree and parents instead of its own, and without a signature, which would no longer match.
// Author, committer, dates and message stay, so the same import gives the same commit again.
func copyCommit(repo, c, tree string, parents []string) (string, error) {
	raw, err := reviewOutput(repo, "cat-file", "commit", c)
	if err != nil {
		return "", err
	}
	header, message, _ := strings.Cut(string(raw), "\n\n")
	var b strings.Builder
	b.WriteString("tree " + tree + "\n")
	for _, p := range parents {
		b.WriteString("parent " + p + "\n")
	}
	drop := false
	for l := range strings.SplitSeq(header, "\n") {
		if !strings.HasPrefix(l, " ") { // a line that starts with a space goes on with the field before it
			key, _, _ := strings.Cut(l, " ")
			drop = slices.Contains([]string{"tree", "parent", "gpgsig", "gpgsig-sha256"}, key)
		}
		if !drop {
			b.WriteString(l + "\n")
		}
	}
	b.WriteString("\n" + message)
	out, err := gitOutput(repo, strings.NewReader(b.String()), []string{"hash-object", "-t", "commit", "-w", "--stdin"}, "hash-object")
	return strings.TrimSpace(string(out)), err
}

// writeSessionTips keeps, for each head an import made anew, the session's own commit and the seed it stands on, and
// drops those of src's earlier import.
func writeSessionTips(repo string, slug repopkg.Slug, heads []head, src Source, seed string) error {
	var tips, seeds []head
	for _, h := range heads {
		if h.session != "" {
			tips, seeds = append(tips, head{branch: h.branch, sha: h.session}), append(seeds, head{branch: h.branch, sha: seed})
		}
	}
	for ns, hs := range map[string][]head{workspace.SessionTips(slug): tips, workspace.SessionSeeds(slug): seeds} {
		if len(hs) == 0 {
			if out, err := repopkg.Git(context.Background(), repo, "for-each-ref", "--count=1", ns+"/"); err == nil && out == "" {
				continue
			}
		}
		if err := writeRefs(repo, ns, hs, src); err != nil {
			return err
		}
	}
	return nil
}
