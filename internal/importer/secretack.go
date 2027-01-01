package importer

import (
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// A repo's acknowledged_secrets in the host policy file lists the secret findings the owner reviewed. An entry is
// COMMIT:PATH:RULE:LINE, a gitleaks fingerprint. The commit's name fixes the content, so an entry never covers
// anything but what the owner read.

// SecretFinding is one gitleaks finding. It never holds the secret.
type SecretFinding struct {
	Rule   string
	File   string
	Commit string // "" for a finding in a file or directory
	Line   int
	// NoAck says that no entry may acknowledge the finding: Commit is a temporary commit of emu's, or gitleaks may
	// have named the wrong one.
	NoAck bool
}

// String is the finding as a report lists it: file, line, rule and commit, sanitized.
func (f SecretFinding) String() string {
	return fmt.Sprintf("%s:%d  %s  commit %s", sys.SanitizeLine(f.File), f.Line, sys.SanitizeLine(f.Rule),
		sys.SanitizeLine(f.Commit[:min(12, len(f.Commit))]))
}

// fingerprint is the acknowledged_secrets entry that names f, or "" when none can.
func (f SecretFinding) fingerprint() string {
	entry := f.Commit + ":" + f.File + ":" + f.Rule + ":" + strconv.Itoa(f.Line)
	if got, err := parseAcknowledged(entry); err != nil || got != f {
		return ""
	}
	return entry
}

// AcknowledgeEntry is the entry that acknowledges f as a TOML string, quotes included, to paste into
// acknowledged_secrets; "" when f cannot be acknowledged.
func (f SecretFinding) AcknowledgeEntry() string {
	entry := f.fingerprint()
	if entry == "" {
		return ""
	}
	return sys.TOMLString(entry)
}

var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// CheckAcknowledged refuses an acknowledged_secrets entry that could name no finding.
func CheckAcknowledged(entry string) error {
	_, err := parseAcknowledged(entry)
	return err
}

// parseAcknowledged reads an entry from both ends, since the path may hold a colon. A path with U+FFFD is refused:
// gitleaks writes that for a byte that is not UTF-8, so the path could be another file's too.
func parseAcknowledged(entry string) (SecretFinding, error) {
	commit, rest, _ := strings.Cut(entry, ":")
	rest, line := cutLastColon(rest)
	file, rule := cutLastColon(rest)
	n, err := strconv.Atoi(line)
	why := ""
	switch {
	case !fullCommit.MatchString(commit):
		why = "the commit must be 40 lower-case hex digits"
	case err != nil || n < 0 || strconv.Itoa(n) != line:
		why = "it must end in a line number"
	case rule == "":
		why = "it names no rule"
	case !fs.ValidPath(file) || file == "." || strings.ContainsRune(file, utf8.RuneError):
		why = "the path must be a plain relative path inside the repo"
	default:
		return SecretFinding{Rule: rule, File: file, Commit: commit, Line: n}, nil
	}
	return SecretFinding{}, fmt.Errorf("%q: want COMMIT:PATH:RULE:LINE; %s", entry, why)
}

// cutLastColon splits s around its last colon; after is "" when it has none.
func cutLastColon(s string) (before, after string) {
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+1:]
}

// SplitAcknowledged splits the findings of a finished scan by acknowledged, the repo's acknowledged_secrets. A scan
// that failed is not passed here: nothing acknowledges what it did not see.
func SplitAcknowledged(findings []SecretFinding, acknowledged []string) (open, acked []SecretFinding) {
	if len(acknowledged) == 0 {
		return findings, nil
	}
	listed := make(map[string]bool, len(acknowledged))
	for _, entry := range acknowledged {
		listed[entry] = true
	}
	for _, f := range findings {
		if fp := f.fingerprint(); fp != "" && listed[fp] {
			acked = append(acked, f)
		} else {
			open = append(open, f)
		}
	}
	return open, acked
}

// AcknowledgeText tells the owner how to acknowledge the open findings, one line to paste for each; "" when none of
// them can be.
func AcknowledgeText(open []SecretFinding) string {
	var b strings.Builder
	shown := map[string]bool{}
	for _, f := range open {
		e := f.AcknowledgeEntry()
		if e == "" || shown[e] {
			continue
		}
		if len(shown) == 0 {
			b.WriteString("   To acknowledge a false positive, add its line to acknowledged_secrets = [...] in the repo's table of the host policy file:\n")
		}
		shown[e] = true
		b.WriteString("     " + e + ",\n")
	}
	return b.String()
}

// SecretsLabel is a scan's state as a one-line summary shows it, with the number of acknowledged findings.
func SecretsLabel(state string, acknowledged int) string {
	if acknowledged == 0 {
		return state
	}
	return fmt.Sprintf("%s (%d acknowledged)", state, acknowledged)
}

// acknowledge is s, the scan of h, with the findings a's policy acknowledges set apart. The analysis cache keeps the
// scan from before this, so every read applies the policy of its own run.
func (a Acceptance) acknowledge(h head, s secretScan) secretScan {
	if s.state != scanDone {
		return s
	}
	if uncommittedTip(h.branch) {
		for i := range s.findings {
			s.findings[i].NoAck = s.findings[i].NoAck || s.findings[i].Commit == h.sha
		}
	}
	s.findings, s.acknowledged = SplitAcknowledged(s.findings, a.Acknowledged)
	return s
}

// uncommittedTip reports whether the tip of branch is a commit emu makes of uncommitted changes, at an export or for
// the pre-check. The next export makes another, so an entry for it would cover nothing.
func uncommittedTip(branch string) bool {
	name := sessionName(branch)
	return name == workspace.WipBranch || strings.HasPrefix(name, wsscript.WorktreeBranchPrefix) || name == stagedLabel
}
