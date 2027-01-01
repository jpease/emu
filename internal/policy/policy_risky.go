package policy

import (
	"fmt"
	"strings"

	"github.com/jpease/emu/internal/importer"
)

// cleanRiskyPath checks one accept_risky_paths or block_paths entry: a literal path relative to the repo root, naming that file or
// directory and everything below it. It returns the entry without its trailing slash, as emu import matches it.
func cleanRiskyPath(raw string) (string, error) {
	if strings.ContainsAny(raw, "*?[\\") || strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", fmt.Errorf("%q: glob characters (* ? [ \\) and control characters are refused; name a literal path", raw)
	}
	if strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("%q: must be relative to the repo root", raw)
	}
	p := strings.TrimSuffix(raw, "/")
	for _, c := range strings.Split(p, "/") {
		if c == "" || c == "." || c == ".." {
			return "", fmt.Errorf("%q: must be a plain relative path inside the repo (no empty, . or .. components)", raw)
		}
	}
	if first, _, _ := strings.Cut(p, "/"); strings.EqualFold(first, ".git") {
		return "", fmt.Errorf("%q: .git is not part of an import", raw)
	}
	return p, nil
}

// resolveRiskyPaths checks the entries, reporting each refused one through check, and returns the cleaned ones.
func resolveRiskyPaths(key string, raw []string, check func(key string, err error)) []string {
	var out []string
	for _, r := range raw {
		p, err := cleanRiskyPath(r)
		check(key, err)
		if err == nil {
			out = append(out, p)
		}
	}
	return out
}

// resolveAcknowledged checks the acknowledged_secrets entries, reporting each refused one through check, and returns
// the others.
func resolveAcknowledged(raw []string, check func(key string, err error)) []string {
	var out []string
	for _, entry := range raw {
		err := importer.CheckAcknowledged(entry)
		check("acknowledged_secrets", err)
		if err == nil {
			out = append(out, entry)
		}
	}
	return out
}

// AcknowledgedSecretsSetting is root's acknowledged_secrets as `emu policy show` prints it, or nothing when the repo's
// table does not set it.
func (p *Policy) AcknowledgedSecretsSetting(root string) []Effective {
	t := p.table(root)
	if len(t.acknowledged) == 0 {
		return nil
	}
	return []Effective{PathList("acknowledged_secrets", t.acknowledged, FromRepo)}
}

// AcceptRiskySetting is root's accept_risky_paths as `emu policy show` prints it, or nothing when the repo's table
// does not set it.
func (p *Policy) AcceptRiskySetting(root string) []Effective {
	t := p.table(root)
	if len(t.accept) == 0 {
		return nil
	}
	return []Effective{{"accept_risky_paths", strings.Join(t.accept, " "), FromRepo}}
}

// BlockPathsSetting is root's block_paths as `emu policy show` prints it, or nothing when the repo's table does not
// set it.
func (p *Policy) BlockPathsSetting(root string) []Effective {
	t := p.table(root)
	if len(t.block) == 0 {
		return nil
	}
	return []Effective{{"block_paths", strings.Join(t.block, " "), FromRepo}}
}
