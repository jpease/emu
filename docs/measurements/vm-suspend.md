# Suspending a Linux VM to disk (2026-12-31, #438)

This file records what `emu-vm run --save` and `--restore` do for an idle Linux session VM: whether the host gets the
memory back, how long a resume takes, what survives, and what it costs on disk. emu itself saves no VM today, and nothing
here changes that.

| Question | Answer |
|---|---|
| Does memory come back? | Yes, all of it: the VM process is gone within 0.2 s of `emu-vm`'s exit. **After a resume the VM holds its full configured memory**, however little the guest uses. An idle 8 GiB guest held 0.54 GiB before its first suspend and 8.08 GiB after the resume |
| How long is a resume? | 0.5 to 1.0 s to the first ssh command for an idle guest. With 1.6, 3.2 and 6.1 GiB of state read from disk: about 3, 7 and 15 s |
| What breaks? | Every ssh connection. With emu as it is, the tool then dies and the session ends. The guest's clock is behind by the time it was suspended |
| What survives? | Every guest process that does not hang on an ssh connection, its memory, and the guest's Docker with its containers |
| What does it cost on disk? | The guest memory that is not zero: 0.1 GiB idle, 6.1 GiB with 6 GiB in use. Memory the guest has freed still counts |

## Conditions

- Apple M4 Max, 16 cores, 64 GiB, macOS 27.3.1 (26C91). The state files and clones were on an external PCIe SSD (APFS).
- `emu-vm` was built from commit `3bd1ed5a`. Each guest was an APFS clone of the Linux golden (Debian 13, kernel
  6.12.121), started with `--ssh-socket`, `--console`, `--save` and `--deadline`. One ran at a time.
- The host was in use by other work. The 1-minute load average was 1.6 to 23.5 at the measured steps; above 24 the script
  waited. The host's memory pressure level was 1 (normal) throughout, and swap stayed at 2.9 to 3.0 GiB.
- The ssh options were those of `sshArgs` (`internal/driver/vm/golden_ssh.go`), without a shared connection.
- No emu session ran, and no proxy VM. Statements marked "code" come from reading emu's source, and [INFERENCE] marks a
  conclusion that neither a run nor the source states. The scripts and raw results are kept outside the repo.

Seven kinds of guest were each booted three times and suspended twice per boot, which makes 42 suspends and 42 resumes.
All of them succeeded. "Loaded" guests held random data: anonymous memory in one process, and a file in the page cache.

| Guest | CPUs | Memory | Anonymous | Page cache file |
|---|---|---|---|---|
| idle | 2, 2, 4 | 2, 4, 8 GiB | none | none |
| loaded | 2, 2, 4 | 2, 4, 8 GiB | 1, 2, 4 GiB | 0.4, 1, 2 GiB |
| freed | 2 | 4 GiB | 2 GiB, then freed | 1 GiB, then deleted |

## Host memory

The footprint (`footprint -p`) of the framework's VM process, `com.apple.Virtualization.VirtualMachine`, in GiB. Each value
is the median; the range is given where it is wider than 0.02.

| Guest | before the first suspend | suspended | after a resume | 20 s later | after the guest touched its data |
|---|---|---|---|---|---|
| 2 GiB idle | 0.38 | no process | 2.08 | 2.08 | |
| 4 GiB idle | 0.44 | no process | 4.08 | 4.08 | |
| 8 GiB idle | 0.54 | no process | 8.08 | 8.08 | |
| 2 GiB loaded | 1.87 | no process | 2.08 | 2.08 | 2.08 |
| 4 GiB loaded | 3.49 (3.49 to 3.57) | no process | 4.08 | 4.08 | 4.08 |
| 8 GiB loaded | 6.58 (6.57 to 6.62) | no process | 8.09 | 8.09 | 8.09 |
| 4 GiB freed | 3.58 (3.56 to 3.59) | no process | 4.08 | 4.08 | |

- **A resume fills the whole VM.** The footprint is the configured size plus 0.08 GiB at once, before the guest touches
  anything. It did not fall within 20 s, and a second suspend and resume gave the same.
- The host's own counters agree. Anonymous plus compressed memory (`vm_stat`) rose by 8.0 to 9.4 GiB at each resume of the
  idle 8 GiB guest, and fell by 7.6 to 8.4 GiB when that guest was suspended again. Other work on the host moves these
  counters by a few GiB too.
- The guest reports no difference: the idle 8 GiB guest had 0.24 GiB used before and after.
- `emu-vm` itself held 15 to 16 MiB resident while a VM ran.
- The system-wide free percentage (`memory_pressure -Q`) was 55 to 69 % and followed the other work more than the VM.

**Do not use the resident size for a resumed VM.** `ps` showed 4.63 GiB for the loaded 4 GiB guest before the suspend, 4.17
after the resume and 7.22 once the guest had touched its data, while the footprint stayed at 4.08. [INFERENCE] It counts
pages twice that two mappings share.

[INFERENCE] The pages a resume adds are zeros, which macOS can compress to almost nothing under memory pressure. The runs
had no such pressure, so this is not shown.

## Time and disk

Medians, with the range. "Save" runs from the signal to `emu-vm`'s exit. "First ssh" runs from the start of
`emu-vm run --restore` to the end of the first successful ssh command.

- **From disk:** the restore read an APFS clone of the state file, none of which was in the host's file cache
  (`mincore`). This is the case of a session that has been idle for long.
- **From cache:** the state file was still wholly in the file cache, 10 s after the save.

| Guest | Save | State on disk | First ssh, from disk | First ssh, from cache |
|---|---|---|---|---|
| 2 GiB idle | 0.34 s (0.33 to 0.52) | 0.11 GiB | 0.55 s (0.53 to 0.65) | 0.50 s (0.37 to 0.52) |
| 4 GiB idle | 0.64 s (0.59 to 1.07) | 0.11 GiB | 0.68 s (0.67 to 0.70) | 0.58 s (0.54 to 0.59) |
| 8 GiB idle | 1.19 s (1.13 to 2.40) | 0.14 GiB | 0.99 s (0.98 to 1.01) | 0.85 s (0.84 to 0.86) |
| 2 GiB loaded | 0.72 s (0.68 to 0.99) | 1.63 GiB | 3.13 s (3.05 to 4.04) | 1.58 s (1.56 to 3.64) |
| 4 GiB loaded | 1.46 s (1.37 to 1.93) | 3.19 GiB (3.19 to 3.26) | 6.79 s (6.02 to 7.55) | 2.93 s (2.93 to 2.99) |
| 8 GiB loaded | 2.80 s (2.72 to 3.40) | 6.14 GiB (6.13 to 6.20) | 14.94 s (14.93 to 16.05) | 5.63 s (5.53 to 11.03) |
| 4 GiB freed | 1.41 s (1.35 to 1.49) | 3.26 GiB (3.26 to 3.26) | 6.80 s (6.06 to 8.14) | 3.00 s (2.98 to 3.03) |

- For comparison, a cold boot of the same clones reached the first ssh command in 2.6 to 2.9 s. That leaves out all of a
  session's setup.
- ssh answered about 0.1 s after the VM ran again. The rest is the framework reading the state.
- "State on disk" counts allocated blocks. The files are not sparse: their length is the same to within 0.01 GiB.
- **Freed memory costs as much as used memory.** The freed guest used 0.2 GiB when it was suspended and still wrote 3.26 GiB,
  because its free pages held old data. A session that once built something large keeps a large state file.
- An idle guest with Docker running and two containers of the session image wrote 0.18 GiB (4 runs).
- The state of a real agent session was not measured. Its size lies between these figures and the VM's memory.
- The clone stays on disk beside the state file.

## What survives

Four more runs (4 GiB, 2 CPUs) had these connections open across a suspend of 14 to 175 s. Two ended the tunnel before
the save, and two left it open. Each row gave the same result in all four runs unless it says otherwise.

| What | Result |
|---|---|
| A process started as a systemd unit | goes on with the same pid, and sees no jump in the guest's time of day (also in the 42 resumes above) |
| 1 to 4 GiB of anonymous memory and the cached file | unchanged, by checksum (18 of 18 resumes) |
| The guest's Docker and a detached container | go on |
| Any ssh connection, on the host | ends when `emu-vm` exits, with status 255: "Connection to vm closed by remote host" |
| A command in the foreground of an `ssh -tt` | dead by the first look after the resume: the guest closes the old connections |
| The same command in a detached `screen` | goes on; `screen -x` from a new connection shows it and it takes input |
| The session's tool, started by emu's own `containerScript` | dead, and its container removed |
| A container started with `docker run -d -it`, with `docker attach` from a new connection | goes on, and takes input. The attach sent the program two window-change signals, which make a full-screen program redraw (2 of 2 runs that looked) |
| The proxy tunnel (`ssh -N -R 127.0.0.1:3128:SOCKET`, to a dummy listener on the host) | ends like the other connections |
| The same tunnel opened again after the resume | carried a request after 0.35 to 0.37 s, at the first try. The guest's old sshd did not hold the port, whether or not the tunnel was closed before the save |
| A download through the tunnel during the suspend | ends early; the guest's `curl` exited 0 with what it had, since this response named no length |

So a reconnect is always needed, and the tool has to run where the loss of an ssh connection does not reach it.

**tmux is not needed.** The session container can hold the terminal, and `docker attach` reconnects to it. The guest image
has `screen`. The session image (`emu:latest`) has none of `tmux`, `screen`, `script` and `dtach`.

### What emu does today when its VM is suspended (code)

- `containerScript` (`session_guest.go`) removes the container on a hangup, and a watchdog in it does so once the ssh
  session's process is gone. That is on purpose: nothing of the agent's runs on after its session. It is why the tool died.
- `watchEgress` (`session.go`) ends the session when the tunnel's ssh exits. It keeps the clone and exports nothing.
- `runTool` also ends the session when `emu-vm` exits, whatever the status.
- The published ports (`-L`) are on the tunnel's ssh, so they close and come back with it.
- The key forwarder and the MCP gateway run in the proxy VM under an ssh of their own. Suspending the session VM does not
  touch them. A request in flight through them is lost, as any connection in the tunnel is.
- The next `emu run` or `emu import` of the repo boots a stopped clone that was never exported, to export it
  (`recoverClone`). For a suspended clone that is a cold boot, which makes its state file unusable (see below).

## The guest's clock

After a resume the guest's clock is behind by the length of the suspend, save and restore included.

| Suspended for | Guest's clock afterwards |
|---|---|
| 11.0 s | 10.8 s behind |
| 25.5 s | 27.6 s behind (this includes the save) |
| 73.6 s | 73.7 s behind |

- The left column runs from the end of the save to a moment after the first ssh. The offset adds up over several suspends.
- emu's command for setting the clock (`sudo date -u -s`, `clock.go`) brought it to within 0.13 s in 4 of 4 runs.
- **D-771 does not catch this (code).** `clockWatch` looks for the host's two clocks moving apart, which happens when the
  host sleeps. They do not when one VM is suspended on a host that is awake. The watch also ends with `emu-vm`.
- The guest's monotonic clock did not jump either: after a suspend of 175 s the journal's monotonic stamps stood at 21 s.
  [INFERENCE] A timeout inside the guest does not count the time suspended.

## What a restore needs

Each attempt restored one saved state (2 CPUs, 2 GiB) onto a fresh APFS copy of the clone as it was at the save.

| Change | Result |
|---|---|
| none, in a bundle at another path | resumes |
| no `--save` this time | resumes; without the flag this VM cannot be suspended again |
| `--cpus 3`; `--mem-gb 3`; no `--ssh-socket`; no `--console` | refused, status 1: `VZErrorDomain` 12, "invalid argument" |
| a fresh clone of the golden, with a machine identifier of its own | refused the same way |
| a state file of garbage | refused the same way |
| a missing state file | refused, status 1: "cannot be opened" |
| a `--deadline` in the past | refused, status 3; the state is not read |
| **the clone's disk from before the last writes** | **resumes, and the guest reads wrong data** |

- **Nothing checks that the disk is the one that was saved.** With the older disk, a file the guest had written read as
  zeros, and the kernel logged no ext4 error. The disk must not change between the save and the restore, and a state must
  not be restored a second time once the guest has run on.
- All refusals for a changed configuration read the same, so emu cannot tell from the message what differed.
- **The fallback works:** a cold boot of the clone without its state recovered the ext4 journal, and 300 of 300 synced
  files were intact. A file written just before the save without a `sync` was gone. emu could run `sync` first.

### The save

- **A failed save loses the running VM.** With a state file already at the path the save fails ("File exists"), and with a
  missing directory too. Apple's header says that the VM is unchanged by a failed save, but `emu-vm` then exits with status 1
  and the VM goes with it (`main.swift`). The disk is left as after a power cut.
- SIGUSR1 to an `emu-vm` started without `--save` kills it at once, and the VM with it.
- The state file is made with mode 0600. Apple's header says that it is encrypted with a key tied to the host.
- While a save runs, `--deadline`, `--min-free`, SIGTERM and the parent's exit do nothing, and no timer bounds the save
  (code: `takeOver` in `Controller.swift`). A save can therefore take the volume below the floor.

### Versions, slots and the deadline

- **Host and macOS version (untested; from Apple's header):** the state restores only on the host that wrote it. A state from a
  newer macOS is refused, and an update of the host can make an older one unusable.
- **A new `emu-vm` (untested):** [INFERENCE] one that attaches other devices cannot restore an older state, as the
  table's refusals suggest. D-381's removal of the balloon device was such a change.
- **`--slot-fd` (code):** `emu-vm` takes it at each start, and its copy closes when it exits. emu holds the same lock, so a
  suspended session keeps its slot, and its GiB under `vm_mem`, until emu closes its own copy. After that another VM may take
  the slot, and a resume has to wait for one. The proxy's listeners go by the slot's number (D-188).
- **`--deadline` (code):** each `emu-vm run` counts awake time from its own start (D-800), so nothing counts it while the VM
  is suspended. emu's own `--timeout` runs in the `emu run` process and goes on through the suspend. emu has to pass a new
  deadline at the resume, and to end a suspended session whose time runs out.

## macOS guests

Only code and documents were read; no macOS VM was booted.

- `--save` and `--restore` take the same path for both platforms, and both configurations go through
  `validateSaveRestoreSupport`.
- `docs/design/vm-driver.md` records an earlier measurement: 4.8 s for a warm start from a saved state, with a 3.7 GB state
  file.
- A macOS session VM has a virtiofs share for its identity, and a network card with NAT. A small program asked the
  framework about each on a generic configuration, and both pass `validateSaveRestoreSupport`. It started no VM.
- emu deletes the share's host directory once the guest has its identity (code), so a restore would need a directory to
  attach under the same tag.
- Its ssh goes to a leased address over TCP and passes the vm-pf rules. Whether the lease and the connections hold over a
  suspend is not known.
- macOS VMs are limited to two per host, so a suspended one would also free one of those.

## Not shown

- A suspend of hours, across a reboot, a sleep of the host or a macOS update.
- A real agent CLI, its open requests to a provider, and its screen after `docker attach`.
- A resume while the host is short of memory, and two VMs resuming at once.
- A state file on the internal disk. The loaded guests' restores from disk ran at 0.39 to 0.55 GiB/s here.
