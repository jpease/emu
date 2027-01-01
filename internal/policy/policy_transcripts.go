package policy

import (
	"fmt"

	"github.com/jpease/emu/internal/sys"
)

// parseTranscriptMaxAge checks the global transcript_max_age key, an age as emu gc --older-than takes one: a positive
// whole number of days, hours, minutes or seconds. nil is unset.
func (p *Policy) parseTranscriptMaxAge(name string, v *string) []error {
	if v == nil {
		return nil
	}
	a, err := sys.ParseAge(*v)
	if err != nil {
		return []error{fmt.Errorf("%s: transcript_max_age: %w", name, err)}
	}
	p.TranscriptMaxAge, p.transcriptAgeText = a, *v
	return nil
}

// TranscriptMaxAgeText is transcript_max_age as the file writes it; "" when unset.
func (p *Policy) TranscriptMaxAgeText() string { return p.transcriptAgeText }

// TranscriptMaxAgeSetting is transcript_max_age as `emu policy show` prints it.
func (p *Policy) TranscriptMaxAgeSetting() Effective {
	if p.TranscriptMaxAge == 0 {
		return Effective{"transcript_max_age", "(unset: kept forever)", FromDefault}
	}
	return Effective{"transcript_max_age", p.transcriptAgeText, FromGlobal}
}
