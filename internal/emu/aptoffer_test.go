package emu

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// An attended run whose route lacks the image of the repo's apt list names the packages and offers the build. A no, a
// run that cannot ask, one that has the image and one with an extension of the owner's build nothing.
func TestAptOffer(t *testing.T) {
	apt := imageext.Apt([]string{"cowsay"}).Name
	for _, tc := range []struct {
		name        string
		image       imageext.Name
		answer      string
		tty, has    bool
		built, asks bool
	}{
		{"yes", apt, "y\n", true, false, true, true},
		{"no", apt, "\n", true, false, false, true},
		{"no terminal", apt, "y\n", false, false, false, false},
		{"image there", apt, "y\n", true, true, false, false},
		{"own extension", "web-test", "y\n", true, false, false, false},
	} {
		var out bytes.Buffer
		built := false
		con := answering(tc.answer, &out)
		con.TTY = tc.tty
		a := aptOffer{con: con, has: func(context.Context) bool { return tc.has },
			build: func(context.Context) error { built = true; return nil }}
		if err := a.run(t.Context(), tc.image, []string{"cowsay"}); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if built != tc.built || strings.Contains(out.String(), "cowsay") != tc.asks || (out.Len() > 0) != tc.asks {
			t.Errorf("%s: built %v, said %q", tc.name, built, &out)
		}
	}
	fail := aptOffer{con: answering("y\n", &bytes.Buffer{}), has: func(context.Context) bool { return false },
		build: func(context.Context) error { return errors.New("no such package") }}
	if err := fail.run(t.Context(), apt, []string{"cowsay"}); err == nil || !strings.Contains(err.Error(), "no such package") {
		t.Errorf("a failed build: %v; the session must not start", err)
	}
}

// emu run makes the offer with the repo's own list, before it takes the workspace; an unattended run does not.
func TestAttendedRunOffersAptBuild(t *testing.T) {
	dir, err := filepath.EvalSymlinks(commitRepo(t, "a.go").Root) // a [repo] table names the resolved root
	if err != nil {
		t.Fatal(err)
	}
	root := repo.Path{Root: dir}
	slug, _ := repo.SlugOf(root)
	oldNeed, oldDrivers, oldCheck, oldOffer := needDocker, hostDrivers, cliCheck, offerApt
	t.Cleanup(func() { needDocker, hostDrivers, cliCheck, offerApt = oldNeed, oldDrivers, oldCheck, oldOffer })
	needDocker = func(context.Context) error { return nil }
	b := stopAtDoctor{withDefaults{&fakeBackend{kind: workspace.KindContainer}}}
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: b} }
	cliCheck = func(context.Context, *config.Config, driver.Driver, *driver.RunOptions, repo.Path) error { return nil }
	var offered imageext.Name
	offerApt = func(_ context.Context, _ *config.Config, _ workspace.Kind, _ string, n imageext.Name) error {
		offered = n
		return errStopRun
	}
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), HostStateDir: t.TempDir()}
	text := "home_seed = []\n[repo." + strconv.Quote(root.String()) + "]\napt = [\"cowsay\"]\n"
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	want := imageext.Apt([]string{"cowsay"}).Name
	if _, _, err := runIn(t.Context(), c, &driver.RunOptions{Tool: tool.ToolClaude}, root, slug, noLand); !errors.Is(err, errStopRun) || offered != want {
		t.Errorf("attended: offered %q, %v; want %q", offered, err, want)
	}
	offered = ""
	if _, _, err := runIn(t.Context(), c, &driver.RunOptions{Tool: tool.ToolClaude}, root, slug, nil); err == nil || offered != "" {
		t.Errorf("unattended: offered %q, %v", offered, err)
	}
}

// Unattended, a container session without the image is refused with the command that builds it.
func TestSessionWithoutItsAptImageNamesTheBuild(t *testing.T) {
	n := imageext.Apt([]string{"cowsay"}).Name
	err := imageext.Missing.Err(n)
	if err == nil || sys.RefusalOf(err.Error()).Try != "emu build "+string(n) || !strings.Contains(err.Error(), "apt") {
		t.Errorf("refusal: %v", err)
	}
}
