# Import controls

This page details how work leaves a session and what emu checks on the way. The summary is in the
[security model](../security.md#model).

## Importing

### Getting work out

`emu import` exports a bundle from a network-less container. It fetches the bundle's objects on the host with hooks
disabled and fsck on, and stores the branches as `refs/agent/<slug>/*`. Nothing is checked out or merged. The branches
of a workspace off the repo's own route go under `emu-<route>/` there ([Routes](running.md#routes)). A session's branch
with such a name refuses the import.

**Every imported commit is untrusted code.**

#### Work outside a branch

Work that is not on a normal branch is kept too:

| Work | Arrives on |
| --- | --- |
| Uncommitted work | `emu-wip-export` |
| Commits on a detached HEAD or in an unfinished rebase | `emu-detached-head` / `emu-rebasing-head` (the import says so) |
| Stash entries, and commits only a tag of the agent's holds | `emu-stash/<n>`, `emu-tag/<name>` |
| Uncommitted work of a `git worktree` inside the clone | `emu-wip-worktree/<name>` (see [Workspaces](workspaces.md#worktrees-in-a-session)) |

The head branch names are emu's own: commits that only a branch already so named holds move to
`emu-earlier-head/<commit>`. A worktree's branches import like any other.

A git repository nested in the workspace is not brought back. emu names it and keeps the workspace until `--force`.

#### Blocked paths

A branch that changes or deletes a blocked path blocks the whole import (exit 1, no refs written) unless you pass
`--accept-risky`.

| Kind | Blocked paths |
| --- | --- |
| git hooks and checkout config | hooks, `.githooks/`, `.husky/`, `.pre-commit-config.yaml`, `.gitattributes`, `.lfsconfig`, `.gitmodules` |
| agent and harness config | `.claude/`, `.codex/`, `.gemini/`, `.agents/`, `.mcp.json`, `AGENTS.md`, `AGENTS.override.md`, `CLAUDE.md`, `.raven/`, `.omp/`, `.opencode/`, `.continue/`, `.roo/`, `opencode.json`, `.cursorrules`, `.windsurfrules`, `.clinerules`, `.aider.conf.yml`, `.github/copilot-instructions.md` |
| editor config | `.vscode/`, `.zed/`, `.idea/`, `.devcontainer/` |
| environment files | a root `.env` or `.env.*` |

Build files, scripts, toolchain files, other dotfiles, symlinks, submodules and newly executable files are listed for
review. A changeset (`.changeset/*.md` other than `README.md`) is not listed as a dotfile when it is deleted or left a
non-executable regular file. Container build files are listed too, since their steps run on the owner's engine when
they build. Names match in any case:

- `Dockerfile` and `Containerfile` at any depth, also `Dockerfile.<name>`, `Dockerfile-<name>`, `Dockerfile_<name>` and
  `<name>.Dockerfile`;
- `compose.yaml`, `compose.yml`, `docker-compose.yml`, `docker-compose.yaml` and variants such as
  `compose.override.yaml` or `docker-compose-dev.yml`;
- `docker-bake.hcl`, `docker-bake.json` and variants such as `docker-bake.override.hcl`.

A container build file under `.devcontainer/` blocks as editor config. One under `.github/` is listed as
`build, CI or toolchain`. A changed submodule pointer is listed even when `.gitmodules` or git config says to ignore
the submodule.

#### Secret scan

The host's `gitleaks` scans each branch's commits since it left `HEAD` (a merge commit against its first parent).

- It runs `gitleaks git` from `PATH` (`brew install gitleaks`) in a temporary directory of emu's, on the repo's git
  directory.
- It uses emu's copy of gitleaks' default rules (8.30.1), with `--ignore-gitleaks-allow`, so a newer `gitleaks` on the
  host brings no new rules. The repo's `.gitleaks.toml`, `.gitleaksignore` and `gitleaks:allow` comments are ignored,
  and nothing from the repo runs.
- No path is exempt. gitleaks' own defaults leave out images, fonts, lockfiles, `node_modules` and more; emu scans them.
  Of a `go.sum`, the lines of the form `module version h1:hash=` are no finding of the rule `generic-api-key`.
- Compressed content, such as an archive's files, and UTF-16 text are not read.
- git runs with hooks, `fsmonitor`, `textconv` and external diff drivers off. Your `color.*`, `log.*`, `diff.*` and
  `format.pretty` settings do not change what is scanned.
- A renamed file is scanned as a new file, so moving a file that holds a finding blocks again.
- A file whose name ends in a backslash cannot be read by gitleaks: adding or changing one is a failed scan.
- A finding is reported by file, line, rule and commit, never by value.
- A finding, or a scan that fails, blocks the whole import until [`--accept-secrets`](#secret-acceptance). `--accept-risky`
  does not cover it. A pushed secret stays in the public history.
- A finding you reviewed can be [acknowledged](#acknowledging-a-finding) instead.
- Without `gitleaks` on `PATH`, the report says `secret scan skipped: gitleaks not installed` and the import goes ahead.

##### Acknowledging a finding

A false positive, such as a fake key in a test file, can be acknowledged once. The import report prints a line for each
open finding. Add that line to `acknowledged_secrets` in the repo's table of the host policy file:

```toml
[repo."/abs/path/to/repo"]
acknowledged_secrets = [
  "<40 hex digits>:testdata/sample.pem:private-key:1",
]
```

An entry is `COMMIT:PATH:RULE:LINE`. It covers the one finding with exactly that commit, path, rule and line. A commit's
name fixes its content, so the same file in a rewritten or later commit blocks again.

- `emu import`, `emu review` and `emu land` honor the list. A task's workspace uses its repo's list. Nothing in the repo
  can add to it.
- So does the [scan of the history](session-contents.md#secret-scan-of-the-history) a new clone or a sync gets, whose
  refusal prints the same lines.
- The report counts the acknowledged findings. The `emu land` window lists each one under what the host policy accepted.
- Removing an entry makes its finding block again at the next import.
- A failed scan blocks whatever the list holds.

Some findings get no line and always block:

- one in the commit emu makes of uncommitted changes (the tip of `emu-wip-export` or of an `emu-wip-worktree/<name>`),
  since the next import makes another commit;
- one in a path that is not UTF-8, or that holds U+FFFD;
- one on a branch that deletes a file whose name ends in a backslash, since gitleaks may then name the wrong commit;
- one in a repository with SHA-256 object names.

#### Every commit is checked

The assessment covers every commit of the imported range, beyond the diff from the base to the tip. A hook or build
script added in one commit and removed in a later one is still in the history the owner merges, and is checked out on a
rebase, bisect or cherry-pick. So it blocks, or is listed with `; only in commit <sha12>` (the oldest commit carrying
it), and `emu review --branch` names such paths.

Merge commits are read against each parent. A path a merge takes unchanged (content and mode, or absence) from a parent
the host's own history holds is left out, with its secret findings and hidden characters, so merging the host's branch
does not flag your changes. The branch's final state is compared with every merge base it has with `HEAD`.

The lists are not exhaustive. Any file can run on the host through a tool that reads it.

#### Merging safely

Merge with the command `emu import` and `emu review --branch` print: `git -c core.hooksPath=/dev/null merge ...`, plus a
`-c` for each filter and merge driver your git config defines (`filter.<name>.smudge=`, `.clean=`, `.process=` and
`.required=false`; `merge.<name>.driver=false`). Why:

- Hooks symlinked into the repo, or a `core.hooksPath` inside it, would be the agent's versions. `--no-verify` still
  runs `post-merge`.
- The branch's `.gitattributes` picks which of your filters and merge drivers run on its files. That includes
  git-lfs's smudge, which fetches from the URL in the branch's `.lfsconfig` and writes bytes nobody reviewed.

With them off, each file is written as committed (a git-lfs file as its pointer), and a file one of your merge drivers
would merge is a conflict. `emu land` does the same.

### Risky-path acceptance

`--accept-risky` lets every blocked path through: hooks, agent config, `context` and `block_paths`. It does not cover
secrets. Only a person at a terminal can use it (see [Lead agents](lead-agents.md#lead-agents)), unless the repo's
`unattended_overrides` names `accept-risky` ([Unattended use](../guides/unattended-use.md)).

For finer control, a repo's `accept_risky_paths` names paths whose changes, deletions included, an import lets through.
It lives in the host policy file and is never read from the repo. Typical entries are agent instruction files
(`AGENTS.md`, `CLAUDE.md`) and skill directories (`.agents/`, `.raven/`). Such files are instructions that the next
agent to open the repo, on the host too, reads and acts on. Accepting them decides what that agent will be told.

How entries match:

- Each entry covers that path and everything below it, but the most specific path wins.
- Hook and agent-settings paths (`.githooks/`, `.husky/`, `.raven/git-hooks/`, `.claude/hooks/`,
  `.claude/settings.json`, `.pre-commit-config.yaml`, `.mcp.json`, ...) below a named directory still block until they
  are named themselves. Naming `.raven/` leaves `.raven/git-hooks/` blocked.
- A path declared as `context` is never accepted by it. A committed change to one blocks the import as
  `context <entry>: committed in the session`, whatever else it matches, until `--accept-risky`.

The import report lists each accepted path and each still-blocked path. One still-blocked path stops the whole import.
`emu review` lists accepted paths the same way.

The repo key `block_paths` adds the owner's own blocked paths. Entries are literal root-relative paths, with the same
checks as `accept_risky_paths`, and are reported as `block_paths <entry>`. Only a strictly deeper `accept_risky_paths`
entry accepts a path below one.

Paths are matched in any case, and `block_paths`, `context` and the built-in lists also match other Unicode spellings
that macOS opens as the same file, such as a ligature for two letters.

### Secret acceptance

`emu import --accept-secrets` lets every open secret finding and failed scan through. It always needs a person at a
terminal: `accept-secrets` in `unattended_overrides` is a policy error.

- A branch with a blocked path and a secret finding needs both `--accept-risky` and `--accept-secrets`. The refusal names
  the flags the import needs.
- An [acknowledged finding](#acknowledging-a-finding) needs no flag, unattended or not. A failed scan cannot be
  acknowledged.
- `emu import --task NAME` takes both flags in the same way.
- `emu log` shows which flags an import was given.

`emu land` takes neither flag. It scans the commits again, and its window lists the blocked paths and the secret scan's
result of each commit, whatever flags the import had. Your confirmation in the window accepts both.

## From session to push

A session has no remote. Work leaves it through `emu import` and is pushed from the host:

1. `emu import` stores the branches as `refs/agent/<slug>/*`.
2. `emu review` shows them. See [Reviewing](#reviewing) below.
3. Merge it yourself by the full commit, or let `emu land --branch NAME` do it after you confirm. See
   [Landing](#landing) below. `emu land --import` runs steps 1 to 3 behind that confirmation.
4. Push from the host, with the host's credentials. Session commits are unsigned; sign on the host if the repo requires
   it.

emu pushes only through `emu land --push`: one commit you confirmed, to a branch emu names on the remote your policy
names ([Pushing a commit for a pull request](landing.md#pushing-a-commit-for-a-pull-request)). The pushed branch runs CI
with what your workflows give it, before any merge. There is no `emu push` command.

### Reviewing

Review covers the gate paths too (`scripts/`, `justfile`, CI config), along with the paths the import blocks. A host
gate run on an imported branch executes agent-written code with the host's credentials.

Merge by the full commit that `emu review --branch` and the import report print, never by `refs/agent/<slug>/<branch>`.
A later import (`emu schedule` imports after every clean run) rewrites that ref in place. The report and `emu review`
show when a ref moved ([The branch view](review.md#the-branch-view)).

### Landing

`emu land --branch NAME` merges with hooks off after you confirm in emu's own window (`emu-confirm`) with Touch ID or
your login password. Nothing skips it, and the confirmation is the review a landing needs. Another process cannot answer
that prompt, unlike a question at a terminal (an agent in a pseudo-terminal passes one) or a dialog (another process can
click it). With `--apply` it stages the changes for you to commit and sign instead.

It refuses a moved branch or tip, an unclean host tree, a conflict and a quarantined repo. A killed landing is undone by
`emu land --abort` or finished by a rerun ([Landing a commit](landing.md#landing-a-commit)).

On a Linux host there is no such window, so `emu land` lands nothing. It refuses with the hooks-off merge command to run
yourself ([Merging safely](#merging-safely)).

### Checks on imported commits

emu runs some checks on imported commits, in three places. Some checks it does not run at all.

#### On the host, reading data only

The risky-path assessment and the `gitleaks` secret scan. They execute nothing from the repo.

#### In a container or a throwaway VM, executing the repo's code

This runs the repo's `verify` policy key, for example `verify = "just check-repo"`. It is set in the host policy file and
never read from the repo. After the refs are written, `emu import` runs it against each branch tip, with no provider
keys and no host path, and only the registry proxy and any `verify_allow` hosts as network. A failure flags the branch
and never blocks the import. See [Verifying imported branches](verify.md#verifying-imported-branches).

#### In the session, as advice

The repo's `commit_hook` and `commit_msg_hook` policy keys run on every commit the agent makes. `git commit --no-verify`
skips them and nothing records a pass, so they check nothing for you (see
[Commit hooks in the session](review.md#commit-hooks-in-the-session)).

#### Not run anywhere by emu

- the repo's own hooks (pre-commit, commit-msg, pre-push);
- whatever of its gate (privacy patterns, license metadata, links, formatting, lint, tests) and attribution scans the
  `verify` command does not cover.

Inside a session these run only if the agent runs them or a commit hook key names them, which is advice. Run them on the
host before pushing, knowing they execute agent-written code, or put them in `verify`. Otherwise CI is the first place
they run, after the branch is public.

Check attestations and verified-cache pre-push stamps are **not carried** from a session. A session cannot produce a
valid one: its gate stops at the first stage that needs Docker, and only the host's wrapper writes the stamp. Both are
regenerated on the host, on the imported SHA.

### GitHub access

`api.github.com` stays denied in `--net dev`, and a session has no `gh` and no GitHub token. The one exception to the
denial is a `[credential]` table you declare for that host: the dev sessions of a repo that lists it read the host
through the key forwarder, and still hold no token ([Host credentials](logging-in.md#host-credentials-credential)).

On the container and macOS VM routes, the host reads issues and PRs for the session with its own `gh`, and files the
session's drafts after the owner confirms each (see [GitHub issues and the outbox](github-outbox.md)).
