# Delegated tasks

`emu task` runs an agent session in the background in its own workspace. The command returns at once, and a clean end
imports the work. You or a lead
agent (Claude Code, Codex, omp) can run it.

This page follows one task from start to cleanup. Every option, state and refusal is in the
[reference](../reference/delegated-tasks.md).

## Before the first task

Set the repo up once ([Running tasks for a repo](../reference/host-agents.md#running-tasks-for-a-repo)). At least,
policy `tool` must name an agent tool (`shell` runs no task). Then check that a task can start and what it reaches:

```sh
emu doctor --task ~/src/app
```

To have a lead agent start tasks through typed tools, see
[Delegating from a host agent](delegating-from-a-host-agent.md).

## Start a task

```sh
emu task start fix-login --prompt "Fix the login redirect and run the tests" ~/src/app
```

The workspace starts from the branch you are on, as committed. Uncommitted changes are left out. Add `--base BRANCH`
to start from another branch, and `--wait` to queue the task when the
[machine cap](../reference/delegated-tasks.md#machine-cap-disk-and-cleanup) is full. See
[Starting a task](../reference/delegated-tasks.md#starting-a-task) for the other options.

## Wait for it

```sh
emu task ls --wait 30m --names fix-login ~/src/app
```

This blocks until the task stops running or 30 minutes pass. It exits 0 when the task finished, 3 when the wait ran out, and 4 when it was not queued or running. To look in while it
runs, use `emu task status fix-login ~/src/app`.

## Read the result

```sh
emu task result fix-login ~/src/app
```

It shows state, branches, verify results, conflicts and the handoff note. Act on the state:

- `imported`: the work is back on the host. Go on to review it.
- `waiting`: the agent asked a question. Answer it with
  `emu task send fix-login --text "Use postgres" ~/src/app`, then wait again.
- `ended`: nothing was imported. The result says why. See
  [how a session's end sets the state](../reference/delegated-tasks.md#how-a-sessions-end-sets-the-state).
- `refused`: the import was refused. Read the refusal, then see `emu import --task` in
  [Ending, cancelling and forgetting](../reference/delegated-tasks.md#ending-cancelling-and-forgetting-a-task).

To stop a task that is still running, use `emu task cancel fix-login ~/src/app`.

## Review and land the branch

Take the branch name from the result. These examples use `feat`.

```sh
emu review --task fix-login --branch feat ~/src/app
emu land --task fix-login --branch feat ~/src/app
```

`review` shows the commits and the diff without running repo code. `land` merges the commit into your checked-out
branch after you confirm it in a window of emu's own. It pushes nothing. If your remote's `main` is protected, see
[Landing](../reference/landing.md) for `emu land --push`.

## Clean up

```sh
emu task forget fix-login ~/src/app
```

This removes the workspace and record, and the imported refs once all work has landed or been pushed.
`emu task forget --landed ~/src/app` does that for every such task.
