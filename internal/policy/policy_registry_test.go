package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
)

// llm_registry is a per-repo opt-in: it reaches that repo's sessions alone, policy show lists it when true, and a
// global one or a value that is no boolean is refused.
func TestLLMRegistryKey(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\nllm_registry = true\n[repo.\"/r/off\"]\nllm_registry = false\n")
	if err != nil {
		t.Fatal(err)
	}
	for root, want := range map[string]bool{"/r/app": true, "/r/off": false, "/r/other": false} {
		var o driver.RunOptions
		es := p.Apply(&o, root, driver.Defaults{})
		if o.LLMRegistry != want || slices.Contains(es, Effective{"llm_registry", "true", FromRepo}) != want {
			t.Errorf("%s: llm registry %v, want %v; %v", root, o.LLMRegistry, want, es)
		}
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global", "llm_registry = true", "llm_registry: only allowed inside a [repo"},
		{"not a boolean", "[repo.\"/r\"]\nllm_registry = \"yes\"", "llm_registry"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}
