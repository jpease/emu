package importer

import (
	"errors"
	"fmt"
	"os/exec"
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

// checkLandedFiles refuses unless each regular file the landing of j wrote is in the work tree as its blob in j.Tree:
// git hashes it as git add would, with drivers off, so git's own conversions (end of line, ident,
// working-tree-encoding) are taken back and a filter's output is not. The tree checks before it see only the index,
// and git status trusts the index's file stamps, so neither notices a file a filter rewrote. A symlink or submodule
// is not filtered and is not checked.
func checkLandedFiles(j LandJournal, drivers []string) error {
	out, err := reviewOutput(j.Root, "ls-tree", "-r", "-z", "--full-tree", j.Tree)
	if err != nil {
		return sys.Errorf("git ls-tree %s: %v; nothing landed", short12(j.Tree), err)
	}
	paths, blobs := landedBlobs(out, j.Paths)
	if len(paths) == 0 {
		return nil
	}
	var in strings.Builder
	for _, p := range paths {
		in.WriteString(cQuote(p) + "\n")
	}
	out, err = gitOutput(j.Root, strings.NewReader(in.String()), append(configArgs(drivers), "hash-object", "--stdin-paths"), "hash-object")
	got := strings.Fields(string(out))
	if err != nil || len(got) != len(blobs) {
		return sys.Errorf("cannot hash the landed files: git hash-object: %v; nothing landed", err)
	}
	var bad []string
	for i, b := range blobs {
		if got[i] != b && len(bad) < 10 {
			bad = append(bad, sys.SanitizeLine(paths[i]))
		}
	}
	if len(bad) > 0 {
		return sys.Errorf("the work tree does not hold the committed %s (a git filter rewrote them); nothing landed", strings.Join(bad, ", "))
	}
	return nil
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
