# Delegating from a lead agent

Claude Code, Codex or omp on your Mac can hand work to emu sessions without a shell. It runs under `srt`, changes things
only through emu's task tools, and you keep the confirmation and push
([Lead agents](../security.md#lead-agents) says what this stops).

```sh
npm install -g @anthropic-ai/sandbox-runtime    # once: srt
emu doctor --task ~/src/app                     # can the repo's tasks start, and what can they reach (policy: tool, task_net, verify)
emu lead claude ~/src/app                       # first use writes the lock-down profile and the agent's guide; starts the control surface and claude under srt (claude | codex | omp)
emu host check ~/src/app                        # does the profile match, does anything run unconfined
emu task status fix-login ~/src/app             # from your terminal: where a task stands (--json for the shape)
emu task result fix-login ~/src/app             # its branches, review flags and handoff note (the agent's words, untrusted)
emu review --task fix-login --branch fix-login ~/src/app   # read the diff yourself
emu land --task fix-login --branch fix-login ~/src/app      # confirm in emu's window
emu land ~/src/app                              # or every branch that is ready, as one series behind one window
emu outbox --lead ~/src/app                     # issues the agent drafted for you; --lead --file asks before sending each
git -C ~/src/app push                           # pushing is yours (or emu land --push, behind the same window)
```

Run `emu host setup` only to set options (`--web`, `--domain`, `--mcp-config`). `emu lead` prints the codex and omp login
command at every launch.

The agent calls `task_start`, `task_result`, `task_send` and `task_land_request`. It can read an issue of the repo's
`issues_repo` (`issue_read`) when an owner, member or collaborator wrote every part of it, and draft new ones
(`outbox_draft`), which only you file. When `issues_repo` is not set and `origin` is on GitHub, `emu lead` offers to set
it; after a no it does not ask again, and `emu doctor --task` shows the line to add.

Only a tool started with `emu lead` is confined.

The verbs also work from your terminal: see the [walkthrough](delegated-tasks.md). A task starts from committed work,
runs on `--net llm` unless the repo's `task_net` is `dev`, and is imported by the same checks as `emu import`.
[Running tasks for a repo](../reference/host-agents.md#running-tasks-for-a-repo) lists the policy it needs.
