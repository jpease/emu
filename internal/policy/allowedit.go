package policy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/jpease/emu/internal/config"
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

// AddAllowHost appends h to the global allow_dev / allow_llm array of <dir>/policy.toml, creating the key (at the top
// of the file, where keys are global) or the file when needed. Everything else in the file, comments included, stays
// byte for byte; the result is parsed before it replaces the file.
func AddAllowHost(dir, key string, h proxy.Host) error {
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
	text, err := insertAllowHost(string(b), key, h)
	if err != nil {
		return sys.Errorf("%s: %v", path, err)
	}
	if _, err := ParsePolicy(path, text); err != nil {
		return err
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
		return "", sys.Errorf("the policy file is a symlink to %s, whose directory does not exist; create it or fix the link", path)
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

// insertAllowHost returns text with h added to the top-level array key.
func insertAllowHost(text, key string, h proxy.Host) (string, error) {
	item := fmt.Sprintf("%q", string(h))
	if !policySetsKey(text, key) {
		line := key + " = [" + item + "]\n"
		if text != "" {
			line += "\n"
		}
		return line + text, nil
	}
	top := text
	if loc := tableHeader.FindStringIndex(text); loc != nil {
		top = text[:loc[0]]
	}
	m := regexp.MustCompile(`(?m)^[ \t]*` + regexp.QuoteMeta(key) + `[ \t]*=[ \t]*\[`).FindStringIndex(top)
	if m == nil {
		return "", fmt.Errorf("cannot find the %s array to extend; add %s by hand", key, item)
	}
	open := m[1] - 1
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
