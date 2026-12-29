# Credentials

A session with no key or login stops at the tool's login prompt, and it has no browser to finish one. A Claude session
without a key does not start at all, unless the repo's policy sets `claude_login` ([Claude logins](../reference/logging-in.md#claude-logins)). So put a key or
token in `~/.config/emu/env` (mode 600, one `NAME=VALUE` per line), which emu reads at every session start.

[`emu setup`](../install.md#setting-up-emu-setup) asks for a Claude token or Anthropic API key and writes the file. By
hand, this example is for Claude Code; other tools' keys are in [Logging in](../reference/logging-in.md).

```sh
mkdir -p ~/.config/emu && touch ~/.config/emu/env && chmod 600 ~/.config/emu/env
claude setup-token                        # on the Mac, once: prints a one-year subscription token
```

Add `CLAUDE_CODE_OAUTH_TOKEN=<token>`, or `ANTHROPIC_API_KEY=<key>` with a spend limit. Every Claude session of every
repo then starts signed in.

To encrypt the file, run `emu secrets encrypt` once (needs `dotenvx`). Then add keys with
`pbpaste | emu secrets set ANTHROPIC_API_KEY`, which refuses a plaintext file.

`emu doctor` reports a missing env file without failing. `emu run` prints a `note:` when the tool has no key in the file
and no shared login (`emu login add`). A login inside a repo's own HOME doesn't count,
and a Claude one is refused unless the repo's policy sets `claude_login`: the repo's sessions can read it
([Logins in HOME](../reference/logging-in.md#logins-in-home)).
