# Owner config in HOME

A session's HOME is per repo and starts empty. The instructions, skills and agent definitions in your own home (`~/.claude/CLAUDE.md`, `~/.omp/agent/AGENTS.md`, `~/.omp/agent/agents/`) are not there. The global policy key `home_seed` copies chosen host files and directories into it at every session start, on both the docker and macOS VM drivers.

- Each entry is `{ from = "...", to = "..." }`. Entries are tables, not strings, so a path needs no separator character.
  - `from` is `~/PATH` or an absolute host path, a file or a directory.
  - A source inside your home lands at the same path below the session's HOME: `~/.claude/CLAUDE.md` becomes `/home/agent/.claude/CLAUDE.md`.
  - `to`, a path relative to the session's HOME, puts it elsewhere. It is required for a source outside your home, as written or once its symlinks are followed.
- The copy is one-way and fresh. At every start, emu deletes the copies the previous start placed and copies in the host's current files. A session's edit to a seeded file lasts until the session ends; it never reaches the next session or the host. A file dropped from a listed directory on the host is deleted from HOME at the next start.
- The refresh deletes only paths it placed itself, from a record on the host (`$EMU_STATE/home-seed/<slug>` for docker, `home-seed.applied` in the VM store). It never deletes anything the session wrote.
  - A file the session or its tool writes beside the seeded ones stays: a login written next to seeded settings, or a new file in a seeded directory.
  - A seeded path the session turned into a directory is still emu's and is replaced whole.
  - HOME may already hold a regular file or directory at a new destination that emu did not place (for example a settings file the tool wrote before you listed it). emu leaves it as it is, names it on stderr and refuses the session start, naming the path. Delete it in HOME to let the seed land.
  - A symlink or a file in the way of a seeded path (as a parent directory or as the destination) is removed and replaced, never followed. A session can't keep its own copy of a seeded path by leaving a symlink there. If the removal fails, the start is refused.
  - A recorded path below a symlink or a non-directory is not deleted through it.
  - The start message `seeding HOME from home_seed` is printed only after the refresh reported placing every path (the VM driver prints a count).
- A `.git` directory or file at any depth below a listed directory is skipped, not copied: remotes, hooks and history are no part of a seeded tree.
- File modes are kept, so a hook script stays executable. A symlink inside a listed directory is copied as a relative link when what it reaches is inside the same source. Empty directories are not copied.
- emu checks the list on the host when `emu run` resolves the session, before anything is seeded or copied. It checks again for each file as it reads it, so a file swapped after the check is refused. Each refusal names the path. emu refuses:
  - a source, or a file inside a listed directory, whose name or the name of any directory above it matches the deny list (case-insensitive): `.credentials.json`, `credentials.json`, `credentials`, `credentials.db`, `auth.json`, `oauth_creds.json`, `oauth*.json`, `*token*.json`, `token`, `tokens`, `*.token`, `google_accounts.json`, `access_tokens.db`, `.claude.json*`, `.netrc`, `_netrc`, `.git-credentials`, `.npmrc`, `.pypirc`, `.pgpass`, `.env`, `.env.*`, `.ssh`, `.gnupg`, `.aws`, `.docker`, `.kube`, `.password-store`, `Keychains`, `*.keychain`, `*.keychain-db`, `id_rsa*`, `id_dsa*`, `id_ecdsa*`, `id_ed25519*`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `.envrc`, `.dev.vars`, `*.env`, `credentials.toml`, `credentials.tfrc.json`, `.vault-token`, `.sentryclirc`, `*.p8`, `*.ppk`, `*.jks`, `*.kdbx`, `*.tfstate*`, `sessions`, `transcripts`, `history`, `.*history*`, `fish_history`, `*.jsonl`, `*.db`, `*.sqlite`, `*.sqlite3`;
  - a source that is, lies in or contains one of these stores below your home: `~/.config/emu` (the env file of provider keys and this policy), `~/.claude/projects`, `~/.claude/todos`, `~/.claude/shell-snapshots`, `~/.claude/statsig`, `~/.claude/ide`, `~/.codex/log`, `~/.gemini/tmp`, `~/.config/gh`, `~/.config/gcloud`, `~/.config/op`, `~/.local/share/keyrings`, `~/Library/Keychains`, `~/Library/Cookies`, and emu's own config, state and temp directories wherever `EMU_CONFIG`, `EMU_STATE` and `EMU_TMP` put them;
  - a path whose spelling as written (through a symlinked parent) is or lies below one of those stores, even when its resolved path is not;
  - a symlink inside a listed directory that leads outside it or to nothing, and a special file (socket, FIFO, device);
  - a source outside your home without `to`, a source that is or holds your whole home, and a missing source;
  - a destination outside HOME;
  - a destination on a path emu reserves in HOME: `~/emu-outbox` (the outbox), `~/emu-handoff.md` (the handoff note), `~/work` and `~/.emu` (the macOS VM guest's workspace and emu's files), and `~/.emu-seed.*` (the refresh's staging directory). The staged GitHub context lies outside HOME (`/emu-context`, `/private/var/emu-context`) and the container workspace is `/work`, so no destination reaches them;
  - two entries landing on the same path, or one inside the other;
  - files totalling more than 64 MiB.
- A denied file inside a listed directory fails the run; it is not skipped. List the narrower paths you need: for example `~/.omp/agent/agents` and `~/.omp/agent/AGENTS.md` rather than `~/.omp/agent`, which holds the logins.
- The deny list guards against listing too much; it is not a scanner. A file with another name that holds a secret is copied.
- Skill and agent-definition directories (`~/.claude/skills`, `~/.omp/agent/agents`) can be listed. They are executable instructions. The agent can edit its own copy, and the edit lasts only until the session ends.
- With nothing listed and nothing placed before, no refresh runs and no extra container starts.
- On docker the refresh runs in a network-less hardened container as the agent user, with the HOME volume mounted. On the macOS VM driver the host queues the files, and the guest applies them after the workspace and before the tool.
- `emu rm` drops the record along with the HOME it describes.

## Commit attribution

A session's HOME holds none of your tool settings files, and emu does not carry them: they hold hooks, permissions, status lines, plugins and host paths that should not run in a session. The exception is whether the tool puts an AI attribution trailer (`Co-Authored-By: ...`) on its commits. emu carries that rule from the host where the tool has one. It does not set one of its own: it neither adds nor strips trailers, and `emu import` takes commits as they were written. A repo's own commit hooks do not run in a session; `commit_msg_hook` ([policy keys](policy-keys.md)) is the way to run one there.

- **claude:** at each session start emu reads `attribution` and `includeCoAuthoredBy` from three files, lowest precedence first: your user settings (`$CLAUDE_CONFIG_DIR/settings.json`, else `~/.claude/settings.json`), then the repo's `.claude/settings.json` and `.claude/settings.local.json` in the host working tree, tracked or not, since a clone lacks an untracked one.
  - A later file's value wins, as in Claude Code. Two `attribution` objects merge key by key (`commit`, `pr`, `sessionUrl`; other keys are dropped). `false` and an object replace each other whole.
  - emu passes only those keys to claude as `--settings '<json>'`, for example `--settings '{"includeCoAuthoredBy":false}'`. Claude Code then applies its own rule between them: `includeCoAuthoredBy: false` is ignored once `attribution` sets `commit` or `pr`.
  - Nothing is written to HOME. `--settings` ranks above the clone's own settings files and below managed settings; emu does not read the host's managed settings.
  - A host that sets neither key adds no `--settings`; the session runs as before.
  - A file that is not a JSON object, or that holds either key with the wrong type, is named on stderr and contributes nothing. The session still starts, as `claude -p` skips such a file.
- **codex** (0.173.0): has no local setting. The trailer follows your ChatGPT account's own commit-attribution setting, which codex asks OpenAI for during a turn. A session signed in to the same account follows the same setting. With an API key, or when codex cannot read the setting, it adds no trailer.
- **omp** (19.4.1) and **gemini** (0.72.0): neither adds an attribution trailer or has a setting for one, so there is nothing to carry.
