package docker

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

const fakeCredential = "github_pat_FAKEFAKEFAKE"

func testCredential() driver.Credential {
	return driver.Credential{Credential: keyproxy.Credential{Name: "github", Host: "api.github.com", Header: "Authorization",
		Scheme: "Bearer ", Paths: []string{"/repos/jpease/"}, Value: fakeCredential}, Source: "EMU_GITHUB_READ_TOKEN",
		URLEnv: []string{"GITHUB_API_URL"}, TokenEnv: []string{"GH_TOKEN"}}
}

// A shell session with a host credential and no provider key gets a forwarder holding the credential alone: the
// session sees its base URL and the placeholder, the value travels only on the forwarder's stdin.
func TestPlanContainerCredentialOnly(t *testing.T) {
	o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "2", Net: proxy.NetDev, Timeout: sys.Timeout(time.Hour)}
	h := containerHost{creds: []driver.Credential{testCredential()}, keyImage: "emu-keyproxy:0123", term: "xterm", pid: 7,
		now: time.Unix(1795000000, 0)}
	p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", h)
	if err != nil {
		t.Fatal(err)
	}
	if p.keys == nil || len(p.keys.keys) != 0 || len(p.keys.creds) != 1 {
		t.Fatalf("keys = %+v", p.keys)
	}
	for _, s := range [][]string{p.args, p.keys.args, p.env} {
		if strings.Contains(strings.Join(s, " "), "FAKE") {
			t.Errorf("credential value in %q", s)
		}
	}
	i := slices.Index(p.keys.args, "--credential")
	if i < 0 || slices.Contains(p.keys.args, "--provider") {
		t.Fatalf("forwarder args %q", p.keys.args)
	}
	if c, err := keyproxy.ParseCredential(p.keys.args[i+1]); err != nil || c.Host != "api.github.com" {
		t.Errorf("--credential %q: %+v, %v", p.keys.args[i+1], c, err)
	}
	if got := p.keys.keys.Stdin() + driver.CredentialStdin(p.keys.creds); got != fakeCredential+"\n" {
		t.Errorf("stdin %q", got)
	}
	env := envValues(p.args)
	url := "http://" + p.keys.name + ":8080/cred/github"
	if v := env["GITHUB_API_URL"]; !slices.Equal(v, []string{url}) {
		t.Errorf("GITHUB_API_URL = %q, want %s", v, url)
	}
	if v := env["GH_TOKEN"]; !slices.Equal(v, []string{tool.PlaceholderKey}) {
		t.Errorf("GH_TOKEN = %q", v)
	}
	if p.class != proxy.ClassFor(tool.ToolShell, nil) {
		t.Errorf("class %v: a credential must not change the session's egress class", p.class)
	}
	if !strings.Contains(p.banner, "credentials github (api.github.com) held by "+p.keys.name+", read-only") {
		t.Errorf("banner %q", p.banner)
	}
}

// A git credential reaches the session as git settings alone: no variable of its own, and the token only on the
// forwarder's stdin.
func TestPlanContainerGitCredential(t *testing.T) {
	c := driver.Credential{Credential: keyproxy.Credential{Name: "private", Kind: keyproxy.KindGit, User: keyproxy.GitUser,
		Host: "github.com", Paths: []string{"/jpease/private"}, Value: fakeCredential}, Source: "EMU_GIT_TOKEN"}
	o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "2", Net: proxy.NetDev, Timeout: sys.Timeout(time.Hour)}
	p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", containerHost{creds: []driver.Credential{c}, keyImage: "emu-keyproxy:0123",
		term: "xterm", pid: 7, now: time.Unix(1795000000, 0)})
	if err != nil {
		t.Fatal(err)
	}
	base := "url.http://" + p.keys.name + ":8080/cred/private/jpease/private.insteadOf"
	env := envValues(p.args)
	if !slices.Equal(env["GIT_CONFIG_KEY_2"], []string{base}) || !slices.Equal(env["GIT_CONFIG_VALUE_2"], []string{"https://github.com/jpease/private"}) {
		t.Errorf("git settings %q = %q", env["GIT_CONFIG_KEY_2"], env["GIT_CONFIG_VALUE_2"])
	}
	for _, s := range [][]string{p.args, p.keys.args, p.env} {
		if strings.Contains(strings.Join(s, " "), "FAKE") {
			t.Errorf("credential value in %q", s)
		}
	}
	if !strings.Contains(strings.Join(env["NO_PROXY"], ""), p.keys.name) {
		t.Errorf("NO_PROXY %q leaves the forwarder to the web proxy", env["NO_PROXY"])
	}
}

// A dev session of a repo whose policy table has no credentials key gets no forwarder, no variable and no banner line
// for a declared credential.
func TestPlanContainerUnlistedCredential(t *testing.T) {
	p, err := policy.ParsePolicy("p.toml", "[credential.github]\nhost = \"api.github.com\"\nsource = \"EMU_GITHUB_READ_TOKEN\"\n"+
		"paths = [\"/repos/jpease/\"]\nurl_env = [\"GITHUB_API_URL\"]\ntoken_env = [\"GH_TOKEN\"]\n[repo.\"/listed\"]\ncredentials = [\"github\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	for root, held := range map[string]bool{"/listed": true, "/r/s": false} {
		o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "2", Net: proxy.NetDev, Timeout: sys.Timeout(time.Hour)}
		p.Apply(&o, root, driver.Defaults{})
		h := containerHost{creds: driver.SessionCredentials(&o), keyImage: "emu-keyproxy:0123", term: "xterm", pid: 7, now: time.Unix(1795000000, 0)}
		plan, err := planContainer(&o, repo.SlugFor(root), "img", h)
		if err != nil {
			t.Fatal(err)
		}
		env := envValues(plan.args)
		if got := len(env["GITHUB_API_URL"])+len(env["GH_TOKEN"]) > 0; got != held {
			t.Errorf("%s: credential variables in the session = %v, want %v", root, got, held)
		}
		if got := strings.Contains(plan.banner, "credentials"); got != held {
			t.Errorf("%s: banner names a credential = %v, want %v: %q", root, got, held, plan.banner)
		}
		if got := plan.keys != nil; got != held {
			t.Errorf("%s: forwarder planned = %v, want %v", root, got, held)
		}
	}
}

// Credentials reach --net dev sessions only.
func TestSessionCredentialsDevOnly(t *testing.T) {
	o := driver.RunOptions{Net: proxy.NetLLM, Credentials: []driver.Credential{testCredential()}}
	if got := driver.SessionCredentials(&o); got != nil {
		t.Errorf("llm session got %+v", got)
	}
	o.Net = proxy.NetDev
	if got := driver.SessionCredentials(&o); len(got) != 1 {
		t.Errorf("dev session got %+v", got)
	}
}
