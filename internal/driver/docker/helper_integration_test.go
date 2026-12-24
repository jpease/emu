//go:build integration

package docker

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/testinstance"
)

// A clean filter the session configured in the clone that never returns must not hold `emu import` (here, its
// export helper) past the helper bound, and no container may be left running afterwards.
func TestHelperHangingCleanFilterIsStopped(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	if r := run(t, repo, "run", "--timeout", "5m", "shell", "--", "bash", "-c", "echo w > work.txt"); r.rc != 0 {
		t.Fatalf("session failed (%d)\n%s", r.rc, r.out)
	}
	slug, err := repopkg.SlugOf(repopkg.Path{Root: repo})
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	plant := `cd /work/repo && git config filter.hang.clean 'sleep 3600' && echo '* filter=hang' > .gitattributes`
	args := helperArgs("-v", workspaceVolume(slug)+":/work", "-e", "HOME=/tmp")
	args = append(args, c.Image, "bash", "-c", plant)
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
		t.Fatalf("planting the filter: %v\n%s", err, out)
	}
	// Cleanups run last-first, so this runs before newRepo's `emu rm --force`, which would otherwise wait out its own
	// helpers' full 10-minute bound on the hanging filter.
	t.Cleanup(func() {
		unplant := helperArgs("-v", workspaceVolume(slug)+":/work", "-e", "HOME=/tmp")
		unplant = append(unplant, c.Image, "bash", "-c", `cd /work/repo && git config --unset filter.hang.clean; rm -f .gitattributes`)
		_ = exec.Command("docker", unplant...).Run()
	})
	old := helperTimeout
	helperTimeout = 20 * time.Second
	defer func() { helperTimeout = old }()
	job := importer.ExportJob{Repo: repo, Slug: slug, Out: t.TempDir(), Limit: 1 << 30}
	start := time.Now()
	err = containerExport(c, job)
	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("export = %v, want the helper-stopped error", err)
	}
	if d := time.Since(start); d > time.Minute {
		t.Errorf("export took %s, want about the 20s helper bound", d)
	}
	out, _ := exec.Command("docker", "ps", "-q", "--filter", "name=emu-helper-", "--filter", "label=emu.instance.name="+testinstance.Name).Output()
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("helper containers left running: %s", out)
	}
}
