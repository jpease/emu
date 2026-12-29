// Package homewatch tells the owner, at each session start, which files that a tool or git loads changed in a repo's
// HOME and clone since the last session's tool started: both persist, so whatever a session wrote there (a shell
// startup file, a CLI's hooks or MCP servers, ~/.gitconfig, a git hook) is loaded by the next one. The host keeps a
// manifest of names, sizes and hashes per tree, slug and route. The manifest is built from agent-written data, so it is
// only ever printed, never used to decide anything.
package homewatch

import (
	"archive/tar"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/foldpath"
	"github.com/jpease/emu/internal/sys"
)

// Tree is a directory that persists between sessions, and what of it is watched.
type Tree struct {
	Watched  []string // relative to the tree
	folded   []string // Watched as foldpath.Fold spells it, index for index
	name     string   // the speaker of the tree's lines
	prefix   string   // goes before a path in them
	loads    string   // what a changed file does to the session
	uncheck  string   // what an owner is told when the tree could not be read
	archived string   // the directory of an archive that holds the tree, with its "/"; "" for the archive's top
	// ignored reports whether a path below a watched one is a file that nothing loads.
	ignored func(p string) bool
}

func newTree(t Tree) *Tree {
	t.folded = make([]string, len(t.Watched))
	for i, w := range t.Watched {
		t.folded[i] = foldpath.Fold(w)
	}
	return &t
}

// Home is a repo's HOME.
var Home = newTree(Tree{Watched: homeWatched, name: "HOME", prefix: "~/", loads: "this session loads it",
	uncheck: "could not check what changed; treat HOME as changed", ignored: claudeMark})

// excludeFile lists files git leaves out of a clone's status. git gives every clone one.
const excludeFile = ".git/info/exclude"

// Clone is a workspace's clone: its git config, its hooks, the attributes that can name a filter which runs a command,
// and the excludes that hide a file. git never runs the ".sample" files it puts beside hooks.
var Clone = newTree(Tree{Watched: []string{".git/config", ".git/hooks", ".git/info/attributes", excludeFile}, name: "workspace", loads: "this session's git loads it",
	uncheck: "could not check .git/config, .git/hooks and .git/info; treat them as changed", archived: "repo/",
	ignored: func(p string) bool { return strings.HasSuffix(p, ".sample") }})

// claudeMark reports whether p is a mark claude keeps beside a plugin's files: which processes use a version of it, and
// since when none does.
func claudeMark(p string) bool {
	return strings.HasPrefix(p, ".claude/plugins/") && (strings.Contains(p, "/.in_use/") || strings.HasSuffix(p, "/.orphaned_at"))
}

// homeWatched are the HOME-relative files and directories a shell, git or an agent CLI loads at start: shell startup
// files, git's config, each CLI's settings, instructions, hooks, commands and MCP server definitions. Of ~/.claude they
// are hostprofile.ClaudeLoads.
var homeWatched = slices.Concat([]string{
	".bashrc", ".bash_profile", ".bash_login", ".bash_logout", ".profile", ".inputrc", ".zshrc", ".zshenv", ".zprofile",
	".gitconfig", ".config/git",
	".claude.json", ".mcp.json", ".claude/settings.json", ".claude/settings.local.json", ".claude/CLAUDE.md",
	".claude/hooks", ".claude/commands", ".claude/agents", ".claude/skills",
	".codex/config.toml", ".codex/AGENTS.md", ".codex/AGENTS.override.md", ".codex/hooks.json", ".codex/rules", ".codex/skills",
	// omp's agent directory entry by entry: its sessions, blobs and databases change in every session. models.yml is
	// left out, since emu links it there for a shared login.
	".omp/agent/config.yml", ".omp/agent/settings.json", ".omp/agent/mcp.json", ".omp/agent/.mcp.json",
	".omp/agent/AGENTS.md", ".omp/agent/RULES.md", ".omp/agent/SYSTEM.md", ".omp/agent/SYSTEM_TEMPLATE.md",
	".omp/agent/APPEND_SYSTEM.md", ".omp/agent/agents", ".omp/agent/commands", ".omp/agent/extensions",
	".omp/agent/hooks", ".omp/agent/instructions", ".omp/agent/prompts", ".omp/agent/rules", ".omp/agent/skills",
	".omp/agent/tools", ".omp/plugins/package.json", ".omp/plugins/omp-plugins.lock.json",
	// omp reads these in HOME for skills, rules, commands and context.
	".agent", ".agents",
	".gemini/settings.json", ".gemini/GEMINI.md", ".gemini/extensions", ".gemini/commands",
}, homeWatchedLater)

// homeWatchedLater are the paths of homeWatched that a stored manifest without laterKey was not asked for. Of claude's
// plugin directory they are the plugins' files and the lists of what is installed and from where: claude writes the
// rest of it by itself.
var homeWatchedLater = []string{
	".zlogin", ".zlogout",
	".claude/rules", ".claude/output-styles", ".claude/workflows", ".claude/agent-memory", ".claude/scripts",
	".claude/statusline-script.sh",
	".claude/plugins/cache", ".claude/plugins/marketplaces", ".claude/plugins/repos", ".claude/plugins/config.json",
	".claude/plugins/installed_plugins.json", ".claude/plugins/known_marketplaces.json",
}

const (
	// MaxDepth is how deep a watched directory is walked; MaxEntries caps the entries recorded per watched root, so a
	// flooded directory cannot hide the others. wsscript.WatchScript carries the same numbers.
	MaxDepth   = 8
	MaxEntries = 500
	// MaxHashed is the largest file hashed; a larger one is compared by size.
	MaxHashed = 1 << 20
)

// Manifest maps a path in the tree to what it held: "f <sha256> <size>" for a file, "l <sha256>" for a link (the
// hash of its target and a newline, as `readlink | sha256sum` gives). A directory above watched paths has an entry
// only when it is a link. A key starting with "!" records something about the walk instead: no watched path starts
// so, hence none collides with a file.
type Manifest map[string]string

const (
	// truncKey prefixes the key of a watched root holding more than MaxEntries entries: "t <entries seen>".
	truncKey = "!truncated "
	// deeperKey prefixes the key of a watched root holding a directory MaxDepth levels down, whose content is not
	// walked.
	deeperKey = "!deeper "
	// unlistedKey prefixes the key of a watched root the script could not list in full.
	unlistedKey = "!unlisted "
	// depthKey holds the MaxDepth of a stored manifest. One without it was walked to oldDepth levels only.
	depthKey = "!depth"
	// heldKey marks a stored manifest the tree could not be compared with yet, which Record leaves alone.
	heldKey  = "!held"
	oldDepth = 3
	// infoKey is in every stored manifest since the clone's .git/info is watched.
	infoKey = "!info"
	// laterKey is in every stored manifest since homeWatchedLater is watched.
	laterKey = "!later"
)

// entry is one file or link at or below a watched root, before the cap picks the ones recorded.
type entry struct {
	path, value string
	from        string // in a tar, the member whose content gives the value; "" when value holds it
	depth       int
}

// shallower orders entries by depth, then name bytes: the order in which the cap keeps them.
func shallower(a, b entry) int {
	return cmp.Or(cmp.Compare(a.depth, b.depth), strings.Compare(a.path, b.path))
}

// builder collects a manifest with at most MaxEntries entries per watched root, the shallowest ones, and records each
// root whose walk was cut short, by that count or by MaxDepth. It holds under twice MaxEntries per root.
type builder struct {
	t    *Tree
	fold bool // the tree's volume folds case, so a watched path is matched however it is spelled
	m    Manifest
	kept map[string][]entry
	seen map[string]int
}

func newBuilder(t *Tree) *builder {
	return &builder{t: t, m: Manifest{}, kept: map[string][]entry{}, seen: map[string]int{}}
}

// deeper records that root holds a directory whose content is not walked.
func (b *builder) deeper(root string) { b.m[deeperKey+root] = "d" }

func (b *builder) add(root string, e entry) {
	e.depth = depthBelow(root, e.path)
	b.seen[root]++
	b.kept[root] = append(b.kept[root], e)
	if len(b.kept[root]) == 2*MaxEntries {
		b.trim(root)
	}
}

func (b *builder) trim(root string) {
	if k := b.kept[root]; len(k) > MaxEntries {
		slices.SortFunc(k, shallower)
		b.kept[root] = k[:MaxEntries]
	}
}

// done records the kept entries that have a value and the roots that held more.
func (b *builder) done() Manifest {
	for root := range b.kept {
		b.trim(root)
		for _, e := range b.kept[root] {
			if e.from == "" {
				b.m[e.path] = e.value
			}
		}
	}
	for root, n := range b.seen {
		if n > MaxEntries {
			b.m[truncKey+root] = "t " + strconv.Itoa(n)
		}
	}
	return b.m
}

// compared gives p and the Watched names as they compare: folded where the volume folds case.
func (t *Tree) compared(p string, fold bool) (string, []string) {
	if fold {
		return foldpath.Fold(p), t.folded
	}
	return p, t.Watched
}

// rootOf returns the Watched entry that p is or lies inside ("" for an unwatched path).
func (t *Tree) rootOf(p string, fold bool) string {
	if t.ignored != nil && t.ignored(p) {
		return ""
	}
	n, names := t.compared(p, fold)
	for i, w := range names {
		if n == w || strings.HasPrefix(n, w+"/") {
			return t.Watched[i]
		}
	}
	return ""
}

// isAncestor reports whether p is a directory above a Watched entry. A link there redirects what a tool loads, so
// the link is recorded itself.
func (t *Tree) isAncestor(p string, fold bool) bool {
	n, names := t.compared(p, fold)
	for _, w := range names {
		if len(w) > len(n) && w[len(n)] == '/' && w[:len(n)] == n {
			return true
		}
	}
	return false
}

// depthBelow is how many levels p lies inside root, which is rootOf(p): 0 for the root itself.
func depthBelow(root, p string) int { return strings.Count(p, "/") - strings.Count(root, "/") }

// Parse reads the records wsscript.WatchScript prints: kind TAB digest TAB size TAB path, NUL-terminated.
// Malformed records and paths neither in Watched nor above it are dropped; past MaxEntries a root's records are
// dropped too and the manifest says so. A "t" record (size: entries found, path: the root) is the script's own report
// of that, a "d" record (path: the root) says the root holds a directory at MaxDepth, and a "u" record (path: the root)
// that it could not all be listed.
func (t *Tree) Parse(out string) Manifest {
	b := newBuilder(t)
	for _, rec := range strings.Split(out, "\x00") {
		if f := strings.SplitN(rec, "\t", 4); len(f) == 4 {
			b.record(f[0], f[1], f[2], path.Clean(f[3]))
		}
	}
	return b.done()
}

func (b *builder) record(kind, digest, size, p string) {
	if b.t.isAncestor(p, false) {
		b.recordAncestor(kind, digest, p)
		return
	}
	root := b.t.rootOf(p, false)
	if root == "" || depthBelow(root, p) > MaxDepth {
		return
	}
	switch kind {
	case "f":
		if _, err := strconv.ParseInt(size, 10, 64); err == nil {
			b.add(root, entry{path: p, value: "f " + digest + " " + size})
		}
	case "l":
		b.add(root, entry{path: p, value: "l " + digest})
	case "t":
		if n, err := strconv.Atoi(size); err == nil && p == root {
			b.seen[p] = max(b.seen[p], n)
		}
	case "d":
		if p == root {
			b.deeper(p)
		}
	case "u":
		if p == root {
			b.m[unlistedKey+p] = "u"
		}
	}
}

// recordAncestor takes a record of p, a directory above watched paths: that it is a link, or cannot be searched.
func (b *builder) recordAncestor(kind, digest, p string) {
	switch kind {
	case "l":
		b.m[p] = "l " + digest
	case "u":
		b.m[unlistedKey+p] = "u"
	}
}

// FromTar builds the manifest of a tree archived as a tar (the VM routes' home.tar, entries named ./path, and repo.tar,
// entries named repo/path). A missing archive is an empty tree. It reads the headers first, to pick what the manifest holds, then the archive
// again for the content of the picked files: a hard link names an earlier member, which may be any file in it, so
// only the second reading knows that member is wanted. foldCase says the tree's volume folds case: a watched path then
// matches in any spelling, and is recorded as found.
func (t *Tree) FromTar(file string, foldCase bool) (Manifest, error) {
	b := newBuilder(t)
	b.fold = foldCase
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return b.m, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	wanted := map[string][]string{} // member name to the manifest paths that take its value
	err = t.scan(f, func(p string, h *tar.Header, _ io.Reader) error {
		b.header(p, h, wanted)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	m := b.done()
	b.addUnread(wanted)
	if err := t.fill(f, m, wanted, foldCase); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return m, nil
}

// addUnread adds the kept entries whose value needs content to wanted.
func (b *builder) addUnread(wanted map[string][]string) {
	for _, kept := range b.kept {
		for _, e := range kept {
			if e.from != "" {
				wanted[e.from] = append(wanted[e.from], e.path)
			}
		}
	}
}

// fill reads the tar f for the members wanted names and records their values in m.
func (t *Tree) fill(f *os.File, m Manifest, wanted map[string][]string, fold bool) error {
	if len(wanted) == 0 {
		return nil
	}
	return t.scan(f, func(p string, h *tar.Header, body io.Reader) error {
		if len(wanted[p]) == 0 {
			return nil
		}
		v, err := valueOf(h, body)
		for _, q := range wanted[p] {
			// Above the watched paths only a link counts.
			if v != "" && (v[0] == 'l' || !t.isAncestor(q, fold)) {
				m[q] = v
			}
		}
		return err
	})
}

// scan calls visit for each member of the tar f, from its start. The bodies visit leaves unread are seeked over.
func (t *Tree) scan(f *os.File, visit func(p string, h *tar.Header, body io.Reader) error) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if err := visit(t.memberPath(h.Name), h, tr); err != nil {
			return err
		}
	}
}

// memberPath is the path in the tree of an archive's member name.
func (t *Tree) memberPath(name string) string {
	return path.Clean(strings.TrimPrefix(strings.TrimPrefix(name, "./"), t.archived))
}

// header takes what the member p's header alone says; a value that needs content is asked for later.
func (b *builder) header(p string, h *tar.Header, wanted map[string][]string) {
	root := b.t.rootOf(p, b.fold)
	if root == "" {
		if !b.t.isAncestor(p, b.fold) {
			return
		}
		switch h.Typeflag {
		case tar.TypeSymlink:
			b.m[p] = linkValue(h.Linkname)
		case tar.TypeLink:
			target := b.t.memberPath(h.Linkname)
			wanted[target] = append(wanted[target], p)
		}
		return
	}
	// An entry past the limit implies a directory at it, for an archive that does not list directories.
	if depth := depthBelow(root, p); depth > MaxDepth || depth == MaxDepth && h.Typeflag == tar.TypeDir {
		b.deeper(root)
		if depth > MaxDepth {
			return
		}
	}
	switch h.Typeflag {
	case tar.TypeReg:
		b.add(root, entry{path: p, from: p})
	case tar.TypeLink:
		b.add(root, entry{path: p, from: b.t.memberPath(h.Linkname)})
	case tar.TypeSymlink:
		b.add(root, entry{path: p, value: linkValue(h.Linkname)})
	}
}

// valueOf is the manifest value of a member that a hard link can name: "" for one that is neither file nor link.
func valueOf(h *tar.Header, body io.Reader) (string, error) {
	switch h.Typeflag {
	case tar.TypeSymlink:
		return linkValue(h.Linkname), nil
	case tar.TypeReg:
		digest := "-"
		if h.Size <= MaxHashed {
			s := sha256.New()
			if _, err := io.Copy(s, body); err != nil {
				return "", err
			}
			digest = hex.EncodeToString(s.Sum(nil))
		}
		return "f " + digest + " " + strconv.FormatInt(h.Size, 10), nil
	}
	return "", nil
}

func linkValue(target string) string {
	s := sha256.Sum256([]byte(target + "\n"))
	return "l " + hex.EncodeToString(s[:])
}

// Changed lists the paths now holds that prev did not hold, or held otherwise, sorted, leaving out seeded (the
// paths home_seed placed: emu wrote them) and the "!" records. With no prev (the first start) nothing is listed.
func Changed(prev, now Manifest, seeded []string) []string {
	if prev == nil {
		return nil
	}
	var out []string
	for p, v := range now {
		if prev[p] != v && !strings.HasPrefix(p, "!") && !slices.Contains(seeded, p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// Unchecked says that the tree could not be read for its manifest, and why. A session can bring that about, so
// it reads as a change at every start until the reading succeeds; route kind's manifest in file stays for that
// comparison. reset is the command that makes a new tree.
func (t *Tree) Unchecked(out io.Writer, file, kind, reset string, why error) error {
	sys.Say(out, sys.WarnLine, "%v", why)
	sys.Say(out, sys.NoteLine, "%s: %s\n%s", t.name, t.uncheck, sys.TryLine(reset))
	all, err := read(file)
	if err != nil || all[kind] == nil || all[kind][heldKey] != "" {
		return err
	}
	all[kind][heldKey] = "h"
	return write(file, all)
}

// Report prints one line for each watched file in the tree that changed since the last session start on route kind, and
// one for each watched root the walk did not cover, then records now as that route's manifest in file (mode 0600),
// which stands until Record replaces it. It never refuses: failures come back for the caller to warn about. It matches
// the manifest's paths folding case for every route: a case-sensitive one holds only the watched spellings, which
// folding leaves matching as before.
func (t *Tree) Report(out io.Writer, file, kind string, now Manifest, seeded []string) error {
	all, err := read(file)
	if err != nil {
		return err
	}
	t.printCuts(out, now)
	t.printChanges(out, all[kind], now, seeded)
	return record(file, all, kind, now)
}

// Record stores now as route kind's manifest in file, for the next Report to compare with. A session start calls it
// once emu, the image and the seed have written what they write to the tree, before its tool runs: what differs later is
// the session's. A manifest this start could not compare with (Unchecked) stays.
func Record(file, kind string, now Manifest) error {
	all, err := read(file)
	if err != nil || all[kind][heldKey] != "" {
		return err
	}
	return record(file, all, kind, now)
}

// Adopt puts into route kind's manifest in file what emu changed in the tree between two sessions, which held before
// ahead of that and after since. A path the last session's tool had changed already stays for the next Report to name.
func Adopt(file, kind string, before, after Manifest) error {
	all, err := read(file)
	if err != nil || all[kind] == nil {
		return err
	}
	prev := all[kind]
	for p, v := range after {
		if v != before[p] && prev[p] == before[p] {
			prev[p] = v
		}
	}
	return write(file, all)
}

func record(file string, all map[string]Manifest, kind string, now Manifest) error {
	now[depthKey], now[infoKey], now[laterKey] = strconv.Itoa(MaxDepth), "i", "l"
	all[kind] = now
	return write(file, all)
}

// Forget drops route kind's manifest from file: the tree it described is gone, and the next Report is a first start.
func Forget(file, kind string) error {
	all, err := read(file)
	if err != nil || all[kind] == nil {
		return err
	}
	delete(all, kind)
	return write(file, all)
}

// read is the manifests in file by route; none when it is missing or damaged, which makes a first start.
func read(file string) (map[string]Manifest, error) {
	all := map[string]Manifest{}
	b, err := os.ReadFile(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return all, nil
	case err != nil:
		return nil, err
	}
	if json.Unmarshal(b, &all) != nil || all == nil {
		return map[string]Manifest{}, nil
	}
	return all, nil
}

// printCuts names each watched root of now that holds something the walk left out, and each linked directory above
// the watched paths, which it did not follow.
func (t *Tree) printCuts(out io.Writer, now Manifest) {
	for _, key := range slices.Sorted(maps.Keys(now)) {
		if t.isAncestor(key, true) {
			sys.Say(out, sys.NoteLine, "%s: %s%s is a symlink; emu did not check what is behind it", t.name, t.prefix, key)
		}
		if root, ok := strings.CutPrefix(key, deeperKey); ok {
			sys.Say(out, sys.NoteLine, "%s: %s%s holds directories %d levels down; emu did not check what is in them", t.name, t.prefix, root, MaxDepth)
		}
		if root, ok := strings.CutPrefix(key, unlistedKey); ok {
			sys.Say(out, sys.NoteLine, "%s: could not list all of %s%s; emu did not check the rest", t.name, t.prefix, root)
		}
		if root, ok := strings.CutPrefix(key, truncKey); ok {
			n, _ := strconv.Atoi(strings.TrimPrefix(now[key], "t "))
			sys.Say(out, sys.NoteLine, "%s: %s%s: %d watched paths not checked (over %d entries)", t.name, t.prefix, root, n-MaxEntries, MaxEntries)
		}
	}
}

// printChanges names what Changed lists. A prev walked to oldDepth holds nothing deeper, and one without laterKey
// nothing of homeWatchedLater, so there is nothing to compare those paths with: they are counted per root instead of
// each being called changed.
func (t *Tree) printChanges(out io.Writer, prev, now Manifest, seeded []string) {
	shallow := prev != nil && prev[depthKey] == ""
	uncompared := map[string]int{}
	var changed []string
	for _, p := range Changed(prev, now, seeded) {
		if p == excludeFile && prev[infoKey] == "" { // every clone has one, and prev did not look
			continue
		}
		root := t.rootOf(p, true)
		if shallow && depthBelow(root, p) > oldDepth || prev[laterKey] == "" && slices.Contains(homeWatchedLater, root) {
			uncompared[root]++
			continue
		}
		changed = append(changed, p)
	}
	for _, root := range slices.Sorted(maps.Keys(uncompared)) {
		sys.Say(out, sys.NoteLine, "%s: %s%s: cannot tell if %d path(s) changed before this start", t.name, t.prefix, root, uncompared[root])
	}
	for _, p := range changed {
		sys.Say(out, sys.NoteLine, "%s: %s%s changed since the last session start; %s", t.name, t.prefix, strings.Trim(strconv.Quote(p), `"`), t.loads)
	}
}

// write replaces file with all, mode 0600.
func write(file string, all map[string]Manifest) error {
	b, err := json.Marshal(all)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}
