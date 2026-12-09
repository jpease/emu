package policy

import (
	"slices"
	"strings"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/keyproxy"
)

// resolveProviderTools checks the repo-only provider_tools key: the provider-side tools (web_search, web_fetch,
// code_execution) the key forwarder lets a repo's held-key sessions use (#185). Every other value is an error; remote
// MCP servers and stored objects have no name, so no policy can allow them.
func resolveProviderTools(v []string, check func(key string, err error)) []keyproxy.ProviderTool {
	var out []keyproxy.ProviderTool
	for _, s := range v {
		t, err := keyproxy.ParseProviderTool(s)
		check("provider_tools", err)
		out = append(out, t)
	}
	return keyproxy.SortProviderTools(out)
}

// providerToolsEffective is provider_tools as `emu policy show` lists it; nothing when unset.
func providerToolsEffective(o *driver.RunOptions) []Effective {
	if len(o.ProviderTools) == 0 {
		return nil
	}
	names := make([]string, len(o.ProviderTools))
	for i, t := range o.ProviderTools {
		names[i] = string(t)
	}
	return []Effective{{"provider_tools", strings.Join(names, " "), FromRepo}}
}

// resolveAllowBetas checks the repo-only allow_betas key: extra anthropic-beta values (name-YYYY-MM-DD) the key
// forwarder lets through for the repo's sessions beyond its built-in list (#185).
func resolveAllowBetas(v []string, check func(key string, err error)) []string {
	var out []string
	for _, s := range v {
		b, err := keyproxy.ParseBeta(s)
		check("allow_betas", err)
		if !slices.Contains(out, b) {
			out = append(out, b)
		}
	}
	return out
}

// allowBetasEffective is allow_betas as `emu policy show` lists it; nothing when unset.
func allowBetasEffective(o *driver.RunOptions) []Effective {
	if len(o.AllowBetas) == 0 {
		return nil
	}
	return []Effective{{"allow_betas", strings.Join(o.AllowBetas, " "), FromRepo}}
}
