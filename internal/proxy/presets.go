package proxy

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Preset names a list of hosts emu ships, which a [repo] table turns on with allow_presets (D-745).
type Preset string

// PresetDocs is the documentation hosts.
const PresetDocs Preset = "docs"

// presetHosts are the hosts of each preset. A host is here only when its operator's own configuration shows that it
// takes no uploads and serves nothing its users wrote. docs/reference/allowlist.md records how each was checked.
var presetHosts = map[Preset][]Host{PresetDocs: {"doc.rust-lang.org", "docs.python.org"}}

// ParsePreset validates one preset name.
func ParsePreset(s string) (Preset, error) {
	if _, ok := presetHosts[Preset(s)]; ok {
		return Preset(s), nil
	}
	var names []string
	for _, p := range slices.Sorted(maps.Keys(presetHosts)) {
		names = append(names, string(p))
	}
	return "", fmt.Errorf("%q is not a preset (%s)", s, strings.Join(names, ", "))
}

// Hosts are the hosts of p.
func (p Preset) Hosts() []Host { return presetHosts[p] }

// source is the Match source of p's hosts.
func (p Preset) source() string { return fmt.Sprintf("%sallow_presets %q", SourceRepo, string(p)) }
