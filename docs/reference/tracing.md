# Tracing a run

`EMU_TRACE=<file> emu run ...` records where the run's wall-clock time went. It appends one JSON line per span to
`<file>` as the span ends. A span is one timed step of the run.

Contents:

- [Trace format](#trace-format)
- [What the spans cover](#what-the-spans-cover)
- [CPU profile (`EMU_PPROF`)](#cpu-profile-emu_pprof)
- [Trace report](#trace-report)
- [Measuring session starts](#measuring-session-starts)

- It is off unless the variable is set.
- emu reads the variable once and removes it from its own environment. So no child it starts (the session watcher,
  a task's runner, `emu-vm`, docker, a session) inherits it, and `just install` does not copy it into the reaper's
  plist.
- A file emu cannot use is reported once on stderr, and the run continues untraced. That is a symlink, a directory,
  another user's file, an unwritable path, or a path inside `EMU_STATE` or `EMU_TMP` (whose contents are mounted
  into sessions).
- The file is created `0600`; an existing regular file of yours is appended to.
- Tracing adds no signal handler. Each span is written when it ends, with one `write(2)` and no fsync, so a trace
  survives SIGKILL. Spans still open at exit are written with `"open": true` and the exit time as their end.

## Trace format

The file is JSON Lines. Each run starts with a header, `{"trace":1,"anchor_unix_ns":N,"pid":P}`: `trace` is the
format version, `anchor_unix_ns` the wall clock at emu's start, `pid` emu's process id. Every line after it, up to
the next header, is a span of that run. A span is

```json
{"id":7,"parent":3,"name":"docker network create","kind":"child","start_ns":1204000,"end_ns":88410000,"error":true,"waits_on":[5],"attrs":{"exit":1,"user_ns":2100000,"sys_ns":900000}}
```

- `id` is unique within the run, from 1. `parent` is the enclosing span's `id`, or 0 for the root. A span started
  with no parent in hand hangs under the run's root, `emu.run`, which starts at the header and ends when emu returns.
- `name` comes from a fixed table, in the alphabet `[a-z0-9 ._:/%[]-]`. (`%`, `[` and `]` let a status line's
  constant format string be a name.) Anything else is written as `invalid`.
- `kind` is `work` (emu's own work), `child` (a child process), `poll` (a readiness poll) or `queue` (waiting for a
  slot, a lock or another party).
- `start_ns` and `end_ns` are nanoseconds since emu's start, read from the monotonic clock. Add `anchor_unix_ns` for
  a wall-clock time.
- `error` (only when `true`) says the step failed. The error text is never recorded.
- `open` (only when `true`) says the span had not ended when emu exited. Its `end_ns` is the exit time, so its
  duration is a lower bound. Count these apart from finished spans.
- `waits_on` (only when non-empty, at most 4) lists spans this one could not finish before: a dependency, which
  parent and child are not.
- `attrs` (only when non-empty) holds integers from a closed set:
  - `exit`, `user_ns`, `sys_ns`: a child's status and CPU time.
  - `polls`, `probe_ns`, `sleep_ns`: a poll's count, time probing and time sleeping. `sleep_ns` is the poll's time
    outside its probes.
  - `ready_lo_ns`, `ready_hi_ns`: the window, on the trace clock, in which a poll's target became ready.
    `ready_lo_ns` is the start of the last failed probe, or the poll's start when none failed. `ready_hi_ns` is the
    end of the first successful one. A poll that never succeeded has no window.

Lines appear in the order spans end, not start. A run with no `emu.run` line did not reach exit (it was killed or
crashed); its spans up to that point remain. Runs appended one after another to one file stay separable by their
headers. Two emu processes tracing to one file at once interleave and cannot be told apart.

A trace never holds argv, environment values, paths, repo names or slugs, file contents or error text. Names come
from fixed tables (a child is `docker network create`, `git merge-base`, `ssh`, or `exec other`), and the API takes
no free-form string. It does show the run's shape and timing (which steps ran, for how long, and which commands
failed), so keep traces private.

## What the spans cover

`emu vm golden provision` is traced as `golden.provision`. It holds the stages `golden.fetch` and
`golden.boot-provision`; the latter holds `golden.clone`, `golden.start`, `golden.wait-ssh`, `golden.steps` (with
one `golden.step` per `[i/N]` step) and `golden.shutdown`. Each status line is also a span named by its constant
format string (`provision [%d/%d]: %s`). The step's text and the other arguments, which hold paths and tool specs,
are not recorded.

A `proc.exit` span is the lifetime of a process emu started and left running (`emu-vm`, the VM tunnel's `ssh`, a key
forwarder, the tool's `ssh`). It hangs under the step that spawned it and can end after that step does, so a reader
checking that spans nest should leave it out. A background poll that runs for the whole session, such as the VM
route's `egress.watch`, hangs under `emu.run` instead. On the VM route the `tunnel` span runs from the tunnel's `ssh`
spawn until the self-check returns, the first traffic through its forward; `self-check` lists it in `waits_on`.

A session's run splits `emu.run` into three phases, each holding that part's steps:

- `session.start`, from entry until the tool's process is spawned (the container route's `docker run` client, the
  VM route's tool `ssh`);
- `session.run`, while the tool runs;
- `session.end`, teardown and the work after it.

A run refused before its tool started has only `session.start`, marked `error`. The tool's exit status is not an
`error`.

On the container route `session.run` holds `container.started`, an instant (`start_ns` equals `end_ns`) at the time
Docker reports it started the container. The gap before it is the daemon's create and start. Docker's clock places
it, so it carries that clock's skew.

The session watcher and the published ports' listeners run in the background for the whole session. `watcher` and
`publish.serve` hang under `emu.run`. The teardown steps that end them, `watcher.end` and `publish.close`, list them
in `waits_on`.

On the container route `plan` holds `plan.env` (the provider environment, and any key commands it runs),
`plan.siblings`, `plan.credentials` (the host credentials' key commands), `plan.key-image`, `plan.cpuset` (the VM's
core count and the running sessions' CPU sets), `plan.mcp`, `plan.hooks`, `plan.precheck` and `plan.container`.

- A key command is a child named `exec other`: neither its command line nor its output is recorded.
- `work.check` and the sidecar and network teardown steps nest under their phase. The image-extension inspect nests
  under `image.check`.
- The `git` that decides whether a linked worktree takes its main worktree's policy table is named like any `git`
  child, but hangs under `emu.run`. The policy lookup is called from too many places to pass it a parent.
- The per-second disk check of a running session is not traced.

On the VM route `emu-vm` reports how long its own stages took, as durations on its monotonic clock, never
timestamps. emu places them as child spans on its own clock.

- `vm.start` runs from `emu-vm run`'s spawn to its start line (the JSON line on its stdout). It holds `vm.config`
  (building the configuration and the machine), `vm.start-call` (the call that starts or restores the VM) and
  `vm.start-callback` (from that call's return to its completion callback). These are laid back to back, ending at
  the start line; time `emu-vm` spent between them is not shown.
- `vm.clone` holds `clone.copy`, `clone.identity` and `clone.restrict` from the `emu-vm clone` spawn, read from the
  `clone stages ...` line it prints on stderr.
- A report whose stages sum to more than the time emu saw the process run is dropped.
- The start line names its format (`"proto"`) and the bundle's guest platform (`"platform"`: `macos` or `linux`).
  `emu vm doctor` and a session's doctor refuse an `emu-vm` whose binary lacks the format this emu reads (rebuild
  with `just install`). An old line without durations still starts a session, with no child spans.

## CPU profile (`EMU_PPROF`)

`EMU_PPROF=<dir>` writes a CPU profile of the `emu` process to `<dir>/emu-<pid>.pprof`. The file is created `0600`,
and the directory `0700` if missing; a directory inside `EMU_STATE` or `EMU_TMP` is refused. It is off unless set.
emu removes it from its own environment like `EMU_TRACE`, and `just install` does not copy it into the reaper's
plist.

A run of about 3 s at 100 Hz gives few samples. So start from the report's per-span work/wait split and use the
profile as a supplement: `go tool pprof bin/emu <dir>/emu-<pid>.pprof`.

## Trace report

`just trace-report <file>...` (`go run ./internal/tracereport`) reads trace files and prints, in ms:

- each run's phases and untraced time;
- over the runs it analyses: the phases' p50, p90 and max (p95 only from 20 samples on);
- the critical path through `session.start` (the chain of steps that decided how long it took);
- every span's duration, open and failed counts, how often it is on the path, and its slack off it;
- the polls' probes, sleep and ready window;
- the child processes' CPU time.

`session.run` and `session.end` are reported only as durations, so post-session work (export, handoff, the import
offer) stays out of the path.

How the path is found, per run:

- The walk starts at `session.start`'s end and goes back. At each span it enters the child that finished last
  before its cursor. Time no child on the path covers is the span's `self`.
- A span that lists `waits_on` and was entered while that span still ran is charged only after it, and the walk
  continues in it.
- Each link's self time is split into `cpu` (a child's user and system time), `probe` and `sleep` (a poll's),
  `queue`, and `other` (a child's off-CPU time, or emu's own work, whose CPU time a span does not measure).
- Slack is how much later an off-path span could end before it would join the path.

A run's untraced time is, in `session.start` and in every `work` span with children, the time none of its children
covers. A `proc.exit` child does not count. A poll's sleep and a child process's own window are accounted by their
kind, not untraced. Above 5 % of `session.start` the run fails: the report names the span with the largest gap,
leaves the run out of the distributions and exits 1.

A run with no `session.start` (another command's) is analysed from `emu.run`. A run with neither, or whose analysed
span is open or failed, is listed and left out.

## Measuring session starts

`just trace-start <container|macos> [N]` (macOS only) runs one warm-up and then N (default 20) session starts of a
no-op tool, `emu --no-input run shell <fixture> -- true`, with `bin/emu`. It reports the warm-up as the cold start,
apart from the N warm ones. The fixture repo of each route is `$TRACE_REPO_CONTAINER` or `$TRACE_REPO_MACOS`,
exported in your `private.just`.

Everything goes to `${TRACE_DIR:-<EMU_STATE's parent>/emu-traces}/<date>-<label>/` (mode 0700; not under
`EMU_STATE`, where emu would refuse the trace):

- one trace and one output log per run;
- `meta.json`: the fixture's path, size and file count, and the emu version;
- `runs.jsonl`: each run's exit status, wall time, 1-minute load average at its start and end, whether it went over
  the core count, and whether the `com.emu.reap` agent ran during it;
- `report.txt`: the runs and both reports, with no path in it.

It refuses to start while the load average is above the core count, or while another `emu` process (other than the
reaper) or an `emu-vm` runs. `FORCE=1` measures anyway, and the runs over the limit are flagged. A failed warm-up
stops it; a later run that fails is recorded and left out of the reports. The baseline of both routes is in
[session-start-baseline.md](../measurements/session-start-baseline.md).
