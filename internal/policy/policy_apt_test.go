package policy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/imageext"
)

// apt gives the repo's sessions and verify runs the image of its list, whatever the order it is written in, and no
// other repo's.
func TestPolicyApt(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\napt = [\"libasound2-dev\", \"cowsay\"]\n[repo.\"/none\"]\napt = []\n")
	if err != nil {
		t.Fatal(err)
	}
	want := imageext.Apt([]string{"cowsay", "libasound2-dev"}).Name
	var o driver.RunOptions
	p.Apply(&o, "/r", driver.Defaults{})
	if o.Image != want || p.RepoImage("/r") != want || p.RepoImage("/none") != "" || p.RepoImage("/other") != "" {
		t.Errorf("images %q, %q, %q, %q; want %q for /r alone", o.Image, p.RepoImage("/r"), p.RepoImage("/none"), p.RepoImage("/other"), want)
	}
	if got := p.AptSetting("/r"); !slices.Equal(got, []Effective{{"apt", "cowsay libasound2-dev", FromRepo}}) || p.AptSetting("/none") != nil {
		t.Errorf("settings %+v, %+v", got, p.AptSetting("/none"))
	}
}

func TestPolicyAptRejects(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"global", `apt = ["cowsay"]`, "apt: only allowed inside a [repo"},
		{"an option", "[repo.\"/r\"]\napt = [\"--allow-unauthenticated\"]", "apt: \"--allow-unauthenticated\" is not a Debian package name"},
		{"beside image", "[repo.\"/r\"]\nimage = \"web\"\napt = [\"cowsay\"]", "apt: cannot be set with image"},
		{"a generated name", "[repo.\"/r\"]\nimage = \"apt-0123456789ab\"", "image: apt-0123456789ab is a name emu gives"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
}

// emu build finds an apt extension by the name of a list some repo has; the owner's own extensions stay beside it.
func TestLoadAndDefinedExtensions(t *testing.T) {
	c := &config.Config{ConfigDir: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(c.ConfigDir, imageext.DirName, "web"), 0o700); err != nil {
		t.Fatal(err)
	}
	a, b := t.TempDir(), t.TempDir()
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(c.ConfigDir, PolicyFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("[repo.'" + a + "']\napt = [\"cowsay\"]\n[repo.'" + b + "']\napt = [\"cowsay\"]\n")
	e := imageext.Apt([]string{"cowsay"})
	names, err := DefinedExtensions(c)
	if want := []string{string(e.Name), "web"}; err != nil || !slices.Equal(names, want) {
		t.Errorf("defined %q, %v; want %q", names, err, want)
	}
	if got, err := LoadExtension(c, e.Name); err != nil || got.Dockerfile != e.Dockerfile {
		t.Errorf("load: %+v, %v", got, err)
	}
	write("[repo.'" + a + "']\napt = [\"cowsay\", \"-y\"]\n")
	if _, err := LoadExtension(c, e.Name); err == nil || !strings.Contains(err.Error(), "not a Debian package name") {
		t.Errorf("a bad name does not stop the build: %v", err)
	}
	write("")
	if _, err := LoadExtension(c, e.Name); err == nil || !strings.Contains(err.Error(), "no repo's apt list") {
		t.Errorf("a list no repo has: %v", err)
	}
}
