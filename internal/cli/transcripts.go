package cli

import (
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/sys"
)

const (
	transcriptsUsage = `usage: emu transcripts <ls|rm>

The transcripts each session's agent CLI left (claude, codex, gemini, omp), which emu copies out of the session's HOME
when the session ends, to $EMU_STATE/transcripts, where no session reaches. 'emu transcripts <command> --help'
describes one.
`
	transcriptsLsUsage = `usage: emu transcripts ls [--json] [repo|workspace]

List the repos with archived transcripts, or one repo's snapshots, oldest first: when, which session, the directory
and the files it holds, and what was left out. The files are what a session wrote: read them as data.

  repo|workspace  a repo path, a workspace name, or a repo's basename; the repo and its workspaces may be gone
  --json          print a JSON array

Docs: {docs}/reference/session-record.md#transcripts
`
	transcriptsRmUsage = `usage: emu transcripts rm [--force] REPO

Delete every archived transcript of a repo, its tasks' included, after asking. Its workspaces and HOMEs stay.

  REPO     a repo path, a workspace name, or a repo's basename; the repo and its workspaces may be gone
  --force  do not ask (required without a terminal or with --no-input)

Docs: {docs}/reference/session-record.md#transcripts
`
)

type transcriptsLsCommand struct {
	target string // "" for every repo
	json   bool
}

type transcriptsRmCommand struct {
	target string
	force  bool
}

func parseTranscriptsLs(args []string) (Command, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	pos, err := operands(rest, 1)
	if err != nil {
		return nil, err
	}
	return transcriptsLsCommand{target: first(pos), json: asJSON}, nil
}

func parseTranscriptsRm(args []string) (Command, error) {
	rest, force := sys.TakeFlag(args, "--force")
	pos, err := operands(rest, 1)
	if err != nil {
		return nil, err
	}
	if len(pos) == 0 {
		return nil, sys.UsageError{Msg: "missing the repo"}
	}
	return transcriptsRmCommand{target: pos[0], force: force}, nil
}

func (o transcriptsLsCommand) Exec(c *config.Config) error {
	return emu.TranscriptsList(c, o.target, o.json)
}

func (o transcriptsRmCommand) Exec(c *config.Config) error {
	return emu.TranscriptsRemove(c, o.target, o.force)
}
