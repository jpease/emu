package policy

import (
	"fmt"

	"github.com/jpease/emu/internal/sys"
)

// parseQuiet checks the global quiet key: a daily HH:MM-HH:MM window, possibly wrapping past midnight, in which
// scheduled runs (emu schedule) skip their tick. nil is unset.
func (p *Policy) parseQuiet(name string, quiet *string) []error {
	if quiet == nil {
		return nil
	}
	q, err := sys.ParseQuietWindow(*quiet)
	if err != nil {
		return []error{fmt.Errorf("%s: quiet: %w", name, err)}
	}
	p.Quiet = q
	return nil
}

// QuietSetting is quiet as `emu policy show` prints it.
func (p *Policy) QuietSetting() Effective {
	if !p.Quiet.IsSet() {
		return Effective{"quiet", "(none)", FromDefault}
	}
	return Effective{"quiet", p.Quiet.String(), FromGlobal}
}
