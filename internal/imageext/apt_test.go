package imageext

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestAptPackagesRefusesWhatIsNoPackageName(t *testing.T) {
	for _, name := range []string{"", "a", "-y", "--allow-unauthenticated", "Foo", "foo bar", "foo;id", "foo=1.0", "foo/sid",
		"foo:arm64", "foo\nRUN id", "$(id)", "./x.deb", "foo*", "^foo", "foo-", "fóo", "foo\\", strings.Repeat("a", 129)} {
		if got, err := AptPackages([]string{"libasound2-dev", name}); err == nil {
			t.Errorf("%q accepted: %q", name, got)
		}
	}
	got, err := AptPackages([]string{"libasound2-dev", "g++", "libgtk-3.0-dev", "g++", "0ad"})
	if want := []string{"0ad", "g++", "libasound2-dev", "libgtk-3.0-dev"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("AptPackages = %q, %v; want %q", got, err, want)
	}
}

// The image's name stands for the list: an added package gives another name, so a session never runs an image of
// another list. The Dockerfile passes the checks an owner's own must, and names reach apt after --.
func TestAptExtension(t *testing.T) {
	one, two := Apt([]string{"cowsay"}), Apt([]string{"cowsay", "libasound2-dev"})
	if one.Name == two.Name || one.Name != Apt([]string{"cowsay"}).Name || !one.Name.IsApt() || !two.Name.IsApt() {
		t.Errorf("names %s and %s", one.Name, two.Name)
	}
	if _, err := ParseName(string(two.Name)); err != nil {
		t.Errorf("emu build cannot name it: %v", err)
	}
	for _, n := range []Name{"apt", "apt-get", "web-test", "apt-0123456789abc"} {
		if n.IsApt() {
			t.Errorf("%s taken for a generated name", n)
		}
	}
	if err := CheckDockerfile(DockerfileName, two.Dockerfile, two.Pins); err != nil {
		t.Error(err)
	}
	if !strings.Contains(two.Dockerfile, " -- cowsay libasound2-dev;") || !strings.HasSuffix(two.Dockerfile, "\nUSER agent\n") {
		t.Errorf("Dockerfile:\n%s", two.Dockerfile)
	}
}

// Docker reads a generated Dockerfile from stdin, and a base with the image's layers and labels makes it current
// without a definition on disk.
func TestBuildAptExtension(t *testing.T) {
	t.Setenv("BUILDX_BUILDER", "")
	e := Apt([]string{"cowsay"})
	if args := e.BuildArgs("emu:latest", "sha256:base"); args[len(args)-1] != "-" {
		t.Errorf("build context %q, want stdin", args[len(args)-1])
	}
	const baseJS = `{"Id":"sha256:base","Config":{"Entrypoint":["/e"],"User":"agent"},"RootFS":{"Layers":["l1"]}}`
	built := `{"Id":"sha256:x","Config":{"Labels":{"emu.image":"` + string(e.Name) + `","emu.base":"sha256:base","emu.def":"` + e.Def +
		`"},"Entrypoint":["/e"],"User":"agent"},"RootFS":{"Layers":["l1","l2"]}}`
	set, _ := fakeDocker(t)
	set(map[string]string{"emu:latest": baseJS, e.Name.StagingTag(): built, e.Name.Tag(): built}, "0")
	if err := e.Build(t.TempDir(), "emu:latest", "sha256:base", os.Stderr); err != nil {
		t.Error(err)
	}
	if s := (Images{}).Check(t.Context(), t.TempDir(), e.Name, "emu:latest"); s != Current {
		t.Errorf("state %q", s.Reason())
	}
}

func TestStaleApt(t *testing.T) {
	t.Setenv("EMU_INSTANCE", "")
	keep, old := Apt([]string{"cowsay"}).Name, Apt([]string{"fortune-mod"}).Name
	tags := []string{keep.Tag(), old.Tag(), "emu-web-test:latest", old.StagingTag(), "emu:latest", "emu-it." + old.Tag()}
	if got := StaleApt(tags, []string{"web-test", string(keep)}); !slices.Equal(got, []string{old.Tag()}) {
		t.Errorf("StaleApt = %q, want %q", got, old.Tag())
	}
}
