# Owner config in HOME

A session's HOME is per repo and starts empty, without the instructions, skills and agent definitions in your own home (`~/.claude/CLAUDE.md`, `~/.omp/agent/AGENTS.md`, `~/.omp/agent/agents/`). The global policy key `home_seed` copies chosen host files and directories into it at every session start, on the docker and macOS VM drivers.

[The first attended run](#the-offer-at-the-first-attended-run) offers to fill it in.

- Each entry is `{ from = "...", to = "..." }`.
  - `from` is `~/PATH` or an absolute host path, a file or directory.
  - A source in your home lands at the same path below the session's HOME (`~/.claude/CLAUDE.md` becomes `/home/agent/.claude/CLAUDE.md`).
  - `to`, relative to the session's HOME, puts it elsewhere. It is required for a source outside your home, as written or after symlinks are followed.
- The copy is one-way and fresh: each start deletes the previous start's copies and copies the host's current files. A session's edit lasts until the session ends and never reaches the host. A file dropped from a listed directory is deleted from HOME at the next start.
- The refresh deletes only paths it placed, from a host record (`$EMU_STATE/home-seed/<slug>` for docker, `home-seed.applied` in the VM store), never anything the session wrote. `emu rm` drops the record with HOME.
  - Files the session or tool writes beside seeded ones stay, such as a login next to seeded settings.
  - A seeded path the session turned into a directory is replaced whole.
  - A directory that the deleted copies leave empty is deleted too, so a listed directory can become a file or a symlink on the host.
  - A regular file or directory at a new destination that emu did not place (such as settings the tool wrote before you listed it) is left, named on stderr, and the session start is refused. Delete it in HOME to let the seed land. A context file that holds only emu's pointer to its guide, which every container session writes, is replaced.
  - A symlink or a file in the way of a seeded path (as parent or destination) is removed and replaced, never followed, so a session cannot keep its own copy that way. A failed removal refuses the start.
  - A recorded path below a symlink or non-directory is not deleted through it.
  - `seeding HOME from home_seed` is printed only after every path was placed (the VM driver prints a count).
- A `.git` directory or file at any depth below a listed directory is skipped.
- File modes are kept, so hook scripts stay executable. A symlink in a listed directory is copied as a relative link when its target is inside the same source. Empty directories are not copied.
- emu checks the list when `emu run` resolves the session, before anything is copied, and again as it reads each file, so a swapped file is refused. Each refusal names the path. emu refuses:
  - a source, or a file in a listed directory, whose name, or the name of any directory above it, matches the deny list (case-insensitive): `.credentials.json`, `credentials.json`, `credentials`, `credentials.db`, `auth.json`, `oauth_creds.json`, `oauth*.json`, `*token*.json`, `token`, `tokens`, `*.token`, `google_accounts.json`, `access_tokens.db`, `.claude.json*`, `.netrc`, `_netrc`, `.git-credentials`, `.npmrc`, `.pypirc`, `.pgpass`, `.env`, `.env.*`, `.ssh`, `.gnupg`, `.aws`, `.docker`, `.kube`, `.password-store`, `Keychains`, `*.keychain`, `*.keychain-db`, `id_rsa*`, `id_dsa*`, `id_ecdsa*`, `id_ed25519*`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `.envrc`, `.dev.vars`, `*.env`, `credentials.toml`, `credentials.tfrc.json`, `.vault-token`, `.sentryclirc`, `*.p8`, `*.ppk`, `*.jks`, `*.kdbx`, `*.tfstate*`, `sessions`, `transcripts`, `history`, `.*history*`, `fish_history`, `*.jsonl`, `*.db`, `*.sqlite`, `*.sqlite3`;
  - a source that is, lies in or contains one of these stores below your home: `~/.config/emu` (provider keys and this policy), `~/.claude/projects`, `~/.claude/todos`, `~/.claude/shell-snapshots`, `~/.claude/statsig`, `~/.claude/ide`, `~/.codex/log`, `~/.gemini/tmp`, `~/.config/gh`, `~/.config/gcloud`, `~/.config/op`, `~/.local/share/keyrings`, `~/Library/Keychains`, `~/Library/Cookies`, and emu's config, state and temp directories wherever `EMU_CONFIG`, `EMU_STATE` and `EMU_TMP` put them;
  - a path whose spelling as written (through a symlinked parent) is or lies below one of those stores, even when its resolved path is not;
  - a symlink in a listed directory that leads outside it or nowhere, and a special file (socket, FIFO, device);
  - a source outside your home without `to`, a source that is or holds your whole home, and a missing source;
  - a destination outside HOME;
  - a destination emu reserves: `~/emu-outbox`, `~/emu-handoff.md`, `~/work` and `~/.emu` (the macOS VM guest's workspace and emu's files), and `~/.emu-seed.*` (staging). The GitHub context and container workspace lie outside HOME (`/emu-context`, `/private/var/emu-context`, `/work`), so no destination reaches them;
  - two entries landing on the same path or one inside the other;
  - files totalling more than 64 MiB.
- A denied file inside a listed directory fails the run. List narrower paths, such as `~/.omp/agent/agents` and `~/.omp/agent/AGENTS.md` instead of `~/.omp/agent`, which holds the logins.
- The deny list matches names alone. After it, the host's `gitleaks` scans what the files hold
  ([Secret scan of copied files](#secret-scan-of-copied-files)).
- Skill and agent-definition directories (`~/.claude/skills`, `~/.omp/agent/agents`) can be listed. They are executable instructions, and the agent can edit its copy until the session ends.
- With nothing listed and nothing placed before, no refresh runs and no extra container starts.
- On docker the refresh runs in a network-less hardened container as the agent user with the HOME volume mounted. On the macOS VM driver the host queues the files and the guest applies them after the workspace and before the tool.

## The offer at the first attended run

An `emu run` at a terminal looks for your own instructions for the tool it starts when the policy file does not set
`home_seed`. It lists what it finds and asks once whether to copy them into sessions. A yes adds the `home_seed`
entries to `policy.toml`, so every repo's sessions get them, starting with this one.

| Tool | Looked for |
|---|---|
| claude | `CLAUDE.md`, `skills`, `commands` and `agents` in `~/.claude`, or in `$CLAUDE_CONFIG_DIR` |
| codex | `AGENTS.md`, `AGENTS.override.md`, `prompts`, `agents` and each skill in `skills`, in `~/.codex` or `$CODEX_HOME`; `~/.agents/skills` |
| gemini | `GEMINI.md`, `skills`, `commands` and `agents` in `~/.gemini` |
| omp | `AGENTS.md`, `skills`, `commands` and `agents` in `~/.omp/agent`, or in `$PI_CODING_AGENT_DIR` |

- Settings files, `~/.claude.json`, logins and session stores are never offered.
- Skills, commands and agent definitions are instructions an agent executes. The agent can edit its session's copy until
  the session ends.
- Each path goes through the checks above first, the secret scan included. A directory that fails one, such as one
  holding a denied file, is left out of the offer and named with the reason.
- codex skills are listed one by one, because codex unpacks skills of its own into the same directory. Add a later skill
  to `home_seed` yourself.
- A no writes nothing to the policy file, and emu does not ask again for any tool. The answer is the file
  `$EMU_HOST_STATE/home-seed-declined`; delete it to be asked again.
- The offer covers the tool of that run. Once `home_seed` is set, also to `[]`, emu does not ask, so add another tool's
  paths yourself.
- Under `--no-input`, without a terminal, in tasks and in scheduled runs emu asks nothing.
- When the policy file cannot be edited, emu prints the lines to add and starts the session without them.

## Secret scan of copied files

`emu run` scans the files of `home_seed`, [`siblings`](build-output.md#sibling-directories-siblings) and policy
[`context`](build-output.md#agent-instructions-kept-out-of-git-context) with the host's `gitleaks` before it copies
anything. It uses the rules of [an import's scan](import-controls.md), and ignores `gitleaks:allow` comments too.

- A finding refuses the start. The refusal names the file, the line and the rule, never the value.
- A scan that fails refuses the start.
- Without `gitleaks` on `PATH`, a note says that nothing was scanned and the start goes on.
- The scan runs last. A start that another check refuses scans nothing.
- An unchanged file is not scanned again. emu keeps the findings in `$EMU_STATE/secret-scan.json` (mode 600), by a digest
  of the file's name and content. A new `gitleaks` or a new rule set starts the list over, and an entry unused for 30
  days is dropped.
- No path is exempt, but `gitleaks` passes over a file with an archive's name (`.zip`, `.gz`) and one whose first bytes
  are those of an archive, a PDF, a font or a program. It does not read UTF-16 text either. Images are scanned.

For `--include` and policy `include` a finding is [a warning](build-output.md#extra-paths-in-the-clone-include). The
siblings an import's verify run gets are scanned the same way, and a finding there means that verify does not run.

## Commit attribution

A session's HOME holds none of your tool settings files, which hold hooks, permissions, status lines, plugins and host paths. The exception is the AI attribution trailer (`Co-Authored-By: ...`): emu carries your rule where the tool has one, never adds or strips trailers itself, and `emu import` takes commits as written. A repo's commit hooks do not run in a session; use [`commit_msg_hook`](policy-keys.md).

- **claude:** at each start emu reads `attribution` and `includeCoAuthoredBy` from, lowest precedence first, your user settings (`$CLAUDE_CONFIG_DIR/settings.json`, else `~/.claude/settings.json`), then the repo's `.claude/settings.json` and `.claude/settings.local.json` in the host working tree, tracked or not.
  - A later value wins, as in Claude Code. Two `attribution` objects merge by key (`commit`, `pr`, `sessionUrl`; others dropped). `false` and an object replace each other whole.
  - emu passes only those keys as `--settings '<json>'`, such as `--settings '{"includeCoAuthoredBy":false}'`. Claude Code ignores `includeCoAuthoredBy: false` once `attribution` sets `commit` or `pr`.
  - Nothing is written to HOME. `--settings` ranks above the clone's settings files and below managed settings; the host's managed settings are not read.
  - A host setting neither key adds no `--settings`.
  - A file that is not a JSON object, or holds either key with the wrong type, is named on stderr and ignored; the session still starts.
- **codex** (0.173.0): no local setting. The trailer follows your ChatGPT account's attribution setting, which codex asks OpenAI for during a turn. With an API key, with the shared codex login, or when codex cannot read it, no trailer.
- **omp** (19.4.1) and **gemini** (0.72.0): no trailer and no setting.
