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

Log in from the host (codex: its device-code flow; omp: the host's omp) and store the login, which every session of
that tool, in every repo, then draws an access token from.

  codex|omp  the tool to log in
  --force    replace a stored login without asking (required without a terminal or with --no-input)

Docs: {docs}/reference/logging-in.md#the-shared-codex-login
`
	loginLsUsage = `usage: emu login ls [--json]

List the stored shared logins: tool, account, email, access token expiry and last refresh. No token is printed.

  --json  print a JSON array, one object per login

Docs: {docs}/reference/logging-in.md#the-shared-codex-login
`
	loginRmUsage = `usage: emu login rm [--force] codex|omp

Revoke the stored login at the provider (best effort) and delete its store, after asking.

  codex|omp  the tool whose login to remove
  --force    do not ask (required without a terminal or with --no-input)

Docs: {docs}/reference/logging-in.md#the-shared-codex-login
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
