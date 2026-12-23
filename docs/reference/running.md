# Running sessions

`emu run` works on one repo. By default that is the git repository containing the current directory, taken at its
work tree root (`git rev-parse --show-toplevel`). An explicit path may be any directory inside the repo. Outside a
git work tree, or in a bare repo, the command fails. emu ignores `GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE` and the
other variables that tie git to one repository, as git sets them for a hook or a `!` alias.

Contents:

- [Options](#options)
- [Idle timeout](#idle-timeout)
- [Routes](#routes)
- [When a session ends](#when-a-session-ends)
- [Arguments and help](#arguments-and-help)
- [JSON output](#json-output)
- [Exit codes](#exit-codes)

A linked worktree and a submodule each count as their own work tree, with their own workspace and slug (the short
name emu gives a workspace). Imported refs (`refs/agent/<slug>/*`) go to that work tree's own repository:

- for a linked worktree, the repository it shares with the main checkout;
- for a submodule, the submodule's repository, never the superproject's.

A linked worktree with no `[repo]` table of its own uses its main repo's (see [Policy file](policy-file.md)). So
`git worktree add ../app-feat feat` gives branch `feat` its own workspace with the repo's image and policy. Tasks are
the exception: they are recorded under the main checkout, and a task command run in a linked worktree reaches the main
checkout's tasks (see [Delegated tasks](../guides/delegated-tasks.md)).

## Options

Options: `--net llm|dev` (default `dev`), `--mem 6g`, `--shm 1g`, `--cpus 3`, `--timeout 8h`,
`--idle-timeout DUR|off`, `--min-free 10g`, `--max-build 5g`, `--max-home 1g`, `--fresh [--force]`,
`--branch NAME`, `--force-linux`, `--wait`, `--golden NAME` (see [Trying a golden](../apple.md#trying-a-golden-without-replacing-the-current-one)), `--issue N`, `--pr N`, `--issues` (see [GitHub issues and the outbox](github-outbox.md)), `--publish PORT` (see [Previewing a session's port](environment.md#previewing-a-sessions-port)). See `emu run --help`.

- **`--mem` and `--timeout`** must be above zero. `--mem` is a whole number with an m, g or t suffix; a bare number
  is MiB. `--timeout` is a whole number with an s, m or h suffix; a bare number is seconds. On the macOS VM and Linux
  VM routes it counts from when the session has its VM slot.
- **`--branch NAME`** seeds the workspace from that branch instead of the checked-out one, on the first run or with
  `--fresh` only.
- **`--fresh`** refuses while a session of the repo is live. Like `rm`, it also refuses while the workspace holds
  unimported work or its work cannot be measured, and asks before discarding the clone. `--force` overrides that
  refusal and the question, and is required without a terminal or with
  `--no-input` (see [Unattended use](../guides/unattended-use.md)). For the workspace of another repository (see
  [Workspaces](workspaces.md)) it also discards the HOME, and the question says so.
- **Agent CLI version:** before a claude, codex, gemini or omp session, `emu run` compares the host's
  `<tool> --version` with the version the session would run. When they differ, at a terminal it offers to keep the
  version, match the host's (a rebuild first) or keep it and stop asking; without one it warns. `emu task` sessions
  never check. See [Matching the host's agent CLI versions](cli-match.md).
- **Stale image or golden:** for those tools, an attended `emu run` whose image or Linux golden is not built from the
  pins in use (after an upgrade that changes `image/`, or with no image yet) asks whether to rebuild it now instead of
  only refusing. Declined, or without a terminal, the session refuses as before, naming the command. On the Linux VM
  route the rebuild is the session image in a build VM and then the Linux golden: many minutes.
- **Defaults from policy:** the [policy file](policy-file.md) can set per-user and per-repo defaults for every option
  except `--branch`, `--include`, `--yolo`, `--fresh`, `--force`, `--force-linux`, `--wait`, `--golden`, `--issue`, `--pr`,
  `--issues` and `--publish`. A flag always wins. `--include` and `--publish` add to the repo's policy `include` and
  `publish` lists.

## Idle timeout

`--idle-timeout DUR` ends a session whose tool writes nothing to stdout or stderr for DUR. Units are as for
`--timeout`; `off` disables it. It ends the session the way `--timeout` does: the container is stopped, or on the
macOS VM route the tool's ssh is ended and the workspace exported. Output means any byte emu relays: the docker
client's on the container route, ssh's on the macOS VM route.

It never applies to a session at a terminal (stdin and stdout both terminals). There, `emu run` notes that a given
`--idle-timeout` is ignored.

Defaults:

- Off for a one-off run.
- `20m` for the `emu run` a schedule's tick starts.
- Off for a tool that prints only at the end of its turn: claude with `-p` and no `--output-format stream-json` (a tick
  that runs `claude -- -p ...`), and gemini with `-p` and `--output-format json`. `--timeout` still ends a hung one.
- `20m` for a task's session, but off for every claude task.

The flag, then the repo's `idle_timeout`, then the global one override either default.

When it fires, emu run prints `emu: the tool produced no output for Ns (--idle-timeout DUR)` on stderr (a tick's
log keeps it). The session record's end reason is `idle-timeout`, not `deadline`. A tool that retries silently (a
throttled claude) can outlast the limit; give its repo a longer `idle_timeout` or `"off"`.

## Routes

An Apple-platform repo (see [apple.md](../apple.md)) runs in a per-session macOS VM cloned from the golden image. Any
other repo takes the Linux route: on macOS a Linux VM of its own (see [Linux VM route](linux-vm-route.md#linux-vm-route)), on a Linux
host a Docker container.

- `--force-linux` sends an Apple-platform repo to the Linux route for one run.
- The repo policy key `route = "container" | "macos"` replaces detection for every command that picks a route
  (`run`, `sync`, `import`, `outbox`, `ls`, `rm`, `gc`). Precedence is `--force-linux`, then the key, then detection.
- The policy file's global `mem` and `cpus` (or `--mem` and `--cpus`) size a macOS VM; `--shm` does not apply.
- At most two VMs run at once (Virtualization.framework's limit). A third session is refused, naming both holders,
  unless `--wait` queues it until a slot frees, saying so once. `--wait` also covers the export of a clone an earlier
  session left unexported, which needs a slot of its own first. `--wait` has no effect on the container route.

Design: D-512 ([DECISIONS.md](../../DECISIONS.md)).

## When a session ends

`emu run` exits with the tool's status. When a started session ends at a terminal, emu asks up to three questions,
each defaulting to no:

- `Import it now? [y/N]` if the workspace holds unimported work.
- `Review BRANCH now? [y/N]` for each branch the import wrote. It runs `emu review --branch BRANCH`, which runs
  nothing from the repo.
- `File N outbox draft(s) now? [y/N]` if the session left drafts. When the repo has no `issues_repo`, a note
  appears instead.

Each answer runs the ordinary command with no override. Nothing is asked under `--no-input`, in a schedule or
without a terminal.

Status 125 or 127 means the session never started: the container could not be created or started, or on the macOS
VM route the guest could not enter the workspace or start the tool. `emu run` then prints no `session ended` notice,
and the message above it says why. A tool that itself exits 125 or 127 is treated the same, since the two cannot be
told apart.

Design: D-122 ([DECISIONS.md](../../DECISIONS.md)).

## Arguments and help

Arguments after `--` go to the tool. For `shell` they are the command to run instead of `bash`, so write a script
as `emu run shell -- bash -c '<script>'`. `emu run shell -- -c '<script>'` is refused, because a first argument
starting with `-` cannot be a program; the `try:` line names the right form.

[Commands](commands.md) lists every `emu` command and subcommand with its options, grouped by task, and links each to
the section that documents it.

`-h`/`--help` on any command prints its synopsis, a short description, its operands and options, and a `Docs:` line
linking the page that documents it, then exits 0 before it does anything, with or without Docker. The link is to the
docs of the version you run: a release's tag, or `main` for any other build. An unexpected argument exits 2 with the
synopsis and a pointer to `--help`.

`emu`, `emu -h` and `emu --help` print a short overview of about fifteen lines: the daily-loop commands (`run`,
`import`, `review`, `land`), a few others, and the two ways to see more.

- `emu help all` prints the full listing.
- `emu help CMD` is `emu CMD --help` (`emu help vm golden` works too).
- `emu --version` is `emu version`.
- An unknown command prints one error line, a one-line usage and, for a close spelling, `did you mean: run?`, then
  exits 2.

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc:

```text
$ emu --version
emu v0.5.1-0.20261217205053-892e2c3b03dc 892e2c3b03dc assets ed979b257a91fc1f
```

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc:

```text
$ emu --help
emu: enclosing mechanism for untrusted agents.

usage: emu <command> [args]

  run [tool] [repo]            run an agent on a clone of the repo
  import [repo]                bring the agent's work back
  review [repo]                show imported branches and their diffs without running repo code
  land [--branch NAME] [repo]  bring one reviewed commit into the checked-out branch, after your confirmation
  ls                           list workspaces
  doctor                       check what each route needs on this host
  version                      print the version (also emu --version)

  emu help all                 every command, with its options
  emu <command> --help         one command's options and docs link (emu help <command> is the same)
```

Design: D-114 ([DECISIONS.md](../../DECISIONS.md)).

## JSON output

`--json` prints one JSON document on stdout instead of text. It works on `ls`, `review`, `outbox`, `denied`,
`allowed`, `log`, `policy show`, `schedule ls`, `import`, `verify`, `land`, `doctor`, `policy check` and `gc`. Each
shape is described under its command.

- The document holds the data the text shows, with snake_case keys, `[]` for empty lists (never `null`) and `null`
  for unknown numbers and dates.
- Notes and warnings stay on stderr.
- Where it makes no sense (`denied --allow`, `outbox --file`), `--json` is a usage error.
- Every object that holds session-written text (branch names, paths, commit authors and subjects, verify output,
  outbox drafts, requested URLs) carries `"untrusted": true`, as `emu-github-issues/1` marks inbound text. In
  `ls --json` that is only the branch names (`branches[].branch`). See [Lead agents](../concepts.md#lead-agents).

## Exit codes

Every emu command exits with one of these (`emu run` and `emu task` also pass on a tool's status, see their sections):

| Code | Meaning |
|---|---|
| 0 | It did what was asked, including a result that is only information. |
| 1 | A refusal, a failure, a blocked import, a declined confirmation, or a `verify` result that flags the commit. |
| 2 | A usage error. The error, the command's synopsis and `see emu <command> --help` go to stderr, and nothing runs. |
| 3 | `emu task ls --wait` only: the wait ran out with every watched task still queued or running. |
| 4 | `emu task ls --wait` only: none of the selected tasks was queued or running, so there was nothing to wait for. |
| 5 | `emu rm --archive` only: every workspace was archived and removed, but a bundle needs commits it does not hold. |
| the tool's status | `emu run` stopped by `--idle-timeout` or `--timeout`. No fixed value. |

Notes on the table:

- **0** includes `policy check` of a denied host and a `verify` run whose result does not flag the commit.
- **1:** a refusal prints `error:` and a `try:` line on stderr. A failure is, for example, a failed Docker call, an
  unreadable file, a required `doctor` check missing, or a workspace `gc` could not remove. A `verify` result flags
  the commit when its command failed, timed out or could not start.
- **2:** an unknown command or option, a missing or extra operand, or a value that does not parse.
- **3 and 4** print the list as 0 does; see **Waiting on tasks from a shell** under
  [Delegated tasks](../guides/delegated-tasks.md).
- **5:** the notes on stderr name each such bundle; see
  [Archiving before removal](workspaces.md#archiving-before-removal---archive).
- **The tool's status** is the status of what emu stopped: the docker client's on the container route (the
  container's exit code), ssh's on the macOS VM route.

`emu verify` never exits with the verify command's own status. That status is `verify.exit` in `--json` (`exit N`
in text), so a command that exits 1 or 2 cannot be mistaken for emu's refusal or usage error. While the command
runs (at most 30 minutes, or the repo's `verify_timeout`), an import's verify run and `emu verify` print
`==> verify BRANCH: still running ...` on stderr every minute, so a caller can tell a slow run from a hang.

With `--json` the same codes apply. Stdout holds a document only when the command got far enough to have a result.
No command prints an error as JSON: a refusal or failure leaves stdout empty and puts its `error:` text on
stderr. So read the exit status first, then stdout.

Some results are also failures. These print their document and then exit 1:

- a blocked `import` (`"imported": false`);
- a flagged `verify`;
- a `doctor` with a required check missing;
- a `land` series that stopped after landing at least one commit;
- a `gc` with a workspace it could not remove.

The documents of `import`, `verify`, `land`, `gc`, `doctor` and `policy check` follow the rules above. A string a
session could have written gets the same escaping as in `emu review --json`, and the object that holds it carries
`"untrusted": true`. The escaping:

- ASCII control characters are dropped.
- Newlines, carriage returns and tabs show as `\n`, `\r`, `\t` in one-line fields.
- Bidi and other invisible characters show as `<U+XXXX>`.

The shapes:

- **`emu import --json`:** `{"imported", "repo", "current", "branches", "allowed_actions"}`. No text report is
  printed.
  - It is the document of `emu review --json` (branch objects are described under [Reviewing imported
    work](review.md)), read right after the refs were written. Each branch's `state` is `imported`.
    Its `verify`/`verify_result` is the result of the verify run the import just made (or a stored one for the same
    tree).
  - A blocked import prints the same document with `"imported": false` and exits 1 with the refusal on stderr. An
    import is blocked when a branch changes hooks or agent config, or carries a secret, and `--accept-risky` was not
    given or not allowed. Nothing was written. Each branch's `blocking` and `secrets` say why, its `state` is
    `unimported` and its `verify.state` `not_run`, and `allowed_actions` is `[]`.
  - A failure before the branches are known (a bad bundle, no workspace) prints no document.
- **`emu verify --json`:** `{"repo", "branch", "imported", "commit", "flagged", "verify", "allowed_actions", "untrusted"}`.
  - `verify` is the object `emu review --json` prints as a branch's `verify`, with `"manual": true`. It holds
    `state` (`passed`, `failed`, `timed_out` or `could_not_start`), `exit`, `duration_ms`, `timed_out`, `reason`,
    the whole kept `output`, `base` and `baseline`. `exit` is the command's own status, or 125 or the client's
    status for a run that could not start.
  - `flagged` is whether the run flags the commit. emu exits 1 exactly then.
  - `branch` is the imported branch (`imported` true) or the host's branch (`detached` when HEAD is).
  - `allowed_actions` are the branch's next steps as `emu review --json` lists them (`[]` for HEAD).
  - A command that was not run at all is a refusal, with no document.
- **`emu land --json`:** `{"repo", "into", "landed", "pushed", "stopped", "recovery", "combined_verify", "left_out", "pr_draft", "pr_draft_error", "allowed_actions", "untrusted"}`.
  - `landed` lists each commit that landed, in order: `{"branch", "task", "commit", "mode", "result", "untrusted"}`.
    `mode` is `merge` or `apply`. `result` is the checked-out branch's commit after a merge, and `null` for
    `--apply`, which stages the changes and leaves HEAD.
  - `pushed` is `null` unless `emu land --push` pushed the commit (or found it pushed already). Then it is
    `{"remote", "repo", "host", "branch", "base", "commit", "compare_url"}`: `branch` is `emu/<task>/<sha12>`, and
    `compare_url` opens the pull request.
  - `stopped` is `null` unless a series stopped. Then it is `{"branch", "commit", "position", "of", "not_attempted": [{"branch", "commit"}], "untrusted"}`:
    the commit it stopped at (1-based `position` of `of`) and the ones not tried. emu then exits 1 with the reason
    on stderr.
  - `recovery` is `null` unless emu first dealt with a landing an earlier `emu land` left unfinished. Then it is
    `{"outcome", "commit", "branch", "message", "untrusted"}`, with `outcome` `recorded`, `undone`, `dropped` or
    `journal_removed` and `message` the text emu prints, on one line.
  - `combined_verify` is `null` unless the confirmation covered a series of two or more commits. Then it is
    `{"tree", "result", "verify"}`, the verify result of the tree the whole series leaves as the window showed it
    ([Landing a commit](landing.md#landing-a-commit)): `result` is `passed`, `flagged` or `not_run`, and `verify` is
    the object `emu review --json` prints for a branch's verify, its base (the checked-out tip) in `verify.base` and
    its output marked untrusted. `verify.commit` is a stand-in commit with that tree, which no ref holds.
  - `left_out` is `[]` unless `emu land` ran with no `--branch`. Then it lists each branch it left out of the series
    it planned: `{"task", "branch", "commit", "reason", "detail", "paths", "fix", "untrusted"}`. `reason` is
    `landed`, `pushed`, `published`, `unchanged`, `superseded`, `task_queued`, `task_running`,
    `flagged_base_passed`, `quarantined`, `conflict`, `changes_nothing`, `uncommitted_snapshot` or
    `unreadable`; `paths` are a conflict's paths, and `fix` its `emu task send ... --base` action for a task's branch,
    else `null`
    ([Landing what is ready](landing.md#landing-what-is-ready)).
  - `pr_draft` is `null` unless a series of two or more commits landed whole. Then it is the pull request draft emu
    wrote, with its `path`, the `push` and `pr_create` commands emu printed and did not run, and what the draft holds,
    marked untrusted ([The pull request draft of a series](landing.md#the-pull-request-draft-of-a-series)).
    `pr_draft_error` is `""` unless that draft could not be written; then it says why, `pr_draft` is `null`, and emu
    still exits 0.
  - The document is printed when a commit landed, a journal was dealt with, or `emu land` with no `--branch` found
    nothing to land (`"landed": []`). It is not printed for a refusal, a declined confirmation or a series that
    stopped at its first commit.
  - `allowed_actions` is always `[]`: nothing is pushed.
  - The owner's confirmation window is asked exactly as without `--json`.
- **`emu doctor --json`:** `{"ok", "failed", "checks": [{"route", "name", "state", "detail", "fix", "required"}]}`,
  the checks in the order of the text report.
  - `state` is `ok`, `missing` or `skipped`.
  - `fix` is the command or step that makes a missing check pass (`""` otherwise).
  - `required` says whether a missing check fails the command.
  - `failed` counts the required checks missing. `ok` is `failed == 0`, and emu exits 1 when it is false.
- **`emu policy check --json`:** `{"host", "results": [{"profile", "tool", "allowed", "source", "entry", "forwarder_only", "held_key_forwarder_only", "detail"}]}`,
  one result per line of the text report, in its order.
  - `profile` is `llm`, `dev` or `mcp` (the MCP listener, with `tool` `""`).
  - `source` is the allowlist file or `policy.toml` key that decides it, and `entry` the entry that matches (both
    `""` when none does).
  - `forwarder_only`: the host is the provider API host of a tool whose key the key forwarder holds.
  - `held_key_forwarder_only`: a held-key session reaches it only through the forwarder.
  - `detail` is the text line's words.
  - A denied host is an answer: `allowed` is `false` and emu exits 0. A stale-proxy warning stays on stderr.
- **`emu gc --json`:** `{"delete", "workspaces", "reclaimed_bytes", "reclaimed_exact", "go_mod_cache"}`.
  - `workspaces` has one `{"route", "workspace", "action", "reason", "size_bytes", "last_used", "repo", "untrusted"}`
    per selected workspace. `action` is `would_remove` (without `--delete`), `removed`, `keep` (`reason` says why:
    in use, or holds unimported work) or `failed` (`reason` is the error). `size_bytes` and `last_used` are `null`
    when unknown.
  - `reclaimed_bytes` adds the sizes of the `would_remove` or `removed` ones. It is a lower bound when
    `reclaimed_exact` is `false`.
  - `go_mod_cache` is `{"files", "bytes"}` for what `--delete` pruned from the Go module proxy's cache, `null` when
    nothing was.
  - The `--delete` question is asked as without `--json`, and a declined one prints no document.

Design: D-109, D-260, D-320 ([DECISIONS.md](../../DECISIONS.md)).
