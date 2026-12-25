// Command emu-precheck is the in-session import pre-check (#281, DECISIONS D-143): it runs emu import's own
// assessment (internal/importer) on the session's commits and says what the import would block or flag. emu builds
// it per session platform beside itself and mounts it read-only at session start with the host policy it applies
// (policy.json, importer.PrecheckPolicy) beside it; $EMU_PRECHECK names it. It is advice: emu import on the host is
// the gate.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/importer"
	repopkg "github.com/jpease/emu/internal/repo"
)

const usage = `usage: emu-precheck [--base REV]
       emu-precheck --staged
       emu-precheck path PATH...
       emu-precheck --version

Says what emu import will block or flag in this workspace, with the import's own checks and the host's policy for
this repo: hook and agent config paths, the secret scan (gitleaks, when installed), hidden or bidi characters,
build files to review and large files. Advice only: emu import on the host is the gate.

  (no argument)  every local branch, and HEAD when detached, against the host's HEAD at session start: each commit
                 of the range, as emu import reads it (a later commit that undoes a change does not clear it).
                 Uncommitted changes are not read; emu import checks them too.
  --base REV     compare with REV instead (when the host's HEAD is not in this workspace)
  --staged       the commit being made (git's index on HEAD); emu's pre-commit hook runs this. Prints nothing when
                 the commit is flagged for nothing.
  path PATH...   what emu import does with a change to each path, and the host policy's accept_risky_paths

Exit status: 0 nothing would block emu import, 1 something would, 2 the check could not run.
`

// emu is the SHA-256 of the emu binary this helper was built with (just build sets it with -ldflags -X); emu
// compares it with its own before it mounts the helper into a session.
var emu = "unknown"

// policyFile is the host policy emu stages beside the helper.
const policyFile = "policy.json"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "--version" {
		_, _ = fmt.Fprintln(stdout, emu)
		return 0
	}
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		_, _ = io.WriteString(stdout, usage)
		return 0
	}
	blocks, err := check(args, stdout)
	switch {
	case err != nil:
		_, _ = fmt.Fprintln(stderr, "emu-precheck: error:", err)
		return 2
	case blocks:
		return 1
	}
	return 0
}

// usageError is a command line the helper does not take.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg + "\n" + usage }

func check(args []string, w io.Writer) (bool, error) {
	p, err := loadPolicy()
	if err != nil {
		return false, err
	}
	if len(args) > 0 && args[0] == "path" {
		if len(args) == 1 {
			return false, usageError{"path needs at least one PATH"}
		}
		paths, err := repoPaths(args[1:])
		if err != nil {
			return false, err
		}
		return importer.PrecheckPaths(w, p, paths)
	}
	root, err := repoRoot()
	if err != nil {
		return false, err
	}
	switch {
	case len(args) == 0:
		return importer.Precheck(w, root, p, "")
	case len(args) == 1 && args[0] == "--staged":
		return importer.PrecheckStaged(w, root, p)
	case len(args) == 2 && args[0] == "--base" && args[1] != "":
		return importer.Precheck(w, root, p, args[1])
	}
	return false, usageError{"unknown arguments: " + strings.Join(args, " ")}
}

// loadPolicy reads the policy file beside the executable.
func loadPolicy() (importer.PrecheckPolicy, error) {
	var p importer.PrecheckPolicy
	exe, err := os.Executable()
	if err != nil {
		return p, err
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(exe), policyFile))
	if err != nil {
		return p, fmt.Errorf("the host policy emu stages beside this helper: %w", err)
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("%s: %w", policyFile, err)
	}
	return p, nil
}

// repoRoot is the top of the work tree holding the current directory.
func repoRoot() (string, error) {
	out, err := repopkg.Git(context.Background(), ".", "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("not in a git work tree")
	}
	return strings.TrimSpace(out), nil
}

// repoPaths makes each path relative to the work tree's top, slash-separated, as emu import names paths. Outside a
// work tree the paths are taken as already relative to it.
func repoPaths(args []string) ([]string, error) {
	root, err := repoRoot()
	if err != nil {
		return args, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	// git reports the top with symlinks resolved; the working directory may still hold one (/var on macOS).
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	if d, err := filepath.EvalSymlinks(wd); err == nil {
		wd = d
	}
	out := make([]string, len(args))
	for i, a := range args {
		abs := a
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(wd, a)
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("%s is outside the work tree %s", a, root)
		}
		out[i] = filepath.ToSlash(rel)
	}
	return out, nil
}
