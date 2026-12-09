package policy

import (
	"errors"
	"strings"
	"unicode"

	"github.com/jpease/emu/internal/importer"
)

// resolveVerify checks verify, the repo-only command emu import runs with `bash -c` against each imported branch,
// inside the backend's network-less boundary (#96). It is host policy like every key: emu never reads it from the
// repo, so a branch cannot choose the check that judges it.
func resolveVerify(v *string, check func(key string, err error)) string {
	return resolveCommandLine("verify", v, check)
}

// resolveCommandLine checks key, a command line emu runs with `bash -c`: one line, with no NUL, newline or other
// control character except tab. Unset is "".
func resolveCommandLine(key string, v *string, check func(key string, err error)) string {
	if v == nil {
		return ""
	}
	switch {
	case strings.TrimSpace(*v) == "":
		check(key, errors.New("must be a command, not empty"))
	case strings.ContainsFunc(*v, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }):
		check(key, errors.New("must be one line: NUL, newline and other control characters are refused"))
	}
	return *v
}

// resolveVerifyReport checks verify_report, the repo-only FORMAT:PATH naming the test report the verify command writes
// (#253, DECISIONS D-148). It only means something next to a verify command, so one without it is an error.
func resolveVerifyReport(v *string, hasVerify bool, check func(key string, err error)) importer.ReportSpec {
	if v == nil {
		return importer.ReportSpec{}
	}
	if !hasVerify {
		check("verify_report", errors.New("needs a verify command: set verify in the same [repo] table"))
		return importer.ReportSpec{}
	}
	spec, err := importer.ParseReportSpec(*v)
	if err != nil {
		check("verify_report", err)
	}
	return spec
}

// VerifySetting is root's verify and verify_report as `emu policy show` prints them, or nothing when the repo's table
// sets neither.
func (p *Policy) VerifySetting(root string) []Effective {
	t := p.table(root)
	var out []Effective
	if t.verify != "" {
		out = append(out, Effective{"verify", t.verify, FromRepo})
	}
	if !t.verifyReport.IsZero() {
		out = append(out, Effective{"verify_report", t.verifyReport.String(), FromRepo})
	}
	return out
}
