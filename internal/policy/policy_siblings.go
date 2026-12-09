package policy

import (
	"github.com/jpease/emu/internal/siblings"
)

// resolveSiblings checks the repo-only siblings key: directories beside the repo that a session gets a read-only
// copy of (#175). Only the lexical rule is checked here; the file system is checked at every session start.
func resolveSiblings(v []string, check func(key string, err error)) []string {
	out := make([]string, 0, len(v))
	for _, raw := range v {
		clean, err := siblings.ParseName(raw)
		check("siblings", err)
		out = append(out, clean)
	}
	return out
}
