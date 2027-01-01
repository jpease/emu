package importer

import (
	"strings"

	"github.com/jpease/emu/internal/foldpath"
	"github.com/jpease/emu/internal/sys"
)

// Overrides is the security overrides emu import was given, or those a blocked import needs.
type Overrides struct {
	Risky   bool // --accept-risky: every blocked path (hooks, agent config, context and block_paths)
	Secrets bool // --accept-secrets: every open secret finding and failed scan
}

// Flags is o as emu import takes it, "" for none.
func (o Overrides) Flags() string {
	var fs []string
	if o.Risky {
		fs = append(fs, "--accept-risky")
	}
	if o.Secrets {
		fs = append(fs, "--accept-secrets")
	}
	return strings.Join(fs, " ")
}

// covers reports whether o holds every override of need.
func (o Overrides) covers(need Overrides) bool {
	return (o.Risky || !need.Risky) && (o.Secrets || !need.Secrets)
}

// Acceptance is what an import lets through of the changes that would block it. Paths, Context and Acknowledged come
// from the host's policy file, never from the repo.
type Acceptance struct {
	Accept  Overrides
	Paths   []string // the repo's accept_risky_paths: relative, slash-separated, no trailing slash
	Block   []string // the repo's block_paths: relative, slash-separated, no trailing slash; blocked like agent config
	Context []string // the repo's context paths: a change to one blocks unless Accept.Risky is set
	CIPaths []string // the repo's ci_paths: CI configuration a landing's ci_config list shows besides .github/workflows and .github/actions
	// Acknowledged is the repo's acknowledged_secrets, each checked by CheckAcknowledged: secret findings that do not block.
	Acknowledged []string
	// Override, when set, is asked before Accept lets a blocked branch through, with the overrides that branch needs and
	// the command that reviews it; an error refuses the import. emu import sets it to the terminal check (emu.ImportOverride).
	Override func(need Overrides, review string) error
	// MaxNewBytes refuses an import, whatever Accept holds, whose new files inflate to more than this (0: no ceiling). emu import
	// sets it to the free-space budget of the export bundle.
	MaxNewBytes sys.Size
	// Record, when set, is told each assessed branch once the import ends, and whether the branches were written:
	// emu import's line in the session record.
	Record func(branches []BranchRecord, imported bool)
	// Doc, when set, is given one ImportDoc (emu import --json) once the import is decided, and no text report is
	// written: an import that blocked gives the document too, then returns its refusal.
	Doc func(ImportDoc)
	// Source is the workspace the bundle comes from, which names the refs written.
	Source Source
	// Seed is the temporary commit of the owner's uncommitted changes the workspace was seeded with, which the import
	// takes out (withoutSeed); "" for one seeded from commits.
	Seed string

	// Retry is what a refused bundle's error tells the owner to do next, for a route where importing again cannot
	// help: the macOS VM's stored bundle was made at session end. Empty: run the import again.
	Retry string

	// LFS, when set, writes a tar of the workspace's Git LFS objects named by oids (driver.Driver.ExportLFS): an
	// import that goes ahead copies the objects its new pointers name from it (importLFS). nil copies none.
	LFS LFSSource

	analyses *analysisCache // the review analysis kept across runs; set by the commands that use it, nil keeps none
	scanner  scanRunner     // scans the branches for secrets; nil is secretScanner. Set by tests that run in parallel
}

func (a Acceptance) secrets() scanRunner {
	if a.scanner != nil {
		return a.scanner
	}
	return secretScanner
}

func (a Acceptance) retryAdvice() string {
	if a.Retry != "" {
		return a.Retry
	}
	return "run the import again"
}

// executablePaths are the paths that run code with no further step (on commit, merge or agent start), matched as a
// sequence of path components at any depth. An accept_risky_paths entry covers one only when it is at least as
// specific (as many components from the root) as the match: naming .raven accepts .raven/notes.md but not
// .raven/git-hooks/pre-commit, which needs .raven/git-hooks (or the file itself) named too.
var executablePaths = [][]string{
	{".githooks"}, {".husky"}, {".raven", "git-hooks"}, {".claude", "hooks"},
	{".pre-commit-config.yaml"}, {".pre-commit-config.yml"},
	{"lefthook.yml"}, {"lefthook.yaml"}, {".lefthook.yml"}, {".lefthook.yaml"},
	{"lefthook-local.yml"}, {"lefthook-local.yaml"}, {".lefthook-local.yml"}, {".lefthook-local.yaml"},
	{".mcp.json"}, {"mcp.json"}, {".cursor", "mcp.json"},
	{".claude", "settings.json"}, {".claude", "settings.local.json"}, {".codex", "config.toml"}, {".gemini", "settings.json"},
	{".vscode", "tasks.json"},
	{"opencode.json"}, {"opencode.jsonc"}, {".aider.conf.yml"}, {".zed", "tasks.json"}, {".zed", "settings.json"},
	{".devcontainer", "devcontainer.json"}, {".devcontainer.json"},
}

// components splits a slash-separated path, dropping empty components (a trailing slash).
func components(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' })
}

// prefixLen is len(prefix) when prefix is p's leading components (case-insensitively: on the default macOS
// filesystem .Raven is .raven), else 0.
func prefixLen(p, prefix []string) int {
	if len(prefix) == 0 || len(prefix) > len(p) {
		return 0
	}
	for i, c := range prefix {
		if !strings.EqualFold(p[i], c) {
			return 0
		}
	}
	return len(prefix)
}

// blockLen is prefixLen for what blocks: components are compared by foldpath.Fold, so other spellings of a name match too.
// Never for accepting a path.
func blockLen(p, prefix []string) int {
	if len(prefix) == 0 || len(prefix) > len(p) {
		return 0
	}
	for i, c := range prefix {
		if foldpath.Fold(p[i]) != foldpath.Fold(c) {
			return 0
		}
	}
	return len(prefix)
}

// executableDepth is the number of leading components of p up to the end of its deepest executablePaths match, or 0.
func executableDepth(p []string) int {
	depth := 0
	for start := range p {
		for _, x := range executablePaths {
			if n := blockLen(p[start:], x); n > 0 {
				depth = max(depth, start+n)
			}
		}
	}
	return depth
}

// longestEntry is the entry of entries covering p (p itself or a path below it) with the most components, matched by
// match (prefixLen or blockLen).
func longestEntry(p []string, entries []string, match func(p, prefix []string) int) (string, int) {
	best, bestLen := "", 0
	for _, e := range entries {
		if n := match(p, components(e)); n > bestLen {
			best, bestLen = e, n
		}
	}
	return best, bestLen
}

// accepts reports why a's policy lets a blocking change to path through, or "" when it still blocks. The most
// specific path wins: the longest accept_risky_paths entry covering path must be
// at least as long as path's deepest executablePaths match.
func (a Acceptance) accepts(path string) string {
	p := components(path)
	e, n := longestEntry(p, a.Paths, prefixLen)
	if n == 0 || n < executableDepth(p) {
		return ""
	}
	return "accept_risky_paths " + e
}

// blockEntry is the block_paths entry covering path (path itself or a path below it), or "".
func (a Acceptance) blockEntry(path string) string {
	e, _ := longestEntry(components(path), a.Block, blockLen)
	return e
}

// acceptsBelow is accepts for a path blocked by the block_paths entry block: an accept_risky_paths entry has to
// be deeper than block (naming the same path or a parent does not undo the owner's own block).
func (a Acceptance) acceptsBelow(path, block string) string {
	p := components(path)
	e, n := longestEntry(p, a.Paths, prefixLen)
	if n <= len(components(block)) || n < executableDepth(p) {
		return ""
	}
	return "accept_risky_paths " + e
}

// contextEntry is the context entry covering path (path itself or a path below it), or "".
func (a Acceptance) contextEntry(path string) string {
	e, _ := longestEntry(components(path), a.Context, blockLen)
	return e
}
