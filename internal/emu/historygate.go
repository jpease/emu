package emu

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// scanHistory is the scan of the git history a session gets; tests replace it.
var scanHistory = importer.ScanHistory

// historyCheck refuses a seed or sync of the repo at root whose history holds a secret that the repo's
// acknowledged_secrets does not list, or cannot be scanned. Without gitleaks it notes, once, that nothing was scanned.
func historyCheck(c *config.Config, root repopkg.Path) repopkg.SeedCheck {
	noted := false
	return func(ctx context.Context, h repopkg.SeedHistory) error {
		p, err := policy.Load(c)
		if err != nil {
			return err
		}
		slug, err := repopkg.SlugOf(root)
		if err != nil {
			return err
		}
		s := scanHistory(ctx, c, slug, h)
		switch {
		case s.Skipped:
			if !noted {
				sys.Note("the git history for the session was not scanned for secrets: gitleaks is not installed")
			}
			noted = true
			return nil
		case s.Failure != "":
			return sys.RefuseNoTry("cannot scan the git history for the session for secrets: " + sys.SanitizeLine(s.Failure))
		}
		open, _ := importer.SplitAcknowledged(s.Findings, p.Repo(root.String()).AcknowledgedSecrets)
		if len(open) == 0 {
			return nil
		}
		return sys.RefuseNoTry(historyRefusal(open, s.Submodules, h.WorkCommit))
	}
}

// historyRefusal names the open findings, capped, and every line that acknowledges one. work is the temporary commit of
// the uncommitted changes, "" for none.
func historyRefusal(open []importer.SecretFinding, submodules map[string]string, work string) string {
	var b strings.Builder
	b.WriteString("gitleaks found a secret in the git history for the session (values not shown); nothing was sent\n")
	for i, f := range open {
		if i == maxFindingLines {
			fmt.Fprintf(&b, "  and %d more\n", len(open)-i)
			break
		}
		b.WriteString("  " + historyFinding(f, submodules[f.Commit], work) + "\n")
	}
	b.WriteString("  fix: rotate a real key, since everyone with the history has it; seed_depth only hides an old one from sessions\n")
	b.WriteString(importer.AcknowledgeText(open))
	uncommitted := func(f importer.SecretFinding) bool { return work != "" && f.Commit == work }
	if slices.ContainsFunc(open, uncommitted) {
		b.WriteString("  A finding in uncommitted changes cannot be acknowledged: remove the secret, or commit the change and acknowledge that commit\n")
	}
	if slices.ContainsFunc(open, func(f importer.SecretFinding) bool { return !uncommitted(f) && f.AcknowledgeEntry() == "" }) {
		b.WriteString("  A finding with no line to add cannot be acknowledged: leave its commit out with another branch or seed_depth, or rewrite the history\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// historyFinding is f on one line, with the submodule it is in.
func historyFinding(f importer.SecretFinding, submodule, work string) string {
	line := f.String()
	if work != "" && f.Commit == work {
		line = fmt.Sprintf("%s:%d  %s  uncommitted changes", sys.SanitizeLine(f.File), f.Line, sys.SanitizeLine(f.Rule))
	}
	if submodule != "" {
		line = "submodule " + sys.SanitizeLine(submodule) + ": " + line
	}
	return line
}
