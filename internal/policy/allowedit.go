package policy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// AllowKey is the policy key holding the extra hosts of profile n.
func AllowKey(n proxy.NetProfile) string {
	if n == proxy.NetLLM {
		return "allow_llm"
	}
	return "allow_dev"
}

// editLock is held from a policy edit's read of the file to its replacement, so parallel edits do not lose one
// another's. It is not a lock on policy.toml, which the edit replaces and which may be a symlink.
const editLock = "policy-edit"

// AddAllowHost appends h to the global allow_dev / allow_llm array of policy.toml, creating the key (at the top
// of the file, where keys are global) or the file when needed. Everything else in the file, comments included, stays
// byte for byte; the result is parsed before it replaces the file.
func AddAllowHost(c *config.Config, key string, h proxy.Host) error {
	unlock, err := c.LockFile(editLock)
	if err != nil {
		return err
	}
	defer unlock()
	return editPolicy(c.ConfigDir, func(text string) (string, error) { return insertAllowHost(text, key, h) }, nil)
}

// AddRepoAllowHost appends h to the allow_dev / allow_llm array of the [repo] table that applies to root, the repo's
// resolved root (its own table, or its main worktree's), creating the key at the top of the table, or the table
// [repo."<root>"] at the end of the file, when needed (D-182). It returns the table's path as the file writes it. Like
// AddAllowHost it keeps the rest of the file byte for byte, and the result must parse and hold h in that table before
// it replaces the file.
func AddRepoAllowHost(c *config.Config, root, key string, h proxy.Host) (table string, err error) {
	unlock, err := c.LockFile(editLock)
	if err != nil {
		return "", err
	}
	defer unlock()
	p, err := LoadPolicy(c.ConfigDir)
	if err != nil {
		return "", err
	}
	resolved, exists := p.RepoTable(root)
	err = editPolicy(c.ConfigDir, func(text string) (string, error) {
		table = filepath.Clean(root)
		if exists {
			var err error
			if table, err = repoTableKey(text, resolved); err != nil {
				return "", err
			}
		}
		return insertRepoAllowHost(text, table, exists, key, h)
	}, func(np *Policy) error {
		t := np.repos[filepath.Clean(table)]
		hs := t.allowDev
		if key == AllowKey(proxy.NetLLM) {
			hs = t.allowLLM
		}
		if !slices.Contains(hs, h) {
			return fmt.Errorf("the edit did not reach the %s of [repo.%q]; add %q there by hand", key, table, string(h))
		}
		return nil
	})
	return table, err
}

// SetIssuesRepo adds issues_repo = r to the [repo] table that applies to root, at the top of the table, creating the
// table at the end of the file when needed, and returns the table's path as the file writes it. It keeps the rest of
// the file byte for byte, as AddRepoAllowHost does. A table that already sets the key is left as it is: the second one
// would not parse, so the edit fails.
func SetIssuesRepo(c *config.Config, root string, r ghctx.Repo) (table string, err error) {
	unlock, err := c.LockFile(editLock)
	if err != nil {
		return "", err
	}
	defer unlock()
	p, err := LoadPolicy(c.ConfigDir)
	if err != nil {
		return "", err
	}
	resolved, exists := p.RepoTable(root)
	err = editPolicy(c.ConfigDir, func(text string) (string, error) {
		line := fmt.Sprintf("issues_repo = %q\n", r)
		if !exists {
			table = filepath.Clean(root)
			return appendRepoTable(text, table, line), nil
		}
		var err error
		if table, err = repoTableKey(text, resolved); err != nil {
			return "", err
		}
		start, _, ok := repoTableBody(&text, table)
		if !ok {
			return "", fmt.Errorf("cannot find the [repo.%q] table header; add %s there by hand", table, strings.TrimSpace(line))
		}
		return text[:start] + line + text[start:], nil
	}, func(np *Policy) error {
		if !np.repos[filepath.Clean(table)].issues.Same(r) {
			return fmt.Errorf("the edit did not reach [repo.%q]; add issues_repo there by hand", table)
		}
		return nil
	})
	return table, err
}

// editPolicy replaces <dir>/policy.toml with edit's result, which must parse and pass check (when not nil). A missing
// file is edited as empty text, and created.
func editPolicy(dir string, edit func(text string) (string, error), check func(*Policy) error) error {
	path := filepath.Join(dir, PolicyFile)
	// A symlinked policy.toml (dotfiles repo, home-manager) is edited in place at its target: renaming a temp file
	// onto the link would replace the link itself.
	perm := fs.FileMode(0o600)
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		// A dangling link is written through too, creating its target; the target's directory must exist.
		if real, err = danglingTarget(path); err != nil {
			return err
		}
	}
	path = real
	if fi, err := os.Stat(path); err == nil {
		perm = fi.Mode().Perm()
	}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text, err := edit(string(b))
	if err != nil {
		return sys.Errorf("%s: %v", path, err)
	}
	np, err := ParsePolicy(path, text)
	if err != nil {
		return err
	}
	if check != nil {
		if err := check(np); err != nil {
			return sys.Errorf("%s: %v", path, err)
		}
	}
	if path == filepath.Join(dir, PolicyFile) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return config.WriteAtomic(path, []byte(text), perm)
}

// danglingTarget follows path through any symlinks whose final target does not exist and returns that target. A path
// that is not a link is returned as is; a link whose target directory is missing is refused rather than replaced.
func danglingTarget(path string) (string, error) {
	followed := false
	for range 40 {
		fi, err := os.Lstat(path)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			break
		}
		followed = true
		to, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(filepath.Dir(path), to)
		}
		path = to
	}
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", sys.Errorf("%s is a symlink loop; fix the link", path)
	}
	if !followed {
		return path, nil
	}
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		return "", sys.Errorf("the policy file links into a missing directory: %s\n  fix: create it or fix the link", path)
	}
	return path, nil
}

var tableHeader = regexp.MustCompile(`(?m)^[ \t]*\[`)

// policySetsKey reports whether the policy text already sets the global key.
func policySetsKey(text, key string) bool {
	var doc map[string]any
	if _, err := toml.Decode(text, &doc); err != nil {
		return false
	}
	_, ok := doc[key]
	return ok
}

// prependKey is the policy text with a global key's line, or lines, at its top, apart from what follows.
func prependKey(text, line string) string {
	if text == "" {
		return line + "\n"
	}
	return line + "\n\n" + text
}

// insertAllowHost returns text with h added to the top-level array key.
func insertAllowHost(text, key string, h proxy.Host) (string, error) {
	item := fmt.Sprintf("%q", string(h))
	if !policySetsKey(text, key) {
		return prependKey(text, key+" = ["+item+"]"), nil
	}
	top := text
	if loc := tableHeader.FindStringIndex(text); loc != nil {
		top = text[:loc[0]]
	}
	m := keyArray(key).FindStringIndex(top)
	if m == nil {
		return "", fmt.Errorf("cannot find the %s array to extend; add %s by hand", key, item)
	}
	return appendItem(text, m[1]-1, key, item)
}

// keyArray matches the start of `key = [` at the start of a line, up to the bracket.
func keyArray(key string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^[ \t]*` + regexp.QuoteMeta(key) + `[ \t]*=[ \t]*\[`)
}

// repoHeader matches a [repo."PATH"] or [repo.'PATH'] table header line; group 1 is the quoted path. A sub-table such as
// [repo."PATH".env] does not match.
var repoHeader = regexp.MustCompile(`(?m)^[ \t]*\[[ \t]*repo[ \t]*\.[ \t]*("(?:[^"\\\n]|\\.)*"|'[^'\n]*')[ \t]*\][ \t]*(?:#.*)?$`)

// unquoteKey is a TOML quoted key's text: a basic string with its escapes undone, or a literal string as written.
func unquoteKey(q string) (string, bool) {
	if strings.HasPrefix(q, "'") {
		return q[1 : len(q)-1], true
	}
	s, err := strconv.Unquote(q)
	return s, err == nil
}

// repoTableKey is the path of the [repo] table in text whose directory is resolved (a cleaned path, symlinks
// resolved), as the table writes it.
func repoTableKey(text, resolved string) (string, error) {
	var doc struct {
		Repo map[string]toml.Primitive `toml:"repo"`
	}
	if _, err := toml.Decode(text, &doc); err != nil {
		return "", err
	}
	for k := range doc.Repo {
		c := filepath.Clean(k)
		if c == resolved {
			return k, nil
		}
		if e, err := filepath.EvalSymlinks(c); err == nil && e == resolved {
			return k, nil
		}
	}
	return "", fmt.Errorf("no [repo] table names %s", resolved)
}

// insertRepoAllowHost returns text with h added to the array key of the [repo] table whose path as written is table:
// the array is extended, or the key added at the top of the table, before any of its sub-tables. When the file has no
// such table (exists false), the table is appended at the end of the file.
func insertRepoAllowHost(text, table string, exists bool, key string, h proxy.Host) (string, error) {
	item := fmt.Sprintf("%q", string(h))
	if !exists {
		return appendRepoTable(text, table, key+" = ["+item+"]\n"), nil
	}
	start, end, ok := repoTableBody(&text, table)
	if !ok {
		return "", fmt.Errorf("cannot find the [repo.%q] table header; add %s to its %s by hand", table, item, key)
	}
	m := keyArray(key).FindStringIndex(text[start:end])
	if m == nil {
		return text[:start] + key + " = [" + item + "]\n" + text[start:], nil
	}
	return appendItem(text, start+m[1]-1, key, item)
}

// appendRepoTable returns text with the table [repo."<table>"] holding line at its end.
func appendRepoTable(text, table, line string) string {
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if text != "" {
		text += "\n"
	}
	return text + fmt.Sprintf("[repo.%q]\n", table) + line
}

// repoTableBody is where the keys of the [repo] table whose path as written is table start and end: after its header
// line, and at the next header (a sub-table's included). It ends a header on the last line of text with a newline.
func repoTableBody(text *string, table string) (start, end int, ok bool) {
	for _, m := range repoHeader.FindAllStringSubmatchIndex(*text, -1) {
		if path, quoted := unquoteKey((*text)[m[2]:m[3]]); !quoted || path != table {
			continue
		}
		if start = m[1]; start == len(*text) {
			*text += "\n"
		}
		start++ // past the header line's newline
		if loc := tableHeader.FindStringIndex((*text)[start:]); loc != nil {
			return start, start + loc[0], true
		}
		return start, len(*text), true
	}
	return 0, 0, false
}

// appendItem returns text with item appended to the array of key whose '[' is at open, keeping its layout: on a line
// of its own before a closing bracket that has one, else after the last element.
func appendItem(text string, open int, key, item string) (string, error) {
	end, last, ok := arrayEnd(text, open)
	if !ok {
		return "", fmt.Errorf("cannot find the end of the %s array; add %s by hand", key, item)
	}
	needComma := text[last] != '[' && text[last] != ','
	lineStart := strings.LastIndexByte(text[:end], '\n') + 1
	if strings.TrimSpace(text[lineStart:end]) == "" && lineStart > open {
		// the closing bracket is on its own line: one new element line before it
		ins := "  " + item + ",\n"
		out := text[:lineStart] + ins + text[lineStart:]
		if needComma {
			out = out[:last+1] + "," + out[last+1:]
		}
		return out, nil
	}
	sep := ""
	switch {
	case text[last] == ',':
		sep = " "
	case needComma:
		sep = ", "
	}
	return text[:last+1] + sep + item + text[last+1:], nil
}

// arrayEnd scans a TOML array whose '[' is at open, skipping strings and comments. It returns the index of the
// matching ']' and of the last significant character before it (the '[' itself for an empty array).
func arrayEnd(text string, open int) (end, last int, ok bool) {
	depth, last := 0, open
	for i := open; i < len(text); i++ {
		switch c := text[i]; c {
		case '"', '\'':
			j, ok := stringEnd(text, i)
			if !ok {
				return 0, 0, false
			}
			i, last = j, j
		case '#':
			i = lineEnd(text, i)
		case '[':
			depth++
			last = i
		case ']':
			depth--
			if depth == 0 {
				return i, last, true
			}
			last = i
		case ' ', '\t', '\r', '\n':
		default:
			last = i
		}
	}
	return 0, 0, false
}

// stringEnd is the index of the quote closing the single-line string that opens at i.
func stringEnd(text string, i int) (int, bool) {
	q := text[i]
	j := i + 1
	for ; j < len(text) && text[j] != q && text[j] != '\n'; j++ {
		if q == '"' && text[j] == '\\' {
			j++
		}
	}
	return j, j < len(text) && text[j] == q
}

// lineEnd is the index of the newline ending the line that holds i, or len(text).
func lineEnd(text string, i int) int {
	for i < len(text) && text[i] != '\n' {
		i++
	}
	return i
}
