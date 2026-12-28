# Linux session VMs under load (2026-12-16, #113)

What Linux VM sessions cost a macOS host while they work: one to three sessions at once, sessions with Docker, the idle
proxy VM and the caps when full. emu was at `d27add27`, with a Linux golden on the default 32 GB disk. The raw samples
are kept outside the repo.

## Conditions

- Apple M4 Max, 16 cores (12 performance, 4 efficiency), 64 GiB, macOS 27.3. `vm_dir` was on an external APFS volume
  with 2 TB free, the state directory on the boot volume with 190 GB free.
- The machine was not idle: Docker Desktop 29.10.2's VM stayed up (about 11 GiB resident), 15 GiB sat in the memory
  compressor before the first run, no swap was in use and the 1-minute load was 1 to 4 before each run. The
  `com.emu.reap` agent was stopped.
- Every session had 2 vCPUs, `--net dev` and a fresh clone (`--fresh`). HOME is kept, so the 5 MB Go module cache was
  warm after the first run.
- Limits were four emu VMs at once (three sessions and the proxy VM) and 4 GiB a VM. No run used the default session
  (6 GiB, 3 CPUs) or default Docker session (12 GiB).
- A run started only below a load of 4 and was to stop at 8. One Docker run crossed 8 as a Time Machine backup started
  after its work finished; it was left out and run again.
- Samples are 5 s apart on host and guest (15 s for a VM's footprint), so a shorter peak is missed.

## Workloads

- **Go.** emu's own module at `0a3d8f27` (42 packages with tests) in the session's container, Go 1.27.5:
  `go build ./...` from an empty build cache, `go test -count=1 ./...`, then `go test -race -count=1 ./...`.
- **Docker.** A compose stack in the session's own engine (29.10.1): `postgres:17` (256 MB shared buffers), `redis:7`
  and a Go program built with BuildKit from `golang:1.24-alpine`. Then `pgbench` at scale 50 with 8 clients for 60 s,
  600 000 Redis keys of 1 000 bytes (398 MB, held) and a Postgres sort that takes 732 MB in memory.

## Sessions at once

Each session is a 4 GiB VM running the Go workload. Times are seconds.

| sessions at once | `emu run`, start to exit | build | test | race test | host load, 1 min (max) | host CPU busy, mean (max) |
|---|---|---|---|---|---|---|
| 1 | 180 | 10.6 | 56.0 | 100.4 | 3.6 | 18 % (36 %) |
| 2 | 190 | 11.5 to 11.6 | 59.4 to 60.4 | 104.9 | 4.2 | 24 % (40 %) |
| 3 | 194 to 196 | 11.7 to 11.8 | 61.3 to 61.4 | 106.9 to 107.8 | 6.7 | 32 % (53 %) |

- Three at once cost each about 8 % more wall time than one alone. All 42 packages passed in every session. An earlier
  three-session run gave 196 s a session and a load of 6.3.
- The tool's first line came 9 to 12 s after `emu run` started, and `emu run` exited 2 to 5 s after the tool. Booting
  the proxy VM added 22 s.
- With three sessions free memory fell to 0.1 GiB and the compressor grew 1.1 to 1.3 GiB (0.4 GiB with two, none with
  one). In the second run Docker Desktop's VM went from 11.0 to 8.2 GiB resident. Nothing was swapped and memory
  pressure stayed normal.

## Memory for the Go workload

One session, the same workload, at three VM sizes.

| `--mem` | build | test | race test | guest memory in use (max sample) | guest memory available (min) | OOM kills |
|---|---|---|---|---|---|---|
| 4 GiB | passed | passed | passed, 100.4 s | 1.8 GiB | 2.0 GiB | 0 |
| 2 GiB | passed | passed | passed, 100.9 s | 1.4 GiB | 0.5 GiB | 0 |
| 1 GiB | passed | passed | 2 of 42 packages failed, 87.1 s | 0.8 GiB | 0.2 GiB | 2 |

- At 1 GiB the guest's kernel killed two race-test binaries (`importer.test`, `keyproxy.test`); the session exited 0.
  Plain build and tests passed at every size, within 2.4 s of each other.
- `/tmp`, a 1 GiB tmpfs counted as guest memory, held up to 0.3 GiB of Go's build files.
- The build cache was 0.3 GiB after build and tests, 0.6 GiB with race tests. `emu ls` showed the workspace left in the
  state directory at 687m, and 106m for a repo that built nothing.

## Docker sessions

One session with `docker = true`, the Docker workload, at three sizes. No run had a failed transaction or OOM kill.

| `mem` + `docker_mem` | VM | `compose up` with build and pulls | pgbench | 732 MB sort | guest memory available (min) | memory stall (PSI some, max) |
|---|---|---|---|---|---|---|
| 2 GiB + 2 GiB | 4 GiB | 21.7 s | 722 tps | 2.3 s | 2.6 GiB | 0.1 % |
| 2 GiB + 1 GiB | 3 GiB | 22.1 s | 676 tps | 2.6 s | 1.6 GiB | 0.4 % |
| 1 GiB + 1 GiB | 2 GiB | 21.5 s | 634 tps | 3.0 s | 0.8 GiB | 1.0 % |

- The smallest VM was 12 % slower in pgbench than the largest and 34 % slower in the sort.
- The engine held 959 MB of images, 1.8 to 1.9 GB of volumes and 509 MB of build cache at the end. The guest's disk
  went from 7.7 GiB used to at most 10.9 of 30 GiB.
- The tool's first line came after 15 to 16 s, about 5 s later than without Docker.

## What a VM takes from the host

- **Memory it has written.** `footprint` showed Docker VMs at whole size soon after their process started: 3.98 GiB at
  44 s (4 GiB VM), 3.0 GiB at 38 s (3 GiB), 2.0 GiB at 29 s (2 GiB). That was before most of the Docker work, with 1.5
  to 1.6 GiB still available in the guest (possibly page cache the VM was filling; not checked). Go sessions, first
  sampled later, reached 3.1 of 4 GiB in three minutes. A Linux VM has no memory balloon, so none goes back before the
  session ends.
- **Resident size.** `ps` showed more than the VM's size: 4.5 to 4.7 GiB for a 4 GiB Go session, 3.5 for 2 GiB, 1.9 for
  1 GiB, and 7.3, 5.4 and 3.7 GiB for Docker sessions of 4, 3 and 2 GiB. The idle proxy VM showed 2.21 GiB resident for
  a 1.51 GiB footprint.
  - In a repeat of the 2 GiB Docker run, `vmmap` put 2.4 GiB resident in the process's regions while `ps` showed 3.6.
  - Docker sessions wrote 3.2 to 3.4 GiB to their clones and stood 1.7 to 3.3 GiB over their size. Host free memory
    fell 7.7 GiB during the 4 GiB one and came back when it ended.
  - The excess came with the footprint, and writes do not explain it: in the 2 GiB run `ps` went from 1.52 to 3.36 GiB
    in 5 s while the guest disk grew 0.67 GiB. The Docker sessions held 1.8 times their footprint from the first minute
    to the end.
- **Where part of the excess is.** One traced pair of 2 GiB Docker runs (`vmmap` full, `footprint -v` and `vm_stat`
  every 3 s):
  - With the guest disk cached (the default) `ps` reached 3.65 GiB against a 2.06 GiB footprint, with 2.7 GiB resident
    in `vmmap`'s regions. Uncached, `ps` was 2.8 to 3.0 GiB. So about 0.9 GiB of excess lies outside the regions and
    follows the disk's caching mode.
  - Another 0.7 to 0.9 GiB is resident in the regions but not in the footprint, cached or not. 0.56 GiB of it is clean
    macOS system-library pages shared with the host (`__TEXT` 318 MiB, `__LINKEDIT` 193 MiB, about 40 MiB of
    `__AUTH_CONST` and `__DATA_CONST`). No `mem` setting changes them.
  - In the cached run the host's file-backed pages rose 4.8 GiB (1.5 during the `dd` with fsync, while `ps` did not
    move). They and free memory returned to starting values (22.5 and 12.1 GiB, from 22.4 and 12.0) within 3 minutes
    of the end, and purgeable pages stayed at 2.29 GiB. That fits the cached excess being the host's cache of the disk
    image.
  - Not settled: one run each, and other processes moved file-backed pages by 6 GiB during the uncached run, so its
    free-memory figures say nothing.
- **Under memory pressure the excess went.** One cached run with `memory_pressure -l warn` for 48 s (64 GiB host, no
  swap):
  - Free memory fell to about 0.1 GiB and file-backed pages from 22.9 to 13.1 GiB. The VM's `ps` size fell from 3.63 to
    0.65 GiB, with `footprint` still 2.06 GiB and no swap-outs.
  - The guest kept working: the Docker stack came down in 1.2 s afterwards.
  - The fall exceeds the 0.9 GiB cache excess because the host also compressed the VM's pages, which `footprint` still
    counts. So `ps` does not measure a VM's cost under pressure; the host loses `mem`, as `linux_vm_mem` counts it.
  - Not separated: whether the disk cache drops without compression. Only the `warn` level was tried.
- **Uncached guest disk.** Five interleaved runs each of the Docker workload on a quiet host:

  | step | uncached | cached |
  |---|---|---|
  | the stack's pgbench load | 5.5 s (5.3 to 5.6) | 4.2 s (4.0 to 4.2) |
  | 1 GiB sort | 2.8 s (2.8 to 2.9) | 2.4 s (2.3 to 2.4) |

  Pull and build (22.6 s against 22.2), the 1.5 GiB `dd` with fsync (651 against 599 MB/s), the redis fill and shutdown
  did not differ beyond the spread. Whole sessions took 215 s against 212. emu uses the cached mode, and uncached is not
  a setting.
- **Disk.** A session's clone in `vm_dir` grew 0.7 GiB with the Go workload and 3.2 to 3.4 GiB with Docker. emu deletes
  it at the session's end.
- **`emu-vm` itself** stayed at 13 MB or less.

## The proxy VM

- **Boot.** Ready 21 to 22 s after the session that started it.
- **Memory.** Footprint 1.2 GiB 30 s after boot, 1.5 GiB after its first Docker session and when idle. During the first
  three-session run the host compressed half of it (1.7 to 0.8 GiB resident) and sessions kept working.
- **CPU when idle.** Over its last 9.5 idle minutes the median was 0.3 % of one core and the mean 2.6 %; 17 of 113
  samples were above 5 %, the highest 28 %.
- **Stop.** 10 min 12 s to 10 min 17 s after the last session ended.

## Caps and the disk floor

- **`linux_vm_mem`.** At `10g`, with two 4 GiB sessions and the proxy VM running, a third was refused in 0.8 s, naming
  the three holders and sizes. With `--wait` it queued, and its tool started 9 s after the two ended.
- **`machine_cap`.** At the default of 2, with the cap full, `emu task start` was refused in 0.1 s, naming the holders.
  With `--wait` the task queued, and `emu task cancel` took it off the queue before a session started. The holders in
  this run were those two sessions; the cap now counts tasks and schedule ticks only.
- **`--min-free`.** A floor above `vm_dir`'s volume's free space was refused in 0.4 s, above the state volume's in
  0.1 s. Neither booted a VM. A breach during a session was not run.

## Sizing

- **`mem` is what the host loses.** Give a session what its work needs. A Go module of this size ran build, tests and
  race tests in 2 GiB; 1 GiB killed race-test binaries.
- **Idle sessions keep their memory.** Exit an interactive session to return it. `idle_timeout` never ends a session at
  a terminal; it applies only to sessions without one ([Idle timeout](reference/running.md#idle-timeout)).
- **`docker_mem` defaults to as much again as `mem`.** A stack of three small containers ran in 1 GiB + 1 GiB, 12 %
  slower than in 2 GiB + 2 GiB. Set `docker_mem` to what the stack's containers hold; the engine does not enforce their
  own `--memory`.
- **`linux_vm_mem` is the sum you can spare.** Count each session's VM and the proxy VM's 2 GiB, and expect a working VM
  to show up to 1.9 times its size as resident. On this host 14 GiB of Linux VMs ran beside other work with no swap,
  the compressor taking 1.1 to 1.3 GiB more, some of it the proxy VM's memory or Docker Desktop's. The default (half the
  host's memory) was not run.
- **CPUs.** Three 2-vCPU sessions on 16 cores slowed each other by about 8 %.
- **Disk.** Keep room in `vm_dir` for what each session writes (0.7 to 3.4 GiB here) and in the state directory for
  each repo's workspace (106m to 687m). The guest's disk had 22 GiB free at session start.
- **The proxy VM** costs 1.2 to 1.5 GiB and almost no CPU while up.

## Not measured

- The default sizes, four sessions at once and the default `linux_vm_mem`.
- An agent CLI in the session: the workloads were scripts.
- A host that swaps (its effect on a guest's disk is tracked separately).
- A repo larger than emu's, or a Docker stack with large images.
- Repeats: only the three-session run and the uncached-disk comparison were run more than once.
