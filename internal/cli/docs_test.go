package cli

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// A release build links the docs at its own tag; every other build links main, since its commit may not be on GitHub.
func TestDocsBase(t *testing.T) {
	for _, tc := range []struct{ version, want string }{
		{"v0.5.0", "https://github.com/jpease/emu/blob/v0.5.0/docs"},
		{"v1.2.3-rc.1", "https://github.com/jpease/emu/blob/v1.2.3-rc.1/docs"},
		{"v0.5.1-0.20261219051316-627b23bc9851", "https://github.com/jpease/emu/blob/main/docs"},
		{"v0.5.1-0.20261219051316-627b23bc9851+dirty", "https://github.com/jpease/emu/blob/main/docs"},
		{"v0.5.0+dirty", "https://github.com/jpease/emu/blob/main/docs"},
		{"(devel)", "https://github.com/jpease/emu/blob/main/docs"},
		{"", "https://github.com/jpease/emu/blob/main/docs"},
	} {
		if got := docsBase(&debug.BuildInfo{Main: debug.Module{Version: tc.version}}); got != tc.want {
			t.Errorf("docsBase(%q) = %q, want %q", tc.version, got, tc.want)
		}
	}
}

// docsLine is the last line of every command's --help: the page, and optionally the section, that documents it.
var docsLine = regexp.MustCompile(`^Docs: \{docs\}/([A-Za-z0-9_./-]+\.md)(?:#([a-z0-9_-]+))?$`)

// githubSlug is the anchor GitHub gives a markdown heading: lower case, punctuation other than '-' and '_' dropped,
// spaces turned into '-'.
func githubSlug(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Every command's --help ends with a link to the docs page (and section) that holds what the help leaves out (#217),
// and the page and its heading exist in this checkout's docs/.
func TestEveryHelpLinksItsDocs(t *testing.T) {
	for _, l := range commandLines {
		_, err := ParseCommand(append(append([]string{}, l.args...), "--help"))
		var ue sys.UsageError
		if !errors.As(err, &ue) || !ue.Help {
			t.Fatalf("%q --help: %v", l.args, err)
		}
		lines := strings.Split(strings.TrimRight(ue.Usage, "\n"), "\n")
		m := docsLine.FindStringSubmatch(lines[len(lines)-1])
		if m == nil {
			t.Errorf("emu %s --help: last line %q is not `Docs: {docs}/PAGE.md[#section]`", strings.Join(l.args, " "), lines[len(lines)-1])
			continue
		}
		page, err := os.ReadFile(filepath.Join("..", "..", "docs", filepath.FromSlash(m[1])))
		if err != nil {
			t.Errorf("emu %s --help links %s: %v", strings.Join(l.args, " "), m[1], err)
			continue
		}
		if m[2] == "" {
			continue
		}
		found := false
		for _, h := range strings.Split(string(page), "\n") {
			if title, ok := strings.CutPrefix(strings.TrimLeft(h, "#"), " "); ok && strings.HasPrefix(h, "#") && githubSlug(title) == m[2] {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("emu %s --help links %s#%s, but the page has no heading with that anchor", strings.Join(l.args, " "), m[1], m[2])
		}
	}
}

func TestExpandDocs(t *testing.T) {
	if got := ExpandDocs("no link\n"); got != "no link\n" {
		t.Errorf("ExpandDocs left text without the placeholder as %q", got)
	}
	got := ExpandDocs("docs: {docs}/reference/landing.md\n")
	if want := "docs: " + docsBase(buildInfo()) + "/reference/landing.md\n"; got != want {
		t.Errorf("ExpandDocs = %q, want %q", got, want)
	}
}
