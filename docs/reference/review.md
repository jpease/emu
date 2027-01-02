# Reviewing imported work

```sh
emu review [--workspace NAME | --task NAME] [--branch NAME] [repo]
```

Contents:

- [A running session](#a-running-session)
- [The branch view](#the-branch-view)
- [The import report](#the-import-report)
- [Limits on imported data](#limits-on-imported-data)
- [Cached analysis](#cached-analysis)
- [Review JSON (`emu review --json`)](#review-json-emu-review---json)
- [Import pre-check in the session](#import-pre-check-in-the-session)
- [Commit hooks in the session](#commit-hooks-in-the-session)

`emu review` shows imported work so you can read it before you land it.

- Without `--branch`, it lists the branches `emu import` brought back (`refs/agent/<slug>/*`) with their import reports.
- With `--branch NAME`, it shows that branch's import report, its commits and the diff from where it left `HEAD`, through git's pager.
- With `--workspace NAME`, it reviews the branches of that [named workspace](workspaces.md#named-workspaces), and the commands it lists carry the flag.
- With `--task NAME`, it reviews the branches of the repo's task NAME (`refs/agent/<task workspace>/*`, see [Delegated tasks](delegated-tasks.md)), with the reviewed-tip record and verify results of the task's workspace. The commands it lists carry `--task NAME`. A task with nothing imported is refused, naming `emu import --task NAME`.

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, in a repo with nothing imported yet:

```text
$ emu review
error: nothing imported for /path/to/repo yet (refs/agent/repo-67341f/* is empty)
  try: emu import
```

Paths shortened: `/path/to/repo` stands for the repo's real path. The command exited 1.

## A running session

`emu diff [--workspace NAME | --task NAME] [repo]` shows the work of a session that is still running, against its seed. The session
goes on. Nothing is imported, checked or recorded, so read the work again with `emu review` after the import.

- It shows the commits on the checked-out branch, then one diff from the seed to the files on disk. Untracked files are
  in it. Ignored files, build output and the policy's `context` copies are not.
- The seed is the newest commit the branch shares with what the host gave the clone. Commits from `emu sync` that the
  session merged are therefore not in the diff.
- A linked worktree (`git worktree add`) with work of its own gets a section of its own.
- The end names what is not shown: branches with commits that no work tree has checked out, and git repositories inside
  a work tree.
- A binary file is named without its content. So is a text file that the session marked binary in `.gitattributes`.
- The first line names the route and the workspace. `--workspace NAME` picks a
  [named workspace](workspaces.md#named-workspaces), and `--task NAME` a [task](delegated-tasks.md).
- Control characters are escaped as in `emu review`, and a terminal gets git's pager.
- The diff ends at 8 MiB, or at what one minute could read. A warning says so.
- Without a running session it refuses and names `emu review`. While a session starts or ends, it refuses too.

git runs inside the session's container or VM, as the session's own user. Everything below the first line is the
session's text, and a hostile session can print anything there. The [import](import-controls.md) is what checks the work.

## The branch view

- The diff header names the full tip commit.
- After the commit list, `--branch` names every path some commit changed that the final diff does not show (added and removed, or changed and reverted). For each it gives the commits and the `git -C <repo> log -p --root --diff-merges=separate --ignore-submodules=none --text --no-ext-diff --no-textconv <revs> -- <path>` that shows it.
- Each branch's `state:` line gives its state ([Listing workspaces](workspaces.md#listing-workspaces)) and verify class, with the base's result beside a flag, such as `state: imported; verify flagged (base fails too)` ([The base commit](verify.md#verifying-imported-branches)).
- The last lines are two commands:
  - `emu land --branch NAME <repo>` (with `--task NAME` for a task). It appears on macOS only, where emu-confirm exists. It is left out for a branch already landed or pushed, one whose verify result flags it, and one whose name sanitizing would change;
  - a merge command pinned to the commit: `git -C <repo> -c core.hooksPath=/dev/null merge <full-sha>`, with the repo's filters and merge drivers turned off ([Merging safely](import-controls.md#merging-safely)).
- `emu import` prints the same `Land:` and `Merge:` lines per branch. Nothing emu prints suggests merging by ref name, because a later import can move the ref.
- The import report marks each ref it moved (`moved <branch>: <old12>..<new12>`) or deleted (`removed <branch> (was <old12>)`), read before the refs are written.
- On a terminal, `--branch` records the commit it showed in `$EMU_STATE/reviewed/<slug>.json` (`{"branches": {NAME: {"sha", "time"}}}`, mode 0600). `emu rm` of the last workspace drops it. When the tip has moved since, `emu review` and the import report say `reviewed at <sha12>; tip is now <sha12>`.

## The import report

An import report lists three groups of changes per branch. [Import controls](import-controls.md#blocked-paths) lists the paths in each.

- `HOOKS AND AGENT CONFIG`: changes to hooks, git checkout config, and agent or editor config. They block the import. Git checkout config is `.gitattributes`, `.lfsconfig` and `.gitmodules`, which pick the filters and merge drivers git runs on a merge or checkout.
- `ACCEPTED BY HOST POLICY`: changes the repo's `accept_risky_paths` lets through, each naming the entry that accepted it. A path declared as context is never here.
- `REVIEW BEFORE BUILDING`: the files to read before building, each with its reason: `build, CI or toolchain`, `container build`, `dotfile`, `symlink`, `submodule` or `made executable`. A [changeset](landing.md#the-pull-request-draft-of-a-series) (`.changeset/*.md` other than `README.md`) is not listed as a `dotfile` when it is deleted or left a non-executable regular file.

One blocking change stops the whole import (exit 1, no refs written). The refusal's `try:` line is the `git log -p` review of the first blocked branch. To accept it, see [Risky-path acceptance](import-controls.md#risky-path-acceptance). A secret finding or a failed scan stops it too, and has its own flag ([Secret acceptance](import-controls.md#secret-acceptance)).

`emu review` reads the policy file too and lists accepted changes the same way:

```text
   HOOKS AND AGENT CONFIG (run on commit, merge or agent start):
     .raven/git-hooks/pre-commit  (git hooks)
   ACCEPTED BY HOST POLICY (do not block; review before merging):
     AGENTS.md  (agent config; accept_risky_paths AGENTS.md)
```

The assessment reads [every commit of the imported range](import-controls.md#every-commit-is-checked), with one `git log --raw`.

Between the flags and the secret scan, the report lists each file whose added lines carry hidden or bidi characters anywhere in the imported range (`git log -p`, streamed), once, with the number of characters. Lines a merge takes unchanged from the host's history are left out ([every commit is checked](import-controls.md#every-commit-is-checked)). This flags the branch for review and never blocks:

```text
   HIDDEN OR BIDI CHARACTERS (not visible in a diff):
     docs/notes.md  (12)
```

`emu review --json` carries the same list as `"hidden": [{"path", "count", "untrusted"}]`.

An import report ends with the [secret scan](import-controls.md#secret-scan). `emu review` reruns it on the current refs:

```text
   secret scan: clean (gitleaks)
   secret scan skipped: gitleaks not installed
   SECRET SCAN FAILED (gitleaks): <first error line>
   SECRETS (gitleaks; values not shown; a pushed secret stays in the history):
     config/prod.env:1  aws-access-token  commit 0123456789ab
   secret findings acknowledged by host policy (acknowledged_secrets): 2
   To acknowledge a false positive, add its line to acknowledged_secrets = [...] in the repo's table of the host policy file:
     "0123456789abcdef0123456789abcdef01234567:config/prod.env:aws-access-token:1",
```

When every finding is acknowledged, the report says `secret scan: no open finding (gitleaks)` and the count. See
[Acknowledging a finding](import-controls.md#acknowledging-a-finding).

The `--branch` diff shows the secret like any other line.

Nothing is checked out and nothing in the repo runs: git runs with hooks, `fsmonitor`, external diff drivers and `textconv` off. emu cleans the agent's text before printing it:

- Control characters are dropped.
- C1 controls and every character a terminal does not draw are shown as `<U+XXXX>`: zero-width and other format characters, bidi controls, soft hyphen, BOM, the tag block U+E0000-E007F, variation selectors, line and paragraph separators, the blank fillers, noncharacters.
- A path, branch name, rule id or other single-line field also shows newline, carriage return and tab as `\n`, `\r` and `\t`, so it can't start a line that reads like part of the report.
- A draft may not carry these characters in a title, label or key. A body may not carry the tag block, noncharacters, the blank fillers, controls, C1 or bidi controls. It may carry U+200D, U+200C and the other invisible format characters, which its preview shows as `<U+XXXX>`.

Every imported commit is still untrusted code (see [Model](../security.md#model)).

## Limits on imported data

- `emu import` fetches the bundle into a quarantine object directory (`<git dir>/objects/emu-quarantine-*`, with the repository's own as its alternate). It moves the pack into the repository only when the import goes ahead, so a blocked or refused import leaves no object behind.
- Before the reports, it sizes the new objects from their headers, inflating nothing.

  | Size | Result |
  | --- | --- |
  | New blobs inflate to more than the free-space budget that caps the bundle | refused, whatever flags are given |
  | A branch adds a file over 256 MiB inflated | refused, whatever flags are given, because the hidden-character scan does not run on one. Five such files are named with sizes. Delete them from the workspace or add them to `.gitignore` |
  | A new blob over 50 MiB inflated | listed under `LARGE FILES` (20 shown, the rest counted; JSON `large_files`, `large_files_omitted`). Flags, never blocks |

- Every host-side git command of import and review, and the gitleaks scan, is killed after 5 minutes (`git <command> timed out after 5m0s`). A timed-out scan is `SECRET SCAN FAILED`, which blocks.
- The review diff is streamed. git is killed after 5 minutes without output. Time spent reading in the pager does not count.
- The reverted section and the JSON `reverted` and `files[].commits` name at most 100 paths, with at most 10 commits each. `commits_omitted` and `reverted_omitted` count the rest.

The bundle holds only what the host repo lacks:

- emu gives the export host commit ids: the HEAD commit, a sample of its recent history, the workspace's imported `refs/agent/<slug>/` and `refs/emu/session/<slug>/` refs and the commit the workspace was last seeded or synced at.
- The ids of the host's other branches are not sent, because the workspace's scripts are the session's to control. So work built on such a branch's commits is bundled in full.
- The bundle packs only the commits on the workspace's branches that none of those ids reach, and names the commits they build on as prerequisites. `git bundle verify` refuses it unless the repository holds each one.
- Every branch is still listed. One the host already holds is listed without objects.
- On the macOS VM route the bundle is made when the session ends. An import after the host dropped one of those commits (a deleted branch, then `git gc`) is refused until the next session exports again.

## Cached analysis

emu keeps each branch's analysis (path assessment, hidden-character and large-file scans, secret scan, counts) in `$EMU_STATE/analysis/<slug>.gob`. `emu review`, and an import of branches that did not move, then start no gitleaks and run no `git log`, `diff` or `rev-list` for them.

- An entry is used only when everything it depends on is unchanged: the branch tip and its merge base with `HEAD`, the repo's `accept_risky_paths`, `block_paths` and context paths, this emu build's risk rules and size ceilings, the gitleaks binary and version, the git binary, the repo's whole git config (`git config --list`) and the environment variables that change git's output.
- The repo's `acknowledged_secrets` is applied to the kept findings at each read, so a change to it counts at once.
- The one thing not followed is the host's own `.gitattributes`, which can only change how the diff stat marks a binary file.
- `emu land` never reads the file. A failed or skipped scan is never kept.
- The file is derived data, capped at 16 MiB (most recently used first; entries unused for 30 days go). Deleting it only costs time.

## Review JSON (`emu review --json`)

`emu review --json` prints `{"repo", "workspace_name", "current", "branches": [...]}` instead of the text. `workspace_name` is `""` for the repo's own workspace and a task's. `branches` holds every imported branch, or only the `--branch` one. Each has:

| Field | Meaning |
| --- | --- |
| `"branch"`, `"commit"` | |
| `"commits_ahead"` | null when git could not count |
| `"reviewed_commit"` | the commit `emu review --branch` last showed, null if none |
| `"moved_since_review"` | the tip is not that commit |
| `"files": [{"path", "added", "deleted", "commits", "untrusted"}]` | null counts for a binary file; `commits` are the full names of the branch's commits that changed it, newest first |
| `"reverted": [{"path", "commits", "untrusted"}]` | paths some commit changed that `files` does not show |
| `"commits": [{"hash", "author", "date", "subject", "untrusted"}]` | |
| `"hidden": [{"path", "count", "untrusted"}]` | files whose added lines carry hidden or bidi characters |
| `"blocking"`, `"accepted"`, `"review": [{"path", "why", "untrusted"}]` | |
| `"secrets": {"state": "clean|findings|skipped|failed|not_run", "failure", "findings": [{"file", "line", "rule", "commit", "untrusted"}], "acknowledged"}` | `acknowledged`, present only above 0, counts the findings `acknowledged_secrets` lists; `state` and `findings` leave them out |
| `"verify"` | below |
| `"untrusted"` | |

Every `untrusted` is true: branch names, paths, authors, subjects and verify output are the session's text. The output carries per-file line counts. It never carries the patch or a secret value. Nothing imported is an error, as in text mode. Each branch also carries `state`, `verify_result`, `verify_base` and `verify_tail` ([Listing workspaces](workspaces.md#listing-workspaces)).

`"verify"` is `{"state": "passed|failed|timed_out|could_not_start|not_run", "reason", "hint", "command", "commit", "image", "exit", "duration_ms", "timed_out", "output", "output_dropped", "untrusted", "fetch_errors", "hosts", "base"}` (classes: [Verify](verify.md#verifying-imported-branches)):

- `exit` and `duration_ms` are null for `not_run`.
- `reason` says why. For `could_not_start` it names what stopped the run, and `exit` is the client's status, `-1` when it never ran.
- `hint` is the one line for a failed command that exited 126 or 127.
- `output` is the sanitized tail of its output, and `output_dropped` the bytes before that tail that were not kept.
- `fetch_errors`, present only above 0, is how many of a `failed` or `timed_out` run's requests the registry proxy answered with a 5xx.
- `hosts`, present only with the repo's `verify_allow`, are the hosts the run reached through emu's proxy.
- `base` is the same object for the same command on the commit's base; its `commit` is the base commit. It is null when no base was looked up (a result stored before emu ran bases). It never changes `state`.

`emu review --json` also carries `"allowed_actions"`:

- On the document: `import` (`emu import REPO`, to bring back later work).
- On each branch, the next step for its `state`:

  | `state` | actions |
  | --- | --- |
  | `imported` | `review` (`emu review --branch BRANCH REPO`); `verify` when the tip has no verify result that ran; `land` |
  | `reviewed`, `published` | `verify` when the tip has no verify result that ran; `land` |
  | `landed`, `pushed` | none |

  `land` is `emu land --branch BRANCH REPO` (with `--task NAME` for a task's branch), left out when the verify result flags the tip. `emu land` still asks the owner's confirmation.

`allowed_actions` is a list of `{"action", "command"}` on `ls`, `review` and `outbox` `--json` output:

- `action` is a stable snake_case name (`import`, `review`, `verify`, `land`, `file`).
- `command` is the runnable, shell-quoted command line, derived from the item's state with the same commands a refusal's `try:` names.
- It never lists an override (`--accept-risky`, `--accept-secrets`, `--yes`, `--force`, `denied --allow`, `outbox --accept-secret`).
- A command carries no text a session wrote, except a branch name emu validated as a ref, quoted. Draft titles, bodies and file names never appear.
- A lead agent may run a listed command. The gates still apply to it.
- No `--json` command prints an error as JSON: a failure is text on stderr and a non-zero exit. So there is no `hint` field. The `try:` line of a refusal is that hint.

## Import pre-check in the session

`emu-precheck` applies `emu import`'s own rules to the session's commits. It reports the commits and paths `emu import` would block or flag, with reasons, so the agent can fix them before import.

- **Build and install.** `just build` builds `bin/emu-precheck-linux-arm64`, `bin/emu-precheck-linux-amd64` and `bin/emu-precheck-darwin-arm64`. Each is a static binary bound to the SHA-256 of `bin/emu`. `just install` copies them beside `emu`. A missing helper, or one not built for this emu, leaves the session without the pre-check.
- **Where it is.** Read-only, outside the workspace and HOME: a bind mount at `/emu-precheck` on the container route, root-owned `/private/var/emu-precheck` in the macOS VM guest. Its `policy.json` holds the host repo's HEAD at session start and the repo's `accept_risky_paths`, `block_paths`, context paths and `acknowledged_secrets`, so the pre-check passes the findings the owner acknowledged. An entry names a finding by commit, path, rule and line, and holds no secret value.
- **Usage.**
  - With no argument, it checks the session's commits against that HEAD. `--base REV` changes the base.
  - `--staged` checks the commit being made.
  - `path PATH` answers for one path and lists the accepted paths.
  - Exit 1 means `emu import` would refuse. Other failures are reported and block nothing.
- **At commit time** it runs only when the repo sets `commit_hook`. See [Commit hooks in the session](#commit-hooks-in-the-session).
- **It is no gate.** It reads the commits as they are, so a later commit that reverts a change does not clear a block. The agent can ignore its output.

## Commit hooks in the session

A repo's `commit_hook` and `commit_msg_hook` policy keys give the agent the owner's fast checks (typically format and lint) on every commit it makes in the session:

```toml
[repo."/abs/path/to/repo"]
commit_hook = "just lint"
commit_msg_hook = 'check-msg "$1"'
```

- **What runs.** `commit_hook` runs from git's `pre-commit` hook. `commit_msg_hook` runs from `commit-msg`, with the message file as `$1`. Each runs with `bash -c` in the session, in its image at the work tree's top directory, on both routes. A non-zero exit refuses the commit. The output, and a line from emu naming the key and exit status, show where `git commit` ran. There is no `pre-push` key: a session never pushes.
- **How emu installs them.** emu's own hook script sits in a directory outside the workspace and HOME that the session can't write: a read-only bind mount at `/emu-hooks` on the container route, root-owned `/private/var/emu-hooks` on the macOS VM route.
  - The session's environment points `core.hooksPath` at it through `GIT_CONFIG_COUNT`/`GIT_CONFIG_KEY_n`/`GIT_CONFIG_VALUE_n`. git applies these after every config file, so editing the clone's `.git/config`, `.git/hooks` or the repo does not change the hook.
  - While a key is set, the repo's own hooks don't run in the session.
  - A policy `env` table can't set any `GIT_CONFIG_*` name (`GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_n`, `GIT_CONFIG_VALUE_n`, `GIT_CONFIG_PARAMETERS`, `GIT_CONFIG_GLOBAL`, `GIT_CONFIG_SYSTEM`, `GIT_CONFIG_NOSYSTEM`): the policy is refused with an error naming the key.
- **They are no gate.** `git commit --no-verify` skips both hooks, and the agent can unset the variables. emu keeps no record of a passing run, because the agent could forge one. `emu import`'s checks, `verify` and the owner's review decide.
- **The import pre-check.** In a session that has `EMU_PRECHECK`, the pre-commit hook runs `$EMU_PRECHECK --staged` before the owner's command. Status 1 refuses the commit. Another failure is reported and holds nothing up. The owner's command runs either way.
- **Finding the host's hooks.** `emu doctor --task REPO` (and `emu lead`'s notes) has a `commit hooks` line when the host repo has a `pre-commit` or `commit-msg` hook, in `.git/hooks` or `core.hooksPath`, whose key is unset. It names the lines to add, `commit_msg_hook` first. When the hook's script lies under a directory git does not track, it adds an `include` line, since a clone lacks that directory. For hook shims that exec scripts under a gitignored `/.raven/`, that gives:

  ```toml
  [repo."/abs/path/to/repo"]
  include = [".raven"]
  commit_msg_hook = '.raven/git-hooks/commit-msg "$1"'
  commit_hook = '.raven/git-hooks/pre-commit'
  ```

- **The session image's tools.** A hook runs with the session image's tools. The host's are not used. A hook that calls a missing tool refuses every commit: a pre-commit that runs `just check-fast`, which needs pnpm, fails with `pnpm: not found` until `commit_hook` installs pnpm and the dependencies first. A commit-msg hook that only rewrites the message is the safe first step.
- **Trying them.** `emu doctor --task REPO --hooks` runs the configured keys in a session of the repo on a scratch clone. It prints each hook's exit status, time and output tail, and the message as committed. It imports nothing and leaves no commit in the workspace. See [Checking the host](doctor.md).
