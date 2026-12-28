//go:build integration

package docker

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/tool"
)

// A login file at each tool's path in a HOME volume is found, and any session of the repo can read it: every session
// runs as the same user on the same HOME. The content is made up. A link at the path is no login.
func TestContainerHomeLogin(t *testing.T) {
	needDocker(t)
	slug := repopkg.SlugFor("/homelogin/" + t.Name())
	c := transcriptConfig(t)
	holds := func(rel string) bool {
		t.Helper()
		ok, err := HomeHolds(context.Background(), c, slug, rel)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	codex := tool.HomeLogin(tool.ToolCodex)
	if holds(codex) {
		t.Error("a login in a HOME that does not exist")
	}
	homeWith(t, slug, "mkdir -p .codex && ln -s /emu-login/codex-auth.json "+codex)
	if holds(codex) {
		t.Error("an earlier session's link counts as a login")
	}
	inHome(t, slug, "rm "+codex)
	for _, tl := range []tool.Tool{tool.ToolClaude, tool.ToolCodex, tool.ToolGemini} {
		rel := tool.HomeLogin(tl)
		if holds(rel) {
			t.Errorf("%s: a login before one is made", tl)
		}
		inHome(t, slug, "umask 077 && mkdir -p $(dirname "+rel+") && echo made-up >"+rel)
		if !holds(rel) {
			t.Errorf("%s: the login at %s is not found", tl, rel)
		}
		args := append(helperArgs("-v", homeVolume(slug)+":/home/agent:ro"), testinstance.Image, "cat", "/home/agent/"+rel)
		if out, err := exec.Command("docker", args...).Output(); err != nil || strings.TrimSpace(string(out)) != "made-up" {
			t.Errorf("%s: another container of the repo's HOME reads %q, %v", tl, out, err)
		}
	}
}
