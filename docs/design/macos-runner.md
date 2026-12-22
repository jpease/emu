# Design: an ephemeral macOS GitHub Actions runner in an emu VM (#244)

Status: proposal. Nothing in it is built, and no decision in it is taken: section 9 holds the owner decisions, each with
numbered options and a recommendation. DECISIONS.md gets entries for the answers once the owner gives them.

The problem in one line: statebloom/statebloom (public) needs its macOS WebKit jobs in a required check, and GitHub's
hosted `macos-latest` capacity cancelled them twice on statebloom/statebloom#242 ("not acquired by Runner of type
hosted"). The owner wants those jobs on this workstation, isolated by emu (#244).

How to cite: cite a section by number and heading, for example "docs/design/macos-runner.md section 6.3 (one job)".
Section numbers are stable. A section that stops applying keeps its number and says what replaced it, and new
sections go at the end.

## 0. Evidence, and how claims are marked

Evidence used, all read on 2026-12-22:

- the code at commit `ea0f27f`: `ci/linux-runner/` (`register.sh`, `entrypoint.sh`, `Dockerfile`), the workflows in
  `.github/workflows/`, `internal/driver/vm/` (`verify.go`, `scratch.go`, `golden_slot.go`, `session.go`,
  `recover.go`, `proxyvm.go`), `internal/proxy/allowlist.go`, `proxy/allow-dev.txt`, `proxy/squid.conf.in`,
  `vm/Sources/EmuVMCore/Arguments.swift`, `vm/host/vm-pf` and `vm/host/guest/provision.sh`;
- docs/design/vm-driver.md sections 4.2 to 4.7, docs/apple.md, docs/reference/allowlist.md;
- DECISIONS.md, listed per topic in section 2.6;
- issue #244 as staged for this session. statebloom/statebloom#242 and the consumer's workflows were not available.

This session ran on Linux, with no macOS host, no Virtualization.framework, no `gh` and no access to GitHub's
documentation. Claims carry one of three marks:

- **unmarked**: read in this repository's code or docs at the commit above;
- **[GH-DOC]**: GitHub's or Apple's documented behaviour as the author knows it; this session neither fetched nor
  ran it;
- **[INFERENCE]**: an assumption or a reasoned guess, which nothing here confirms.

Section 11 lists every [GH-DOC] and [INFERENCE] claim the design depends on, together with the check that settles it
on the host.

## 1. Problem and goal

### 1.1 Problem

- The consumer's macOS WebKit jobs must be in a required check. A required check that hosted capacity cancels blocks
  merges.
- The workstation already runs emu's macOS VM route. Every piece needed to boot a throwaway macOS guest, confine its
  network and delete it afterwards already exists for sessions and verify runs (section 2).
- The repository's only self-hosted runner, `ci/linux-runner`, refuses public repositories outright:
  `register.sh` exits when `gh repo view` reports the repo is not private. Its comment gives the reason: "a
  self-hosted runner on a public repo runs a fork's pull request code on this machine".

### 1.2 Goal

1. Run one GitHub Actions job per macOS VM. The VM is cloned from a golden, holds the runner for exactly one job, and
   is deleted afterwards (`--ephemeral` or its equivalent, section 6.4).
2. Labels `self-hosted,macOS,ARM64`.
3. No long-lived GitHub credential in the guest. The host's `gh` mints whatever the guest gets, and what it mints is
   good for one runner at most.
4. A golden provisioned with Node, pnpm and Playwright WebKit.
5. Respect the host's two-macOS-VM limit. By default at most one runner VM runs at a time, so emu sessions keep a
   slot. CPU, memory, time and disk caps work as they do for other emu VMs.
6. Accept a public repository, documenting the conditions under which that is safe (section 3.3, section 8).

### 1.3 Not in scope

- Linux or x86 runners, and changes to `ci/linux-runner`.
- Organisation- or enterprise-level runner fleets, and autoscaling beyond the host's two macOS VMs.
- Running fork pull requests on this runner. The consumer routes them to hosted runners, and this design does not
  try to make fork code safe to run here.
- Signing, notarisation or any job that needs Apple credentials.
- Changes to the consumer repository. Section 8 states what it must do, and its owner makes those changes there.

## 2. Current behaviour, with evidence

### 2.1 The Linux runner

`ci/linux-runner/register.sh` builds a Docker image with the runner release (version and SHA-256 read from the
release's body) and mints a registration token with
`gh api -X POST repos/OWNER/REPO/actions/runners/registration-token`. It then starts one long-lived container
capped by `RUNNER_CPUS` (default 2) and `RUNNER_MEMORY` (default 4g). `entrypoint.sh` registers with `--replace` and
runs `run.sh`. The runner is persistent: its `_work` volume and its registration survive between jobs.
`.github/workflows/linux.yml` runs on `ubuntu-latest` so that "fork pull requests never execute on the self-hosted
runner (#335)".

This design copies two things from it: the host mints the token, and the runner is capped. It drops the rest: a
persistent registration, a shared work volume, a registration token that sits in the runner's environment for its
whole life, and the private-repo refusal (section 3.3 replaces that refusal).

### 2.2 Throwaway macOS VMs: the verify run

The verify run of the macOS VM route (`internal/driver/vm/verify.go`, D-186) is the nearest existing shape:

- It boots a throwaway APFS clone of the newest golden as a scratch bundle, `vm_dir/verify-PID.bundle`. `emu reap`
  deletes a scratch bundle whose process is gone and whose lock is free (`scratch.go`, `scratchPattern`).
- It takes a macOS VM slot of its own and never waits for one: a full host reports "not run".
- It has a fixed 15-minute limit for clone, boot, identity check, tunnel, self-check and inputs
  (`verifyStartLimit`), then the command's own limit.
- It runs its script over ssh as the guest user `agent`. Its only egress is the registry proxy, plus the policy's
  `verify_allow` hosts through a per-slot verify listener (D-191).
- It stops and deletes the clone however the run ends.

A runner VM is the same thing with a different command (the runner instead of the verify script) and different
egress (GitHub's Actions service instead of the registry proxy alone).

### 2.3 Slots, the machine cap and caps

- At most two macOS VMs run at once on a host, a Virtualization.framework limit (D-003; vm-driver.md 4.5). A third
  start fails with `VZErrorDomain Code=6`.
- emu's slots are `flock`ed files at `$EMU_HOST_STATE/vm/slots/{0,1}`, shared by every emu instance (D-189). The
  open file is handed to `emu-vm --slot-fd`, so a slot stays held until the VM process exits.
- Provisioning, doctor, recovery and verify each take a slot. Verify never waits for one (D-186).
- `machine_cap` (D-136, default 2) counts held machine slots plus macOS VM slots in use (`HeldSlots`,
  `golden_slot.go`). D-136 chose its default of 2 because it "suits a workstation that also runs CI runners (#264)".
- `emu-vm run` takes `--cpus`, `--mem-gb`, `--deadline` and `--min-free`. It stops the VM when its parent exits
  (exit status 6), at the deadline (3) or below the disk floor (4) (`Arguments.swift`).
- A macOS guest with nobody logged in to its desktop ignores a stop request, so that stop ends forced (status 5).
  Provisioning logs `agent` in to the desktop at every boot (D-075, `provision.sh agent-login`).
- There is no per-clone disk quota. A clone's disk is a sparse image, and the only disk control is the `--min-free`
  floor on `vm_dir`'s volume (D-015).

### 2.4 Network

- The host's pf anchor `com.apple/100.EmuVM` (`vm/host/vm-pf`) blocks every IPv4 packet from a guest except DHCP and
  the host's own ssh to the guest, and blocks all IPv6. A guest has no DNS servers and the search domain `invalid`
  (`provision.sh network`).
- Each guest also loads its own inbound filter, `com.apple/100.EmuGuest`, which admits only the host, against
  guest-to-guest traffic (D-166).
- The guest's system proxy and `/etc/zshenv` point at `127.0.0.1:3128`. The host's `ssh -R` carries that port to
  the proxy VM's Squid (D-511, D-512), on a listener that belongs to the slot and the profile.
- Squid allows only CONNECT to port 443 and refuses IP literals (`proxy/squid.conf.in`). Every allowlist entry is an
  exact host name: `internal/proxy/allowlist.go` refuses wildcards and leading dots ("list exact hosts").
  `proxy/allow-dev.txt` says "avoid wildcards".
- `dev` includes `github.com`, `codeload.github.com`, `objects.githubusercontent.com`,
  `release-assets.githubusercontent.com` and `raw.githubusercontent.com`. `api.github.com` is denied to sessions
  because the allowlist works per host name, so a token could be sent out (D-045).

### 2.5 The golden

- A golden is provisioned by `emu vm golden provision` from a base bundle, one `provision.sh` verb per ssh call as
  the guest's admin. Its name carries a digest of every input (vm-driver.md 4.2).
- Extra tools come from the global `[[vm_tools]]` tables: archives are pinned by URL and SHA-256 and checked on the
  host and again in the guest. npm and pip packages are pinned to exact versions and installed as `_emu-build` with
  install scripts off unless the entry opts in (D-060, D-102). Node must be an `archive` entry whose `bin` includes
  `npm`.
- `--trial NAME` makes a golden that is never the newest and never pruned. `emu run --golden NAME` uses it for one
  run (D-165).
- There is one golden set per host: per-repo goldens were rejected because each costs 47 GB or more (D-060).
- sshd takes public keys only, from root-owned `/etc/ssh/emu-keys/USER`. `agent` has no sudo, and `agent.sh check`
  asserts it (D-083).
- Every clone of a golden starts with the golden's ssh host key. emu replaces it after reading the per-boot token over
  virtiofs, and pins the new one (D-078, amendment #344).

### 2.6 Decisions this feature touches

- **No decision covers self-hosted Actions runners.** The private-only rule (#335) lives only in `register.sh` and
  `linux.yml`. This design asks for a new entry that states when a public repository is acceptable (section 9,
  decision 1).
- **D-003, D-043, D-189**: the two-VM limit, refusal by default, and host-wide slots. A runner VM is one more slot
  holder.
- **D-136**: the machine cap. The design must say whether a runner VM counts against it (section 9, decision 5).
- **D-186**: verify never waits for a slot, so a busy runner turns some imports' verify into "not run".
- **D-019, D-045, D-191**: every allowed host is a way out for data, and GitHub tokens stay out of guests. The
  runner's own GitHub credential is a new kind of credential in a guest (section 3.4).
- **D-055**: GitHub operations are brokered by the host's `gh`, and "pull request, release and workflow operations
  stay host-only". Minting a runner credential on the host fits that rule.
- **D-060, D-089, D-102, D-165**: golden pinning, its age warning, how installs run, and trial goldens.
- **D-179**: release builds run on a hosted macOS runner because "a hosted runner is free for a public repo".
  Secret-bearing release work keeps that rule (section 3.6).
- **D-044, D-464**: schedules run as one LaunchAgent each, and a LaunchAgent was rejected for the proxy VM's
  supervisor. The runner's host process needs a home of its own (section 9, decision 3).
- **D-104**: the session record (`sessions.jsonl`). Runner jobs need the same kind of trail (section 6.7).

## 3. Threat model

### 3.1 Actors and what each controls

| Actor | Controls |
| --- | --- |
| The owner | The host, the host's `gh` login, emu's policy, the runner golden, the consumer's repository settings. |
| Collaborators with write access to the consumer | Branches in the consumer repository, so the workflow file and the job code of a `push` or same-repo `pull_request` run. |
| Fork contributors (anyone, on a public repo) | The workflow file and job code of their pull request's runs, once those runs are allowed to start (section 3.3). |
| Dependency and action authors | Everything a job installs or `uses:`, which runs as the job. |
| GitHub | Which job the runner receives, the job's token, its secrets and the runner's protocol. |

### 3.2 Assets

- The host: the owner's files, `gh` login, Keychain, emu state and the other guests.
- The other slot's guest, an emu session, with its workspace and its tunnel to the proxy VM.
- The proxy VM, shared with every session: Squid, the key forwarders and the MCP gateway (D-511).
- The consumer's secrets and `GITHUB_TOKEN`, available to jobs that GitHub gives them to.
- The runner registration: whoever holds a credential that can register runners can put a machine of their own
  under the consumer's `self-hosted` labels and receive its jobs, secrets included.
- The golden: every later job and, if shared, every session starts from it.
- The host's disk, memory and VM slots.

### 3.3 Who can put a job on the runner

This is the main risk. The issue's `runs-on` expression is not a control:

- For a `pull_request` run, GitHub takes the workflow file from the pull request's merge commit [GH-DOC]. A fork can
  change the expression to `runs-on: [self-hosted, macOS, ARM64]`, or add a job of its own with those labels. The
  expression only routes well-behaved runs.
- What stops a fork's run from reaching the runner is GitHub's approval of fork workflow runs. On a public
  repository, runs from some or all outside contributors wait for a maintainer to approve them, depending on the
  repository setting [GH-DOC]. Approving a run means letting its workflow file pick this runner.
- Runner groups can restrict a runner to selected repositories and, on some plans, to selected workflow files at a
  ref. A group's runners are refused to public repositories unless the group allows them [GH-DOC]. Runner groups
  exist only for organisation-level runners [GH-DOC]. A ref restriction to `main` would also refuse the same-repo
  pull request runs the required check needs [INFERENCE].
- `pull_request_target` runs the base branch's workflow with the repository's secrets. A job that checks out the
  pull request's head then runs fork code with secrets [GH-DOC]. The consumer must not use it to reach this runner
  (section 8).

The design therefore treats **every job as untrusted code**, whatever its trigger, and asks the owner to accept one
residual risk explicitly: **a maintainer who approves a fork's run lets that run's workflow choose this runner**
(section 9, decision 1). What stands between such a job and the owner is the VM boundary of sections 3.5 to 3.7, the
same boundary that holds prompt-injected agent code in a session.

### 3.4 Registration credentials

Two ways exist to get a runner onto GitHub [GH-DOC]:

1. **Registration token** (`POST .../actions/runners/registration-token`, what `ci/linux-runner` uses). It is valid
   for about an hour and **can register any number of runners** with any name and labels. Inside the guest, job code
   that reads it can register a runner on a machine of its own. That runner then competes for the consumer's
   self-hosted jobs, including `push` runs on `main` with secrets, until the owner notices and removes it.
   `--ephemeral` limits only the runner the guest starts; the token stays good for more.
2. **Just-in-time configuration** (`POST .../actions/runners/generate-jitconfig`). The host names the runner, its
   labels and its group. GitHub returns an encoded configuration for that one runner, which runs one job and is
   removed. It can register nothing else. Job code that reads it can at most impersonate the same runner during the
   same job, which it already controls.

The design uses option 2: the host mints the JIT configuration, and the guest never sees a registration token. That
meets goal 3 better than `--ephemeral` with a registration token, and section 4 (alternative A7) records the
difference. It also makes the clone's order of events matter: the host mints only after the guest passed its
self-check, and deletes the runner by ID on every exit path (section 7).

The host's `gh` token needs admin on the consumer repository (both endpoints require it [GH-DOC]). It never leaves
the host. Nothing the guest writes is passed to `gh` as an argument or a path: the runner's name and labels are
built on the host, and the runner ID comes from GitHub's response to the host.

### 3.5 Network reach

The guest keeps the VM route's confinement (section 2.4): no route to the host's ports or DNS, no route to the other
guest, and egress only through the proxy VM's Squid by host name. What changes is the list of hosts.

- The runner talks to GitHub's Actions service over HTTPS: `github.com`, `api.github.com`, and hosts under
  `actions.githubusercontent.com` for the job's pipeline, logs and results. Artifacts and caches go to storage hosts
  under `blob.core.windows.net` [GH-DOC]. GitHub's published lists use wildcards for several of these [GH-DOC].
- emu's allowlists take exact host names only (section 2.4). The design needs either an exact list that `emu denied`
  shows to be complete, or an exception for the runner's listener (section 9, decision 4).
- A job reaches whatever the runner's list holds. `api.github.com` and the storage hosts accept any account's
  credentials, so a job can send data out through them (D-019's warning: the allowlist limits destinations and says
  nothing about accounts). The job could send its own secrets out the same way on a hosted runner. What is new here
  is anything of the owner's that the guest can read, and the design keeps that empty (section 3.6).
- The runner's listener is its own. It is not the `dev` list, so a session never gets the Actions hosts, and the
  runner never gets the LLM vendors' hosts or the key forwarder (section 6.5).
- The proxy VM is shared with sessions. A job that compromises Squid or the relay reaches the sessions' egress and
  their key forwarders. This is the same exposure a hostile session already has (D-511), and it does not grow with
  this design [INFERENCE: the runner's listener uses the same Squid code path as a session's].

### 3.6 What survives between jobs

| Where | What survives | Why it is acceptable, or what the design does |
| --- | --- | --- |
| The clone | Nothing. It is deleted after every job and on every failure path (section 7). | Same rule as verify (D-186). |
| The golden | Unchanged by jobs. Clones are APFS copy-on-write, and jobs run as an unprivileged guest user. | A guest-root escalation still sees only its clone. |
| Golden-wide guest secrets | Every clone starts with the golden's ssh host key (until it is replaced at boot) and the same `/etc/kcpassword` (D-075, D-078). | A job that gains root in its guest learns them. A separate runner golden (section 6.2) keeps them apart from the session golden's. |
| The host | The runner's log lines and exit status, and the host's record of the job (section 6.7). | Treated as untrusted text and sanitised before display, as session output is. |
| The proxy VM | Squid's access log lines. | As for sessions. |
| GitHub | Caches, artifacts, logs and the job's result. | The same as a hosted runner. Cache scoping by ref is GitHub's [GH-DOC]. |
| The host's slot and machine cap | Released when `emu-vm` exits (kernel `flock`). | No count to repair (D-136). |

The secrets a job receives from GitHub are the consumer's, and they are present only if the consumer's workflow passes
them. The design adds no secret of the owner's to the guest: no `gh` token, no provider key, no SSH key and no
Keychain. Release and signing work stays on hosted runners (D-179) or the host.

### 3.7 Attacks, and what stops each

| # | Attack | What stops it |
| --- | --- | --- |
| T1 | A fork's pull request edits the workflow to target `self-hosted`. | GitHub's fork-run approval (section 8). Residual risk: an approved run (section 3.3). |
| T2 | Job code reads the runner credential and registers a runner of its own. | JIT configuration: there is no registration token in the guest (section 3.4). |
| T3 | Job code reaches the host's ports, DNS or the other guest. | Host pf anchor and guest filter (D-003, D-166). The guest filter's guest-to-guest check is not yet tested on a host (vm-driver.md). |
| T4 | Job code sends data to an arbitrary host. | Squid's exact-host list. Residual risk: hosts that take any account (section 3.5). |
| T5 | Job code persists into the next job. | The clone is deleted. Nothing is written back into the golden (section 3.6). |
| T6 | Job code escapes the VM through a Virtualization.framework or macOS bug. | Not stopped by this design, and the same exposure as a session's. The owner accepts it or keeps the runner off (section 9, decision 1). |
| T7 | Job code fills the disk or runs forever. | `--min-free`, `--deadline` and the job's own `timeout-minutes` (section 6.6). |
| T8 | Job code feeds hostile text to the host through its log or exit path. | The host parses only the runner's exit status and its own state. Log text is sanitised before display. |
| T9 | Job code takes both VM slots or starves sessions. | At most `runner_vms` runner VMs, default 1 (section 6.6). |
| T10 | A stale registration lingers online after a crash and takes a job that then never runs. | The host deletes its runners by ID, and sweeps by name prefix at start (section 7). |

## 4. Alternatives

| # | Option | Verdict |
| --- | --- | --- |
| A1 | Keep `macos-latest`, add retries or a re-run step. | Leaves the required check at the mercy of hosted capacity. Fine as the fork path; too fragile as the only path. |
| A2 | GitHub's larger hosted macOS runners. | Paid per minute [GH-DOC], and no emu work. A good fallback if the owner prefers money to host load. |
| A3 | A third-party hosted macOS runner service. | Paid, and gives the consumer's job and secrets to another party. Out of emu's scope. |
| A4 | A runner directly on the host, persistent or ephemeral. | Untrusted job code as the owner's user. Rejected for the reason D-003 rejected a host user for sessions. |
| A5 | A persistent runner in one long-lived VM, as `ci/linux-runner` is in Docker. | State survives between jobs (T5), and the registration lasts. Rejected. |
| A6 | Tart, or GitHub's or the community's VM-based runner managers. | D-003 rejected Tart and Lima for the VM layer: neither gives the per-slot pf, parent-death stop or self-check, so `emu-vm` would remain. A second VM stack for one job type doubles what the owner maintains. |
| A7 | Ephemeral runner with a registration token passed into the guest (the issue's literal shape). | Works, but the token can register more runners (section 3.4, T2). Replaced by JIT configuration, which keeps the issue's one-job-per-VM shape. |
| A8 | Run WebKit on Linux (Playwright's Linux WebKit build) on the existing Linux runner or hosted Linux. | Not the macOS WebKit the consumer asked for, and the Linux runner refuses public repos. Recorded only because it costs no macOS VM. |
| A9 | Make the macOS jobs non-required. | Removes the need, and the consumer's owner has asked for the opposite. |
| A10 | **This design: one JIT-configured runner per throwaway emu VM, started by a host process emu owns.** | Recommended. It reuses the verify run's shape, emu's slots, caps, pf and proxy VM, and keeps every GitHub credential the owner holds on the host. |

How the host learns that a job is waiting is a separate choice (section 9, decision 2): keep one runner VM booted and
waiting (warm), poll the API and boot on demand, or use GitHub's scale-set long-poll protocol.

## 5. Where the code lives

Recommendation: inside emu, as a command (`emu runner`, name open) beside verify in `internal/driver/vm`. A
script in `ci/` is the alternative this section turns down.

- The runner needs slot locks, `emu-vm` arguments, the vm-pf check, the identity check, the proxy VM's listeners,
  scratch-bundle reaping and the session record. All of these are Go internals (sections 2.2 to 2.5). A Bash script
  would reimplement them or shell out to undocumented hidden commands.
- `ci/linux-runner` stays a script because Docker does all of its isolation work.

The cost is that emu gains its first feature that serves a repository other than the session's own workspace, and its
first long-running host process besides the proxy VM's supervisor and the reaper. Section 9, decision 3 covers how
that process runs.

## 6. Proposed design

### 6.1 Policy

The runner is off unless the global policy names it. It is global-only, like `vm_tools` and `machine_cap`, because
it uses host-wide slots and the host's `gh` login. The key names are illustrative:

```toml
[[runners]]
repo     = "statebloom/statebloom"   # exactly one OWNER/REPO; the host's gh must have admin on it
labels   = ["self-hosted", "macOS", "ARM64"]
golden   = "runner"                  # a --trial golden name (section 6.2)
cpus     = 4
mem      = "12g"
job_timeout = "90m"                  # the VM's hard limit for one job, on top of the start limit
idle_timeout = "10m"                 # a VM that got no job by then is deleted (warm mode)
allow    = []                        # extra exact hosts for jobs, on top of the Actions list (section 6.5)
public_repo_ok = true                # required when the repo is public (section 9, decision 1)

# runner_vms = 1                     # global: at most this many runner VMs at once, 0 to 2; default 1
```

A public repository is refused unless `public_repo_ok = true` and the host's checks of section 8 pass. This keeps
`register.sh`'s refusal as the default and makes the exception explicit for each repository.

### 6.2 The runner golden

- A separate golden, built as a trial golden (`emu vm golden provision --trial runner`, D-165), so the session golden
  and its guest secrets (section 3.6) are never a job's starting point, and a runner golden rebuild never changes what
  sessions run. Section 9, decision 6 holds the alternative.
- On top of the base provisioning (network, sshd, guest pf, `agent` without sudo, desktop login):
  - the Actions runner release for `osx-arm64`, pinned by version and SHA-256 like every other `vm_tools` archive
    (D-060), root-owned and unpacked into a writable per-clone directory at job start [INFERENCE: the runner writes
    next to its binaries, so a root-owned install needs a copy into the user's home];
  - Node as an `archive` entry and pnpm as an `npm` entry, at the versions the consumer pins;
  - Playwright's WebKit build, installed into a shared browsers directory with `PLAYWRIGHT_BROWSERS_PATH` set in
    `/etc/zshenv` [INFERENCE: the job's Playwright version must match the browser build, or Playwright downloads its
    own at job time];
  - no agent CLIs: the runner golden runs no agent.
- On macOS Playwright's "system dependencies" step installs nothing; it applies to Linux [GH-DOC, Playwright's docs].
  WebKit needs a macOS version Playwright still supports, which ties the golden's base to the consumer's Playwright
  version (D-089's age warning applies).
- The golden's tools are part of its digest, as for session goldens. A pin change means a new runner golden.

### 6.3 One job

The host process repeats this cycle, one cycle per job:

1. **Slot.** Take a free macOS VM slot without waiting, as verify does. If `runner_vms` runner VMs already run, or no
   slot is free, sleep with jitter and try again. The runner never pre-empts a session, a task, a verify run or
   provisioning.
2. **Clone.** Clone the runner golden into a scratch bundle, `vm_dir/runner-PID.bundle`. It is a new `scratchPattern`
   prefix, so `emu reap` deletes it once its process is gone.
3. **Boot.** `emu-vm run` with the runner's `--cpus` and `--mem-gb`, `--deadline` = now + start limit (15 minutes,
   as verify) + `job_timeout`, `--min-free` as policy, and `--slot-fd`.
4. **Confine and check.** The identity check (D-078), the vm-pf check every 5 s (D-084), the tunnel to the runner's
   listener (section 6.5), and the self-check: the guest filter is loaded, direct internet and the host are
   unreachable, `github.com` answers through the proxy, and a host off the list gets 403.
5. **Mint.** Only now, the host's `gh api -X POST repos/OWNER/REPO/actions/runners/generate-jitconfig` with the
   runner's name (`emu-<hostid>-<slot>-<random>`), labels and work folder. The host records the returned runner ID
   before anything else.
6. **Hand over.** Over the admin's ssh, write the encoded configuration into a 0600 file owned by `agent` in a fresh
   directory. As `agent`, start `run.sh --jitconfig "$(cat FILE)"` and remove the file once the runner has read it
   [INFERENCE: the runner keeps what it needs in memory or its own files after start]. The configuration never
   appears on a command line on the host.
7. **Wait.** Wait for the runner process to exit, the deadline, the disk floor, a failed vm-pf check, or (warm mode)
   `idle_timeout` with no job assigned. The host reads the runner's exit status and nothing else from the guest.
8. **Tear down.** Stop the VM, delete the clone, `DELETE repos/OWNER/REPO/actions/runners/ID` if GitHub still lists
   it, release the slot (by the process exiting), write the record's end line (section 6.7).

### 6.4 Ephemeral by construction

A JIT-configured runner takes one job and unregisters itself [GH-DOC]. The VM is deleted whatever the runner does, so
the design does not depend on that behaviour: if a runner survived its job, it would die with its VM, and step 8
deletes its registration.

The runner normally updates itself when GitHub announces a newer version, and GitHub stops sending jobs to runners
that fall too far behind [GH-DOC]. In a throwaway VM a self-update downloads into the clone at every job start. The
design starts the runner with updates disabled and treats "runner too old" as a signal to rebuild the runner golden.
`emu doctor` warns when the golden's runner pin is older than a threshold (section 9, decision 7).

### 6.5 Egress

- A new class of proxy listener, "runner", one per macOS slot, beside the session and verify listeners (D-188,
  D-191). It allows the runner's Actions list, `proxy/allow-runner.txt` (exact hosts, new), plus the policy's
  `allow` for that runner, plus the registry proxy for npm and PyPI (D-117).
- The guest's system proxy is the one `provision.sh network` sets. The runner and most tools read `https_proxy` from
  the environment [GH-DOC]. Node's built-in `fetch` does not, unless a newer Node is told to [INFERENCE: which
  consumer steps rely on it].
- Wildcard hosts are the open problem (section 3.5, section 9, decision 4).

### 6.6 Caps and slots

- `runner_vms`, global, 0 to 2, default 1. With 1, a session or verify can always take the other slot, unless
  something else already holds it.
- Each runner VM uses its policy's `cpus` and `mem`. macOS requires at least 4 GiB (D-043).
- The job's hard limit is `job_timeout` on top of the start limit. The consumer's own `timeout-minutes` should be
  lower, so GitHub records a timeout rather than a lost runner.
- The disk floor is the host-wide `--min-free`. A job that fills the clone hits it and ends with status 4, and every
  other VM on that volume with it (D-015's known cost).
- Whether a runner VM counts against `machine_cap` is section 9, decision 5.

### 6.7 Records and commands

- One record line per job in the host's state: start, runner name and ID, slot, golden, end reason (`job-done`,
  `idle`, `deadline`, `disk-floor`, `egress-lost`, `vm-exited`, `mint-failed`), and the job ID if GitHub reported one.
  The shape follows `sessions.jsonl` (D-104).
- `emu runner status` shows the runner VMs, their slots and their last few records. `emu runner stop` ends the host
  process after the current job, or at once with `--now`. The names are illustrative.
- The runner's diagnostic logs (`_diag`) are copied out on failure only, size-capped, as untrusted text.

## 7. Failure and cleanup paths

| Failure | What happens | Cleanup |
| --- | --- | --- |
| No slot free | Step 1 sleeps and retries. A queued job waits on GitHub. | None needed. |
| Clone or boot fails, or no identity within the start limit | The cycle ends before the mint. | Clone deleted, slot released. Backoff before the next cycle. |
| Self-check or vm-pf check fails | As above. The record says `egress-lost`. | Same. |
| `gh` fails to mint (not logged in, no admin, rate limit, GitHub down) | VM stopped before anything is handed in. Record `mint-failed`. | Clone deleted. Exponential backoff, capped. `emu doctor` names the cause. |
| Runner exits non-zero after a job | The job's result is GitHub's. | Normal teardown, and the registration is deleted if it is still listed. |
| No job assigned before `idle_timeout` (warm mode) | VM stopped. | Registration deleted by ID, clone deleted. |
| Deadline | `emu-vm` stops the VM (status 3). GitHub marks the job failed when the runner stops answering [GH-DOC]. | Registration deleted, clone deleted. |
| Disk floor | `emu-vm` stops the VM (status 4). | As above. |
| Host process killed (SIGKILL) | `emu-vm` sees its parent go and stops the VM (status 6). Up to about 30 s of guest time remains (vm-driver.md 4.6). | `emu reap` deletes the scratch bundle. The next start of the host process sweeps GitHub for offline runners with this host's name prefix and deletes them. |
| Host reboot or crash | No VM runs after boot. | As above, at the host process's next start. A registration not swept stays offline; GitHub removes offline ephemeral runners after a day [GH-DOC]. |
| GitHub cancels the job | The runner exits. | Normal teardown. |
| Guest hangs with the runner alive | The deadline ends it. | As for the deadline. |
| A stop request is ignored (nobody logged in to the desktop) | The stop is forced (status 5), which is harmless for a throwaway clone. | Normal. |
| Code=6 with a free emu slot (a VM outside emu) | Step 3 fails. The host process backs off and says so once. | Clone deleted. |

Every path ends with the same three steps in the same order: delete the clone, delete the registration if it exists,
release the slot. A failure of one does not skip the next. A registration delete that fails is retried by the
start-up sweep.

## 8. Requirements on the consumer repository

The consumer's owner makes these changes; emu checks what it can read with the host's `gh`.

1. **Fork runs need approval.** Set "require approval for all outside collaborators" (or the strictest equivalent)
   for fork pull request workflows [GH-DOC]. emu checks this setting through the API before the first cycle and
   refuses to start when it is weaker [INFERENCE: that the setting is readable through the REST API with the host's
   token].
2. **Route forks to hosted runners**, as the issue says:
   `runs-on: ${{ github.event.pull_request.head.repo.fork && 'macos-latest' || fromJSON('["self-hosted","macOS","ARM64"]') }}`.
   This only routes well-behaved runs; it is no control (section 3.3).
3. **A maintainer reads the workflow diff before approving a fork's run.** An approved run can choose this runner.
4. **No `pull_request_target`, `workflow_run` or `issue_comment` job that runs pull request code** with these labels
   [GH-DOC: these triggers run with the base's permissions and secrets].
5. **Least privilege.** `permissions:` set per job, and no secret the macOS job does not need. A job here should need
   none.
6. **`timeout-minutes`** below the runner's `job_timeout`.
7. **No other self-hosted runner** with the same labels on the repository, so a job never lands on a machine this
   design does not cover.

## 9. Owner decisions

Each decision lists numbered options and a recommendation. None is decided.

1. **Accept a self-hosted runner on a public repository at all.**
   1. Yes, under section 8's conditions, with a new DECISIONS.md entry that amends the #335 rule for this route only:
      a public repo is allowed when `public_repo_ok = true` and emu's checks pass. `ci/linux-runner` keeps its
      refusal.
   2. Yes, but only with an organisation runner group restricted to this repository (and, where the plan allows, to
      named workflows), which emu checks through the API.
   3. No: use a paid larger hosted runner (A2) and leave emu out of it.
   - **Recommendation: 1.** The VM boundary is the one emu already trusts with prompt-injected agent code, and the
     JIT configuration removes the worst credential risk (T2). Option 2 adds protection only if statebloom is an
     organisation and its plan supports workflow restrictions, and a `main`-only restriction would refuse same-repo
     pull requests [INFERENCE]. Take 2 on top of 1 if both hold.
2. **How the host learns of a job.**
   1. Warm: keep one runner VM booted, registered and waiting. A job starts at once. The VM holds a slot and its
      memory while idle, and it cycles every `idle_timeout`.
   2. On demand: poll the API for queued jobs whose labels match (every 30 s or so), then boot. Adds about a minute
      of start time (boot ~16 s, D-003, plus checks and runner start [INFERENCE]). No slot or memory is held while
      idle.
   3. GitHub's runner scale-set protocol (the long-poll message queue that Actions Runner Controller uses) [GH-DOC].
      Jobs are pushed to the host, with no polling, but it is a larger protocol to implement and track.
   - **Recommendation: 2.** It keeps the second slot free for sessions when no CI runs, and a one-minute delay matters
     little to a CI job. Polling costs two to four API calls a cycle, well inside the token's hourly limit
     [INFERENCE: exact count]. Move to 3 only if polling proves unreliable.
3. **Where the host process runs.**
   1. A LaunchAgent `com.emu.runner.<name>`, installed by `emu runner add` and removed by `emu runner rm`, as
      schedules are (D-044).
   2. In the foreground (`emu runner serve`), started by the owner when wanted.
   3. A mode of the proxy VM's supervisor.
   - **Recommendation: 1, with 2 for testing.** Schedules already use this pattern, and launchd restarts the process
     after a crash or reboot. D-464 rejected a LaunchAgent for the proxy VM only because it would run without
     sessions, which does not apply here. Option 3 ties two unrelated lifetimes together.
4. **Egress for GitHub's wildcard hosts.**
   1. Exact hosts only: start from GitHub's published list, run the consumer's jobs, and add what `emu denied` shows.
      Storage hosts that change per account or over time break jobs until someone adds them.
   2. Allow suffix entries (`.actions.githubusercontent.com`, `.blob.core.windows.net`) for the runner listener only,
      in a separate file that sessions never use. This amends the exact-host rule of `internal/proxy/allowlist.go` for
      one class.
   3. No proxy for the runner VM: a NAT route out with pf limiting it to port 443.
   - **Recommendation: 1 first, 2 if 1 fails in practice.** Option 1 keeps the allowlist's rule. If the storage host
     names turn out to vary, take 2, scoped to that listener, with its own DECISIONS.md entry. A suffix on
     `blob.core.windows.net` lets a job reach any Azure storage account, which is the same leak T4 already accepts
     for `api.github.com`. Option 3 drops the host-name confinement every other emu guest has.
5. **Does a runner VM count against `machine_cap`?**
   1. Yes: unattended tasks and schedule ticks see it as one more slot in use.
   2. No: it counts only against `runner_vms` and the VM slots.
   - **Recommendation: 1.** D-136 exists to keep unattended load bounded on a shared machine, and D-136 itself
     expected CI runners on it. With the default cap of 2 and one runner VM, one task can still run.
6. **Runner golden: separate or the session golden.**
   1. A separate trial golden for runners (section 6.2).
   2. The session golden with Node, pnpm and WebKit added through `vm_tools`.
   - **Recommendation: 1.** It keeps golden-wide guest secrets and the agent CLIs apart from CI jobs, and lets the two
     be rebuilt on their own schedules. The cost is a second golden of about 47 GB (D-003) and a second provisioning
     run.
7. **Runner version updates.**
   1. Pin in the golden, disable self-update, and have `emu doctor` warn when the pin is older than 30 days. The owner
      rebuilds the runner golden.
   2. Let the runner self-update at each job start, through the proxy.
   - **Recommendation: 1.** It matches D-060's pinning and avoids a download per job. The 30-day figure is a guess
     at GitHub's support window [INFERENCE] and is set once that window is checked.
8. **Which surface first.**
   1. Only the command and policy of section 6, behind `runners` in the global policy.
   2. Also a `ci/macos-runner/README.md` pointer beside `ci/linux-runner`, so the two runners are found together.
   - **Recommendation: 1, plus a short pointer in `ci/linux-runner/register.sh`'s header**, so a reader of the
     private-only rule finds where the public exception lives.

## 10. Implementation outline

For sizing only. Nothing here is started.

1. Runner golden: provisioning verbs for the runner archive and the shared Playwright browsers directory, and the
   `[[vm_tools]]` entries for Node and pnpm. Checked on the host by provisioning a trial golden.
2. The runner listener class and `proxy/allow-runner.txt`, with the allowlist tests extended to the new class.
3. The cycle of section 6.3 in `internal/driver/vm`, sharing code with verify (clone, boot, start limit, self-check,
   scratch bundle). Pure functions for the runner name, the deadline and the end reason, tested directly (CONTRIBUTING
   "Style").
4. The host-side GitHub calls (mint, delete, list by prefix, settings check) behind an interface, with a fake for
   tests. Tests use no real GitHub.
5. Policy keys, `emu policy check` output, `emu doctor` checks (gh login and admin, settings, golden age, runner pin).
6. The LaunchAgent and `emu runner add|rm|status|stop`.
7. DECISIONS.md entries for every answer of section 9, docs/reference pages, and a CHANGELOG entry at implementation
   time.
8. The owner's live check of section 11 on the host, then the consumer's workflow change.

## 11. What is verified and what is assumed

### 11.1 Confirmed from this repository

- The private-only rule and its reason (`ci/linux-runner/register.sh`, `.github/workflows/linux.yml`).
- The two-VM limit and the slot mechanism, verify's throwaway-clone shape, the scratch-bundle reaping, `emu-vm`'s
  exit statuses and parent-death stop (section 2).
- The guest's network confinement as configured: host pf anchor, guest inbound filter, no DNS, proxy at
  `127.0.0.1:3128`, CONNECT-443-only Squid, exact-host allowlists without wildcards (section 2.4).
- How goldens are provisioned and pinned, and trial goldens (section 2.5).
- The decisions cited in section 2.6.

### 11.2 From GitHub's or Apple's documentation, unchecked here [GH-DOC]

Each needs a check on the host or against current GitHub documentation before implementation:

| Claim | How to check |
| --- | --- |
| A `pull_request` run's workflow file comes from the pull request, so a fork can change `runs-on`. | GitHub's "Events that trigger workflows"; a test fork pull request on a scratch public repo. |
| Fork-run approval settings and what each level covers. | Repository Settings, Actions; GitHub's docs on approving fork runs. |
| Registration tokens can register many runners; JIT configurations register one; both need repo admin. | GitHub REST docs for self-hosted runners; mint both on a scratch repo. |
| A JIT runner takes one job and unregisters itself. | Run one JIT runner against a scratch repo. |
| Runner groups: org-only, public-repo toggle, workflow restrictions and their plan requirements. | GitHub docs; whether statebloom is an organisation. |
| The runner's required hosts, and which are wildcards. | GitHub's "Communication requirements for self-hosted runners"; `emu denied` during a real job. |
| The runner honours `https_proxy`. | A job through the runner listener. |
| Runner self-update, and how far behind GitHub accepts a runner. | GitHub's runner release notes and docs. |
| Offline ephemeral runners are removed after about a day. | GitHub docs; observe after a killed cycle. |
| Playwright's macOS "dependencies" step installs nothing, and its WebKit build supports the golden's macOS version. | Playwright's docs and release notes for the consumer's version. |
| `pull_request_target` and `workflow_run` run with the base's secrets. | GitHub's security hardening guide. |

### 11.3 Assumptions [INFERENCE]

- The runner needs a writable copy of its install directory, so a root-owned install in the golden is copied into the
  user's home at job start.
- The runner keeps what it needs after start, so the JIT file can be removed once it has started.
- The runner's listener uses the same Squid code path as a session's, so the proxy VM's exposure does not grow.
- The fork-approval setting is readable through the REST API with the host's token.
- On-demand start adds about a minute (boot, checks, runner start). Polling costs two to four API calls a cycle.
- A workflow restriction pinned to `main` would refuse same-repo pull request runs.
- Node's built-in `fetch` ignores `https_proxy` unless the Node version and its flags say otherwise.

### 11.4 macOS behaviour not run here

Nothing in this document was run on macOS. On the host, before implementation:

1. Provision a runner trial golden, then check that `agent` can run the runner from a copied directory and that
   Playwright's WebKit launches headless in a guest with the desktop logged in (D-075).
2. Boot a clone under the existing verify confinement with a hand-made runner listener, start a JIT runner against a
   scratch private repo, run one job, and record every host `emu denied` shows.
3. Kill the host process mid-job and confirm that the VM stops, reap deletes the bundle and the start-up sweep
   deletes the registration.
4. Measure the time from cycle start to job pickup, and a WebKit test run's memory in the guest, to set `mem` and
   `job_timeout`.
5. Confirm the guest filter blocks the other slot's guest (vm-driver.md lists it as untested on a host). This design
   relies on it more than sessions do, because its guest runs code from the internet by design.
