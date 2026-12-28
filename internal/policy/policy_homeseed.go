package policy

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homeseed"
)

// homeSeedDoc is one home_seed entry as written: a host path and, optionally, where it lands in the session's HOME.
// The key is global only, never inside a [repo] table, so no repository can choose what of the owner's home a session
// gets.
type homeSeedDoc struct {
	From string `toml:"from"`
	To   string `toml:"to"`
}

// parseHomeSeed checks each entry lexically (homeseed.ParseEntry) into p.HomeSeed; the file system checks run at
// every session start.
func (p *Policy) parseHomeSeed(name string, docs []homeSeedDoc) []error {
	p.HomeSeedSet = docs != nil
	var errs []error
	for _, d := range docs {
		e, err := homeseed.ParseEntry(d.From, d.To)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: home_seed: %w", name, err))
			continue
		}
		p.HomeSeed = append(p.HomeSeed, e)
	}
	return errs
}

// HomeSeedLines is the home_seed key for entries, as the policy file writes it.
func HomeSeedLines(entries []homeseed.Entry) string {
	var b strings.Builder
	b.WriteString("home_seed = [\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "  { from = %q", e.From)
		if e.To != "" {
			fmt.Fprintf(&b, ", to = %q", e.To)
		}
		b.WriteString(" },\n")
	}
	b.WriteString("]")
	return b.String()
}

// SetHomeSeed adds home_seed with entries at the top of the policy file, which must not set the key yet. It keeps the
// rest of the file byte for byte, as AddAllowHost does.
func SetHomeSeed(c *config.Config, entries []homeseed.Entry) error {
	unlock, err := c.LockFile(editLock)
	if err != nil {
		return err
	}
	defer unlock()
	return editPolicy(c.ConfigDir, func(text string) (string, error) {
		if policySetsKey(text, "home_seed") {
			return "", errors.New("home_seed is already set")
		}
		return prependKey(text, HomeSeedLines(entries)), nil
	}, func(np *Policy) error {
		if !slices.Equal(np.HomeSeed, entries) {
			return errors.New("the edit did not reach home_seed")
		}
		return nil
	})
}

// applyHomeSeed sets o's home_seed from the global key and returns it as `emu policy show` lists it: one entry with
// source "policy", or none when the key is unset, like the other lists.
func (p *Policy) applyHomeSeed(o *driver.RunOptions) []Effective {
	o.HomeSeed = p.HomeSeed
	if len(p.HomeSeed) == 0 {
		return nil
	}
	vs := make([]string, len(p.HomeSeed))
	for i, e := range p.HomeSeed {
		vs[i] = e.String()
	}
	return []Effective{{"home_seed", strings.Join(vs, ", "), FromGlobal}}
}
