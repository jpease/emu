package cli

import (
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/importer"
)

const reviewUsage = `usage: emu review [--json] [--task NAME] [--branch NAME] [repo]

  repo             the git repository (default: the one containing the current directory)
  --branch NAME    show this imported branch: its import report, its commits and the diff from where it left HEAD
  --task NAME      review the branches imported from the repo's task NAME (refs/agent/<task workspace>/*, see emu
                   task start) instead of the repo's own; the commands it lists carry --task NAME
  --json           print one JSON object instead of text; see below

Without --branch, lists the branches emu import brought back (refs/agent/<slug>/*) with their import reports.
A report includes the gitleaks secret scan of the branch's commits: findings by file, line, rule and commit,
never the secret itself (the --branch diff does show it), or that gitleaks is not installed. Changes to paths the
repo's accept_risky_paths in policy.toml names are listed as accepted, the rest of the hook and agent config changes
as blocking.
Nothing is checked out and nothing in the repo runs: git runs with hooks, fsmonitor, external diff drivers and
textconv off, and control characters in the agent's text are shown as <U+XXXX>, never sent to the terminal.

--json prints {"repo", "current", "branches": [...]}: one entry per imported branch (just the --branch one with
--branch) with branch, commit, commits_ahead (null if git could not count), files [{path, added, deleted}] (null
counts for a binary file), commits [{hash, author, date, subject}], blocking, accepted and review [{path, why}],
and secrets {state: clean|findings|skipped|failed|not_run, failure, findings [{file, line, rule, commit}]}. It
carries no patch and never the secret; empty lists are []. Nothing imported is an error, as in text mode. The document and
each branch carry allowed_actions [{action, command}]: import for the repo; review, verify and land for a branch, as
its state allows; never an override.
`

type reviewCommand importer.ReviewOptions

func parseReviewCommand(args []string) (Command, error) {
	o, err := importer.ParseReview(args)
	return reviewCommand(o), err
}

func (o reviewCommand) Exec(c *config.Config) error { return emu.Review(c, importer.ReviewOptions(o)) }
