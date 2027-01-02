# Running sessions

`emu run` works on one repo: by default the work tree root of the git repository containing the current directory, or
any directory inside the repo given as a path. Outside a work tree, or in a bare repo, it fails. emu ignores `GIT_DIR`, `GIT_WORK_TREE`,
`GIT_INDEX_FILE` and the other variables that tie git to one repository.

Contents:

- [A second session on one repo](#a-second-session-on-one-repo)
- [Options](#options)
- [Idle timeout](#idle-timeout)
- [Sessions at a terminal](#sessions-at-a-terminal)
- [Routes](#routes)
- [When a session ends](#when-a-session-ends)
- [Arguments and help](#arguments-and-help)
- [JSON output](#json-output)
- [Exit codes](#exit-codes)

A linked worktree and a submodule each have their own workspace and slug (the workspace's short name). Imported refs
(`refs/agent/<slug>/*`) go to the worktree's shared repository, or to the submodule's own, never the superproject's.
A worktree without its own `[repo]` table uses its main repo's (see [Policy file](policy-file.md)), so
`git worktree add ../app-feat feat` gives `feat` its own workspace with the same image and policy. Tasks are recorded
under the main checkout (see [Linked worktrees](delegated-tasks.md#linked-worktrees)).

## A second session on one repo

One session runs in a workspace at a time. `emu run --workspace NAME` runs another at once, in a workspace of its own:

```sh
emu run claude                     # the repo's own workspace
emu run --workspace two claude     # at the same time, in workspace two
emu import --workspace two         # its work comes back as refs/agent/<its slug>/*
```

- The first run with a name makes the workspace. It has its own clone, and its own HOME without logins. Later runs with
  the name resume it. A tool with a [shared login](logging-in.md) needs no login there.
- NAME is 1 to 32 lowercase letters, digits and single hyphens.
- At a terminal, `emu run` on a busy workspace offers a free one, named by a number from 2 up. Without a terminal, or
  with `--no-input`, it refuses and names the flag. With `--fresh` it refuses too.
- VM slots, the memory caps and the disk floor count the session like any other.
- A schedule uses the repo's own workspace. `emu schedule add` refuses `--workspace`.

The other commands take the same flag ([Named workspaces](workspaces.md#named-workspaces)). To work on two branches of
the host repo, use a linked worktree instead: each has a workspace of its own without a flag.

## Options

Options: `--net llm|dev` (default `dev`), `--mem 6g`, `--shm 1g`, `--cpus 3`, `--timeout 8h`,
`--idle-timeout DUR|off`, `--min-free 10g`, `--max-build 5g`, `--max-home 1g`, `--fresh [--force]`,
`--branch NAME`, `--uncommitted`, `--workspace NAME`, `--force-linux`, `--wait`, `--golden NAME` (see [Trying a golden](../apple.md#trying-a-golden-without-replacing-the-current-one)), `--issue N`, `--pr N`, `--issues` (see [GitHub issues and the outbox](github-outbox.md)), `--publish PORT` (see [Previewing a session's port](environment.md#previewing-a-sessions-port)). See `emu run --help`.

- **`--mem` and `--timeout`** must be above zero. `--mem` takes a whole number with an m, g or t suffix (bare is MiB), `--timeout` one with an s, m
  or h suffix (bare is seconds). On a Mac with less than 16 GB of memory the default `--mem` is
  [smaller](linux-vm-route.md#slots-and-the-memory-cap). On the VM routes the timeout counts from when the session has its VM slot.
- **`--timeout` counts the time the host is awake.** While it sleeps or is suspended the clock stands still, so a session
  that slept ends that much later by the time of day. See [Timeout](resource-limits.md#timeout).
- **`--branch NAME`** seeds the workspace from that branch instead of the checked-out one, on the first run or with
  `--fresh` only.
- **`--uncommitted`** seeds your uncommitted changes to tracked files too, on the first run or with `--fresh` only. It takes
  no `--branch`. See [Uncommitted changes](session-contents.md#uncommitted-changes).
- **`--fresh`** refuses while a session of the repo is live. Like `rm`, it refuses when the workspace holds unimported
  work or cannot be measured, and asks before discarding the clone. `--force` overrides both, and is required without a
  terminal or with `--no-input` (see [Unattended use](../guides/unattended-use.md)). For another repository's workspace
  (see [Workspaces](workspaces.md)) it also discards the HOME, and the question says so.
- **Agent CLI version:** an attended `emu run` offers to match the host's `<tool> --version` when it differs from the
  session's; without a terminal it warns. The policy key `cli_match = "keep"` turns this off. `emu task` never checks.
  See [Matching the host's agent CLI versions](cli-match.md).
- **Stale image or golden:** an attended `emu run` of an agent tool whose image or Linux golden is not built from the
  pins in use offers to rebuild it. Declined, or without a terminal, the session refuses, naming the command. On the
  Linux VM route the rebuild takes many minutes. See [Stale images](images.md#stale-images).
- **Debian packages:** an attended `emu run` offers to build the image for the repo's
  [`apt`](images.md#debian-packages-apt) list when there is none. Declined, or without a terminal, the session
  refuses, naming the command.
- **Defaults from policy:** the [policy file](policy-file.md) can set per-user and per-repo defaults for every option
  except `--branch`, `--workspace`, `--include`, `--yolo`, `--fresh`, `--force`, `--force-linux`, `--wait`, `--golden`, `--issue`,
  `--pr`, `--issues` and `--publish`. A flag always wins. `--include` and `--publish` add to the policy `include` and
  `publish` lists. No policy key sets `--yolo` for `emu run` or a schedule (tasks use `task_yolo`).

## Codex that cannot ask for approval

Codex's own command sandbox cannot start in a Linux session: the Linux VM route, and a Linux host's container route
without [`container_runtime`](resource-limits.md#container-runtime). Without `--yolo`, codex asks you to run each
command outside it. Where it cannot ask, no command could run, so emu refuses before the session starts:

- `codex exec` and `codex review` (`emu run codex -- exec ...`, a schedule of one, a task with `task_yolo = false` and
  its follow-ups);
- `-a never` or `-c approval_policy=never`.

The fix is `--yolo` (`task_yolo = true` for a task) or a macOS VM. A run whose own arguments already let commands run
starts: codex's `--dangerously-bypass-approvals-and-sandbox` or `-s danger-full-access`, `-c sandbox_mode=...` or
`-c default_permissions=...` naming full access, and automatic approval review (`--approve-for-me`). emu decides from
the arguments alone and never opens a `config.toml` in the session's HOME.

## Idle timeout

`--idle-timeout DUR` ends a session whose tool writes nothing to stdout or stderr for DUR (units as for `--timeout`;
`off` disables). It ends the session as `--timeout` does: the container stops, or on the macOS VM route the tool's ssh
ends and the workspace is exported. Output means any byte emu relays from the docker client or ssh.

It never applies to a session at a terminal (stdin and stdout both terminals), where `emu run` notes a given flag is
ignored.

Defaults:

| Run | Default |
|---|---|
| One-off run | off |
| A schedule tick's `emu run` | `20m` |
| A tool that prints only at the end of its turn: claude `-p` without `--output-format stream-json`, gemini `-p --output-format json` | off (`--timeout` still ends a hung one) |
| Task session | `20m`, off for claude tasks |

The flag, then the repo's `idle_timeout`, then the global one override these.

When it fires, stderr gets `emu: the tool produced no output for Ns (--idle-timeout DUR)` (a tick's log keeps it) and the
record's end reason is `idle-timeout`. A tool that retries silently (a throttled claude) can outlast the limit; give its
repo a longer `idle_timeout` or `"off"`.

## Sessions at a terminal

When stdin and stdout are both terminals, emu stands between your terminal and the tool. The tool runs on a terminal of
its own, of the same size as yours. Keys, Ctrl-C, resizing and the exit status work as without emu. When
either is not a terminal, only the filter applies, to
[what still goes to a terminal](#when-input-or-output-is-redirected).

### Pasting and dragging files

A session has no access to your clipboard or your files, so the tool sees only what your terminal types into it:

- **Text** pastes as usual.
- **An image in the clipboard** does not arrive. The tool looks for a clipboard inside the session and finds none.
- **A file dragged onto the window** arrives as its path on your computer, which does not exist in the session.

To show an agent an image, start the session with `emu run --include PATH`, which copies the file into the workspace, and
name it in your prompt.

### The warning before the time limit

Ten minutes before `--timeout` ends the session, emu shows a line on the last row and rings the bell. For a timeout
under 20 minutes it comes halfway.

```text
emu: this session ends at 14:32 (--timeout 8h); its work is kept
```

- emu waits until the tool has written nothing for a second. A tool that never pauses gets the line after a minute.
- The time it names is worked out when the line shows, so any sleep until then is in it.
- The tool's next redraw removes the line. After 20 seconds emu makes the tool redraw.
- The limit still holds. To get more time, start the session with a longer `--timeout`.

At the limit emu ends the tool, keeps the work, and prints the command that goes on with it. Runs without a terminal
have the same limit and get no warning.

### What the tool cannot send to your terminal

Text, colours, cursor movement, the alternate screen, mouse reporting, bracketed paste, titles, progress and links pass.
emu leaves these out:

- clipboard access: OSC 52 and OSC 5522;
- iTerm2's own commands (OSC 1337) and kitty's file transfer (OSC 5113);
- DCS, APC, PM and SOS strings, which carry images among other things;
- requests that your terminal answers as if you had typed the answer, except those below:
  - identity: `CSI = c`, `CSI x`, `ESC Z` and ENQ;
  - status: `CSI n` and `CSI ? n`;
  - settings: `CSI ? m`, `CSI ? S`, `CSI $ w`, `CSI $ u`, `CSI & u`, `CSI " v`, `CSI * y`, `CSI ' |`, `CSI # |` and
    `CSI # R`;
  - the window's state, position, sizes and titles: `CSI 11 t`, `CSI 13 t` to `CSI 16 t` and `CSI 18 t` to `CSI 21 t`;
  - every OSC that asks for a value with `?`, such as the palette (OSC 4), and OSC 60;
- the 8-bit forms of control codes, and the switch out of UTF-8 (`ESC %`).

A tool may ask for these, because the answers are numbers in a fixed form or the terminal's own name:

- the cursor position (`CSI 6 n`, `CSI ? 6 n`);
- device attributes, and the terminal's name and version (`CSI c`, `CSI > c`, `CSI > q`);
- the state of a mode (`CSI $ p`, `CSI ? $ p`);
- the keyboard flags (`CSI ? u`);
- the text and background colours (OSC 10 and 11 with `?`).

What you may notice:

- Copying inside a tool does not reach your clipboard. Select with the mouse instead (most terminals: hold Shift or
  Option).
- Images are not shown.
- An OSC that emu reads to its end before judging it, such as a colour setting, is left out when the tool pauses for 50 ms
  partway through it.

To pass everything unchanged for one repo, set `raw_terminal = true` in its `[repo]` table. A session can then read and
write your clipboard as far as your terminal allows it.

### When input or output is redirected

When stdin or stdout is not a terminal, as in `echo … | emu run …` or `emu run … > file`, emu looks at stdout and stderr
one by one:

- **A terminal** gets the filtered output. Besides the list above, emu leaves out what only a tool that reads your
  terminal can use:
  - every request, also those a tool may otherwise make;
  - the alternate screen, mouse and focus reporting, bracketed paste, keyboard and keypad modes, and reports of a new
    window size or colour scheme;
  - a title, link or other sequence that is over 4 KiB or that the tool does not finish.
- **A file or a pipe** gets every byte as the tool wrote it, so binary output and diffs arrive whole. `emu run … | cat`,
  `| tee` and `| less -R` therefore pass the sequences on to your terminal, as does showing a saved file later. Use
  `less` without `-R`, or `cat -v`, to look at output you do not trust.

`raw_terminal = true` turns the filter off here too.

### How a session leaves your terminal

When the tool ends, or emu ends it, emu switches off what the tool switched on and left on: the alternate screen, mouse,
focus, colour-scheme and size reporting, bracketed paste, and the keyboard and keypad settings. It then prints again what
it said during the session.
It discards input that has arrived and that nobody has read, so a late answer does not reach your shell.

## Routes

An Apple-platform repo (see [apple.md](../apple.md)) runs in a per-session macOS VM cloned from the golden image. Any
other repo takes the Linux route: on macOS a [Linux VM](linux-vm-route.md#linux-vm-route) of its own, on a Linux host a
Docker container.

- `--force-linux` sends an Apple repo to the Linux route for one run. The repo then has a workspace on each route it
  ran on, each with its own clone and HOME.
- `emu import` and `emu sync` act on every route that holds a workspace for the repo.
  - The branches of the repo's own route import as `refs/agent/<slug>/<branch>`. Those of another route import as
    `refs/agent/<slug>/emu-<route>/<branch>`, for example `emu-linux-vm/main`. That is the name `--branch` takes.
  - `emu sync` records the host commit of each workspace it synced, so a later run says when its own clone is old.
  - When one route fails, the other is still done. A note says which was done, and the command fails.
- The policy key `route = "container" | "macos"` replaces detection and decides which route is the repo's own.
  Precedence: `--force-linux`, the key, detection.
- The global `mem` and `cpus` keys (or `--mem` and `--cpus`) size a macOS VM; `--shm` does not apply.
- At most two macOS VMs run at once (Virtualization.framework's limit). A third session is refused, naming both holders,
  unless `--wait` queues it, saying so once. `--wait` also covers exporting an earlier session's unexported clone, which
  needs a slot first.
- All VMs share one memory budget, `vm_mem`. A session over it is refused, naming the holders, or queued with `--wait`
  ([Slots and the memory cap](linux-vm-route.md#slots-and-the-memory-cap)).
- On a Linux host all session containers share a [memory budget](resource-limits.md#memory-budget). A session over it is
  refused, naming the holders, or queued with `--wait`.
- On both VM routes a start also depends on the host's
  [memory pressure](linux-vm-route.md#memory-pressure).

## When a session ends

`emu run` exits with the tool's status. At a terminal, a started session's end asks up to two questions, each
defaulting to no:

- `Review and land now? [y/N]` if the workspace holds unimported work. A yes runs `emu land --import`: it imports the
  work, prints the diff of each branch that is ready, then opens the confirmation window for them
  ([Importing and landing in one step](landing.md#importing-and-landing-in-one-step)). A no prints that command for
  later.
- `File N outbox draft(s) now? [y/N]` if there are drafts. Without `issues_repo` a note appears instead.

Each runs the ordinary command with no override. The yes to the first confirms no landing: the window does. Nothing is
asked under `--no-input`, in a schedule or without a terminal.

Status 125 or 127 means the session never started (the container could not be created or started, or the macOS guest
could not enter the workspace or start the tool). `emu run` then prints no `session ended` notice, and the message above
says why. A tool that exits 125 or 127 is treated the same, since they cannot be told apart.

## Arguments and help

Arguments after `--` go to the tool. For `shell` they are the command run instead of `bash`, so write a script as
`emu run shell -- bash -c '<script>'`. `emu run shell -- -c '<script>'` is refused, since a first argument starting with
`-` cannot be a program; the `try:` line names the right form.

[Commands](commands.md) lists every command. `-h`/`--help` on any command prints its synopsis, description, operands,
options and a `Docs:` link (the running release's tag, else `main`), then exits 0 before doing anything, with or without
Docker. An unexpected argument exits 2 with the synopsis and a pointer to `--help`.

`emu`, `emu -h` and `emu --help` print a short overview: the daily-loop commands and how to see more.

- `emu help all` prints the full listing, with the [advanced commands](commands.md#advanced-commands) in a group at its
  end.
- `emu help CMD` is `emu CMD --help` (`emu help vm golden` works).
- `emu --version` is `emu version`.
- An unknown command prints an error, a one-line usage and, for a close spelling, `did you mean: run?`, then exits 2.

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc:

```text
$ emu --version
emu v0.5.1-0.20261217205053-892e2c3b03dc 892e2c3b03dc assets ed979b257a91fc1f
```

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc:

```text
$ emu --help
emu - enclosing mechanism for untrusted agents.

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

## JSON output

`--json` prints one JSON document on stdout instead of text, on `ls`, `review`, `outbox`, `denied`, `allowed`, `log`,
`policy show`, `schedule ls`, `import`, `verify`, `land`, `doctor`, `policy check` and `gc`. Shapes are described under
each command.

- It holds the text report's data with snake_case keys, `[]` for empty lists (never `null`) and `null` for unknown
  numbers and dates.
- Notes and warnings stay on stderr.
- Where it makes no sense (`denied --allow`, `outbox --file`), it is a usage error.
- Every object holding session-written text (branch names, paths, commit authors and subjects, verify output, outbox
  drafts, requested URLs) carries `"untrusted": true`; in `ls --json` only `branches[].branch`. See
  [Lead agents](../security.md#lead-agents).

## Exit codes

Every emu command exits with one of these (`emu run` and `emu task` also pass on a tool's status):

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

- **0** includes `policy check` of a denied host and a `verify` result that does not flag.
- **1:** a refusal prints `error:` and `try:` on stderr. Failures include a failed Docker call, an unreadable file, a
  missing required `doctor` check or a workspace `gc` could not remove. `verify` flags when its command failed, timed out
  or could not start.
- **2:** an unknown command or option, a missing or extra operand, or an unparsable value.
- **3 and 4** print the list as 0 does; see [Waiting from a shell](delegated-tasks.md#waiting-from-a-shell).
- **5:** stderr notes name each such bundle ([Archiving before removal](workspaces.md#archiving-before-removal---archive)).
- **The tool's status** is that of what emu stopped: the docker client's (the container's exit code) or ssh's.

`emu verify` never exits with the verify command's status (that is `verify.exit` in `--json`, `exit N` in text), so a
command exiting 1 or 2 is not mistaken for emu's own. While it runs (at most 30 minutes, or `verify_timeout`), an
import's verify run and `emu verify` print `==> verify BRANCH: still running ...` on stderr every minute.

With `--json` the codes are the same. Stdout holds a document only when the command got far enough to have a result; no
error is printed as JSON. So read the exit status first. These print their document and exit 1:

- a blocked `import` (`"imported": false`);
- a flagged `verify`;
- a `doctor` with a required check missing;
- a `land` series that stopped after landing at least one commit;
- a `gc` with a workspace it could not remove.

In the `import`, `verify`, `land`, `gc`, `doctor` and `policy check` documents, session-writable strings are escaped as in
`emu review --json` and their object carries `"untrusted": true`. ASCII control characters are dropped; newlines, CRs and
tabs in one-line fields show as `\n`, `\r`, `\t`; bidi and invisible characters show as `<U+XXXX>`.

The shapes:

- **`emu import --json`:** `{"imported", "repo", "workspace_name", "current", "branches", "allowed_actions"}`. No text report is
  printed.
  - It is the `emu review --json` document ([Reviewing imported work](review.md)), read right after the refs were
    written: each branch `state` is `imported`, and `verify`/`verify_result` come from this import's run (or a stored
    one for the same tree).
  - A blocked import (a branch changes hooks or agent config or carries a secret, without an allowed
    `--accept-risky` or `--accept-secrets`, whichever it needs) writes nothing, prints `"imported": false`, exits 1 with the refusal on stderr. Branches show why
    in `blocking` and `secrets`, with `state` `unimported`, `verify.state` `not_run` and `allowed_actions` `[]`.
  - A failure before the branches are known (a bad bundle, no workspace) prints no document.
  - An import from two [routes](#routes) prints one document with the branches of both. `imported` is `false` when
    either failed, and each branch's `state` says whether it was written.
- **`emu verify --json`:** `{"repo", "workspace_name", "branch", "imported", "commit", "flagged", "verify", "allowed_actions", "untrusted"}`.
  - `verify` is the object `emu review --json` prints as a branch's `verify`, with `"manual": true`. It holds
    `state` (`passed`, `failed`, `timed_out` or `could_not_start`), `exit`, `duration_ms`, `timed_out`, `reason`,
    the whole kept `output`, `base` and `baseline`. `exit` is the command's own status, or 125 or the client's
    status for a run that could not start.
  - `flagged` is whether the run flags the commit. emu exits 1 exactly then.
  - `branch` is the imported branch (`imported` true) or the host's branch (`detached` when HEAD is).
  - `allowed_actions` are the branch's next steps as `emu review --json` lists them (`[]` for HEAD).
  - A command that was not run at all is a refusal, with no document.
- **`emu land --json`:** `{"repo", "into", "landed", "pushed", "stopped", "recovery", "combined_verify", "left_out", "pr_draft", "pr_draft_error", "allowed_actions", "untrusted"}`.
  - `landed` lists each commit that landed, in order: `{"branch", "task", "workspace_name", "commit", "mode", "result", "untrusted"}`.
    `workspace_name` is the [named workspace](workspaces.md#named-workspaces) it came from, `""` for the repo's own.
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
    it planned: `{"task", "workspace_name", "branch", "commit", "reason", "detail", "paths", "fix", "untrusted"}`. `reason` is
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
- **`emu policy check --json`:** `{"host", "results": [{"profile", "tool", "allowed", "source", "entry", "forwarder_only", "held_key_forwarder_only", "held_key_denied", "detail"}]}`,
  one result per line of the text report, in its order.
  - `profile` is `llm`, `dev` or `mcp` (the MCP listener, with `tool` `""`).
  - `source` is the allowlist file or `policy.toml` key that decides it, and `entry` the entry that matches (both
    `""` when none does).
  - `forwarder_only`: the host is the provider API host of a tool whose key the key forwarder holds.
  - `held_key_forwarder_only`: a held-key session reaches it only through the forwarder.
  - `held_key_denied`: a held-key session does not reach it.
  - `detail` is the text line's words.
  - A denied host is an answer: `allowed` is `false` and emu exits 0. A stale-proxy warning stays on stderr.
- **`emu gc --json`:** `{"delete", "workspaces", "reclaimed_bytes", "reclaimed_exact", "transcripts", "go_mod_cache"}`.
  - `workspaces` has one `{"route", "workspace", "action", "reason", "size_bytes", "last_used", "repo", "untrusted"}`
    per selected workspace. `action` is `would_remove` (without `--delete`), `removed`, `keep` (`reason` says why:
    in use, or holds unimported work) or `failed` (`reason` is the error). `size_bytes` and `last_used` are `null`
    when unknown.
  - `reclaimed_bytes` adds the sizes of the `would_remove` or `removed` ones. It is a lower bound when
    `reclaimed_exact` is `false`.
  - `transcripts` has one `{"workspace", "repo", "action", "reason", "snapshots", "bytes"}` per repo with archived
    transcripts older than `transcript_max_age`, `[]` without any. `action` is `would_prune`, `pruned`, `keep`
    (`reason` is `quarantined`) or `failed` (`reason` is the error). `reclaimed_bytes` does not count them.
  - `go_mod_cache` is `{"files", "bytes"}` for what `--delete` pruned from the Go module proxy's cache, `null` when
    nothing was.
  - The `--delete` question is asked as without `--json`, and a declined one prints no document.
