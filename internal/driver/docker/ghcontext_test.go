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

// The staged GitHub context is a read-only bind outside both volumes: export and the status probe mount only the
// volumes, so it can never be committed, exported or imported, and the session cannot write the host's copy.
func TestPlanContainerMountsGitHubContextReadOnly(t *testing.T) {
	slug := repo.SlugFor("/r/s")
	o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetLLM, Timeout: sys.Timeout(time.Hour)}
	h := containerHost{term: "xterm", pid: 7, now: time.Unix(1795000000, 0), ghContext: "/tmp/emu/ghctx-7.x"}
	p, err := planContainer(&o, slug, "img", h)
	if err != nil {
		t.Fatal(err)
	}
	image := slices.Index(p.args, "img")
	mount := slices.Index(p.args, "/tmp/emu/ghctx-7.x:/emu-context:ro")
	if mount < 1 || p.args[mount-1] != "-v" || mount > image {
		t.Errorf("no read-only context mount before the image: %q", p.args)
	}
	if !slices.Contains(p.args[:image], "EMU_CONTEXT=/emu-context") {
		t.Errorf("EMU_CONTEXT not set: %q", p.args)
	}
	for _, a := range p.args {
		if strings.Contains(a, ":/emu-context") && (strings.Contains(a, "/work") || strings.Contains(a, "/home/agent")) {
			t.Errorf("context mounted inside a volume: %q", a)
		}
	}
	h.ghContext = ""
	p, err = planContainer(&o, slug, "img", h)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(p.args, " "), "emu-context") {
		t.Errorf("a run without --issue mounts context: %q", p.args)
	}
}

func TestOutboxArgsReadHomeReadOnlyWithoutNetwork(t *testing.T) {
	a := outboxArgs("emu-home-x", "img")
	joined := strings.Join(a, " ")
	for _, want := range []string{"--network none", "--cap-drop ALL", "--read-only", "--user 1000:1000", "-v emu-home-x:/h:ro img bash -c"} {
		if !strings.Contains(joined, want) {
			t.Errorf("outbox container lacks %q: %q", want, a)
		}
	}
	if !strings.Contains(outboxScript, "d=/h/emu-outbox\n") || !strings.Contains(outboxScript, "-size -65537c") {
		t.Errorf("outbox script reads the wrong place or size:\n%s", outboxScript)
	}
}

func TestHandoffArgsReadHomeReadOnlyWithoutNetwork(t *testing.T) {
	joined := strings.Join(handoffArgs("emu-home-x", "img"), " ")
	for _, want := range []string{"--network none", "--cap-drop ALL", "--read-only", "--user 1000:1000", "--entrypoint ", "-v emu-home-x:/h:ro img bash -c"} {
		if !strings.Contains(joined, want) {
			t.Errorf("handoff container lacks %q: %q", want, joined)
		}
	}
	if !strings.Contains(handoffScript, "-name 'emu-handoff.md'") || !strings.Contains(handoffScript, "head -c 16385 ") {
		t.Errorf("handoff script reads the wrong file or size:\n%s", handoffScript)
	}
}

func TestHomeHoldsArgsReadHomeReadOnlyWithoutNetwork(t *testing.T) {
	joined := strings.Join(homeHoldsArgs("emu-home-x", "img", ".codex/auth.json"), " ")
	for _, want := range []string{"--network none", "--cap-drop ALL", "--read-only", "--user 1000:1000", "-v emu-home-x:/h:ro img bash -c"} {
		if !strings.Contains(joined, want) {
			t.Errorf("home check container lacks %q: %q", want, joined)
		}
	}
	if !strings.HasSuffix(joined, " emu /h/.codex/auth.json") {
		t.Errorf("home check looks elsewhere: %q", joined)
	}
}
