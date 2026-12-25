# Tracing a run

`EMU_TRACE=<file> emu run ...` records where the run's wall-clock time went. It appends one JSON line per span (a timed
step) to `<file>` as the span ends.

Contents:

- [Trace format](#trace-format)
- [What the spans cover](#what-the-spans-cover)
- [CPU profile (`EMU_PPROF`)](#cpu-profile-emu_pprof)
- [Trace report](#trace-report)
- [Measuring session starts](#measuring-session-starts)

- It is off unless the variable is set. emu removes the variable from its own environment, so no child (session watcher,
  task runner, `emu-vm`, docker, a session) inherits it, and `just install` does not copy it into the reaper's plist.
- A file emu cannot use is reported once on stderr and the run continues untraced: a symlink, a directory, another
  user's file, an unwritable path, or a path inside `EMU_STATE` or `EMU_TMP` (whose contents are mounted into sessions).
- The file is created `0600`; an existing regular file of yours is appended to.
- A trace survives SIGKILL: each span is written as it ends, without fsync. Spans open at exit are written with
  `"open": true` and the exit time as their end.

## Trace format

The file is JSON Lines. Each run starts with a header, `{"trace":1,"anchor_unix_ns":N,"pid":P}`: `trace` is the
format version, `anchor_unix_ns` the wall clock at emu's start, `pid` emu's process id. Every line after it, up to
the next header, is a span of that run. A span is

```json
{"id":7,"parent":3,"name":"docker network create","kind":"child","start_ns":1204000,"end_ns":88410000,"error":true,"waits_on":[5],"attrs":{"exit":1,"user_ns":2100000,"sys_ns":900000}}
```

| Field | Meaning |
|---|---|
| `id`, `parent` | `id` is unique in the run, from 1. `parent` is the enclosing span, 0 for the root `emu.run` (header to return). |
| `name` | From a fixed table in `[a-z0-9 ._:/%[]-]`; anything else is written as `invalid`. |
| `kind` | `work` (emu's own), `child` (a child process), `poll` (readiness poll) or `queue` (waiting for a slot, lock or party). |
| `start_ns`, `end_ns` | Monotonic nanoseconds since emu's start; add `anchor_unix_ns` for wall-clock time. |
| `error` | Only when `true`: the step failed. The text is never recorded. |
| `open` | Only when `true`: not ended at exit, so the duration is a lower bound. Count these apart. |
| `waits_on` | Only when non-empty, at most 4: spans this one could not finish before. |
| `attrs` | Only when non-empty: integers from a closed set (below). |

- `exit`, `user_ns`, `sys_ns`: a child's status and CPU time.
- `polls`, `probe_ns`, `sleep_ns`: a poll's count, time probing and time outside its probes.
- `ready_lo_ns`, `ready_hi_ns`: the window in which a poll's target became ready, from the last failed probe's start (or
  the poll's) to the first successful one's end. A poll that never succeeded has none.

Lines appear in the order spans end. A run with no `emu.run` line did not reach exit; its spans remain. Runs appended to
one file stay separable by their headers, but two processes tracing to one file at once interleave and cannot be told
apart.

A trace never holds argv, environment values, paths, repo names or slugs, file contents or error text. It does show
which steps ran, for how long and which commands failed, so keep traces private.

## What the spans cover

A session's run splits `emu.run` into three phases, each holding its steps:

- `session.start`: from entry until the tool's process is spawned;
- `session.run`: while the tool runs;
- `session.end`: teardown and the work after.

A run refused before its tool started has only `session.start`, marked `error`. The tool's exit status is not an `error`.

- `proc.exit` is the lifetime of a process emu left running (`emu-vm`, the tunnel's `ssh`, a key forwarder, the tool's
  `ssh`). It can end after its parent does, so leave it out when checking that spans nest.
- Background work (`egress.watch`, `watcher`, `publish.serve`) hangs under `emu.run`. The teardown steps `watcher.end`
  and `publish.close` list theirs in `waits_on`, as `self-check` lists `tunnel` (from the tunnel's `ssh` spawn until the
  self-check returns).
- On the container route `container.started` is an instant placed by Docker's clock (it carries that clock's skew; the
  gap before it is the daemon's create and start), and
  `plan` holds `plan.env`, `plan.siblings`, `plan.credentials`, `plan.key-image`, `plan.cpuset`, `plan.mcp`,
  `plan.hooks`, `plan.precheck` and `plan.container`.
- A key command is a child named `exec other`; neither its command line nor its output is recorded. The per-second disk
  check is not traced.
- `emu vm golden provision` is traced as `golden.provision` with `golden.*` stages, one `golden.step` per `[i/N]` step.
  Each status line is also a span named by its constant format string, without its arguments.
- On the VM route `vm.start` and `vm.clone` hold child spans from durations `emu-vm` reports. A report whose stages sum to
  more than emu saw the process run is dropped. `vm.start` holds `vm.config`, `vm.start-call` and `vm.start-callback`,
  laid back to back and ending at `emu-vm`'s start line, so time between them is not shown. `vm.clone` holds
  `clone.copy`, `clone.identity` and `clone.restrict`. A start line without durations still starts a session, with no
  child spans.
- `emu vm doctor` and a session's doctor refuse an `emu-vm` that lacks the start-line format this emu reads (rebuild with
  `just install`).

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
- over the analysed runs: the phases' p50, p90 and max (p95 only from 20 samples on);
- the critical path through `session.start` (the chain of steps that decided how long it took);
- every span's duration, open and failed counts, how often it is on the path, and its slack off it (how much later it
  could end before joining the path);
- the polls' probes, sleep and ready window;
- the child processes' CPU time.

`session.run` and `session.end` are reported only as durations, so post-session work (export, handoff, the import offer)
stays out of the path.

The path walks back from `session.start`'s end, at each span entering the child that finished last. Time no child on the
path covers is the span's `self`. A span that lists `waits_on` is charged only after what it waited on. Self time splits
into `cpu` (a child's), `probe` and `sleep` (a poll's), `queue` and `other` (a child's off-CPU time, or emu's own work).

Untraced time is what no child covers in `session.start` and every `work` span with children (`proc.exit` does not
count). Above 5 % of `session.start` the run fails: the report names the span with the largest gap, leaves the run out of
the distributions and exits 1. A run with no `session.start` is analysed from `emu.run`. A run with neither, or whose
analysed span is open or failed, is listed and left out.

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
