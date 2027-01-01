# Unattended use

Every command takes `--no-input`, before or after its name. (After `--`, `emu run`'s arguments belong to the tool.)
With it, or whenever stdin is not a terminal, nothing prompts. A command that would ask refuses before changing
anything and never reads stdin, so a scheduled or piped run cannot hang.

- `--yes` answers the confirmations of `emu outbox --file`, `emu denied --allow` and `emu schedule add`.
- `--force` answers the deletions `emu rm`, `emu gc --delete`, `emu clean` and `emu run --fresh`. On `rm` and
  `run --fresh` it also discards unimported work. `emu rm --archive DIR` implies `--force` once it has saved that
  work in DIR. On a terminal the deletions ask `[y/N]` first.

These flags override a security gate:

- `emu import --accept-risky` (when a branch changes a blocked path);
- `emu denied --allow HOST --yes`;
- `emu outbox --file --yes`.

Each needs a person. It refuses when stdin or stdout is not a terminal or `--no-input` is set, unless
`unattended_overrides` in `policy.toml` names it: `allow` globally, `accept-risky` and `outbox` in the repo's `[repo]`
table (see [Policy file](../reference/policy-file.md)). `emu schedule` never passes them.

`emu import --accept-secrets` (when a branch holds a secret finding or its scan failed) always needs a person at a
terminal. No policy value allows it unattended, and `accept-risky` does not cover it. An unattended import passes a
finding only when the repo's `acknowledged_secrets` lists it
([Acknowledging a finding](../reference/import-controls.md#acknowledging-a-finding)).

Every refusal prints `error: <what>` then `try: <command>`, the next command to run. That is an `emu`, `git`, `sudo`
or `brew` command, or `${EDITOR:-vi}` on the file to edit. Usually it gets past the refusal.

At the three security gates, the `try:` command shows what is refused and is never the override:

- `emu policy check HOST --net NET` for `denied --allow`;
- `emu outbox --show NAME REPO` for `outbox --file`;
- for a blocked import, the `git -C REPO log -p ... HEAD..SHA` line the report prints. The blocked branch is not
  written, so `emu review` cannot show it.

A usage error prints the error, the command's synopsis and `see emu <command> --help` instead, and exits 2.

```
$ emu rm /r < /dev/null
error: emu rm deletes linux-vm workspace r-1a2b3c needs a confirmation, and there is no terminal
  try: emu rm --force /r
```

When stdout is not a terminal, text reports wrap session text in `-----BEGIN SESSION-AUTHORED <WHAT> <marker>-----`
and `-----END SESSION-AUTHORED <WHAT> <marker>-----` lines. The marker is random per run, so a line the session wrote
cannot close the block. The wrapped text is:

- the commit list (`COMMITS`) and diff (`DIFF`) of `emu review --branch`;
- the work `emu diff` shows (`DIFF`);
- a verify output tail (`VERIFY OUTPUT`) in `emu import` and `emu review`;
- an outbox draft's body (`DRAFT BODY`);
- the agent's handoff note (`HANDOFF NOTE`);
- in `emu task status`, a running task's latest messages and tool calls (`TASK ACTIVITY`);
- in `emu task status` and `emu task result`, a task's refusal detail, branch names and commit subjects
  (`TASK DETAIL`, `TASK BRANCHES`).
