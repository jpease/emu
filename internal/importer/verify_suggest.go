package importer

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// Limits on what SuggestVerify reads from git: a justfile, and the names at the tree's root.
const (
	maxJustfile = 1 << 20
	maxRootTree = 4 << 20
)

// SuggestVerify proposes a verify command for the repo at root from its justfile: the check recipe, else test. It
// reads HEAD's file from git and runs nothing. file is the justfile's name in the tree. A repo without a justfile or
// such a recipe is a refusal.
func SuggestVerify(ctx context.Context, root string) (file, recipe string, err error) {
	if _, err := repopkg.Git(ctx, root, "rev-parse", "--verify", "-q", "HEAD^{commit}"); err != nil {
		return "", "", sys.Refuse(root+" has no commit to read a justfile from", "git -C "+sys.ShellQuote(root)+" log")
	}
	tree, err := repopkg.GitCapped(ctx, root, maxRootTree, "the file list at HEAD", "ls-tree", "-z", "HEAD")
	if err != nil {
		return "", "", err
	}
	const byHand = "\n  fix: set verify in the repo's [repo] table in policy.toml to the command that checks it"
	file, blob := findJustfile(tree)
	if file == "" {
		return "", "", sys.RefuseNoTry("no verify command to suggest: HEAD has no justfile" + byHand)
	}
	text, err := repopkg.GitCapped(ctx, root, maxJustfile, file, "cat-file", "blob", blob)
	if err != nil {
		return "", "", err
	}
	if recipe = verifyRecipe(text); recipe == "" {
		return "", "", sys.RefuseNoTry(fmt.Sprintf("no verify command to suggest: %s at HEAD has no check or test recipe that runs without arguments", file) + byHand)
	}
	return file, recipe, nil
}

// findJustfile is the regular file just reads in tree (`git ls-tree -z` of the root) and its blob; just takes
// justfile or .justfile in any case.
func findJustfile(tree string) (name, blob string) {
	for e := range strings.SplitSeq(tree, "\x00") {
		meta, n, _ := strings.Cut(e, "\t")
		f := strings.Fields(meta)
		if l := strings.ToLower(n); (l == "justfile" || l == ".justfile") && len(f) == 3 && strings.HasPrefix(f[0], "100") {
			return n, f[2]
		}
	}
	return "", ""
}

// recipeHeader matches the header of a check or test recipe whose parameters all have a default, so `just NAME` runs
// it. Group 1 is the name. `NAME := VALUE` is a variable.
var recipeHeader = regexp.MustCompile(`(?m)^@?(check|test)(?:[ \t]+(?:\*\$?[A-Za-z_][\w-]*|[+*]?\$?[A-Za-z_][\w-]*=(?:"[^"\n]*"|'[^'\n]*'|[^\s:"'()]*\([^)\n]*\)|[^\s:"'()]+)))*[ \t]*:(?:[^=]|$)`)

// verifyRecipe is the recipe of the justfile text to verify with: check, else test, else "".
func verifyRecipe(text string) string {
	recipe := ""
	for _, m := range recipeHeader.FindAllStringSubmatch(text, -1) {
		if m[1] == "check" {
			return "check"
		}
		recipe = m[1]
	}
	return recipe
}
