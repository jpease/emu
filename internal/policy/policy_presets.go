package policy

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/proxy"
)

// resolvePresets checks allow_presets, the repo-only list of host lists emu ships that the repo's dev sessions reach
// (D-745): known names, each once.
func resolvePresets(names []string, check func(key string, err error)) []proxy.Preset {
	var out []proxy.Preset
	for _, n := range names {
		p, err := proxy.ParsePreset(n)
		if err == nil && slices.Contains(out, p) {
			err = fmt.Errorf("%q is listed twice", n)
		}
		check("allow_presets", err)
		out = append(out, p)
	}
	return out
}

// RepoPresets are the allow_presets of the [repo] table that applies to root, the repo's resolved root.
func (p *Policy) RepoPresets(root string) []proxy.Preset { return p.table(root).presets }

// presetEffective lists presets as `emu policy show` prints them, each with its hosts, or nothing without any.
func presetEffective(presets []proxy.Preset) []Effective {
	if len(presets) == 0 {
		return nil
	}
	shown := make([]string, len(presets))
	for i, p := range presets {
		shown[i] = fmt.Sprintf("%s (%s)", p, strings.Join(hostNames(p.Hosts()), " "))
	}
	return []Effective{{"allow_presets", strings.Join(shown, ", "), FromRepo}}
}
