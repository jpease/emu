// Package homewatch tells the owner, at each session start, which tool-config files in a repo's HOME changed since
// the last session start: a repo's HOME persists, so whatever a session wrote there (a shell startup file, a CLI's
// hooks or MCP servers, ~/.gitconfig) is loaded by the next one. The host keeps a manifest of names, sizes and
// hashes per slug and route. The manifest is built from agent-written data, so it is only ever printed, never used to
// decide anything.
package homewatch

import (
	"archive/tar"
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
)

// Watched are the HOME-relative files and directories a shell, git or an agent CLI loads at start: shell startup
// files, git's config, each CLI's settings, instructions, hooks, commands and MCP server definitions.
var Watched = []string{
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
}

const (
	// MaxDepth is how deep a watched directory is walked; MaxEntries caps the entries recorded per watched root, so a
	// flooded directory cannot hide the others. wsscript.HomeWatchScript carries the same number.
	MaxDepth   = 3
	MaxEntries = 500
	// MaxHashed is the largest file hashed; a larger one is compared by size.
	MaxHashed = 1 << 20
)

// Manifest maps a HOME-relative path to what it held: "f <sha256> <size>" for a file, "l <sha256>" for a link (the
// hash of its target and a newline, as `readlink | sha256sum` gives).
type Manifest map[string]string

// truncKey prefixes the manifest key that records a watched root holding more than MaxEntries entries: "t <entries
// seen>". No watched path starts with "!", so it never collides with a file; Changed skips it and Report prints it.
const truncKey = "!truncated "

// builder collects a manifest with at most MaxEntries entries per watched root and counts what it saw, so a root
// cut short is recorded in the manifest and its change shows.
type builder struct {
	m    Manifest
	seen map[string]int
}

func newBuilder() *builder { return &builder{m: Manifest{}, seen: map[string]int{}} }

func (b *builder) add(p, v string) {
	root := rootOf(p)
	b.seen[root]++
	if b.seen[root] <= MaxEntries {
		b.m[p] = v
	}
}

func (b *builder) done() Manifest {
	for root, n := range b.seen {
		if n > MaxEntries {
			b.m[truncKey+root] = "t " + strconv.Itoa(n)
		}
	}
	return b.m
}

// rootOf returns the Watched entry that p is or lies inside ("" for an unwatched path).
func rootOf(p string) string {
	for _, w := range Watched {
		if p == w || strings.HasPrefix(p, w+"/") {
			return w
		}
	}
	return ""
}

// watched reports whether a HOME-relative path is one of Watched or lies at most MaxDepth levels inside one.
func watched(p string) bool {
	for _, w := range Watched {
		if p == w {
			return true
		}
		if rest, ok := strings.CutPrefix(p, w+"/"); ok && strings.Count(rest, "/") < MaxDepth {
			return true
		}
	}
	return false
}

// Parse reads the records wsscript.HomeWatchScript prints: kind TAB digest TAB size TAB path, NUL-terminated.
// Malformed records and paths outside Watched are dropped; past MaxEntries a root's records are dropped too and the
// manifest says so. A "t" record (size: entries found, path: the root) is the script's own report of that.
func Parse(out string) Manifest {
	b := newBuilder()
	for _, rec := range strings.Split(out, "\x00") {
		f := strings.SplitN(rec, "\t", 4)
		if len(f) != 4 {
			continue
		}
		p := path.Clean(f[3])
		if !watched(p) {
			continue
		}
		switch f[0] {
		case "f":
			if _, err := strconv.ParseInt(f[2], 10, 64); err == nil {
				b.add(p, "f "+f[1]+" "+f[2])
			}
		case "l":
			b.add(p, "l "+f[1])
		case "t":
			if n, err := strconv.Atoi(f[2]); err == nil && p == rootOf(p) {
				b.seen[p] = max(b.seen[p], n)
			}
		}
	}
	return b.done()
}

// FromTar builds the manifest of a HOME archived as a tar (the macOS VM route's home.tar, entries named ./path). A
// missing archive is an empty HOME.
func FromTar(file string) (Manifest, error) {
	b := newBuilder()
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return b.m, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		p := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if !watched(p) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeReg:
			digest := "-"
			if h.Size <= MaxHashed && b.seen[rootOf(p)] < MaxEntries {
				s := sha256.New()
				if _, err := io.Copy(s, tr); err != nil {
					return nil, fmt.Errorf("%s: %w", file, err)
				}
				digest = hex.EncodeToString(s.Sum(nil))
			}
			b.add(p, "f "+digest+" "+strconv.FormatInt(h.Size, 10))
		case tar.TypeSymlink:
			s := sha256.Sum256([]byte(h.Linkname + "\n"))
			b.add(p, "l "+hex.EncodeToString(s[:]))
		}
	}
	return b.done(), nil
}

// Changed lists the paths now holds that prev did not hold, or held otherwise, sorted, leaving out seeded (the
// paths home_seed placed: emu wrote them) and the truncation records. With no prev (the first start) nothing is listed.
func Changed(prev, now Manifest, seeded []string) []string {
	if prev == nil {
		return nil
	}
	var out []string
	for p, v := range now {
		if prev[p] != v && !strings.HasPrefix(p, truncKey) && !slices.Contains(seeded, p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// Report prints one line for each watched file in HOME that changed since the last session start on route kind,
// then records now as that route's manifest in file (mode 0600). It never refuses: failures come back for the
// caller to warn about.
func Report(out io.Writer, file, kind string, now Manifest, seeded []string) error {
	all := map[string]Manifest{}
	b, err := os.ReadFile(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		_ = json.Unmarshal(b, &all) // a damaged manifest is a first start
	}
	for _, root := range slices.Sorted(maps.Keys(now)) {
		if v, ok := strings.CutPrefix(now[root], "t "); ok && strings.HasPrefix(root, truncKey) {
			n, _ := strconv.Atoi(v)
			_, _ = fmt.Fprintf(out, "note: HOME: manifest truncated at %d entries under ~/%s; %d more watched paths there not checked\n", MaxEntries, strings.TrimPrefix(root, truncKey), n-MaxEntries)
		}
	}
	for _, p := range Changed(all[kind], now, seeded) {
		_, _ = fmt.Fprintf(out, "note: HOME: ~/%s changed since the last session start; this session loads it\n", strings.Trim(strconv.Quote(p), `"`))
	}
	all[kind] = now
	if b, err = json.Marshal(all); err != nil {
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
