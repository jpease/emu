# Linux session VMs under load (2026-12-16, #113)

This file records what Linux VM sessions cost a macOS host while they work: one to three sessions at once, sessions
with Docker, the proxy VM while idle, and the caps when they are full. emu was at `d27add27`, with a Linux golden on
the default 32 GB disk. The raw samples are kept outside the repo.

## Conditions

- Apple M4 Max, 16 cores (12 performance, 4 efficiency), 64 GiB, macOS 27.3. `vm_dir` was on an external APFS volume
  with 2 TB free, the state directory on the boot volume with 190 GB free.
- The machine was not idle. Docker Desktop 29.10.2's VM stayed up (about 11 GiB resident), 15 GiB sat in the memory
  compressor before the first run, and no swap was in use. The 1-minute load average was 1 to 4 before each run. The
  `com.emu.reap` agent was stopped for the window.
- Every session had 2 vCPUs, `--net dev` and a fresh clone of its repo (`--fresh`; HOME is kept, so the 5 MB Go
  module cache was warm after the first run).
- The window's limits were four emu VMs at once (three sessions and the proxy VM) and 4 GiB a VM. No run used the
  default session (6 GiB, 3 CPUs) or the default Docker session (12 GiB).
- A run started only below a load average of 4 and was to stop at 8. One Docker run crossed 8 as a Time Machine
  backup started; it had finished its work, is left out below, and was run again.
- Samples are 5 s apart on the host and in the guest (15 s for a VM's footprint), so a shorter peak is missed.

## Workloads

- **Go.** emu's own module at `0a3d8f27` (42 packages with tests) in the session's container, with Go 1.27.5:
  `go build ./...` from an empty build cache, `go test -count=1 ./...`, then `go test -race -count=1 ./...`.
- **Docker.** A compose stack in the session's own engine (29.10.1): `postgres:17` (256 MB shared buffers),
  `redis:7` and a Go program built with BuildKit from `golang:1.24-alpine`. Then `pgbench` at scale 50 with 8
  clients for 60 s, 600 000 Redis keys of 1 000 bytes (398 MB, held), and a Postgres sort that takes 732 MB in memory.

## Sessions at once

Each session is a 4 GiB VM running the Go workload. Times are seconds.

| sessions at once | `emu run`, start to exit | build | test | race test | host load, 1 min (max) | host CPU busy, mean (max) |
|---|---|---|---|---|---|---|
| 1 | 180 | 10.6 | 56.0 | 100.4 | 3.6 | 18 % (36 %) |
| 2 | 190 | 11.5 to 11.6 | 59.4 to 60.4 | 104.9 | 4.2 | 24 % (40 %) |
| 3 | 194 to 196 | 11.7 to 11.8 | 61.3 to 61.4 | 106.9 to 107.8 | 6.7 | 32 % (53 %) |

- Three sessions at once cost each one about 8 % more wall time than a session alone. All 42 packages passed in
  every session. The three-session run was made twice; the first gave 196 s a session and a load of 6.3.
- The tool's first line came 9 to 12 s after `emu run` started, and `emu run` exited 2 to 5 s after the tool. A
  session that also had to boot the proxy VM waited 22 s more.
- With three sessions the host's free memory fell to 0.1 GiB and the compressor grew by 1.1 to 1.3 GiB. In the
  second of the two runs Docker Desktop's VM went from 11.0 to 8.2 GiB resident. Nothing was swapped and the memory
  pressure level stayed normal. With two sessions the compressor grew by 0.4 GiB; with one it did not grow.

## Memory for the Go workload

One session, the same workload, at three VM sizes.

| `--mem` | build | test | race test | guest memory in use (max sample) | guest memory available (min) | OOM kills |
|---|---|---|---|---|---|---|
| 4 GiB | passed | passed | passed, 100.4 s | 1.8 GiB | 2.0 GiB | 0 |
| 2 GiB | passed | passed | passed, 100.9 s | 1.4 GiB | 0.5 GiB | 0 |
| 1 GiB | passed | passed | 2 of 42 packages failed, 87.1 s | 0.8 GiB | 0.2 GiB | 2 |

- At 1 GiB the guest's kernel killed two race-test binaries (`importer.test`, `keyproxy.test`); the session went on
  and exited 0. The plain build and tests passed at every size, within 2.4 s of each other.
- `/tmp`, a 1 GiB tmpfs that counts as the guest's memory, held up to 0.3 GiB of Go's build files.
- The build cache was 0.3 GiB after the build and tests and 0.6 GiB with the race tests. `emu ls` showed the
  workspace the session leaves in the state directory at 687m, and at 106m for a repo that built nothing.

## Docker sessions

One session with `docker = true`, the Docker workload, at three sizes. Every run finished with no failed
transaction and no OOM kill.

| `mem` + `docker_mem` | VM | `compose up` with build and pulls | pgbench | 732 MB sort | guest memory available (min) | memory stall (PSI some, max) |
|---|---|---|---|---|---|---|
| 2 GiB + 2 GiB | 4 GiB | 21.7 s | 722 tps | 2.3 s | 2.6 GiB | 0.1 % |
| 2 GiB + 1 GiB | 3 GiB | 22.1 s | 676 tps | 2.6 s | 1.6 GiB | 0.4 % |
| 1 GiB + 1 GiB | 2 GiB | 21.5 s | 634 tps | 3.0 s | 0.8 GiB | 1.0 % |

- The smallest VM was 12 % slower in pgbench than the largest and 34 % slower in the sort.
- The engine held 959 MB of images, 1.8 to 1.9 GB of volumes and 509 MB of build cache at the end. The guest's disk
  went from 7.7 GiB used to 10.9 GiB at most, of 30 GiB.
- The tool's first line came 15 to 16 s after `emu run` started, about 5 s later than without Docker.

## What a VM takes from the host

- **Memory it has written.** `footprint` showed a Docker session's VM at its whole size within 45 s of its process
  starting: 3.98 GiB at 44 s for the 4 GiB VM, 3.0 GiB at 38 s for the 3 GiB one and 2.0 GiB at 29 s for the 2 GiB
  one. That is before most of the Docker work: the guest still showed 1.5 to 1.6 GiB of memory available (its page
  cache counts as available, which may be what the VM was filling; not checked). The Go sessions were first sampled
  later and reached 3.1 GiB of their 4 GiB in three minutes. A Linux VM has no memory balloon, so none of it goes
  back before the session ends.
- **Resident size.** `ps` showed more than the VM's size: 4.5 to 4.7 GiB for a 4 GiB Go session, 3.5 GiB for a 2 GiB
  one, 1.9 GiB for a 1 GiB one, and 7.3, 5.4 and 3.7 GiB for the Docker sessions of 4, 3 and 2 GiB. The excess was
  traced only in part, below. In a repeat of the 2 GiB Docker run, `vmmap` put 2.4 GiB resident in the regions of the
  VM's process while `ps` showed 3.6 GiB. The Docker sessions wrote 3.2 to 3.4 GiB to their clones and stood 1.7 to
  3.3 GiB over their size. The host's free memory fell by 7.7 GiB during the 4 GiB Docker session and came back when
  it ended. The excess came with the footprint, not with the writes: in the 2 GiB Docker run `ps` showed 1.52 GiB, then
  3.36 GiB 5 s later, while the guest disk grew by 0.67 GiB, and the three Docker sessions held 1.8 times their
  footprint from the first minute to the end. The idle proxy VM showed 2.21 GiB resident for a 1.51 GiB footprint.
  A traced pair of runs of one 2 GiB Docker session (one run each, `vmmap` full, `footprint -v` and `vm_stat` every
  3 s) found where part of it is:
  - With the guest disk cached (the default) `ps` reached 3.65 GiB against a 2.06 GiB footprint, and `vmmap`'s
    regions held 2.7 GiB resident. With the disk attached uncached `ps` was 2.8 to 3.0 GiB, within 0.3 GiB of the
    2.7 GiB `vmmap` showed. So about 0.9 GiB of the cached run's excess is outside the process's regions and follows
    the disk's caching mode. The other 0.7 to 0.9 GiB is resident in the regions but not in the footprint, and the
    uncached run kept it: 0.56 GiB of it is clean macOS system-library pages the process maps and shares with the rest
    of the host (`__TEXT` 318 MiB, `__LINKEDIT` 193 MiB, about 40 MiB of `__AUTH_CONST` and `__DATA_CONST`). They
    are not the VM's memory, and no `mem` setting changes them.
  - The host's file-backed pages (`vm_stat`) rose by 4.8 GiB during the cached session, 1.5 GiB of it during the
    `dd` with fsync, while `ps` did not move. They and the host's free memory returned to their starting values
    (22.5 GiB and 12.1 GiB, from 22.4 and 12.0) within 3 minutes of the session's end. Purgeable pages stayed at
    2.29 GiB throughout. That fits the cached excess being the host's cache of the disk image, released when the
    session ended.
  - Under memory pressure the excess went. In one run of the same session (guest disk cached, 64 GiB host, no swap
    in use), `memory_pressure -l warn` raised the host to the kernel's warning level for 48 s. Free memory fell to
    about 0.1 GiB and the host's file-backed pages from 22.9 to 13.1 GiB. The VM's `ps` resident size fell from 3.63
    to 0.65 GiB, while its `footprint` stayed at 2.06 GiB and swap-outs stayed at 0. The guest kept working: the
    Docker stack came down in 1.2 s afterwards. The fall is larger than the 0.9 GiB cache excess because the host also
    compressed the VM's own pages, which `footprint` still counts. So `ps` does not measure what a VM costs under
    pressure, and the VM's memory (`mem`) is what the host loses, as `linux_vm_mem` counts it. Whether the disk cache
    alone drops without compressing the VM's memory was not separated.
  - Not settled: one run of each, on a host whose other processes moved its file-backed pages by 6 GiB during the
    uncached run, so the uncached free-memory figures say nothing; one pressure run, which stopped at the first
    stage (`warn`), so a harder squeeze was not tried.
- **Uncached guest disk.** Five runs each of the Docker workload, interleaved, on a quiet host: the stack's pgbench
  load took 5.5 s uncached (5.3 to 5.6) against 4.2 s cached (4.0 to 4.2), and the 1 GiB sort 2.8 s (2.8 to 2.9)
  against 2.4 s (2.3 to 2.4). The pull and build step (22.6 s against 22.2 s), the 1.5 GiB `dd` with fsync (651
  against 599 MB/s), the redis fill and the shutdown did not differ beyond the runs' spread. The whole session took
  215 s against 212 s. emu uses the cached mode; uncached is not a setting.
- **Disk.** A session's clone in `vm_dir` grew by 0.7 GiB with the Go workload and 3.2 to 3.4 GiB with the Docker
  workload. emu deletes it at the session's end.
- **`emu-vm` itself** stayed at 13 MB or less.

Issues: #171, #225, #226.

## The proxy VM

- **Boot.** It was ready 21 to 22 s after the session that started it.
- **Memory.** Its footprint was 1.2 GiB 30 s after boot and 1.5 GiB after its first Docker session, as it was when
  idle after the Go runs and a Docker run. During the first three-session run the host compressed half of it (1.7
  to 0.8 GiB resident) and its sessions kept working.
- **CPU when idle.** Over its last 9.5 minutes, with no session, the median was 0.3 % of one core and the mean 2.6 %;
  17 of 113 samples were above 5 %, the highest 28 %.
- **Stop.** It stopped 10 min 12 s to 10 min 17 s after the last session ended.

## Caps and the disk floor

- **`linux_vm_mem`.** At `10g`, with two 4 GiB sessions and the proxy VM running, a third session was refused in
  0.8 s, naming the three holders and their sizes. With `--wait` it queued, and its tool started 9 s after the two
  sessions ended.
- **`machine_cap`.** At the default of 2, with those two sessions running, `emu task start` was refused in 0.1 s,
  naming them. With `--wait` the task queued, and `emu task cancel` took it off the queue before a session started.
- **`--min-free`.** A floor above the free space of `vm_dir`'s volume was refused in 0.4 s, and one above the state
  volume's free space in 0.1 s. Neither booted a VM. A breach during a session was not run: it needs a volume near
  its floor, and these had 2 TB and 190 GB free.

## Sizing

- **`mem` is what the host loses.** The VM holds all of its memory within a minute of boot in the Docker runs and keeps
  it until the session ends, whatever the tool needs. Give a session what its work needs and end idle sessions
  (`idle_timeout`).
  For a Go module of this size, 2 GiB ran the build, the tests and the race tests; 1 GiB killed race-test binaries.
- **`docker_mem` defaults to as much again as `mem`.** A stack of three small containers ran in 1 GiB + 1 GiB, 12 %
  slower than in 2 GiB + 2 GiB. Set `docker_mem` to what the stack's containers hold. The engine does not enforce
  their own `--memory`.
- **`linux_vm_mem` is the sum you can spare.** Count each session's VM and the proxy VM's 2 GiB, and expect a
  working VM to show up to 1.9 times its size as resident. In the traced 2 GiB run about 0.9 GiB of that excess was
  the host's cache of the disk and about 0.6 GiB shared system pages, and a host under pressure took it back. On this
  host, with Docker Desktop's VM and other work running, 14 GiB of Linux VMs ran with no swap, and the compressor
  took 1.1 to 1.3 GiB more, some of it the proxy VM's memory or Docker Desktop's. The default, half the host's
  memory, was not run.
- **CPUs.** Three 2-vCPU sessions on 16 cores slowed each other by about 8 %.
- **Disk.** Keep room in `vm_dir` for what each session writes (0.7 to 3.4 GiB here) and in the state directory for
  each repo's workspace (106m to 687m here). The guest's own disk had 22 GiB free at a session's start.
- **The proxy VM** costs 1.2 to 1.5 GiB of memory and almost no CPU while it is up, and stops ten minutes after the
  last session.

## Not measured

- The default sizes, four sessions at once, and the default `linux_vm_mem`.
- An agent CLI in the session: the workloads were scripts.
- A host that swaps (what it does to a guest's disk is tracked separately).
- A repo larger than emu's, and a Docker stack with large images.
- A second run of anything but the three-session run: every other figure comes from one run.

Issues: #135.
