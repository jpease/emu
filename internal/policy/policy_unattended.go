package policy

import (
	"fmt"
	"slices"
	"strings"
)

// The overrides of a security gate that unattended_overrides can let through without a terminal. accept-risky
// (emu import --accept-risky) and outbox (emu outbox --file --yes) act on one repo and are named in its [repo]
// table; allow (emu denied --allow --yes) widens the one proxy every session uses and is named globally. emu import
// --accept-secrets is not one of them: it always needs a person.
const (
	OverrideAcceptRisky = "accept-risky"
	OverrideOutbox      = "outbox"
	OverrideAllow       = "allow"
)

var (
	repoOverrides   = []string{OverrideAcceptRisky, OverrideOutbox}
	globalOverrides = []string{OverrideAllow}
)

// resolveUnattended checks unattended_overrides at one level (repo: inside a [repo] table), reporting each refused
// value through check, and returns the accepted ones.
func resolveUnattended(raw []string, repo bool, check func(key string, err error)) []string {
	allowed, other, where := globalOverrides, repoOverrides, "inside a [repo.\"PATH\"] table"
	if repo {
		allowed, other, where = repoOverrides, globalOverrides, "outside [repo] tables (global)"
	}
	var out []string
	for _, v := range raw {
		switch {
		case slices.Contains(allowed, v):
			if !slices.Contains(out, v) {
				out = append(out, v)
			}
		case slices.Contains(other, v):
			check("unattended_overrides", fmt.Errorf("%q is only allowed %s", v, where))
		case v == "accept-secrets":
			check("unattended_overrides", fmt.Errorf("%q is not allowed: emu import --accept-secrets always needs a person at a terminal (acknowledged_secrets lists findings you reviewed)", v))
		default:
			check("unattended_overrides", fmt.Errorf("unknown override %q (accept-risky and outbox per repo, allow globally)", v))
		}
	}
	return out
}

// Unattended reports whether the policy lets override run without a terminal: allow from the global keys, the
// others from root's table. root is the repo's resolved root; it is ignored for allow.
func (p *Policy) Unattended(root, override string) bool {
	if override == OverrideAllow {
		return slices.Contains(p.global.unattended, override)
	}
	return slices.Contains(p.table(root).unattended, override)
}

// UnattendedSetting is unattended_overrides as `emu policy show` prints it for root: the global and the repo's
// values, or the default that every override needs a terminal.
func (p *Policy) UnattendedSetting(root string) []Effective {
	var out []Effective
	if g := p.global.unattended; len(g) > 0 {
		out = append(out, Effective{"unattended_overrides", strings.Join(g, " "), FromGlobal})
	}
	if r := p.table(root).unattended; len(r) > 0 {
		out = append(out, Effective{"unattended_overrides", strings.Join(r, " "), FromRepo})
	}
	if len(out) == 0 {
		out = append(out, Effective{"unattended_overrides", "(none: every override needs a terminal)", FromDefault})
	}
	return out
}
