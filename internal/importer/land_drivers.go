package importer

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// driverKeys matches the git config keys that define a filter or a merge driver: the commands git runs on a file
// whose attributes name them.
const driverKeys = `^(filter|merge)\..*\.(smudge|clean|process|driver)$`

// hostDrivers is the git config settings that turn off every filter and merge driver repo's git config defines, in
// any scope (system, global, the repo's own, and GIT_CONFIG_* in the environment), for each git command that writes
// or hashes a landed file. A landing's .gitattributes is the session's, so it can name any of them, git-lfs's
// included: left on, a merge, read-tree -u or checkout-index would run the host's command on the session's files
// and write bytes nobody reviewed, from a URL the session chose in LFS's case. With them off git writes each file as
// its blob, and a path a merge driver would merge is a conflict (the driver becomes false). D-007's "not
// enumerable" is about the session's config; the host's git lists. A name holding "=" is refused: git -c splits a
// setting at its first "=", so no -c could name it.
func hostDrivers(repo string) ([]string, error) {
	out, err := reviewOutput(repo, "config", "--null", "--name-only", "--get-regexp", driverKeys)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, nil // none defined
	}
	if err != nil {
		return nil, sys.Errorf("cannot list the filters and merge drivers in the git config of %s: %v", repo, err)
	}
	var off []string
	seen := map[string]bool{}
	for _, key := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		section, rest, _ := strings.Cut(key, ".")
		name := rest[:strings.LastIndexByte(rest, '.')]
		if seen[section+"."+name] {
			continue
		}
		seen[section+"."+name] = true
		if strings.Contains(name, "=") {
			return nil, sys.Errorf("the git config of %s defines the %s driver %q, which emu cannot turn off (git -c cannot name it); rename it",
				repo, section, sys.SanitizeLine(name))
		}
		if section == "merge" {
			off = append(off, "merge."+name+".driver=false")
			continue
		}
		p := "filter." + name + "."
		off = append(off, p+"smudge=", p+"clean=", p+"process=", p+"required=false")
	}
	return off, nil
}

// configArgs is settings as git's -c arguments.
func configArgs(settings []string) []string {
	args := make([]string, 0, 2*len(settings))
	for _, s := range settings {
		args = append(args, "-c", s)
	}
	return args
}

// landOutput is reviewOutput with drivers (hostDrivers) off too.
func landOutput(repo string, drivers []string, args ...string) ([]byte, error) {
	return gitOutput(repo, nil, append(configArgs(drivers), args...), args[0])
}

// gitOutput runs git with argv on repo, reading stdin (nil: none), and returns its stdout, killing it after
// repo.GitTimeout; what names the command in a timeout.
func gitOutput(repo string, stdin *strings.Reader, argv []string, what string) ([]byte, error) {
	ctx, cancel := repoContext()
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", reviewArgv(repo, argv...)...)
	if stdin != nil {
		cmd.Stdin = stdin
	}
	cmd.WaitDelay = waitDelay
	out, err := cmd.Output()
	return out, repopkg.Bounded(ctx, err, "git "+what)
}

// checkLandedFiles refuses unless each regular file the landing of j wrote is in the work tree as its blob in j.Tree
// (differingBlobs, with drivers off): the file is the blob itself, or git would add it as the blob. So git's own
// conversions (end of line, ident, working-tree-encoding) are taken back and a filter's output is not. The tree checks
// before it see only the index, and git status trusts the index's file stamps, so neither notices a file a filter
// rewrote. A symlink or submodule is not filtered and is not checked, and a file the sparse checkout leaves out
// (skip-worktree, with no file) was never written.
func checkLandedFiles(j LandJournal, drivers []string) error {
	out, err := reviewOutput(j.Root, "ls-tree", "-r", "-z", "--full-tree", j.Tree)
	if err != nil {
		return sys.Errorf("git ls-tree %s: %v; nothing landed", short12(j.Tree), err)
	}
	// The flags are read now, after the landing: it writes new index entries.
	_, skip, err := indexFlags(j.Root)
	if err != nil {
		return sys.Errorf("%v; nothing landed", err)
	}
	written := slices.DeleteFunc(slices.Clone(j.Paths), func(p string) bool {
		return skip[p] && !exists(filepath.Join(j.Root, p))
	})
	paths, blobs := landedBlobs(out, written)
	if len(paths) == 0 {
		return nil
	}
	differ, err := differingBlobs(j.Root, paths, blobs, drivers)
	if err != nil {
		return sys.Errorf("cannot hash the landed files: %v; nothing landed", err)
	}
	var bad []string
	for _, p := range differ[:min(10, len(differ))] {
		bad = append(bad, sys.SanitizeLine(p))
	}
	if len(bad) > 0 {
		return sys.Errorf("the work tree does not hold the committed %s (a git filter rewrote them); nothing landed", strings.Join(bad, ", "))
	}
	return nil
}

// differingBlobs is those of paths, files in repo's work tree, that are not the blob of the same index in blobs:
// neither byte for byte nor as git add would store them with drivers (hostDrivers; nil keeps the host's filters on)
// off. The bytes are compared first, since git hash-object converts line endings that git add leaves alone for a file
// whose indexed blob already holds CRLF.
func differingBlobs(repo string, paths, blobs, drivers []string) ([]string, error) {
	got, err := hashFiles(repo, paths, true, drivers)
	if err != nil {
		return nil, err
	}
	var rest, want []string
	for i, p := range paths {
		if got[i] != blobs[i] {
			rest, want = append(rest, p), append(want, blobs[i])
		}
	}
	if len(rest) == 0 {
		return nil, nil
	}
	if got, err = hashFiles(repo, rest, false, drivers); err != nil {
		return nil, err
	}
	var differ []string
	for i, p := range rest {
		if got[i] != want[i] {
			differ = append(differ, p)
		}
	}
	return differ, nil
}

// hashFiles is the blob id of each of paths in repo's work tree, in order: of its bytes with raw, else as git add
// would convert it, with drivers off.
func hashFiles(repo string, paths []string, raw bool, drivers []string) ([]string, error) {
	var in strings.Builder
	for _, p := range paths {
		in.WriteString(cQuote(p) + "\n")
	}
	args := append(configArgs(drivers), "hash-object", "--stdin-paths")
	if raw {
		args = append(args, "--no-filters")
	}
	out, err := gitOutput(repo, strings.NewReader(in.String()), args, "hash-object")
	if err != nil {
		return nil, sys.Errorf("git hash-object: %w", err)
	}
	got := strings.Fields(string(out))
	if len(got) != len(paths) {
		return nil, sys.Errorf("git hash-object named %d of %d files", len(got), len(paths))
	}
	return got, nil
}

// checkFlagged refuses when one of paths, which a landing changes, is marked assume-unchanged or skip-worktree and its
// file is not what the commit head holds: git status does not report such an edit, and the landing or its undo would
// overwrite it. The host's own filters run, so an unmodified git-lfs file passes (D-175).
func checkFlagged(repo, head string, paths []string) error {
	assume, skip, err := indexFlags(repo)
	if err != nil {
		return err
	}
	var flagged []string
	for _, p := range paths {
		if (assume[p] || skip[p]) && exists(filepath.Join(repo, p)) {
			flagged = append(flagged, p)
		}
	}
	if len(flagged) == 0 {
		return nil
	}
	edited, err := editedFiles(repo, head, flagged)
	if err != nil || len(edited) == 0 {
		return err
	}
	p := edited[0]
	// One command per flag: git update-index given both applies only one of them.
	var fix []string
	for _, f := range []struct {
		set  bool
		flag string
	}{{assume[p], "--no-assume-unchanged"}, {skip[p], "--no-skip-worktree"}} {
		if f.set {
			fix = append(fix, "git -C "+sys.ShellQuote(repo)+" update-index "+f.flag+" "+sys.ShellQuote(p))
		}
	}
	return sys.Refuse(fmt.Sprintf("%s in %s is marked assume-unchanged or skip-worktree and differs from the checked-out commit, and the landing changes it; nothing landed",
		sys.SanitizeLine(p), repo), strings.Join(fix, " && "))
}

// editedFiles is those of paths in repo's work tree that are not a regular file holding the regular file the commit
// head has there.
func editedFiles(repo, head string, paths []string) ([]string, error) {
	out, err := reviewOutput(repo, "ls-tree", "-r", "-z", "--full-tree", head)
	if err != nil {
		return nil, sys.Errorf("git ls-tree %s: %v", short12(head), err)
	}
	checked, blobs := landedBlobs(out, paths)
	blobOf := make(map[string]string, len(checked))
	for i, p := range checked {
		blobOf[p] = blobs[i]
	}
	var edited, files, want []string
	for _, p := range paths {
		st, err := os.Lstat(filepath.Join(repo, p))
		if blobOf[p] == "" || err != nil || !st.Mode().IsRegular() {
			edited = append(edited, p)
			continue
		}
		files, want = append(files, p), append(want, blobOf[p])
	}
	if len(files) == 0 {
		return edited, nil
	}
	differ, err := differingBlobs(repo, files, want, nil)
	if err != nil {
		return nil, sys.Errorf("cannot hash the marked files: %v", err)
	}
	return append(edited, differ...), nil
}

// landedBlobs is each regular file in out, a git ls-tree -r -z listing, that is one of landedPaths, with its blob.
func landedBlobs(out []byte, landedPaths []string) (paths, blobs []string) {
	landed := make(map[string]bool, len(landedPaths))
	for _, p := range landedPaths {
		landed[p] = true
	}
	for _, e := range strings.Split(string(out), "\x00") {
		meta, path, ok := strings.Cut(e, "\t")
		f := strings.Fields(meta)
		if ok && len(f) == 3 && (f[0] == "100644" || f[0] == "100755") && landed[path] {
			paths, blobs = append(paths, path), append(blobs, f[2])
		}
	}
	return paths, blobs
}

// cQuote is p quoted as git's --stdin-paths unquotes a line starting with '"', so any byte of a path survives.
func cQuote(p string) string {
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
