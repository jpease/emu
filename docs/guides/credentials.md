# Credentials

A session with no key or login stops at the tool's login prompt, and the sandbox has no browser to finish one. Put a
key or token in the env file emu reads at every session start: `~/.config/emu/env`, mode 600, one `NAME=VALUE` per line.
The example below is for Claude Code. Codex, Gemini and omp take their own keys
([reference/logging-in.md](../reference/logging-in.md)).

```sh
mkdir -p ~/.config/emu && touch ~/.config/emu/env && chmod 600 ~/.config/emu/env
claude setup-token                        # on the Mac, once: prints a one-year subscription token
```

Add the token to the file as `CLAUDE_CODE_OAUTH_TOKEN=<token>`. An API key works the same way
(`ANTHROPIC_API_KEY=<key>`); use a key with a spend limit. Every Claude session of every repo then starts signed in.

To encrypt the file, run `emu secrets encrypt` once (it needs the `dotenvx` binary). After that, add a key with
`pbpaste | emu secrets set ANTHROPIC_API_KEY`. `emu secrets set` refuses a plaintext file, so it can't create the first
one.

`emu doctor` reports a missing env file but doesn't fail on it. `emu run` prints a `note:` line when the tool has no key
in the file and no shared login (`emu login add`). A login made inside a repo's own HOME doesn't count, so the note can
appear for a repo you already signed in to.
