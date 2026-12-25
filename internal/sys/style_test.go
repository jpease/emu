package sys

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// ownWords are the packages whose text is not a line emu prints: this one builds the prefixes, internal/mcpgw answers
// in MCP replies and internal/mcpauth writes a browser page, both unchanged for their readers.
var ownWords = []string{"internal/sys/", "internal/mcpgw/", "internal/mcpauth/"}

// shellFiles are the scripts emu runs or installs that live outside Go strings.
var shellFiles = []string{
	"vm/host/vm-pf", "vm/host/install.sh", "vm/host/guest/admin-setup.sh", "vm/host/guest/provision.sh",
	"vm/host/guest/agent.sh", "vm/host/guest/linux/build.sh", "vm/host/guest/linux/provision.sh",
	"vm/host/guest/linux/guest.sh", "image/emu-entrypoint.sh", "image/extensions/web-test/emu-pg",
	"scripts/preflight.sh",
}

// namelessLine is a script line that states a kind without saying who speaks.
var namelessLine = regexp.MustCompile(`(echo|printf)\s+(-[a-z]+\s+)?["'](==>|note:|warning:|error:)[ \t]`)

// styleFault is why a line with the text s breaks docs/reference/output-style.md; "" when it does not.
func styleFault(s string) string {
	line := strings.TrimLeft(s, "\r\n")
	for _, p := range []string{"==> ", "note: ", "warning: ", "error: ", "emu: "} {
		if strings.HasPrefix(line, p) {
			return "writes the prefix " + strconv.Quote(p) + " by hand; use sys.Say, Info, Note, Warn or Interject"
		}
	}
	if strings.Contains(s, "; run: ") || strings.Contains(s, "; try: ") {
		return "puts a command mid-sentence; give it its own line with sys.TryLine"
	}
	if namelessLine.MatchString(s) {
		return "has a script line with a kind and no speaker; start it with the script's name"
	}
	return ""
}

func TestStyleFault(t *testing.T) {
	for s, bad := range map[string]bool{
		"note: x":                       true,
		"\r\nemu: x":                    true,
		"x is old; run: just install":   true,
		`set -e; echo "warning: x" >&2`: true,
		`echo "emu: warning: x" >&2`:    false,
		"cannot read the note: x":       false,
	} {
		if got := styleFault(s) != ""; got != bad {
			t.Errorf("styleFault(%q) flagged %v, want %v", s, got, bad)
		}
	}
}

func TestEveryLineFollowsTheOutputStyle(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	files := 0
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			for _, p := range ownWords {
				if strings.HasPrefix(filepath.ToSlash(rel), p) {
					return nil
				}
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			files++
			ast.Inspect(f, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if s, err := strconv.Unquote(lit.Value); err == nil {
						if why := styleFault(s); why != "" {
							t.Errorf("%s %s", fset.Position(lit.Pos()), why)
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 100 {
		t.Errorf("read only %d Go files; the walk is not reaching the sources", files)
	}
	for _, name := range shellFiles {
		src, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Error(err)
			continue
		}
		for i, line := range strings.Split(string(src), "\n") {
			if why := styleFault(line); why != "" {
				t.Errorf("%s:%d %s", name, i+1, why)
			}
		}
	}
}
