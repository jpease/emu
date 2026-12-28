package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/tool"
)

func TestSessionEnv(t *testing.T) {
	o := &RunOptions{Tool: tool.ToolCodex, Net: proxy.NetLLM, Env: map[string]string{"Z": "1", "A": "x y"}}
	got := SessionEnv(o, RouteVM, "8", 17179869184)
	want := []string{"A=x y", "Z=1", "EMU_SESSION=1", "EMU_TOOL=codex", "EMU_NET=llm", "EMU_CPUS=8",
		"EMU_MEM_BYTES=17179869184", "EMU_ROUTE=vm", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"}
	if !slices.Equal(got, want) {
		t.Errorf("SessionEnv %q, want %q", got, want)
	}
}

// The host's COLORTERM reaches a session of either route when it names true colour, unless the repo's policy env sets
// its own.
func TestSessionEnvColorTerm(t *testing.T) {
	for _, tc := range []struct{ host, policy, want string }{
		{"truecolor", "", "COLORTERM=truecolor"},
		{"24bit", "", "COLORTERM=24bit"},
		{"", "", ""},
		{"yes", "", ""},
		{"truecolor\nEVIL=1", "", ""},
		{"truecolor", "24bit", "COLORTERM=24bit"},
	} {
		o := &RunOptions{Tool: tool.ToolClaude, Net: proxy.NetLLM, ColorTerm: HostColorTerm(tc.host)}
		if tc.policy != "" {
			o.Env = map[string]string{"COLORTERM": tc.policy}
		}
		for _, route := range []string{RouteContainer, RouteVM} {
			var got []string
			for _, kv := range SessionEnv(o, route, "4", 1) {
				if strings.HasPrefix(kv, "COLORTERM=") {
					got = append(got, kv)
				}
			}
			if strings.Join(got, " ") != tc.want {
				t.Errorf("host %q, policy %q, %s: %q, want %q", tc.host, tc.policy, route, got, tc.want)
			}
		}
	}
}

// emu-verify's command gets the import gate's registry settings (VerifyRegistryEnv), with GOPROXY's direct dropped, on
// either profile. It loses the session's git and GitHub settings, and its web proxy variables unless the repo sets verify_allow. A setting the repo's
// policy env names is left to it, as at the gate.
func TestSessionVerifyEnv(t *testing.T) {
	const url = "http://emu-goproxy:3150"
	unset := []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", "NO_PROXY", "no_proxy", "NODE_USE_ENV_PROXY"}
	gate := VerifyRegistryEnv(nil, url)
	if gate[0] != "GOPROXY="+url+",direct" {
		t.Fatalf("the gate's settings start with %q", gate[0])
	}
	registry := slices.Concat([]string{"GIT_CONFIG_COUNT", "EMU_GITHUB_URL", "CARGO_NET_GIT_FETCH_WITH_CLI", "UV_PYTHON_INSTALL_MIRROR", "MISE_URL_REPLACEMENTS",
		"GOPROXY=" + url}, gate[1:])
	for _, n := range []proxy.NetProfile{proxy.NetDev, proxy.NetLLM} {
		if got, want := SessionVerifyEnv(&RunOptions{Net: n}, url), slices.Concat(unset, registry); !slices.Equal(got, want) {
			t.Errorf("%s: %q\nwant %q", n, got, want)
		}
		if got := SessionVerifyEnv(&RunOptions{Net: n, VerifyAllow: []proxy.Host{"cdn.example.com"}}, url); !slices.Equal(got, registry) {
			t.Errorf("%s with verify_allow: %q\nwant %q", n, got, registry)
		}
	}
	own := SessionVerifyEnv(&RunOptions{Net: proxy.NetDev, Env: map[string]string{"GOPROXY": "direct", "HEX_MIRROR": "https://hex.example.com"}}, url)
	for _, kv := range own {
		if strings.HasPrefix(kv, "GOPROXY") || strings.HasPrefix(kv, "HEX_MIRROR") {
			t.Errorf("%q replaces the policy env's", kv)
		}
	}
	if !slices.Contains(own, "RUSTUP_DIST_SERVER="+url+"/rustup") {
		t.Errorf("no rustup mirror beside the policy env: %q", own)
	}
}

// A dev session's git stages a uv.lock that uv wrote against the registry proxy and a private registry's credential as the lock
// their own URLs make: the
// image's attributes file and GitConfigEnv's clean filter, on both routes' proxy addresses.
func TestRegistryCleanFilterRestoresPyPIURLs(t *testing.T) {
	const lock = `source = { registry = "https://pypi.org/simple" }
sdist = { url = "https://files.pythonhosted.org/packages/5f/56/a-0.8.0.tar.gz", hash = "sha256:00" }
source = { registry = "https://py.example.com/simple/" }
sdist = { url = "https://py.example.com/files/b-1.0.tar.gz", hash = "sha256:01" }
`
	creds := []Credential{{Credential: keyproxy.Credential{Name: "wheels", Kind: keyproxy.KindPyPI, Host: "py.example.com", Paths: []string{"/"}}, Index: "/simple/"}}
	attrs, err := filepath.Abs(filepath.Join("..", "..", "image", "registry.gitattributes"))
	if err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"http://emu-goproxy:3150", "http://127.0.0.1:3131"} {
		dir := t.TempDir()
		env := os.Environ()
		for _, kv := range GitConfigEnv(&RunOptions{Net: proxy.NetDev}, url, "", creds, "http://s-keys:8080") {
			if kv == "GIT_CONFIG_VALUE_0="+RegistryAttributes {
				kv = "GIT_CONFIG_VALUE_0=" + attrs // the image's file, here from the source tree
			}
			env = append(env, kv)
		}
		session := strings.ReplaceAll(strings.ReplaceAll(lock, "https://pypi.org/simple", url+"/pypi/simple/"),
			"https://files.pythonhosted.org/", url+"/pypi/files/")
		session = strings.ReplaceAll(session, "https://py.example.com/", "http://s-keys:8080/cred/wheels/")
		if err := os.WriteFile(filepath.Join(dir, "uv.lock"), []byte(session), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-q"}, {"add", "uv.lock"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir, cmd.Env = dir, env
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		cmd := exec.Command("git", "show", ":uv.lock")
		cmd.Dir, cmd.Env = dir, env
		if got, err := cmd.Output(); err != nil || string(got) != lock {
			t.Errorf("%s: staged uv.lock %q, %v; want %q", url, got, err, lock)
		}
	}
}

// A Gemini session gets folder trust off on every route that builds its env here, after emu's own variables, and no
// other tool gets it.
func TestSessionEnvSandbox(t *testing.T) {
	for _, route := range []string{RouteContainer, RouteVM} {
		o := &RunOptions{Tool: tool.ToolGemini, Net: proxy.NetLLM}
		got := SessionEnv(o, route, "4", 1)
		want := "GEMINI_CLI_TRUST_WORKSPACE=true"
		if len(got) == 0 || got[len(got)-1] != want || !slices.Contains(got, "EMU_ROUTE="+route) {
			t.Errorf("%s gemini: SessionEnv %q, want it to end with %q", route, got, want)
		}
		for _, tl := range []tool.Tool{tool.ToolClaude, tool.ToolCodex, tool.ToolShell} {
			o.Tool = tl
			if got := SessionEnv(o, route, "4", 1); slices.Contains(got, want) {
				t.Errorf("%s %s: SessionEnv %q sets the Gemini variable", route, tl, got)
			}
		}
	}
}

// The record names what a refresh deletes, so a line emu would not have written is never trusted.
func TestPathRecord(t *testing.T) {
	f := filepath.Join(t.TempDir(), "rec", "slug")
	if got, err := ReadPathRecord(f); err != nil || got != nil {
		t.Fatalf("no record: %q, %v", got, err)
	}
	if err := WritePathRecord(f, []string{"AGENTS.md", ".claude"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("AGENTS.md\n../escape\n.git\n.claude\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadPathRecord(f); err != nil || !slices.Equal(got, []string{"AGENTS.md", ".claude"}) {
		t.Errorf("record %q, %v; want the invalid lines dropped", got, err)
	}
	if err := WritePathRecord(f, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Errorf("an empty record was kept: %v", err)
	}
	if err := WritePathRecord(f, nil); err != nil {
		t.Errorf("removing an absent record: %v", err)
	}
}

// A build VM passes the package managers' settings as build arguments, which an extension may declare without a
// default: imageext.PassedArgs names exactly those settings.
func TestImageExtPassedArgsAreTheRegistrySettings(t *testing.T) {
	var names []string
	for _, kv := range PackageEnv("http://127.0.0.1:3131") {
		name, _, _ := strings.Cut(kv, "=")
		names = append(names, name)
	}
	if !slices.Equal(names, imageext.PassedArgs) {
		t.Errorf("PackageEnv sets %v; imageext.PassedArgs = %v", names, imageext.PassedArgs)
	}
}

// An image extension may not set any variable a session sets itself: imageext's list covers reservedEnv, and
// every variable SessionEnv sets.
func TestImageExtOwnsEverySessionVariable(t *testing.T) {
	for _, n := range reservedEnv {
		if !imageext.OwnsEnv(n) {
			t.Errorf("imageext.OwnsEnv(%q) = false", n)
		}
	}
	for _, tl := range []tool.Tool{tool.ToolClaude, tool.ToolCodex, tool.ToolGemini, tool.ToolOmp} {
		for _, kv := range SessionEnv(&RunOptions{Tool: tl}, RouteContainer, "1", 1) {
			if name, _, _ := strings.Cut(kv, "="); !imageext.OwnsEnv(name) {
				t.Errorf("%s sets %q, which imageext.OwnsEnv does not cover", tl, name)
			}
		}
	}
}
