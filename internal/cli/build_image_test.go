package cli

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

func TestParseBuildCommand(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want buildCommand
	}{
		{[]string{"build"}, buildCommand{}},
		{[]string{"build", "refresh"}, buildCommand{refresh: true}},
		{[]string{"build", "all"}, buildCommand{all: true}},
		{[]string{"build", "base"}, buildCommand{base: true}},
		{[]string{"build", "--local", "refresh"}, buildCommand{refresh: true, local: true}},
		{[]string{"build", "all", "--local"}, buildCommand{all: true, local: true}},
		{[]string{"build", "--local", "base", "web-test"}, buildCommand{base: true, local: true, names: []string{"web-test"}}},
		{[]string{"build", "--print", "web-test"}, buildCommand{print: true, names: []string{"web-test"}}},
		{[]string{"build", "web-test", "base", "audio-rust"}, buildCommand{base: true, names: []string{"web-test", "audio-rust"}}},
	} {
		got, err := ParseCommand(tc.args)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q = %#v, %v; want %#v", tc.args, got, err, tc.want)
		}
	}
	// A name that is not a valid extension name never reaches the config directory or docker; all and refresh pick
	// their own targets, so naming another beside them is ambiguous.
	for _, args := range [][]string{
		{"build", "../x"}, {"build", "Web"}, {"build", "keyproxy"}, {"build", "mcpgw"},
		{"build", "all", "web-test"}, {"build", "refresh", "base"}, {"build", "all", "refresh"},
		{"build", "web-test", "web-test"}, {"build", "base", "base"},
		// --local builds the base image, so it needs a target that makes one; it is given once.
		{"build", "--local"}, {"build", "--local", "web-test"}, {"build", "--local", "--local", "base"},
		{"build", "--print"}, {"build", "--print", "base"}, {"build", "--print", "web-test", "audio-rust"}, {"build", "--print", "--local", "web-test"},
	} {
		_, err := ParseCommand(args)
		var ue sys.UsageError
		if !errors.As(err, &ue) || ue.Help || ue.Usage != briefUsage([]string{"build"}, buildUsage) {
			t.Errorf("%q: %v; want a usage error with build's brief usage", args, err)
		}
	}
}

// Bare emu build builds nothing: it fails before Docker with build's brief usage and names the extensions defined here.
func TestBuildWithoutTargetNamesTheTargets(t *testing.T) {
	cfg := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cfg, imageext.DirName, "web-test"), 0o700); err != nil {
		t.Fatal(err)
	}
	err := buildCommand{}.Exec(&config.Config{ConfigDir: cfg})
	var ue sys.UsageError
	if !errors.As(err, &ue) || ue.Usage != briefUsage([]string{"build"}, buildUsage) || !strings.Contains(ue.Msg, "refresh, all, base") || !strings.Contains(ue.Msg, "web-test") {
		t.Errorf("bare build: %#v; want a usage error naming the targets and web-test", err)
	}
}

// refresh rebuilds only what emu built before and is now out of date; an extension never built, one whose image emu
// did not build, an up-to-date one and a directory that is no extension's name are left alone.
func TestOutdatedPicksOnlyBuiltAndOutOfDate(t *testing.T) {
	states := map[imageext.Name]imageext.State{
		"current": imageext.Current, "missing": imageext.Missing, "foreign": imageext.Foreign,
		"stale": imageext.Stale, "edited": imageext.Edited,
	}
	got := outdated([]string{"Bad", "current", "edited", "foreign", "missing", "stale"}, func(n imageext.Name) imageext.State {
		return states[n]
	})
	if want := []string{"edited", "stale"}; !slices.Equal(got, want) {
		t.Errorf("outdated = %q, want %q", got, want)
	}
}

// Extensions build in turn: a bad name or a failed build does not stop the rest, and the error names exactly the ones
// that failed.
func TestBuildEachContinuesPastFailures(t *testing.T) {
	var built []imageext.Name
	err := buildEach([]string{"Bad", "audio-rust", "shell-prompt", "web-test"}, func(n imageext.Name) error {
		built = append(built, n)
		if n == "audio-rust" {
			return errors.New("docker build failed")
		}
		return nil
	})
	if want := []imageext.Name{"audio-rust", "shell-prompt", "web-test"}; !slices.Equal(built, want) {
		t.Errorf("built %q, want %q", built, want)
	}
	if err == nil || !strings.HasSuffix(err.Error(), ": Bad, audio-rust") {
		t.Errorf("error %v; want it to name Bad and audio-rust only", err)
	}
	if err := buildEach(nil, func(imageext.Name) error { t.Fatal("built with no names"); return nil }); err != nil {
		t.Errorf("no extensions: %v", err)
	}
}

// emu build --print shows what an apt list's image is built from. A bad package name in the policy stops emu build
// before anything is built or Docker is asked.
func TestBuildReadsAptLists(t *testing.T) {
	c := &config.Config{ConfigDir: t.TempDir()}
	write := func(list string) {
		text := "[repo.'" + t.TempDir() + "']\napt = " + list + "\n"
		if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`["cowsay"]`)
	e := imageext.Apt([]string{"cowsay"})
	var out strings.Builder
	if err := (buildCommand{print: true, names: []string{string(e.Name)}}).printExtension(c, &out); err != nil || out.String() != e.Dockerfile {
		t.Errorf("--print: %v\n%s", err, &out)
	}
	write(`["cowsay", "-y"]`)
	for _, o := range []buildCommand{{all: true}, {refresh: true}, {names: []string{string(e.Name)}}} {
		if err := o.Exec(c); err == nil || !strings.Contains(err.Error(), "not a Debian package name") {
			t.Errorf("%+v: %v", o, err)
		}
	}
}
