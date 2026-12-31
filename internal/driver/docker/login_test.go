package docker

import (
	"github.com/jpease/emu/internal/guide"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/wsscript"
)

// codexLinked is a codex session's command: the link step, then cmd.
func codexLinked(cmd ...string) []string {
	return append([]string{"bash", "-c", wsscript.LoginLinkScript, "emu", "/emu-login", ".codex/auth.json=codex-auth.json", "--"}, cmd...)
}

// A codex session mounts the staged directory read-only at /emu-login and nothing else of the login: the store
// ($EMU_STATE/logins) never appears in its arguments. Another tool's session gets neither the mount nor the step.
func TestPlanContainerLogin(t *testing.T) {
	slug := repo.SlugFor("/r/s")
	const staged, store = "/tmp/emu/login-7.abc", "/state/logins/codex"
	h := containerHost{term: "screen", pid: 7, now: time.Unix(1795000000, 0), login: staged}
	o := driver.RunOptions{Tool: tool.ToolCodex, CPUs: "2", Net: proxy.NetLLM, Timeout: sys.Timeout(time.Hour)}
	p, err := planContainer(&o, slug, "img", h)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(p.args, " ")
	if i := slices.Index(p.args, staged+":/emu-login:ro"); i < 1 || p.args[i-1] != "-v" {
		t.Errorf("no read-only mount of the staged directory in %q", p.args)
	}
	if strings.Contains(all, "logins") || strings.Contains(all, store) || strings.Count(all, staged) != 1 {
		t.Errorf("the store or a second mount in %q", p.args)
	}
	i := slices.Index(p.args, "img")
	if got, want := p.args[i+1:], codexLinked("codex", "--no-daemon", "-c", "developer_instructions="+strconv.Quote(guide.Prompt+guide.CodexNoSandbox)); !slices.Equal(got, want) {
		t.Errorf("command %q, want %q", got, want)
	}

	o.Tool = tool.ToolClaude
	if p, err = planContainer(&o, slug, "img", h); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(p.args, " "), "/emu-login") {
		t.Errorf("a claude session got the codex login: %q", p.args)
	}
}

// A sibling copy never lands on the login's mount point.
func TestSiblingRefusesLoginDir(t *testing.T) {
	if containerRefusal("/emu-login/x") == "" {
		t.Error("a sibling may land in /emu-login")
	}
}
