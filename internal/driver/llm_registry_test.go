package driver

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/proxy"
)

// With llm_registry an llm session gets the registry proxy's settings, Hex's and rustup's mirrors included, and
// GOPROXY without direct: it has no GitHub to fall back to. Its git maps uv.lock back as a dev session's does. Without
// the key it gets none, and on dev the key changes nothing.
func TestLLMRegistryEnv(t *testing.T) {
	const url = "http://emu-goproxy:3150"
	llm := &RunOptions{Net: proxy.NetLLM, LLMRegistry: true}
	env := RegistryEnv(llm, url)
	for _, want := range []string{"GOPROXY=" + url, "npm_config_registry=" + url + "/npm/", "UV_DEFAULT_INDEX=" + url + "/pypi/simple/",
		"HEX_MIRROR=" + url + "/hex", "EMU_REGISTRY_URL=" + url, "RUSTUP_DIST_SERVER=" + url + "/rustup"} {
		if !slices.Contains(env, want) {
			t.Errorf("llm with the key lacks %q: %q", want, env)
		}
	}
	if git := GitConfigEnv(llm, url, "/hooks", nil, ""); !slices.Contains(git, "GIT_CONFIG_VALUE_0="+RegistryAttributes) {
		t.Errorf("no uv.lock filter on llm with the key: %q", git)
	}
	if all := strings.Join(append(env, GitConfigEnv(llm, url, "/hooks", nil, "")...), " "); strings.Contains(all, "/github/") {
		t.Errorf("llm with the key names the GitHub route, which refuses it: %s", all)
	}
	own := RegistryEnv(&RunOptions{Net: proxy.NetLLM, LLMRegistry: true, Env: map[string]string{"GOPROXY": "off"}}, url)
	if slices.ContainsFunc(own, func(kv string) bool { return strings.HasPrefix(kv, "GOPROXY=") }) {
		t.Errorf("GOPROXY replaces the policy env's: %q", own)
	}
	if off := &(RunOptions{Net: proxy.NetLLM}); RegistryEnv(off, url) != nil || GitConfigEnv(off, url, "/hooks", nil, "") != nil || off.HasRegistry() {
		t.Error("an llm session without the key has registry settings")
	}
	dev, both := &RunOptions{Net: proxy.NetDev}, &RunOptions{Net: proxy.NetDev, LLMRegistry: true}
	if !slices.Equal(RegistryEnv(dev, url), RegistryEnv(both, url)) || !dev.HasRegistry() {
		t.Error("the key changes a dev session's settings")
	}
}

// The start banner names the channel the key opens, on llm alone.
func TestRegistryBanner(t *testing.T) {
	if b := RegistryBanner(proxy.NetLLM, true); !strings.Contains(b, "llm_registry") || !strings.Contains(b, "names and versions") {
		t.Errorf("banner %q", b)
	}
	if RegistryBanner(proxy.NetLLM, false) != "" || RegistryBanner(proxy.NetDev, true) != "" {
		t.Error("a session whose egress the key does not widen has the line")
	}
}
