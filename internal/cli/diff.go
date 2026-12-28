package cli

import (
	"cmp"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/repo"
)

const diffUsage = `usage: emu diff [--workspace NAME | --task NAME] [repo]

Shows what a running session has changed since its seed: its commits, its uncommitted changes and its untracked files.
The session keeps running. git runs inside the session, and nothing is imported or checked.

  repo             the git repository (default: the one containing the current directory)
  --workspace NAME show the session in the workspace emu run --workspace NAME made instead of the repo's own
  --task NAME      show the session of the repo's task NAME instead of the repo's own

Docs: {docs}/reference/review.md#a-running-session
`

type diffCommand emu.DiffOptions

func parseDiffCommand(args []string) (Command, error) {
	rest, task, err := repo.TakeTask(args)
	if err != nil {
		return nil, err
	}
	rest, name, err := repo.TakeWorkspace(rest, task)
	if err != nil {
		return nil, err
	}
	pos, err := operands(rest, 1)
	if err != nil {
		return nil, err
	}
	return diffCommand{RepoArg: cmp.Or(first(pos), "."), Workspace: name, Task: task}, nil
}

func (o diffCommand) Exec(c *config.Config) error {
	noteOwn(c, o.RepoArg, o.Workspace, o.Task)
	return emu.ShowDiff(c, emu.DiffOptions(o))
}
