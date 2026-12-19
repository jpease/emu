package cli

import (
	"regexp"
	"runtime/debug"
	"strings"
)

// docsPlaceholder in a usage text stands for the docs directory of the source this binary was built from, so `--help`
// links the page that describes the version you run (DECISIONS D-555).
const docsPlaceholder = "{docs}"

// docsRepo is the prefix of a file's URL in emu's GitHub repository; a git ref follows it.
const docsRepo = "https://github.com/jpease/emu/blob/"

// releaseVersion is a module version a release tag names: vMAJOR.MINOR.PATCH with an optional pre-release, and no
// build metadata (`+dirty` marks a build from a changed tree).
var releaseVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

// pseudoVersion is the tail Go gives a build from an untagged commit (v0.5.1-0.20261219051316-627b23bc9851): a
// 14-digit timestamp and a 12-digit commit, which no release tag has.
var pseudoVersion = regexp.MustCompile(`\d{14}-[0-9a-f]{12}$`)

// ExpandDocs replaces docsPlaceholder in text with the docs URL of the running binary's version (docsBase).
func ExpandDocs(text string) string {
	if !strings.Contains(text, docsPlaceholder) {
		return text
	}
	return strings.ReplaceAll(text, docsPlaceholder, docsBase(buildInfo()))
}

// docsBase is the docs directory on GitHub at the release tag bi's module version names, or on main for any other
// build: a checkout's "(devel)", a pseudo-version or a changed tree, whose commit may never have been pushed.
func docsBase(bi *debug.BuildInfo) string {
	ref := "main"
	if v := bi.Main.Version; releaseVersion.MatchString(v) && !pseudoVersion.MatchString(v) {
		ref = v
	}
	return docsRepo + ref + "/docs"
}
