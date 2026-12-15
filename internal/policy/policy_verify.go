package policy

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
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

// resolveVerifyTimeout checks verify_timeout, the repo-only limit of a verify run's command (D-191): a duration from
// driver.VerifyTimeoutMin to driver.VerifyTimeoutMax. Like verify_report it needs a verify command. Unset is 0, the
// default driver.VerifyTimeout.
func resolveVerifyTimeout(v *string, hasVerify bool, check func(key string, err error)) sys.Timeout {
	if v == nil {
		return 0
	}
	if !hasVerify {
		check("verify_timeout", errors.New("needs a verify command: set verify in the same [repo] table"))
		return 0
	}
	t, err := sys.ParseTimeout(*v)
	switch {
	case err != nil:
		check("verify_timeout", err)
	case t.Duration() < driver.VerifyTimeoutMin || t.Duration() > driver.VerifyTimeoutMax:
		check("verify_timeout", fmt.Errorf("%s is out of range: from %s to %s", t, sys.Timeout(driver.VerifyTimeoutMin), sys.Timeout(driver.VerifyTimeoutMax)))
	}
	return t
}

// resolveVerifyAllow checks verify_allow, the repo-only hosts a verify run reaches through emu's proxy besides the
// registry proxy (D-191), as a [repo] table's allow_dev is checked (resolveRepoHosts): a registry host D-117 took off
// the dev list, or an image registry host the image route serves (D-430), is refused. It needs a verify command.
// Unset or empty is none, the default.
func resolveVerifyAllow(entries []string, hasVerify bool, check func(key string, err error)) []proxy.Host {
	hosts := resolveRepoHosts("verify_allow", entries, check)
	if len(hosts) > 0 && !hasVerify {
		check("verify_allow", errors.New("needs a verify command: set verify in the same [repo] table"))
		return nil
	}
	return hosts
}

// VerifySetting is root's verify, verify_timeout, verify_allow and verify_report as `emu policy show` prints them, or
// nothing when the repo's table sets no verify. The time limit is shown with its default.
func (p *Policy) VerifySetting(root string) []Effective {
	t := p.table(root)
	if t.verify == "" {
		return nil
	}
	out := []Effective{{"verify", t.verify, FromRepo}}
	if t.verifyTimeout != 0 {
		out = append(out, Effective{"verify_timeout", t.verifyTimeout.String(), FromRepo})
	} else {
		out = append(out, Effective{"verify_timeout", sys.Timeout(driver.VerifyTimeout).String(), FromDefault})
	}
	if len(t.verifyAllow) > 0 {
		out = append(out, Effective{"verify_allow", strings.Join(hostNames(t.verifyAllow), " "), FromRepo})
	}
	if !t.verifyReport.IsZero() {
		out = append(out, Effective{"verify_report", t.verifyReport.String(), FromRepo})
	}
	return out
}
