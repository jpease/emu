package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/keyproxy"
)

// provider_tools names the provider-side tools a repo's held-key forwarder lets through; it is repo-only, takes the
// fixed vocabulary alone, and emu policy show lists it.
func TestProviderToolsIsARepoKey(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\nprovider_tools = [\"web_fetch\", \"web_search\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	var o driver.RunOptions
	es := p.Apply(&o, "/r/app", driver.Defaults{})
	if want := []keyproxy.ProviderTool{keyproxy.WebSearch, keyproxy.WebFetch}; !slices.Equal(o.ProviderTools, want) {
		t.Errorf("ProviderTools = %v, want %v", o.ProviderTools, want)
	}
	if !slices.Contains(es, Effective{"provider_tools", "web_search web_fetch", FromRepo}) {
		t.Errorf("policy show lacks provider_tools: %v", es)
	}
	var other driver.RunOptions
	for _, e := range p.Apply(&other, "/r/other", driver.Defaults{}) {
		if e.Key == "provider_tools" {
			t.Errorf("another repo got %v", e)
		}
	}
	if other.ProviderTools != nil {
		t.Errorf("another repo got %v", other.ProviderTools)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global", `provider_tools = ["web_search"]`, "provider_tools: only allowed inside a [repo"},
		{"remote mcp", "[repo.\"/r\"]\nprovider_tools = [\"mcp\"]", `[repo."/r"]: provider_tools: unknown provider tool "mcp"`},
		{"stored files", "[repo.\"/r\"]\nprovider_tools = [\"files\"]", `provider_tools: unknown provider tool "files"`},
		{"case", "[repo.\"/r\"]\nprovider_tools = [\"Web_Search\"]", `provider_tools: unknown provider tool`},
		{"not a list", "[repo.\"/r\"]\nprovider_tools = \"web_search\"", `provider_tools`},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}

// allow_betas is a repo-only key of name-YYYY-MM-DD values; it reaches the run options and emu policy show.
func TestAllowBetasIsARepoKey(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\nallow_betas = [\"new-thing-2026-12-01\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	var o driver.RunOptions
	es := p.Apply(&o, "/r/app", driver.Defaults{})
	if !slices.Equal(o.AllowBetas, []string{"new-thing-2026-12-01"}) {
		t.Errorf("AllowBetas = %v", o.AllowBetas)
	}
	if !slices.Contains(es, Effective{"allow_betas", "new-thing-2026-12-01", FromRepo}) {
		t.Errorf("policy show lacks allow_betas: %v", es)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global", `allow_betas = ["a-2026-01-01"]`, "allow_betas: only allowed inside a [repo"},
		{"malformed", "[repo.\"/r\"]\nallow_betas = [\"files-api\"]", `allow_betas: "files-api" is not a beta name`},
		{"tool beta", "[repo.\"/r\"]\nallow_betas = [\"web-search-2025-03-05\"]", "provider_tools"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}
