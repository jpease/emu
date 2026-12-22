# Delegating from a lead agent

You can let Claude Code, Codex or omp on your Mac hand work to emu sessions without giving it a shell. The tool runs
under `srt`'s sandbox, and emu's task tools are the only way it changes anything. You keep the confirmation and the push
([concepts.md](../concepts.md#lead-agents) says what this does and doesn't stop).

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

`emu lead` writes the profile with default options on first use; run `emu host setup` only to set options (`--web`, `--domain`, `--mcp-config`). It prints the login command for codex and omp at every launch. The agent calls `task_start`, `task_result`,
`task_send` and `task_land_request`. It can read an issue of the repo's `issues_repo` (`issue_read`) when an owner,
member or collaborator wrote every part of it, and draft new ones (`outbox_draft`), which only you file. Only a tool
started with `emu lead` is confined; one you start any other way is not.

Without an agent, the same verbs work from your terminal: `emu task start fix-login --prompt "Fix the login redirect"
~/src/app`, then `emu task send fix-login --text "Use postgres" ~/src/app` to answer a question it left. A task starts
from committed work, runs on `--net llm` unless the repo's `task_net` is `dev`, and is imported by the same checks as
`emu import`. [Running tasks for a repo](../reference/host-agents.md#running-tasks-for-a-repo) lists the policy a repo
needs before its first task.
