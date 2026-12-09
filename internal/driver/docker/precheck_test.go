package docker

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// A container session with an import pre-check mounts the staged directory read-only outside both volumes and names
// the helper in EMU_PRECHECK; one without gets neither.
func TestPlanContainerPrecheck(t *testing.T) {
	slug := repo.SlugFor("/r/s")
	o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetLLM, Timeout: sys.Timeout(time.Hour)}
	h := containerHost{term: "xterm", pid: 7, now: time.Unix(1795000000, 0), precheck: "/tmp/emu/precheck-7.x"}
	p, err := planContainer(&o, slug, "img", h)
	if err != nil {
		t.Fatal(err)
	}
	image := slices.Index(p.args, "img")
	mount := slices.Index(p.args, "/tmp/emu/precheck-7.x:/emu-precheck:ro")
	if mount < 1 || p.args[mount-1] != "-v" || mount > image {
		t.Errorf("no read-only pre-check mount before the image: %q", p.args)
	}
	if env := slices.Index(p.args, "EMU_PRECHECK=/emu-precheck/emu-precheck"); env < 1 || p.args[env-1] != "-e" || env > image {
		t.Errorf("EMU_PRECHECK not set: %q", p.args)
	}
	if strings.HasPrefix(containerPrecheck, "/work") || strings.HasPrefix(containerPrecheck, "/home/agent") {
		t.Errorf("pre-check at %s lies in a volume", containerPrecheck)
	}

	h.precheck = ""
	if p, err = planContainer(&o, slug, "img", h); err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(p.args, " "); strings.Contains(joined, "precheck") || strings.Contains(joined, "PRECHECK") {
		t.Errorf("a session without a pre-check gets one: %s", joined)
	}
}
