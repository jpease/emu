# Output style

How emu words and lays out what it prints. It covers every line a person reads: the CLI, the scripts emu runs on the
host and in a guest, and its helper programs.

## Line kinds

| Prefix | Use it for | From Go |
|---|---|---|
| `==>` | a step emu is taking or has taken | `sys.Info`, `sys.Section` |
| `note:` | something worth knowing; nothing is wrong | `sys.Note` |
| `warning:` | something is at risk and emu carries on | `sys.Warn` |
| `error:` | emu stopped, or a step of it failed | `sys.Refuse`, `sys.Errorf`, `sys.Say(w, sys.ErrorLine, …)` |

`sys.Say(w, kind, …)` writes any of them to a given writer. A line has one prefix: write `note:`, never `==> note:`.
The result of a command (a table, a report, JSON) is not a message and takes no prefix.

## Who is speaking

emu's own lines on its own terminal have no name. A line that lands inside another program's output starts with the
speaker's name, then the kind:

- `emu: warning: …` while a session's tool owns the terminal (`sys.Interject`), in a guest script and in a git hook.
  At a terminal the line shows on the last row between two redraws, and again below the session when the tool has ended.
- `emu-vm: …`, `vm-pf: error: …`, `provision: warning: …` for a helper program or script.

A step has no kind after the name: `emu: kept the changes as a stash entry`.

## Commands to run

A command the reader should run is on its own line under the message, never inside a sentence:

```text
note: this session has no import pre-check (emu-precheck): not installed
  try: just install
```

Build it with `sys.TryLine`; a refusal (`sys.Refuse`) does this itself. A command named as a fact ("emu rm refuses it
without --force") stays in the sentence.

A `try:` line holds a command that runs as typed, apart from a `<placeholder>` only the reader can fill, and one that
takes the reader further: never the command they just ran. A fix that is an edit, such as a line for `policy.toml`, is not a command; it goes on a `fix:` line.

Text that a program also reads (`--json`, a stored record) keeps the command in the one line (`sys.RunJoint`); where a
person reads the same text as a message, the printer moves the command to a `try:` line. A cell of a table or a line of
a report keeps the report's own shape, such as the `fix:` lines of `emu doctor`.

## Layout

- A blank line comes between phases (`sys.Section`), none within one.
- A second fact goes on its own line, indented two spaces. A long message is a short first line with one fact per line
  below it.
- A normal run prints nothing that is expected and needs no action. A fact about a default (what a profile limits) is
  said the first time and by the command that sets it up, and later starts leave it out.

## How much to say

A message says what something means for the reader. Why, and how to fix it, are where the reader asks for them: a
report such as `emu doctor`, or a documentation page the message names.

- One finding, one line, at most 80 characters apart from paths and commands.
- Several findings of one kind make one note with a line each, and one `try:` line for the full report:

```text
note: tasks here are limited
  rust crates: no package registry
  issues: tasks cannot take them
  commit hooks: skipped in tasks
  try: emu doctor --task ~/src/app
```

- At a question, say only what is needed to answer it.
- A step that worked and needs nothing from the reader is not announced, and neither are its socket or log paths.

## Questions

- A yes/no question ends `[y/N]` and defaults to no. What it is about is directly above it.
- When a step that was asked for fails and there is a fallback, say why, then ask before going on with the fallback.
  Never continue silently.
- A choice between options shows what differs first, one fact per line with the values aligned, then numbered options:

```text
omp version mismatch

  This host:     19.8.10  (/Users/me/.local/bin/omp)
  This session:  19.4.1   (pinned and tested by emu)

  1) Use 19.4.1 (default)
  2) Use 19.4.1 and don't ask again about 19.8.10
  3) Use 19.8.10 (not tested by emu). First rebuilds
     the macOS image that all macOS VM sessions on this host use: an hour or more.
  4) Use 19.4.1 and never ask about host versions

Choose [1/2/3/4]:
```

  Each option reads as its outcome, the default is marked, the slow or costly one comes after the quick ones with its
  cost, an answer that changes the policy file comes last, and anything emu has not tested says so.

## Colour

On a terminal the prefixes, `try:` and check statuses are coloured. `NO_COLOR` (any value) and `TERM=dumb` turn colour
off; a pipe or a file never gets it. Colour marks emu's own voice only: relayed text is never coloured.

## Text that is not emu's

Text from a session, a guest or an issue is sanitized and visibly marked: `guest:` at the start of a line, a `  | `
gutter, or `BEGIN`/`END` fences when a program reads stdout.

## Unchanged by this guide

`--json` output, MCP protocol replies, the fences and gutters, and which of stdout and stderr a line goes to.

`internal/sys/style_test.go` fails on a prefix written by hand and on a command written mid-sentence.
