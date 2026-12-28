package cli

import (
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/importer"
)

const reviewUsage = `usage: emu review [--json] [--workspace NAME | --task NAME] [--branch NAME] [repo]

Lists the branches emu import brought back, with their import reports, or shows one branch in full. Nothing is
checked out and nothing in the repo runs.

  repo             the git repository (default: the one containing the current directory)
  --branch NAME    show this imported branch: its import report, its commits and the diff from where it left HEAD
  --workspace NAME review the branches imported from the workspace emu run --workspace NAME made
  --task NAME      review the branches imported from the repo's task NAME (emu task start) instead of the repo's own
  --json           print one JSON object instead of text

Docs: {docs}/reference/review.md#the-branch-view
`

type reviewCommand importer.ReviewOptions

func parseReviewCommand(args []string) (Command, error) {
	o, err := importer.ParseReview(args)
	return reviewCommand(o), err
}

func (o reviewCommand) Exec(c *config.Config) error {
	noteOwn(c, o.RepoArg, o.Workspace, o.Task)
	return emu.Review(c, importer.ReviewOptions(o))
}
