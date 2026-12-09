package policy

import (
	"fmt"
	"strings"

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
