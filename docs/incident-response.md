# If you suspect a session was compromised

Use this page when a session did something you didn't expect, or work it imported looks like it came from an injected
prompt. Step 1 stops the session and freezes its workspace. Nothing is deleted, so you can inspect before you decide.

[concepts.md](concepts.md) is the threat model and says what a session can and can't reach.
[SECURITY.md](../SECURITY.md) is for reporting a flaw in emu itself.

1. `emu quarantine REPO`. It marks the repo's workspaces first, so no `emu run`, `emu import`, `emu sync`, `emu clean`
   or scheduled tick touches them, and `emu gc` leaves them. Then it stops the session: its `emu run` gets SIGTERM, and
   a leftover container is stopped. Nothing is deleted; the clone and HOME stay as the session left them.
2. `emu log REPO` shows which sessions ran, with which tool, `--net` and flags, when, and how each ended. It also shows
   what each import took and accepted (`--accept-risky`, `accept_risky_paths`, the secret scan) and what
   `emu outbox --file` sent. `emu denied` and `emu allowed` name the session behind each container request.
   `emu review` shows what was imported.
3. Inspect with the read-only, network-less `docker run` that `emu quarantine` prints, or the macOS VM store's
   `repo.tar` and `home.tar` (list them; extract only into a scratch directory). Nothing from the workspace runs unless
   you run it.
4. Discard with `emu rm --force REPO` (the clone, HOME with its logins, and the mark). If it was a false alarm, run
   `emu quarantine --lift REPO` at a terminal instead. Branches already under `refs/agent/<slug>/*` stay until you
   delete them, and anything you merged is in the host repo. Either way, revoke whatever credentials the session's HOME
   held (tool logins).

The record (`$EMU_STATE/sessions.jsonl`, kept forever) is written by emu as the owner, so a process running as the owner
can rewrite it. It holds no prompts, keys or draft text. See
[Session record and quarantine](reference.md#session-record-and-quarantine).
