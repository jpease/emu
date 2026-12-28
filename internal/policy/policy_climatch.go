package policy

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/jpease/emu/internal/config"
)

// KeepCLIsLine is the policy line that stops emu run's check of the host's agent CLI version.
const KeepCLIsLine = `cli_match = "keep"`

// parseCLIMatch checks the global cli_match key: ask compares the host's agent CLI with the session's at an attended
// emu run, keep does not (D-621). nil is ask.
func (p *Policy) parseCLIMatch(name string, v *string) []error {
	if v == nil {
		return nil
	}
	if *v != "ask" && *v != "keep" {
		return []error{fmt.Errorf(`%s: cli_match: must be "ask" or "keep", got %q`, name, *v)}
	}
	p.cliMatchSet, p.KeepCLIs = true, *v == "keep"
	return nil
}

// CLIMatchSetting is cli_match as `emu policy show` prints it.
func (p *Policy) CLIMatchSetting() Effective {
	e := Effective{"cli_match", "ask", FromDefault}
	if p.KeepCLIs {
		e.Value = "keep"
	}
	if p.cliMatchSet {
		e.Source = FromGlobal
	}
	return e
}

// cliMatchAsk matches a cli_match = "ask" line up to its value's end; group 1 is what precedes the value.
var cliMatchAsk = regexp.MustCompile(`(?m)^([ \t]*cli_match[ \t]*=[ \t]*)(?:"ask"|'ask')`)

// SetKeepCLIs sets cli_match to keep in the policy file: at its top, or in place of the ask it holds. It keeps the
// rest of the file byte for byte, as AddAllowHost does.
func SetKeepCLIs(c *config.Config) error {
	unlock, err := c.LockFile(editLock)
	if err != nil {
		return err
	}
	defer unlock()
	return editPolicy(c.ConfigDir, func(text string) (string, error) {
		if !policySetsKey(text, "cli_match") {
			line := KeepCLIsLine + "\n"
			if text != "" {
				line += "\n"
			}
			return line + text, nil
		}
		end := len(text)
		if loc := tableHeader.FindStringIndex(text); loc != nil {
			end = loc[0]
		}
		return cliMatchAsk.ReplaceAllString(text[:end], `${1}"keep"`) + text[end:], nil
	}, func(np *Policy) error {
		if !np.KeepCLIs {
			return errors.New("the edit did not reach cli_match")
		}
		return nil
	})
}
