package policy

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/imageext"
)

// image is per repo: emu run gets it for that repo only, emu ls reads it through RepoImage, and policy show names the
// image the repo's sessions run.
func TestPolicyImage(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nimage = \"web-test\"\n[repo.\"/other\"]\ntool = \"codex\"\n")
	if err != nil {
		t.Fatal(err)
	}
	var mine, other driver.RunOptions
	p.Apply(&mine, "/r/", driver.Defaults{})
	p.Apply(&other, "/other", driver.Defaults{})
	if mine.Image != "web-test" || other.Image != "" {
		t.Errorf("Apply: image %q for the repo, %q for another; want web-test and none", mine.Image, other.Image)
	}
	if p.RepoImage("/r") != "web-test" || p.RepoImage("/other") != "" || p.RepoImage("/elsewhere") != "" {
		t.Error("RepoImage leaked the image to another repo")
	}
	for _, tc := range []struct {
		name      string
		n         string
		container bool
		want      Effective
	}{
		{"base", "", true, Effective{"image", "emu:latest", FromDefault}},
		{"extension", "web-test", true, Effective{"image", "emu-web-test:latest", FromRepo}},
		{"macOS route", "web-test", false, Effective{"image", "emu-web-test:latest (container route only; unused here)", FromRepo}},
	} {
		if got := ImageSetting(imageext.Name(tc.n), "emu:latest", tc.container); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestPolicyImageRejects(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		// The host owner picks the image per repo; a global image would reach every repo's sessions.
		{"global", `image = "web"`, "image: only allowed inside a [repo"},
		{"bad name", "[repo.\"/r\"]\nimage = \"../../etc\"", "image: bad image name"},
		{"upper case", "[repo.\"/r\"]\nimage = \"Web\"", "image: bad image name"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
}
