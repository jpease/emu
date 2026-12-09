package driver

import (
	"regexp"

	"github.com/jpease/emu/internal/sys"
)

var trialNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)

// CheckTrialName reads the NAME of emu vm golden provision --trial and emu run --golden: lower-case letters, digits
// and hyphens, at most 31 characters, so it is one safe path element of vm_dir (trial-NAME.bundle).
func CheckTrialName(flag, v string) error {
	if !trialNamePattern.MatchString(v) {
		return sys.UsageError{Msg: flag + " takes a trial golden's name: lower-case letters, digits and hyphens, at most 31, starting with a letter or digit"}
	}
	return nil
}
