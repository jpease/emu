# Delegating from a host agent

You can let Claude Code, Codex or omp on your Mac hand work to emu sessions without giving it a shell. The tool runs
under `srt`'s sandbox, and emu's task tools are the only way it changes anything. You keep the confirmation and the push
([concepts.md](../concepts.md#host-agents) says what this does and doesn't stop).

```sh
npm install -g @anthropic-ai/sandbox-runtime    # once: srt
emu doctor --task ~/src/app                     # can the repo's tasks start, and what can they reach (policy: tool, task_net, verify)
emu host setup claude ~/src/app                 # write the lock-down profile and the agent's guide (claude | codex | omp)
emu host check ~/src/app                        # does the profile match, does anything run unconfined
emu host run claude ~/src/app                   # start the control surface and claude under srt
emu task status fix-login ~/src/app             # from your terminal: where a task stands (--json for the shape)
emu task result fix-login ~/src/app             # its branches, review flags and handoff note (the agent's words, untrusted)
emu review --task fix-login --branch fix-login ~/src/app   # read the diff yourself
emu land --task fix-login --branch fix-login ~/src/app      # confirm in emu's window
git -C ~/src/app push                           # pushing is yours (or emu land --push, behind the same window)
```

`emu host setup` prints a one-time login command for codex and omp. The agent calls `task_start`, `task_result`,
`task_send` and `task_land_request`. Only a tool started with `emu host run` is confined; one you start any other way
is not.

Without an agent, the same verbs work from your terminal: `emu task start fix-login --prompt "Fix the login redirect"
~/src/app`, then `emu task send fix-login --text "Use postgres" ~/src/app` to answer a question it left. A task starts
from committed work, runs on `--net llm` unless the repo's `task_net` is `dev`, and is imported by the same checks as
`emu import`. [Running tasks for a repo](../reference/host-agents.md#running-tasks-for-a-repo) lists the policy a repo
needs before its first task.
