package proxy

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/tool"
)

func TestRenderProxy(t *testing.T) {
	ps, _ := ParsePools("10.1.0.0/16", "10.2.0.0/16", "")
	got, err := RenderProxy(ProxyInputs{
		SquidTemplate: testTemplate,
		Pools:         ps,
		Vendors: map[tool.Tool]string{tool.ToolClaude: "claude.example\n", tool.ToolCodex: "codex.example\n",
			tool.ToolGemini: "gemini.example\n"},
		AllowDev:   "dev.example.com\n",
		AllowSwift: "swift.example.com\n",
		ExtraLLM:   []Host{"x.io", "x.io", "claude.example"},
		ExtraDev:   []Host{"y.io", "dev.example.com"},
		MCP:        []Host{"mcp.example.com", "mcp.example.com"},
		Credential: []Host{"api.github.com", "api.openai.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"allow-llm-claude.txt": "claude.example\n",
		"allow-llm-codex.txt":  "codex.example\n",
		"allow-llm-gemini.txt": "gemini.example\n",
		// allow_llm stays whole: a vendor host listed there reaches every session, not only the vendor's.
		"allow-llm-extra.txt": "# The owner's allow_llm hosts (policy.toml), served to every session; emu writes this file.\nx.io\nclaude.example\n",
		// A credential host is added once, and a provider's host is not repeated.
		"allow-keys.txt": "# The key forwarders' upstream hosts (internal/keyproxy) and the policy's [credential] hosts; emu writes this file.\napi.anthropic.com\napi.openai.com\ngenerativelanguage.googleapis.com\nchatgpt.com\napi.github.com\n",
		"allow-goproxy.txt": "# The Go module proxy's upstream hosts (internal/goproxy); emu writes this file.\nproxy.golang.org\nsum.golang.org\nstorage.googleapis.com\nregistry.npmjs.org\npypi.org\nfiles.pythonhosted.org\nindex.crates.io\nstatic.crates.io\nrepo.hex.pm\nbuilds.hex.pm\nstatic.rust-lang.org\nrepo.maven.apache.org\nplugins.gradle.org\nplugins-artifacts.gradle.org\nrubygems.org\napi.nuget.org\nregistry-1.docker.io\nauth.docker.io\nproduction.cloudflare.docker.com\nproduction.cloudfront.docker.com\n" +
			"docker-images-prod.6aa30f8b08e16409b46e0173d6de2f56.r2.cloudflarestorage.com\nghcr.io\npkg-containers.githubusercontent.com\ngithub.com\ncodeload.github.com\nraw.githubusercontent.com\nobjects.githubusercontent.com\nrelease-assets.githubusercontent.com\n" +
			"media.githubusercontent.com\ngithub-cloud.githubusercontent.com\ngithub-cloud.s3.amazonaws.com\n",
		"allow-dev.txt":   "dev.example.com\n\n" + extrasHeader + "y.io\n",
		"allow-swift.txt": "swift.example.com\n",
		"allow-mcp.txt":   "# The hosts of the [mcp_server] urls (policy.toml), served to the MCP gateways only; emu writes this file.\nmcp.example.com\n",
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s = %q, want %q", name, got[name], w)
		}
	}
	if len(got) != len(want)+1+len(VMSquidConfFiles) {
		t.Errorf("files %v", slices.Sorted(maps.Keys(got)))
	}
	for _, name := range append([]string{SquidConfFile}, VMSquidConfFiles...) {
		if !strings.Contains(got[name], "extra_llm_hosts") || !strings.Contains(got[name], "mcp_hosts") {
			t.Errorf("%s must serve the allow_llm and mcp lists", name)
		}
	}
	if _, err := RenderProxy(ProxyInputs{SquidTemplate: "no placeholders", Pools: ps}); err == nil {
		t.Error("a template without placeholders must fail")
	}
}

// The checkout's template and allowlists render with the default pools, every placeholder is filled, and compose.yaml
// mounts every rendered file where squid.conf reads it, but the configurations of the proxy VM's Squids, which its
// override mounts in squid.conf's place.
func TestRenderProxyShippedFiles(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	vendors := map[tool.Tool]string{}
	for _, vt := range vendorTools {
		vendors[vt] = read(filepath.Join("proxy", ClassOf(vt, false).ListFile()))
	}
	got, err := RenderProxy(ProxyInputs{
		SquidTemplate: read("proxy/squid.conf.in"), Pools: defaultTestPools(t), Vendors: vendors,
		AllowDev: read("proxy/allow-dev.txt"), AllowSwift: read("proxy/allow-swift.txt"),
	})
	if err != nil {
		t.Fatal(err)
	}
	conf := got["squid.conf"]
	if strings.Contains(conf, "@") {
		t.Error("squid.conf has an unfilled placeholder")
	}
	compose := read("compose.yaml")
	for name := range got {
		if slices.Contains(VMSquidConfFiles, name) {
			if mount := "${EMU_PROXY_DIR}/" + name + ":/etc/squid/squid.conf:ro"; !strings.Contains(VMComposeOverride("squid"), mount) ||
				strings.Contains(compose, name) {
				t.Errorf("%s must be mounted by the proxy VM's override alone (%s)", name, mount)
			}
			continue
		}
		mount := "${EMU_PROXY_DIR:-./proxy}/" + name + ":/etc/squid/" + name + ":ro"
		if !strings.Contains(compose, mount) {
			t.Errorf("compose.yaml does not mount %s (%s)", name, mount)
		}
		if name != "squid.conf" && !strings.Contains(conf, `"/etc/squid/`+name+`"`) && name != extraLLMFile && name != mcpFile {
			t.Errorf("squid.conf does not read %s", name)
		}
	}
}
