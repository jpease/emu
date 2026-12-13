package proxy

import (
	"os"
	"path/filepath"
	"slices"
)

// Match is the decision of a session's allowlists for one host and what decided it.
type Match struct {
	Allowed bool
	Entry   string // the allowlist entry that matched; "" when denied
	Source  string // the list holding Entry: proxy/allow-llm-claude.txt, allow_dev ...; "" when denied
	// Forwarder is set when the host is the provider's API host of a held-key class: only the key forwarder reaches it.
	Forwarder bool
}

// Extras are the policy's hosts on top of the shipped lists: the global allow_llm and allow_dev, and the allow_llm and
// allow_dev of one repo's table, which reach that repo's container sessions alone (D-182).
type Extras struct {
	LLM, Dev         []Host
	RepoLLM, RepoDev []Host
}

// The Match sources of a repo table's hosts.
const (
	SourceRepoLLM = "[repo] allow_llm"
	SourceRepoDev = "[repo] allow_dev"
)

// MatchHost decides whether a session of profile p and class c reaches h, by the same lists and matching as the
// rendered proxy (exact name or a ".parent" entry; a policy host a base file already allows is attributed to the base
// file, as mergeAllowlist drops it). A held class never reaches its held providers' upstream hosts, a repo's hosts
// included: the per-session rules come after the held refusals. Lists are checked in order: the class's vendor lists,
// allow_llm, then for dev allow-dev.txt, allow_dev, then the repo's allow_llm and, for dev, its allow_dev. The shell
// class has no vendor list, so its match is what every session of the profile reaches.
func MatchHost(root string, p NetProfile, c Class, x Extras, h Host) (Match, error) {
	if slices.Contains(c.HeldHosts(), h) {
		return Match{Forwarder: true}, nil
	}
	type list struct {
		source string
		set    map[string]bool
	}
	hostSet := func(hs []Host) map[string]bool {
		set := map[string]bool{}
		for _, x := range hs {
			set[string(x)] = true
		}
		return set
	}
	fileSet := func(name string) (list, error) {
		b, err := os.ReadFile(filepath.Join(root, "proxy", name))
		return list{"proxy/" + name, baseEntries(string(b))}, err
	}
	var lists []list
	for _, t := range c.lists() {
		vendor, err := fileSet(vendorListFile(t))
		if err != nil {
			return Match{}, err
		}
		lists = append(lists, vendor)
	}
	lists = append(lists, list{"allow_llm", hostSet(x.LLM)})
	if p == NetDev {
		dev, err := fileSet("allow-dev.txt")
		if err != nil {
			return Match{}, err
		}
		lists = append(lists, dev, list{"allow_dev", hostSet(x.Dev)})
	}
	lists = append(lists, list{SourceRepoLLM, hostSet(x.RepoLLM)})
	if p == NetDev {
		lists = append(lists, list{SourceRepoDev, hostSet(x.RepoDev)})
	}
	for _, l := range lists {
		if e := coveringEntry(l.set, h); e != "" {
			return Match{Allowed: true, Entry: e, Source: l.source}, nil
		}
	}
	return Match{}, nil
}
