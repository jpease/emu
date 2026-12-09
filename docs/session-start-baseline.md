# Session-start baseline (2026-12-04, #300)

Where `emu run` spends its start-up on each route. Method: `just trace-start <route> 20` (see
[Tracing a run](reference.md#tracing-a-run-emu_trace)), one warm-up (cold) run and 20 warm runs of
`emu --no-input run shell <fixture> -- true`, on one commit (`b9b3617`). All times are milliseconds, p50 over the 20
warm runs unless stated. The raw traces are kept outside the repo.

## Conditions

- Apple M4 Max, 16 cores, 64 GiB, macOS 27.2.1, Docker Desktop 29.10.1 running; one fixture repo per route, 29 KB and
  about 30 files (a Go module for the container route, a `Package.swift` package for the macOS route).
- Not an idle box: the 1-minute load average was 2 to 5 during the container runs and 4 to 7 during the macOS runs,
  which is the VM sessions' own load. The `com.emu.reap` agent ran during every macOS run. No run exceeded the core
  count, and every run exited 0.
- The fixtures are small. Costs that grow with repo size (the repo tar, the seed, the export) are measured at their
  fixed part only.

## Totals

| | container | macOS VM |
|---|---|---|
| `session.start` p50 (p90, max) | 2 890 (3 014, 3 080) | 35 016 (36 890, 38 662) |
| `session.start`, cold (warm-up run) | 3 183 | 32 062 |
| `session.run` (tool `true`) | 170 | 140 |
| `session.end` | 430 | 6 344 |
| `emu run` wall time, p50 (min, max) | 3 513 (3 288, 3 708) | 41 868 (39 685, 45 724) |
| untraced share of `session.start` | 0.8 to 1.1 % | 0.4 to 0.5 % |

The cold run is not slower on the macOS route: a session boots a clone of the golden image every time, so there is no
warm state to lose.

## Critical path

The links below are the steps of `session.start` on its critical path, with the inclusive p50. All were on the path in
20 of 20 runs.

### Container route

| step | p50 | share | what it is |
|---|---|---|---|
| `net.check` | 1 074 | 37 % | one `docker run` that checks the session network's egress |
| `preflight` | 796 | 28 % | of which `proxy.ensure`'s `docker compose up -d --wait` is 573 (proxy already running) |
| `seed` | 437 | 15 % | volume and home seeding, seven docker and git calls |
| `plan` | 197 | 7 % | `plan.env` 155, `plan.precheck` 41 |
| `buildsize.warn` | 161 | 6 % | a `docker volume inspect` and a helper `docker run`; since #369 it runs beside the start, and its span can end after `session.start`, so per-step totals from newer traces do not match this baseline |
| `net.create` | 96 | 3 % | five docker calls |

Child processes are almost all off-CPU wait: `docker run` in `net.check` spends 17 ms on the CPU of 1 060.

### macOS VM route

| step | p50 | share | what it is |
|---|---|---|---|
| `tunnel` / `self-check` | 8 898 | 25 % | the first traffic through the forward, which is `self-check`'s `ssh` (p90 10 321, max 13 476) |
| `boot` | 8 603 | 25 % | `ssh.wait` 7 274 (two probes taking 5 273 ms, with a 2 002 ms sleep between), `bridge.wait` 757, `pf.up` 134, `session.id.verify` 235, `vm.wait-started` 173, `vm.clone` 7 |
| `workspace.in` | 4 995 | 14 % | 11 sequential `ssh` calls: `home-seed` 1 271, `tar.repo` 663 (p90 2 096), `tar.home` 832, `clone.ensure` 164 |
| `plan` | 168 | 0.5 % | |

The tool does not spawn until `workspace.in` has returned and the store has recorded the clone as started (#371). A session killed before that leaves a clone that recovery deletes instead of exporting, because it holds nothing the store lacks (see [apple.md](apple.md)). That window is `boot`, `tunnel` / `self-check` and `workspace.in`: about 22 s at the p50 here.

emu-vm's stages inside `vm.start` (174): `vm.config` 9, `vm.start-call` 0.2, `vm.start-callback` 162.

## Overhead of tracing

20 interleaved untraced and traced runs per route, after one warm-up, on the same commit:

| | untraced p50 (min, max) | traced p50 (min, max) | difference |
|---|---|---|---|
| container | 3 507 (3 352, 3 671) | 3 466 (3 296, 3 610) | -41 ms |
| macOS VM | 41 771 (37 767, 43 982) | 41 741 (39 625, 46 001) | -30 ms |

Neither route shows a measurable overhead on this box: the traced median is lower in both, and the difference is
smaller than the spread of the runs.

## Findings

Each suspected cost either has an issue with this evidence or is dropped as not worth the work:

- `ssh.wait`: 5.3 s of probes and a 2 s poll interval, 7.3 s of the VM start.
- `self-check`, 8.9 s, against an expected 2 s.
- `buildsize.warn`, 10.9 s over `ssh` on a 29 KB repo (moved to the start of the export by #403: at start the clone holds no build output).
- The sequential `ssh` calls in `workspace.in`, 5.0 s.
- Container: `net.check` 1.07 s, `docker compose up` 0.57 s on a running proxy, repeated `docker version`, `image inspect`
  and `network` calls (about 0.3 s together), and the `buildsize.warn` helper container 0.16 s.
- Dropped: the 2 s `session.id.verify` interval (0 ms of sleep at p50, 235 ms in all), `bridge.wait` (757 ms, three
  250 ms sleeps while the bridge comes up; the interval is already short), and the extra `docker image inspect` in
  `imageID` taken alone (41 ms, 1.4 % of the start; it is counted in the repeated-calls issue).

## The first `xcrun` in a clone (2026-12-06, #312)

On the macOS route, `buildsize.warn` ended (it ran at session start when measured; it now runs at the export) when the
guest's first `xcrun -f git` does: the warm-up that `warmXcrun` starts once ssh answers. Six sessions on the current
golden, at `b0ae2f7` (ms, p50 with min and max):

| | p50 | min | max |
|---|---|---|---|
| `xcrun.warm` (first `xcrun -f git` after boot, beside the push) | 17 862 | 17 066 | 19 024 |
| `buildsize.warn` | 10 305 | 6 505 | 12 558 |
| `session.start` | 27 827 | 27 075 | 28 694 |
| later in the same boot: `xcrun -f git`, cached | 31 | 17 | 77 |
| `xcrun -f git` after `xcrun -k` (cache rebuilt, files already read once) | 892 | 681 | 1 172 |
| first `xcrun -f clang`, first `xcrun -f swift` | 894, 2 778 | 672, 2 362 | 1 426, 3 184 |

A golden whose agent ran `xcrun` while it was provisioned does not start its clones with a warm cache, so warming the
cache in provisioning does not help. xcrun keeps its cache in `$(getconf DARWIN_USER_TEMP_DIR)/xcrun_db`, the agent's
`/var/folders/.../T/`, and no option or variable moves it. macOS empties that directory at boot: in every run, none of
its entries predates the boot, and `xcrun_db` is created 25 s after it, by the warm-up. The current golden's agent
already ran `xcrun simctl` during provisioning, and its `C/` directory keeps those entries from that date. Most of the
first call's cost is the boot's, not the cache's: the same lookup with the cache deleted takes 0.9 s once the boot has
read the files once, which points to the first reads from the clone's disk (not measured apart). `warmXcrun` stays: it
moves that cost off the critical path as far as the push allows.

## HOME size (2026-12-08, #376)

What a large HOME costs per session on the macOS VM route, from the stored `home.tar` that is pushed into every guest
and tarred out of it at the end. Measured on an Apple M4 Max, macOS 27.2.1, with
`emu --no-input run shell <repo> -- true`, on a scratch Swift package repo (`repo.tar` 71 680 bytes, export bundle
1 194 bytes) and the existing golden `golden-20261130`. The binary was built at `af1c635`, which has `EMU_TRACE`; the
current build refuses that golden until it is re-provisioned. The figures therefore predate the incremental export
bundle and the shared export ssh connection; the handling of `repo.tar` and `home.tar` they measure is the same.
`vm_dir` and the trace files were on an external APFS volume; the store (`~/.local/state/emu/vm/ws/<slug>/`) was on
the internal disk.

Large HOME: one 5 GiB file of random bytes written under `~/.cargo/registry/cache/` in the guest, so the stored
`home.tar` was 5 376 296 960 to 5 376 317 440 bytes. Three traced sessions (seconds):

| span | run 1 | run 2 | run 3 |
|---|---|---|---|
| `emu.run` | 71.2 | 71.9 | 72.1 |
| `session.start` | 49.3 | 49.1 | 49.1 |
| `workspace.in` | 36.4 | 36.3 | 35.3 |
| of which `tar.home` (push and extract `home.tar` into the guest) | 34.6 | 35.5 | 34.6 |
| `session.end` | 21.8 | 22.7 | 22.9 |
| of which `export` | 17.8 | 19.1 | 20.1 |
| of which the ssh that tars HOME out | 15.2 | 15.8 | 16.4 |

Small HOME: the same repo and golden after deleting that file; the stored `home.tar` was 7 618 560 bytes. One traced
session: `emu.run` 32.1 s; `session.start` 26.4 s (`xcrun.warm` 17.1 s and `boot` 8.7 s dominate; `workspace.in`
8.1 s with `tar.home` 2.4 s); `session.end` 5.4 s. Only one traced small-HOME run completed (the volume holding the
traces became unreadable during the others), so it is a single sample.

Untraced wall-clock with the older installed build `05a77ae` (no `EMU_TRACE`), same repo and golden: `home.tar` about
3.6 MB: 42.0 and 39.9 s (after a 64.9 s first run that also built a helper image); `home.tar` 5.38 GB: 76.0, 75.6 and
77.7 s.

Derived: 5.0 GiB of HOME adds about 32 s to the start push (`tar.home` 2.4 s to about 35 s, roughly 155 MB/s into the
guest) and about 15 to 16 s to the end (roughly 340 MB/s out), about 40 s per session in total (72 s against 32 s), or
about 7 to 8 s per GiB. `repo.tar` and the bundle were too small here to measure; a large repo was not measured.

Not measured: a large `repo.tar`, the container route, and the current build. A HOME of many small files is measured
below (#422).

`--max-home` (default 1g, about 10 s per session at this rate) warns at session end above that size (DECISIONS D-172).

### A HOME of many small files (2026-12-08, #422)

The same route, with about 50 000 files of 20 KiB (random bytes) under `~/.npm/_cacache/content-v2` (600 MB) and
`~/.cargo/registry/cache` (400 MB) in the agent's HOME: the stored `home.tar` was 1 030 369 280 bytes. Apple M4 Max,
golden `golden-20261209-050620-931412e11a83`, binary at `5609e01`, 2026-12-08. Another project's build was loading the
machine during the runs (load average about 20), so the figures are good to about 10 %. Seconds:

| | with the files, three runs | before, two runs (`home.tar` 5 171 200 bytes) | after deleting the files (`home.tar` 8 089 600 bytes) |
|---|---|---|---|
| `emu.run` | 56.4, 58.7, 60.4 | 30.3, 33.0 | 33.2 |
| `session.start` | 44.6, 46.9, 49.1 | 17.1, 18.2 | 21.9 |
| of which `workspace.in` | 29.9, 32.5, 32.5 | 2.9, 2.6 | |
| of which `tar.home` | 29.2, 30.9, 31.4 | 1.4, 1.4 | 3.6 |
| `session.end` | 11.7, 11.7, 11.2 | 12.8, 13.2 | 10.1 |
| of which `export` | 8.0, 7.2, 7.6 | 10.6, 10.0 | |

About 29 s per GB at session start for small files; none measurable at session end (the end was no slower with the
files than without). One large file cost 7 to 8 s per GB at start and end together (above). So the start push, the
extraction of many files in the guest, is what a HOME of caches costs, and tarring it out is not. `--max-home`'s
warning therefore states both rates, about 7 and about 29 s per GiB (#422).

This is why the language caches are not excluded by default: a cold cache costs every session a download
through the registry proxy, where a warm one costs about 29 s per GB of start. The policy key `home_exclude` lets an
owner trade the other way per repo, and the built-in exclusion of the Photos library is for a different reason (a
sparse Spotlight file that the store's reader refuses); see DECISIONS D-178.
