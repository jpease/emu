package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
)

func homeExcludeOf(t *testing.T, text, repo string) ([]string, Effective) {
	t.Helper()
	p, err := ParsePolicy("p.toml", text)
	if err != nil {
		t.Fatal(err)
	}
	var o driver.RunOptions
	for _, e := range p.Apply(&o, repo, driver.Defaults{}) {
		if e.Key == "home_exclude" {
			return o.HomeExclude, e
		}
	}
	t.Fatal("policy show lacks home_exclude")
	return nil, Effective{}
}

// The key is global or per repo; the repo's table replaces the global list, and [] in a table lists none.
func TestHomeExcludeKeyPrecedence(t *testing.T) {
	const text = "home_exclude = [\".npm/_cacache\", \"Pictures/Photos Library.photoslibrary\"]\n[repo.\"/a\"]\nhome_exclude = [\".cargo/registry/cache\"]\n[repo.\"/b\"]\nhome_exclude = []\n"
	for _, c := range []struct {
		repo string
		want []string
		src  policySource
		show string
	}{
		{"/a", []string{".cargo/registry/cache"}, FromRepo, ".cargo/registry/cache (macOS VM route only)"},
		{"/b", []string{}, FromRepo, "(none; macOS VM route only)"},
		{"/c", []string{".npm/_cacache", "Pictures/Photos Library.photoslibrary"}, FromGlobal,
			".npm/_cacache, Pictures/Photos Library.photoslibrary (macOS VM route only)"},
	} {
		got, e := homeExcludeOf(t, text, c.repo)
		if !slices.Equal(got, c.want) || e.Source != c.src || e.Value != c.show {
			t.Errorf("%s: %q, %+v; want %q, %s, %q", c.repo, got, e, c.want, c.src, c.show)
		}
	}
}

func TestHomeExcludeUnsetShowsNone(t *testing.T) {
	got, e := homeExcludeOf(t, "", "/a")
	if len(got) != 0 || e.Source != FromDefault || e.Value != "(none; macOS VM route only)" {
		t.Errorf("%q, %+v", got, e)
	}
}

func TestHomeExcludeKeyRefusals(t *testing.T) {
	for name, text := range map[string]string{
		"empty":        "home_exclude = [\"\"]\n",
		"absolute":     "home_exclude = [\"/Users/agent/.npm\"]\n",
		"parent":       "[repo.\"/a\"]\nhome_exclude = [\"../x\"]\n",
		"glob":         "home_exclude = [\".npm/*\"]\n",
		"unclean":      "home_exclude = [\".npm/\"]\n",
		"outbox":       "home_exclude = [\"emu-outbox\"]\n",
		"tool state":   "[repo.\"/a\"]\nhome_exclude = [\".claude\"]\n",
		"not a list":   "home_exclude = \".npm\"\n",
		"after a good": "home_exclude = [\".npm\", \"work\"]\n",
	} {
		_, err := ParsePolicy("p.toml", text)
		if err == nil || !strings.Contains(err.Error(), "home_exclude") {
			t.Errorf("%s: err %v; want a home_exclude error", name, err)
		}
	}
}
