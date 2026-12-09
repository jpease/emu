package vm

import (
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// The resolved dependency trees of a golden's vm_tools packages (#201). Only the top package of an npm or pip entry
// is pinned, so the rest of its tree is whatever the registry resolved on the day of provisioning. provision.sh prints
// each tree, one sorted line per package (npm: its place and name@version; pip: name==version), and `golden provision`
// shows how they differ from the previous golden's before it publishes the new one. The agent CLIs are installed from
// image/clis' lockfile instead and are not compared here.

// treesFile is the sidecar beside a golden that records its resolved trees, like macosFile.
func (m images) treesFile(golden string) string { return m.golden(golden) + ".trees" }

// treeHeader starts a tool's section in a trees file; no tree line starts with it.
const treeHeader = "== "

// formatTrees is the trees file of trees, by tool name: each name's header line, then its tree's lines.
func formatTrees(trees map[string]string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(trees)) {
		b.WriteString(treeHeader + name + "\n")
		for _, l := range treeLines(trees[name]) {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// parseTrees reads a trees file back into the lines of each tool's tree.
func parseTrees(text string) map[string][]string {
	out := map[string][]string{}
	name := ""
	for l := range strings.Lines(text) {
		l = strings.TrimRight(l, "\n")
		if n, ok := strings.CutPrefix(l, treeHeader); ok {
			name = n
			out[name] = nil
			continue
		}
		if name != "" && l != "" {
			out[name] = append(out[name], l)
		}
	}
	return out
}

// treeLines are a tree's non-empty lines, sorted.
func treeLines(tree string) []string {
	var out []string
	for l := range strings.Lines(tree) {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return out
}

// treeDiff is how the trees cur differ from prev, by tool name: a line only prev has as "- ", one only cur has as
// "+ ", a tool new to the set with all its lines, and a tool gone from it named. Empty when nothing changed.
func treeDiff(prev map[string][]string, cur map[string]string) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(cur)) {
		now := treeLines(cur[name])
		before, had := prev[name]
		if !had {
			out = append(out, name+": new in the tool set")
		}
		for _, l := range before {
			if !slices.Contains(now, l) {
				out = append(out, name+": - "+l)
			}
		}
		for _, l := range now {
			if !slices.Contains(before, l) {
				out = append(out, name+": + "+l)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(prev)) {
		if _, ok := cur[name]; !ok {
			out = append(out, name+": no longer in the tool set")
		}
	}
	return out
}

// showTrees prints, before the new golden is published, how its resolved trees differ from those of prev (the newest
// golden so far, "" for none), so the owner sees a changed dependency the day it arrives.
func (e *env) showTrees(prev string, trees map[string]string) {
	if prev == "" {
		if len(trees) > 0 {
			sys.Info("provision: no earlier golden to compare the resolved dependency trees with")
		}
		return
	}
	b, err := os.ReadFile(e.img.treesFile(prev))
	if err != nil {
		if len(trees) > 0 {
			sys.Info("provision: %s recorded no resolved dependency trees (%v); nothing to compare with", prev, err)
		}
		return
	}
	diff := treeDiff(parseTrees(string(b)), trees)
	if len(diff) == 0 {
		if len(trees) > 0 {
			sys.Info("provision: the resolved dependency trees are the same as %s's", prev)
		}
		return
	}
	sys.Info("provision: the resolved dependency trees differ from %s's (- there, + now):", prev)
	for _, l := range diff {
		sys.Info("  %s", l)
	}
}
