package cli

import (
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/login"
	"github.com/jpease/emu/internal/sys"
)

const (
	loginUsage = `usage: emu login <add|ls|rm>

The shared logins: one login per tool, held on the host in $EMU_STATE/logins/<tool> (owner-only), which emu alone
reads. Every session of the tool, of every repo, gets an access token and never the refresh token: codex in a private
auth.json, omp only through its key forwarder. 'emu login <command> --help' describes one.
`
	loginAddUsage = `usage: emu login add [--force] codex|omp

codex: log in from the host with codex's device-code flow (needs "device code sign-in for Codex" enabled in ChatGPT
Settings > Security): emu prints a URL and a one-time code, waits up to 15 minutes while you enter the code in a
browser on this Mac, and stores the login with the account it belongs to. At each codex session start emu refreshes
the login on the host when its access token would expire before the session's deadline plus 10 minutes, and gives the
session an auth.json with the access token only. While the env file holds OPENAI_API_KEY, the key forwarder holds the
key and the login is not staged.

omp: run the host's omp (it must be installed on this Mac) as 'omp login openai-codex' against a store of its own,
then read the login's access token with 'omp token openai-codex'. At each omp session start emu refreshes it the same
way and the session's key forwarder holds it; the session gets a models.yml pointing omp's openai-codex provider at
the forwarder and no token. An Anthropic key in the env file is held beside it.

Replacing a stored login asks first; --force does not ask (required without a terminal or with --no-input).
`
	loginLsUsage = `usage: emu login ls [--json]

List the stored shared logins: tool, account, email, when the access token expires and when it was last refreshed. No
token is printed.

  --json  print a JSON array, one object per login: tool, account, email, expires and refreshed (RFC 3339, null when
          unknown), error ("" unless the store cannot be read or no longer matches its account); [] when there are none
`
	loginRmUsage = `usage: emu login rm [--force] codex|omp

Revoke the stored login at the provider (best effort: a failure is reported, not fatal) and delete its store, after
asking. --force skips the question; without a terminal, or with --no-input, it is required. Sessions already running
keep their access token until it expires.
`
)

func parseLoginAdd(args []string) (Command, error) {
	rest, force := sys.TakeFlag(args, "--force")
	t, err := loginToolOperand(rest)
	return loginAddCommand{tool: t, force: force}, err
}

func parseLoginLs(args []string) (Command, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	if _, err := operands(rest, 0); err != nil {
		return nil, err
	}
	return loginLsCommand{json: asJSON}, nil
}

func parseLoginRm(args []string) (Command, error) {
	rest, force := sys.TakeFlag(args, "--force")
	t, err := loginToolOperand(rest)
	return loginRmCommand{tool: t, force: force}, err
}

func loginToolOperand(args []string) (string, error) {
	pos, err := operands(args, 1)
	if err != nil {
		return "", err
	}
	if len(pos) == 0 {
		return "", sys.UsageError{Msg: "missing the tool"}
	}
	if _, ok := login.For(pos[0]); !ok {
		return "", sys.UsageError{Msg: "no shared login for " + pos[0] + "; tools with one: " + strings.Join(login.Tools(), ", ")}
	}
	return pos[0], nil
}

type loginAddCommand struct {
	tool  string
	force bool
}

type loginLsCommand struct{ json bool }

type loginRmCommand struct {
	tool  string
	force bool
}

func (o loginAddCommand) Exec(c *config.Config) error { return emu.LoginAdd(c, o.tool, o.force) }

func (o loginLsCommand) Exec(c *config.Config) error { return emu.LoginList(c, o.json) }

func (o loginRmCommand) Exec(c *config.Config) error { return emu.LoginRemove(c, o.tool, o.force) }
