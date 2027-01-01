# The agent on the host

This page details what a lead agent can do and what restricts it. The summary is in the
[security model](../security.md#lead-agents).

## Lead agents

Besides the session and the owner, emu has a third actor, and it is the main way to use emu: an agent on the host that
drives emu with the owner's credentials, such as the host's `omp` running `emu run`, `emu review` and `emu outbox`.

This agent is not sandboxed, and it reads text the session wrote: `emu run -p` output, commit subjects and diffs in
`emu review`, verify output, outbox drafts, denied hosts and the files of every merged branch. Text a session plants
there can be an instruction to that agent, as an issue body can be one to the session.

### The task model

A lead agent does not run sessions itself. It starts a *task* and gets it back like a subagent's result
([design/host-tasks.md](../design/host-tasks.md)). The task runs in its own workspace with no option the caller can widen,
imports with no override, and a landing needs the owner's confirmation in emu's window (`emu-confirm`: commit, diff stat
and flag lists; Touch ID or password). The lead cannot push. See [Delegated tasks](delegated-tasks.md),
[The task control surface](host-agents.md#the-task-control-surface-emu-host-serve) and
[Landing a commit](landing.md#landing-a-commit). Every start, send, cancel, land request and land is in the session
record, which `emu log` prints.

### What emu does about it

#### It marks the session's text

The `--json` output of `emu review`, `emu outbox`, `emu denied` and `emu allowed` carries `"untrusted": true` on every
object holding session text: branch names, paths, commit authors and subjects, verify output, draft titles and bodies,
and requested URLs. The staged `emu-github-issues/1` snapshot does the same for issue text going in. `emu ls --json`
holds only the branch names of `branches`.

- Those fields are sanitized as text reports are: characters a terminal does not draw as they are (bidi controls,
  zero-width and tag characters, C1 controls) read `<U+XXXX>`.
- A branch whose name that would change lists no `allowed_actions` with `--branch`.
- When stdout is not a terminal, text reports put the commit list, diff, verify output tail and draft body between
  `BEGIN SESSION-AUTHORED` and `END SESSION-AUTHORED` lines, with a marker random per run
  ([Unattended use](../guides/unattended-use.md)).

#### It names the review and leaves out the override

An import blocked by a hook, agent-config change or secret finding, `emu denied --allow` and `emu outbox --file` refuse
with a `try:` line that shows what is refused (`git log -p` of the branch, `emu policy check HOST` or
`emu outbox --show NAME`), never `--accept-risky`, `--accept-secrets` or `--yes`. The `error:` text of a blocked import
names the flags it needs, for the owner. The flags stay in `--help` and the reference.

#### Overrides need a terminal

`emu import --accept-risky` (once a branch would block), `emu denied --allow --yes` and `emu outbox --file --yes` refuse
when stdin or stdout is not a terminal or `--no-input` is set. The owner opts a step in with
[`unattended_overrides`](policy-file.md#tasks-and-unattended-runs), which lets a lead agent or script take it with nobody
reviewing. `emu import --accept-secrets` refuses in the same way, and no policy value opts it in. `emu schedule` never
passes these flags.

#### It lists the next valid commands

`emu ls --json`, `emu review --json` and `emu outbox --json` carry `allowed_actions`, a list of `{"action", "command"}`
(a stable snake_case name and a runnable, shell-quoted command) derived from each item's state. It holds the commands a
refusal's `try:` names (`import`, `review`, `file`) and a branch's next steps (`verify`, and `land`, which still asks for
confirmation), never an override (`--accept-risky`, `--accept-secrets`, `--yes`, `--force`, `denied --allow`), and no
session-written text except a validated, quoted branch name. Shapes are in [JSON output](running.md#json-output).

### What the control surface and the profile restrict

`emu lead` sets up the [lock-down profile](host-agents.md#the-lead-agents-lock-down-profile): no shell, edit, write or web
tool, emu's task tools bound to one repo as the only MCP server, and the tool under `srt`, which hides the home
directory, `$EMU_STATE` and `$EMU_TMP`, the repo's `.git` and its untracked and ignored files, and every host but the
provider. It never lets the tool write under `$EMU_STATE`, where the control socket is. Confinement is required: emu starts a tool
only under srt.

The profile also installs an [agent guide](../../internal/hostprofile/host-agent-guide.md). It is advice to a
well-behaved agent; the limits below hold with or without it.

**Goal 1 holds only under the profile.** The goal that the lead agent can do little without going through emu is met only
for a tool started with `emu lead`. A tool started any other way (your own `claude`, a terminal tab, another agent) has
its shell and your credentials. It can run `git merge` on an unreviewed ref, run emu in a pseudo-terminal so the terminal
check passes, and edit its own settings. `emu host check` sees such a tool only while it runs, and emu cannot stop it.

### What an injected lead agent can still do

Even under the profile, a prompt-injected lead agent can do the following. `emu host check` prints this per tool
([design/host-tasks.md](../design/host-tasks.md) sections 6.2 and 12.3, which also record what was run per tool).

- **Send what it can read to its provider.** Everything it can read can leave to the provider's domain (and `--domain`
  hosts); srt cannot see inside the connection. It can read:
  - the repo's tracked files;
  - what lies outside the home directory, `/Volumes`, your temporary directories and `/Users/Shared` (`/etc`, `/usr`,
    `/opt` with Homebrew's data, `/Library` and the like);
  - every result the surface returns.
- **Search the web at the provider.** Server-side search runs beyond srt. The profile turns it off in the tool's settings
  unless `--web`; only that setting stops it. Queries are an outbound channel, and results are untrusted input.
- **Use the task tools in ways you did not mean.** It can start tasks (up to the machine cap), send, cancel and request
  landings for its repo, each recorded. A landing still needs your confirmation, so read what the window shows. A request
  or result that pushes you to confirm quickly is the injection.
- **Plant text for you and later agents.** It writes the next task's prompt, and you read its summary of the result. A
  task's output can carry an instruction into a merged file.
- **Keep state.** The tool's own state is read back by a later session.
- **claude:** read claude's OAuth token (the login keychain stays readable) and write the part of its own configuration
  directory under the profile that the profile does not write-deny. Your `~/.claude` and `~/.claude.json` are out of
  its reach.
- **codex:** run with `danger-full-access` and srt's weaker network isolation, so srt is its only boundary.
  - Its `apply_patch` tool cannot be turned off (codex 0.173.0 has no setting); srt denies its writes.
  - Its own state in the profile home (sessions, history) and its `TMPDIR` stay writable; nothing it loads as
    configuration or instructions does.
  - It has no file tool and reads nothing in the repo.
- **omp:** write its own state in its agent directory (sessions, blobs, databases; nothing loaded as configuration or
  instructions). Its hooks and extensions were not tested under srt. The repo's `.omp/config.yml` still sets what omp's
  overlay does not.
- **Anything you do outside the profile.** A person, or an agent you let in, who runs `emu import` with
  `--accept-risky` or `--accept-secrets`, `emu land` or `git merge` in your terminal is not stopped by it.

It also cannot cover:

- An agent in a pseudo-terminal is indistinguishable from a person; the profile prevents it only by taking the shell away.
- The markers are a label the reading agent must respect, no boundary.
- Once a branch is merged, an instruction file in it (`AGENTS.md`, `CLAUDE.md`, a skill directory) is read by the next
  agent to open the repo. Review covers those files as code; scanning imports for instructions is out of scope.
