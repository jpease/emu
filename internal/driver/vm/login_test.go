package vm

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/tool"
)

func (r *rig) runCodexWithLogin(dir string) (int, error) {
	o := r.opts()
	o.Tool = tool.ToolCodex
	r.labels[macLayout.loginInstall()] = "install login"
	r.labels[macLayout.loginLinkCommand(string(tool.ToolCodex))] = "link login"
	return r.d.Run(context.Background(), r.idle(), driver.Session{Opts: o, Slug: r.slug, Login: dir})
}

// The staged login goes in as one tar holding exactly the staged files (never the host's store), installed by root
// through the guest admin at macLayout.login after home.tar, then linked into the agent's HOME before the tool starts.
func TestLoginInstalledThenLinked(t *testing.T) {
	r := newRig(t)
	r.seed()
	staged := map[string]string{"codex-auth.json": `{"auth_mode":"chatgptAuthTokens"}` + "\n"}
	if rc, err := r.runCodexWithLogin(r.stageContext(staged)); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v", rc, err)
	}
	if got := r.log(); !inOrder(got, []string{"ssh seed", "ssh install login", "ssh link login", "ssh receive env", "start ssh tool"}) {
		t.Errorf("session events %q; want the login installed and linked after the workspace, before the tool", got)
	}
	if u := r.users["install login"]; u != "admin" {
		t.Errorf("login installed as %q; want the guest admin", u)
	}
	files, modes := tarFiles(t, []byte(r.stdins["install login"]))
	if !maps.Equal(files, staged) {
		t.Errorf("login tar %q; want only the staged files %q", files, staged)
	}
	for n, m := range modes {
		if m != 0o444 {
			t.Errorf("%s mode %o in the tar; want 0444", n, m)
		}
	}
	for _, c := range r.remotes {
		if strings.Contains(c, "logins/") || strings.Contains(c, "credential.json") {
			t.Errorf("a guest command names the host's store: %s", c)
		}
	}
	link := macLayout.loginLinkCommand(string(tool.ToolCodex))
	if !strings.Contains(link, macLayout.login) || !strings.Contains(link, ".codex/auth.json=codex-auth.json") {
		t.Errorf("link step %q", link)
	}
}

// Without a staged login the link step still runs (removing a link home.tar kept from an earlier session) and nothing
// is installed; a tool without a shared login gets neither.
func TestLoginLinkWithoutStaged(t *testing.T) {
	r := newRig(t)
	r.seed()
	if rc, err := r.runCodexWithLogin(""); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v", rc, err)
	}
	if got := r.log(); slices.Contains(got, "ssh install login") || !slices.Contains(got, "ssh link login") {
		t.Errorf("session events %q", got)
	}
	if macLayout.loginLinkCommand(string(tool.ToolClaude)) != "" {
		t.Error("claude has a login link step")
	}
}

// macLayout.login lies outside what the store keeps: home.tar and repo.tar never hold the token.
func TestLoginOutsideHomeAndRepoTars(t *testing.T) {
	for _, dir := range []string{macLayout.home, macLayout.work, macLayout.repo, macLayout.emu} {
		if strings.HasPrefix(macLayout.login, dir+"/") {
			t.Errorf("%s lies in %s", macLayout.login, dir)
		}
	}
	for name, c := range map[string]string{"home.tar": builtinHomeTar, "repo.tar": macLayout.repoTarCommand()} {
		if strings.Contains(c, macLayout.login) {
			t.Errorf("%s command names the login: %s", name, c)
		}
	}
}
