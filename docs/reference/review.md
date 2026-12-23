# Reviewing imported work

```sh
emu review [--task NAME] [--branch NAME] [repo]
```

Contents:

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
- With `--task NAME`, it reviews the branches imported from the repo's task NAME (`refs/agent/<task workspace>/*`, see [Delegated tasks](../guides/delegated-tasks.md)) instead of the repo's own. It shows the same reports, with the reviewed-tip record and verify results of the task's workspace, and the commands it lists (`import`, `review`) carry `--task NAME`. A task with nothing imported yet is refused as a repo is, naming `emu import --task NAME`.

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, in a repo with nothing imported yet:

```text
$ emu review
error: nothing imported for /path/to/repo yet (refs/agent/repo-67341f/* is empty)
  try: emu import
```

Paths shortened: `/path/to/repo` stands for the repo's real path. The command exited 1.

## The branch view

- After the commit list, `--branch` names every path some commit changed that the final diff does not show (added and removed, or changed and reverted). For each path it gives the commits and the `git -C <repo> log -p --root --diff-merges=separate --ignore-submodules=none --text --no-ext-diff --no-textconv <revs> -- <path>` that shows it.
- The diff header names the full tip commit.
- Under each branch's heading, the `state:` line gives its state and verify class. A flagged branch has its base's result beside the flag, as `emu task ls` words it: `state: imported; verify flagged (base fails too)`, or `flagged (base passed)`, `flagged (base timed out)`, `flagged (base could not start)`, `flagged (base not run)`. The base's own result is on a separate line further down, and never unflags the branch.
- The last lines are two commands:
  - the runnable `emu land --branch NAME <repo>` (with `--task NAME` for a task). It appears on macOS only, where emu-confirm exists. It is left out for a branch already landed or pushed, one whose verify result flags it, and one whose name sanitizing would change;
  - a merge command pinned to the commit: `git -C <repo> -c core.hooksPath=/dev/null merge <full-sha>`, with the filter and merge-driver settings of the repo turned off.
- `emu import` prints the same `Land:` and `Merge:` lines per branch. Nothing emu prints suggests merging by ref name, because a later import can move the ref.
- On a terminal, `--branch` also writes `{"branches": {NAME: {"sha", "time"}}}` to `$EMU_STATE/reviewed/<slug>.json` (mode 0600; one entry per branch reviewed). `emu rm` of the last workspace drops it.
- When a branch's tip is not the recorded commit, `emu review` (list and branch view) and the import report say `reviewed at <sha12>; tip is now <sha12>`.
- The import report marks each ref it moved (`moved <branch>: <old12>..<new12>`) or deleted (`removed <branch> (was <old12>)`), read before the refs are written. It prints one pinned merge line per branch.

## The import report

An import report lists three groups of changes per branch:

- `HOOKS AND AGENT CONFIG`: changes that block the import. These are changes to hooks, git checkout config, and agent or editor config. Git checkout config is `.gitattributes`, `.lfsconfig` and `.gitmodules`, which pick the filters and merge drivers git runs on a merge or checkout.
- `ACCEPTED BY HOST POLICY`: changes the repo's `accept_risky_paths` lets through, each naming the entry that accepted it. A path declared as context is never in this section. A committed change to one blocks with the reason `context <entry>: committed in the session`, whatever else it matches, and only `--accept-risky` imports it.
- `REVIEW BEFORE BUILDING`: the files to read before building, each with its reason: `build, CI or toolchain`, `container build`, `dotfile`, `symlink`, `submodule` or `made executable`. `container build` covers `Dockerfile` and `Containerfile` at any depth (also `Dockerfile.<name>`, `Dockerfile-<name>`, `Dockerfile_<name>` and `<name>.Dockerfile`), `compose.yaml`, `compose.yml`, `docker-compose.yml`, `docker-compose.yaml` and their variants such as `compose.override.yaml` or `docker-compose-dev.yml`, and `docker-bake.hcl` or `docker-bake.json` with their variants such as `docker-bake.override.hcl`. Names match in any case. A container build file under `.devcontainer/` blocks as editor config, and one under `.github/` is listed as `build, CI or toolchain`. A changed submodule pointer is listed even when `.gitmodules` or git config says to ignore the submodule.

One blocking change stops the whole import (exit 1, no refs written), even when others are accepted. The refusal's `try:` line is the `git log -p` review of the first blocked branch.

`--accept-risky` lets every change and secret finding through, all or nothing. Only a person at a terminal can use it, unless the repo's `unattended_overrides` names `accept-risky` ([Unattended use](../guides/unattended-use.md)).

`emu review` reads the policy file too and lists accepted changes the same way:

```text
   HOOKS AND AGENT CONFIG (run on commit, merge or agent start):
     .raven/git-hooks/pre-commit  (git hooks)
   ACCEPTED BY HOST POLICY (do not block; review before merging):
     AGENTS.md  (agent config; accept_risky_paths AGENTS.md)
```

The assessment reads every commit of the imported range with one `git log --raw`, not only the diff from where the branch left `HEAD`. A path that blocks or needs review in any commit is listed even if a later commit undoes it. When the final diff does not show that flag, the entry adds `; only in commit <sha12>` (the oldest commit carrying it). A blocking one blocks the import. Merge commits are read against each parent. A path a merge takes unchanged (content and mode, or absence) from a parent the host's own history holds is left out, with its secret findings: merging the host's branch does not flag the owner's changes. The branch's final state is compared with every merge base it has with `HEAD`.

Between the flags and the secret scan, the report lists each file whose added lines carry hidden or bidi characters anywhere in the imported range (`git log -p`, streamed). Each file appears once, with the number of such characters. This flags the branch for review and never blocks the import:

```text
   HIDDEN OR BIDI CHARACTERS (not visible in a diff):
     docs/notes.md  (12)
```

`emu review --json` carries the same list as `"hidden": [{"path", "count", "untrusted"}]`.

An import report ends with the secret scan of the branch's commits since it left `HEAD`. `emu review` reruns it on the current refs:

```text
   secret scan: clean (gitleaks)
   secret scan skipped: gitleaks not installed
   SECRET SCAN FAILED (gitleaks): <first error line>
   SECRETS (gitleaks; values not shown; a pushed secret stays in the history):
     config/prod.env:1  aws-access-token  commit 0123456789ab
```

- The scan runs `gitleaks git` from `PATH` (`brew install gitleaks`) in a temporary directory of emu's, on the repo's git directory.
- It uses gitleaks' default rules and `--ignore-gitleaks-allow`. The repo's `.gitleaks.toml` and `.gitleaksignore` are not read. git runs with hooks, `fsmonitor`, `textconv` and external diff drivers off, and your `color.*`, `log.*`, `diff.*` and `format.pretty` settings do not change what is scanned.
- A renamed file is scanned as a new file under its new name, so moving a file that holds a finding blocks again.
- A file whose name ends in a backslash cannot be read by gitleaks: adding or changing one is a failed scan.
- `emu import` treats a finding or a failed scan like a hook change: nothing is imported (exit 1) unless `--accept-risky`. A missing `gitleaks` does not block.
- The `--branch` diff shows the secret like any other line.

Nothing is checked out and nothing in the repo runs: git runs with hooks, `fsmonitor`, external diff drivers and `textconv` off. emu cleans the agent's text before printing it:

- Control characters are dropped.
- C1 controls and every character a terminal does not draw are shown as `<U+XXXX>`: zero-width and other format characters, bidi controls, soft hyphen, BOM, the tag block U+E0000-E007F, variation selectors, line and paragraph separators, the blank fillers, noncharacters.
- A path, branch name, rule id or other single-line field also shows newline, carriage return and tab as `\n`, `\r` and `\t`, so it can't start a line that reads like part of the report.
- A draft may not carry these characters in a title, label or key. A body may not carry the tag block, noncharacters, the blank fillers, controls, C1 or bidi controls. It may carry U+200D and U+200C and the other invisible format characters, which its preview shows as `<U+XXXX>`.

Every imported commit is still untrusted code (see [Model](../concepts.md#model)).

## Limits on imported data

- `emu import` fetches the bundle into a quarantine object directory (`<git dir>/objects/emu-quarantine-*`, with the repository's own directory as its alternate). It moves the pack into the repository only when the import goes ahead, so a blocked or refused import leaves no object behind.
- Before the reports, it sizes the new objects from their headers, inflating nothing (`git rev-list --objects` into `git cat-file --batch-check`).
  - The import refuses, even with `--accept-risky`, when the new blobs inflate to more than the free-space budget that caps the bundle.
  - A report lists each new blob over 50 MiB inflated under `LARGE FILES` (20 shown, the rest counted; JSON `large_files`, `large_files_omitted`). This flags the branch for review and never blocks.
  - The import refuses, even with `--accept-risky`, a branch that adds a file over 256 MiB inflated: the hidden-character scan does not run on one. The refusal names each such file (five shown) and its size; delete it from the workspace or add it to `.gitignore`.
- Every host-side git command of import and review, and the gitleaks scan, is killed after 5 minutes (`git <command> timed out after 5m0s`). A timed-out scan is `SECRET SCAN FAILED`, which blocks.
- The review diff is streamed. git is killed after 5 minutes without producing output, not while you read in the pager.
- The reverted section names at most 100 paths, with at most 10 commits each (the rest counted). So do the JSON `reverted` and `files[].commits`; `commits_omitted` and `reverted_omitted` give the counts.

The bundle holds only what the host repo lacks:

- emu gives the export the host's commit ids, as for the status probe: the HEAD commit, a sample of its recent history, the workspace's imported `refs/agent/<slug>/` refs and the commit the workspace was last seeded or synced at.
- The ids of the host's other branches are not sent, because the workspace's scripts are the session's to control. So work built on such a branch's commits is bundled in full.
- The bundle packs only the commits on the workspace's branches that none of those ids reach. It names the commits those build on as prerequisites, and `git bundle verify` refuses the bundle unless the repository holds each one.
- Every branch is still listed; one the host already holds is listed without objects.
- On the macOS VM route the bundle is made when the session ends. An import after the host dropped one of those commits (a deleted branch, then `git gc`) is refused until the next session exports again.

## Cached analysis

emu keeps the analysis of a branch in `$EMU_STATE/analysis/<slug>.gob`: the assessment above, the hidden-character and large-file scans, the secret scan and the counts. `emu review`, and an import of branches that did not move, then start no gitleaks and run no `git log`, `diff` or `rev-list` for them.

- An entry is used only when everything the analysis depends on is unchanged: the branch tip and its merge base with `HEAD`, the repo's `accept_risky_paths`, `block_paths` and context paths, the risk rules and the size ceilings of this emu build, the gitleaks binary and version, the git binary, the repo's whole git config (`git config --list`) and the environment variables that change git's output. A change to any of them analyses the branch again.
- The one thing the entries do not follow is the host's own `.gitattributes`, which can only change how the diff stat marks a binary file.
- `emu land` never reads the file. A scan that failed or was skipped (gitleaks not installed) is never kept.
- The file is derived data, capped at 16 MiB (most recently used first; entries unused for 30 days go). Deleting it only costs time.

Design: D-171 ([DECISIONS.md](../../DECISIONS.md)).

## Review JSON (`emu review --json`)

`emu review --json` prints `{"repo", "current", "branches": [...]}` instead of the text. `branches` holds every imported branch, or only the `--branch` one with `--branch`. Each branch object has:

- `"branch"` and `"commit"`;
- `"commits_ahead"`: null when git could not count;
- `"reviewed_commit"`: the commit `emu review --branch` last showed for this branch, null if none;
- `"moved_since_review"`: the tip is not that commit;
- `"files": [{"path", "added", "deleted", "commits", "untrusted"}]`: null counts for a binary file; `"commits"` are the full names of the branch's commits that changed it, newest first;
- `"reverted": [{"path", "commits", "untrusted"}]`: paths some commit changed that `"files"` does not show;
- `"commits": [{"hash", "author", "date", "subject", "untrusted"}]`;
- `"hidden": [{"path", "count", "untrusted"}]`: files whose added lines carry hidden or bidi characters;
- `"blocking"`, `"accepted"` and `"review": [{"path", "why", "untrusted"}]`;
- `"secrets": {"state": "clean|findings|skipped|failed|not_run", "failure", "findings": [{"file", "line", "rule", "commit", "untrusted"}]}`;
- `"verify"`, described below;
- `"untrusted"`.

Every `untrusted` is true: branch names, paths, authors, subjects and verify output are the session's text. The output carries per-file line counts, not the patch, and never a secret value. Nothing imported is an error, as in text mode.

`"verify"` is `{"state": "passed|failed|timed_out|could_not_start|not_run", "reason", "hint", "command", "commit", "image", "exit", "duration_ms", "timed_out", "output", "output_dropped", "untrusted", "fetch_errors", "hosts", "base"}`:

- `exit` and `duration_ms` are null when the command was not run (`not_run`).
- `reason` says why. For `could_not_start` it names what stopped the run, and `exit` is then the client's status, `-1` when it never ran.
- `hint` is the one line for a failed command that exited 126 or 127.
- `output` is the sanitized tail of its output, and `output_dropped` the bytes before that tail that were not kept.
- `fetch_errors`, present only above 0, is how many of a `failed` or `timed_out` run's requests the registry proxy answered with a 5xx (see [Verifying imported branches](verify.md#verifying-imported-branches)).
- `hosts`, present only for a run with the repo's `verify_allow`, are the hosts it reached through emu's proxy.
- `base` is the same object for the same command on the commit's base; its `commit` is the base commit, not the branch tip (see [Verifying imported branches](verify.md#verifying-imported-branches)). It is null when no base was looked up (a result stored before emu ran bases). It is information only and never changes `state`.

`emu review --json` also carries `"allowed_actions"` at two levels:

- On the document: `import` (`emu import REPO`, to bring back later work).
- On each branch, the next step for its `state`:
  - `review` (`emu review --branch BRANCH REPO`, with BRANCH and REPO shell-quoted) while it is `imported`;
  - then `verify` when the tip has no verify result that ran, while it is `imported`, `reviewed` or `published`;
  - and `land` (`emu land --branch BRANCH REPO`, with `--task NAME` for a task's branch) for an `imported`, `reviewed` or `published` branch, unless its verify result flags the tip. `emu land` still asks the owner's confirmation;
  - none once it is `landed` or `pushed`.

A branch that blocks an import lists no override: `--accept-risky` is never listed.

`allowed_actions` is a list of `{"action", "command"}` on `ls`, `review` and `outbox` `--json` output:

- `action` is a stable snake_case name (`import`, `review`, `verify`, `land`, `file`).
- `command` is the runnable, shell-quoted command line. emu derives it from the item's state, with the same commands a refusal's `try:` names.
- It never lists an override (`--accept-risky`, `--yes`, `--force`, `denied --allow`, `outbox --accept-secret`).
- A command carries no text a session wrote, except a branch name emu validated as a ref, quoted. Draft titles, bodies and file names never appear.
- A lead agent may run a listed command; the gates still apply to it.
- No `--json` command prints an error as JSON: a failure is text on stderr and a non-zero exit. So there is no `hint` field; the `try:` line of a refusal is that hint.

## Import pre-check in the session

`emu-precheck` applies `emu import`'s own rules to the session's commits. It reports the commits and paths `emu import` would block or flag, with the reason for each, so the agent can fix them before import.

- **Build and install.** `just build` builds `bin/emu-precheck-linux-arm64`, `bin/emu-precheck-linux-amd64` and `bin/emu-precheck-darwin-arm64`. Each is a static binary bound to the SHA-256 of `bin/emu`. `just install` copies them beside `emu`.
  - emu picks the helper for the session's platform and mounts it only when it was built for this emu.
  - A missing or mismatched helper leaves the session without the pre-check.
- **Where it is.** Read-only, outside the workspace and HOME: a bind mount at `/emu-precheck` on the container route, and root-owned `/private/var/emu-precheck` in the macOS VM guest. Its `policy.json` holds the host repo's HEAD at session start and the repo's `accept_risky_paths` and `block_paths`. Nothing else of the policy reaches the session.
- **Usage.**
  - With no argument, it checks the session's commits against the host's HEAD at session start. `--base REV` changes that base.
  - `--staged` checks the commit being made.
  - `path PATH` answers for one path and lists the accepted paths.
  - Exit 1 means `emu import` would refuse. Other failures are reported and block nothing.
- **At commit time** it runs only when the repo sets `commit_hook`; see [Commit hooks in the session](#commit-hooks-in-the-session).
- **What it is not:** a gate. It reads the commits as they are, so a later commit that reverts a change does not clear a block. The agent can ignore its output.

Design: D-143, D-144 ([DECISIONS.md](../../DECISIONS.md)).

## Commit hooks in the session

A repo's `commit_hook` and `commit_msg_hook` policy keys give the agent the owner's fast checks on every commit it makes in the session. These are typically format and lint, not the full suite:

```toml
[repo."/abs/path/to/repo"]
commit_hook = "just lint"
commit_msg_hook = 'check-msg "$1"'
```

- **What runs.** `commit_hook` runs from git's `pre-commit` hook. `commit_msg_hook` runs from `commit-msg`, with the message file as `$1`.
  - Each runs with `bash -c` in the session, in its image and workspace (the work tree's top directory), on both routes.
  - A non-zero exit refuses the commit. The command's output, and a line from emu naming the key and its exit status, show where `git commit` ran.
  - There is no `pre-push` key: a session never pushes.
- **How emu installs them.** The hook is emu's own script (`wsscript.CommitHookScript`) under git's name, beside the key's command. It sits in a directory outside the workspace and HOME that the session can't write: a read-only bind mount at `/emu-hooks` on the container route, root-owned `/private/var/emu-hooks` on the macOS VM route.
  - The session's environment points `core.hooksPath` at it through `GIT_CONFIG_COUNT`/`GIT_CONFIG_KEY_n`/`GIT_CONFIG_VALUE_n`. git applies these after every config file, so editing the clone's `.git/config`, `.git/hooks` or the repo does not change the hook.
  - While a key is set, the repo's own hooks don't run in the session (a clone has none in `.git/hooks`).
  - A policy `env` table can't set any `GIT_CONFIG_*` name (`GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_n`, `GIT_CONFIG_VALUE_n`, `GIT_CONFIG_PARAMETERS`, `GIT_CONFIG_GLOBAL`, `GIT_CONFIG_SYSTEM`, `GIT_CONFIG_NOSYSTEM`): the policy is refused with an error naming the key.
- **What it is not:** a gate. `git commit --no-verify` skips both hooks, and the agent can unset the variables. emu keeps no record of a passing run, because the hook runs where the agent could forge one. `emu import`'s checks, `verify` and the owner's review decide.
- **The import pre-check.** In a session that has `EMU_PRECHECK`, the pre-commit hook runs `$EMU_PRECHECK --staged` before the owner's command. Status 1 refuses the commit, because `emu import` would refuse it. Another failure is reported and holds nothing up. The owner's command runs either way.
- **Finding the host's hooks.** `emu doctor --task REPO` (and `emu lead`'s notes) has a `commit hooks` line when the host repo has a `pre-commit` or `commit-msg` hook, in `.git/hooks` or `core.hooksPath`, whose key is unset. It names the lines to add, `commit_msg_hook` first. When the hook's script lies under a directory git does not track, it adds an `include` line, since a clone lacks that directory. For hook shims that exec scripts under a gitignored `/.raven/`, that gives:

  ```toml
  [repo."/abs/path/to/repo"]
  include = [".raven"]
  commit_msg_hook = '.raven/git-hooks/commit-msg "$1"'
  commit_hook = '.raven/git-hooks/pre-commit'
  ```

- **The session image's tools.** A hook runs with the tools of the session image, not the host's. A hook that calls a tool the image lacks refuses every commit the worker makes: a pre-commit that runs `just check-fast`, which needs pnpm, fails with `pnpm: not found` until `commit_hook` installs pnpm and the dependencies first. A commit-msg hook that only rewrites the message is the safe first step.
- **Trying them.** `emu doctor --task REPO --hooks` runs the configured keys in a session of the repo on a scratch clone. It prints each hook's exit status, time and output tail, and the message as committed. It imports nothing and leaves no commit in the workspace. See [Checking the host](doctor.md).

Design: D-133, D-143, D-155, D-545, D-546 ([DECISIONS.md](../../DECISIONS.md)).
