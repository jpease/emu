# Verify: checking imported branches

A repo's `verify` key has `emu import` run the repo's own checks against each imported branch, and `verify_report`
compares the result with the base's report.

Contents:

- [Verifying imported branches](#verifying-imported-branches)
- [Comparing with the base's report](#comparing-with-the-bases-report)

## Verifying imported branches

A repo's `verify` policy key names a command that `emu import` runs against each imported branch after it has written the refs. Use it for checks that execute the repo's own code, such as a gate or a lint run:

```toml
[repo."/abs/path/to/repo"]
verify = "just check-repo"
```

**Where it runs (container route).** A container from the repo's session image: `emu-NAME:latest` when the repo's `image` key is set, else the base image.

- emu runs `docker run --rm` with the export container's hardening (`--cap-drop ALL`, `no-new-privileges`, read-only root, `--user 1000:1000`), on a network of its own (below).
- `--cpus`, `--memory` and `--shm-size` come from the repo's `cpus`, `mem` and `shm`, as its sessions get them (no flags). The run is pinned to a CPU set as a session is ([Session environment and resources](environment.md#session-environment-and-resources)). It also gets `--pids-limit 2048` and a time limit, after which emu stops it: 30 minutes, or the repo's `verify_timeout` (`5m` to `4h`).
- The container carries the `emu.deadline` label, so `emu reap` stops it if `emu import` is gone.
- There are no provider keys, no HOME volume (HOME is an empty 1 GiB tmpfs) and no workspace volume. `/work` is an anonymous volume removed with the container.
- emu starts the proxy first, as `emu run` does. When it can't (or it refuses to restart while sessions are live), the run does not happen and the report says why.
- No host path is mounted except:
  - the history the run starts from: a temporary directory at `/seed`, read-only, holding one pack of HEAD's and the base branch's history, which emu makes once per import;
  - what the policy inputs below add: a temporary directory holding the include tar at `/in`, and each sibling's staged copy;
  - the host's Git LFS objects of the commit's tree, as a tar in that same `/in` directory, copied and checked as a seed copies them ([Git LFS in a session](workspaces.md#git-lfs-in-a-session)). The run installs them before its checkout, so the LFS files have their content.

**What it gets from policy.** The run gets what a session of the repo gets from the host's policy and files, through the same code, never from the branch:

- the repo's `include` paths, copied over the checkout from the host repo as a session's include copy is, so a gitignored `vendor/` is there;
- its `[repo.env]` table, as environment variables;
- its `siblings`, read-only, at the same container paths;
- its `base` branch as `refs/remotes/origin/<base>`, set to the host branch's commit, which the seed holds, so `git log origin/main..HEAD` works;
- its `shm` as `--shm-size` (the session's default, 1 GiB, when unset; Docker's 64 MiB breaks Chromium).

An include path or sibling the host refuses (it is missing, or holds credentials) is a run that did not happen, with the reason. The command is a host-authored `bash -c` line, so a repo whose image holds its environment links it in the command itself: `verify = "ln -s /opt/venv .venv && just check"` (see the image extension notes).

**Its network** (on the macOS VM route, see below). The run's only network is one emu makes for it, `emu-verify-...-vnet`, whose only other member is `emu-goproxy`, the read-only registry proxy. There is no web proxy, no GitHub and no key forwarder on it.

- It is internal, takes a /28 from a slice of the `dev` pool that no session uses, and carries the run's `emu.deadline` label. emu removes it when the run ends, and `emu reap` removes one a killed import left.
- The run gets a `dev` session's registry settings (see [npm, PyPI and crates.io](allowlist.md#npm-pypi-and-cratesio) and [Go modules](allowlist.md#go-modules)), plus `HEX_MIRROR=http://emu-goproxy:3150/hex` and `RUSTUP_DIST_SERVER=http://emu-goproxy:3150/rustup`. cargo uses the image's source replacement. The repo's `[repo.env]` table overrides any of them.
- So the command installs from the committed lockfile: `npm ci`, `pnpm install --frozen-lockfile`, `cargo build --locked`, `mix deps.get`, a `rust-toolchain.toml` pin through rustup. HOME is empty, so each run downloads again; packages the proxy already cached come from its cache.
- The package managers' caches and a pinned toolchain land in HOME, the 1 GiB tmpfs, which counts against the run's memory. A repo whose toolchain and caches outgrow it keeps them in an image extension.
- uv has no mirror setting: `uv sync` rewrites `uv.lock` to the proxy's URLs in the run's own checkout, which is thrown away. Use `uv sync`, not `uv sync --locked` or `--frozen`.
- Downloads share the proxy's 10 GiB cache and its 8 concurrent downloads with the sessions.

**Hosts for the run.** A repo's `verify_allow` lists other hosts the run may reach, such as the CDN a test suite downloads a browser from. It is off by default.

```toml
[repo."/abs/path/to/repo"]
verify = "just check-repo"
verify_allow = ["cdn.example.com"]
```

- The run's network is then `emu-verify-...-vhnet`, and emu's proxy (Squid) joins it beside `emu-goproxy`. The run gets a `dev` session's proxy settings (`HTTPS_PROXY=http://emu-proxy:3129` and the rest, with `NO_PROXY` naming both proxies).
- The proxy serves the verify runs' slice of the `dev` pool on its `dev` listener alone, and no class rule names it. The run's subnet gets those hosts as a session's subnet gets its repo's `allow_dev` ([Hosts for one repo](allowlist.md#hosts-for-one-repo)): from when the network exists until the run ends, applied with `squid -k reconfigure`. So the run reaches the listed hosts and the registry proxy, and nothing else: no host of `allow-dev.txt`, no GitHub unless listed, no key forwarder. A host not listed fails as without the key.
- A listed host is reached under the same rules as any allowlisted host: port 443, by name, never a private address.
- The hosts are part of the run key, and the import summary, `emu review` and `emu review --json` (`hosts`) name them for each run.
- A listed host is one the branch's code can send data to. GitHub, listed, is one it could push to with a token it finds; the run holds none of a session's.

**Where it runs (macOS VM route).** A repo on the macOS VM route runs the same command in a throwaway clone of the newest golden, booted for the run and deleted after it.

- The clone is `vm_dir/verify-PID.bundle`, named after the `emu import` or `emu verify` process. emu stops and deletes it when the run ends, whether the command passed, failed, timed out or could not start. `emu reap` deletes one a killed process left (see [Leftover scratch bundles](../apple.md#leftover-scratch-bundles)).
- It takes one of the two VM slots and counts against `machine_cap` like a session. With both slots in use the run is not run, `verify not run: no VM slot: both macOS VM slots are in use (...)`, naming the holders and the `emu verify` command that runs it again. `emu import` never waits for a slot.
- The VM gets the repo's `mem` and `cpus`, as its sessions do, and emu-vm's 10 GiB free-space floor on `vm_dir`'s volume. The command runs as `agent` in a fresh repository at `~/work/repo` in the guest, with the same script, the same seed and bundle, the same Git LFS objects, and the same `include` paths, `[repo.env]`, `siblings` (at a session's guest paths, `~/work/NAME` beside the repo included) and `base`. There is no `/dev/shm` to size. HOME is the golden's: nothing of a session's `home.tar` goes in, and the workspace store is neither read nor written.
- Its only network is the tunnel's forward of the guest's `127.0.0.1:3131` to emu's registry proxy, with the same registry settings. Nothing listens at the guest's proxy port, and there is no key forwarder and no MCP gateway. Before anything is sent in, a self-check over the guest admin's login confirms that: the guest's pf filter is loaded, direct internet, the host's ssh and DNS and the proxy port fail, and the registry proxy answers. `emu run`'s watch of `vm-pf` and of the tunnel runs too. A run whose confinement is lost is not run.
- With `verify_allow`, the tunnel also forwards the guest's proxy port, `127.0.0.1:3128`, to its VM slot's verify listener (`vm0-verify` at 3170 or `vm1-verify` at 3171), which allows those hosts alone; the slot's entry is set before the tunnel opens and dropped after it closes, as a session's repo hosts are. The self-check then requires a host off the list (`github.com`, or `example.invalid` when `github.com` is listed) to be refused there.
- The time limit (30 minutes, or `verify_timeout`) starts when the command's ssh starts. Cloning, booting, the identity check and sending the inputs in have a separate limit of 15 minutes; a VM that does not come up within it is not run, with the reason. At the time limit emu ends the agent's processes in the guest, as `docker stop` does in a container.
- A run that fails because of emu, before the command (the golden missing, the VM not booting, a failed self-check), is `not run`, with the reason and `emu vm doctor` to try. A failure inside the script (bundle, fetch, checkout, include copy) is `could_not_start`, as in a container.
- The registry proxy sees every VM's tunnel as the host, so a failed dependency fetch is not counted (`fetch_errors` stays 0).

On the Linux VM route a run is the same in a throwaway `vm_dir/linux-verify-PID.bundle` of the Linux golden, with one
difference: the command runs in a container of the golden's copy of the repo's image (the session image, or
its `image` extension), as a session's tool does ([Linux VM route](linux-vm-route.md#linux-vm-route)), so it has the container
route's toolset, PATH and `/dev/shm` (the repo's `shm`).

**How the branch gets there.**

- Once per import (or `emu verify`), and only if a run is needed, the host packs the history of its HEAD and of the policy `base` branch into a temporary directory (`git pack-objects` piped to `git index-pack` in that directory, hooks off). Every run mounts it read-only at `/seed`.
- For each run, the host then runs `git bundle create - refs/agent/<slug>/<branch> ^<HEAD> ^<base>` (hooks and `fsmonitor` off) into the container's stdin. This is a thin bundle of the branch's own commits, so the bytes sent scale with the branch, not the repo. A commit already in the seed, such as a base commit, is not sent.
- The container makes a fresh repository at `/work/repo` with `/seed/objects` as an alternate object store, and fetches the bundle into it. It checks out exactly the imported commit under the branch's name and runs the command there with `bash -c`.
- `git log` works through the seed's history; there is no remote. The command can read the history of the host's HEAD and base branch and the commits of its own branch, and no other imported branch.
- Nothing from the repo runs on the host.

**What it reports.** The import summary, `emu review` and `emu review --json` show the exit status, the duration, whether it timed out, and the last 8 KiB of its output (the text reports show its last 20 lines), sanitized like other agent text.

- A non-zero exit, a timeout or a run that could not start flags the branch (`VERIFY FAILED`, `VERIFY TIMED OUT`, `VERIFY COULD NOT START`).
- A flag never blocks the import and never changes which refs are written.
- A failed or timed-out run during which the registry proxy answered a request with a 5xx (an upstream registry failed, or the proxy was too busy) adds `dependency fetch failed (N upstream errors)` under the flag, and `emu review --json` carries `fetch_errors`. emu counts these from the proxy's own log, by the run's network address, never from the output. The flag stands, but the result is not kept: the next import runs it again. A registry's 404 (no such package) is not counted.

**Classes.** A result is `passed`, `failed`, `timed_out` or `could_not_start`.

- emu's own script reports whether the command started, not anything the command prints or returns. `VerifyScript` moves the container's stdout to its stderr, so everything printed arrives as output. It keeps the original stdout as a status descriptor and writes one line to it after emu's own steps have all succeeded (receive the bundle, fetch it, check out the commit, extract the include copy). It closes the descriptor before the `exec`, so the command can't hold it.
- A run whose container ended without that line is `could_not_start`: docker did not start the container (its own exit 125, a failed `docker run` client), or a step of emu's failed (a bundle that can't be checked out, git's 128).
- The command's output and exit status can't change that class. A command that started and exits 125, 126, 127 or 128 is `failed`.
- A `could_not_start` run flags the branch as a failure does, and says so ("the command never ran, so this is not a test failure"). It shows the output of the steps (git's message, docker's). `emu import` runs it again next time instead of keeping it, and no base is run beside it.
- A command that exits 126 or 127 is `failed`, with a hint: the status usually means a missing program or one that can't execute, but any command can exit with it, and `emu verify` runs it again to check.
- No class removes a flag. The raw output and exit status are stored as they were, `-1` for a client that never ran.

**When it runs.** A result is stored per commit, with the commit's tree, in `$EMU_STATE/verify/<slug>.json` (default `~/.local/state/emu/verify/`).

- Importing a branch whose tip already has a result for the same command reuses it ("kept from an earlier import"), unless its dependency fetches failed.
- So does a tip with the tree of a commit that has one, such as the same change signed again or committed after `emu land --apply`, since the command sees only the checked-out tree. The report says "kept from an earlier import of a commit with the same tree". `emu review` shows it as run `on <commit12> (same tree)`, and `--json` names that commit in the verify object's `from`.
- A moved branch, an earlier "not run" or "could not start", or a changed run key runs again.
- The run key is the `verify` value, the `image` key and the policy inputs above (`include`, `[repo.env]`, `siblings`, `base`, `shm`, `verify_timeout`, `verify_allow`) as the policy states them, and the run's network. The contents of an included path or sibling are not part of it. Rebuilding the image does not change it. A result stored by an emu whose verify had no network runs again once. A repo that sets neither `verify_timeout` nor `verify_allow` keeps its stored results; raising the limit runs a timed-out commit again.
- The file is rewritten at each import to hold only the current branch tips. `emu review` shows a result only for the commit the branch points at, or one with its tree, and the current run key; otherwise it says there is none.
- The base commit's results (below) are kept under the same key.

**Without an import.** `emu verify [--json] [--task NAME] [--branch NAME] [repo]` runs the same command through the same code path: the same `VerifyJob`, so the same `docker run` argv (image, caps, network and hosts, writable copy, 2048 processes, time limit).

- It runs against the commit HEAD points at. With `--branch`, it runs against the imported branch `refs/agent/<slug>/NAME`.
- With `--task NAME` (which needs `--branch`), it runs against the branch imported from that task's workspace, `refs/agent/<task slug>/NAME`. The result is stored under the task's slug, so `emu task result` and `emu review --task` show it.
- Uncommitted changes are not in it.
- It prints the result with all the kept output. It exits 1 when the result flags the commit (the command failed or timed out, or the run could not start), whatever the command's own status was. That status is in the output (`exit N`) and in `--json`. With `--json` it prints one document instead (see [Exit codes](running.md#exit-codes)).
- The result goes to the same `$EMU_STATE/verify/<slug>.json`, marked `"manual": true` (`emu review --json` shows `manual`; the text says `manual run`). It replaces the earlier result for that commit and leaves the other results. An import never reuses it.
- With no `verify` key, or the image extension not built, it stops with `error:` and `try:` lines; on a Linux host so does Docker not running. On the VM routes it does the same when the route is not set up, the VM slots are in use or the VM does not come up: `verify not run: ...` and a `try:` line.

**The base commit.** Next to each result that ran, emu shows the same command's result on the branch's base, so a failure that was already there is not mistaken for a regression: `base 3a06cefbe3dc: exit 1 too (3.2s; information only, the branch stays flagged)`.

- This is information only unless the repo sets `verify_report` (see [Comparing with the base's report](#comparing-with-the-bases-report)). Without it, a branch that fails or times out stays flagged whatever the base did, and a base that fails never turns a failing branch into "not new".
- The base of an imported branch (at import, in `emu review` and with `emu verify --branch`) is its merge base with the host's HEAD when the result was produced.
- The base of `emu verify` on HEAD is HEAD's merge base with the repo's policy `base` branch (a host branch), or, with no `base` key, with `origin/HEAD`. With neither, or when HEAD is already in that branch, the base is "not run" with the reason. A branch with no common history with HEAD has no base either.
- The base runs the same job as the branch (same image, caps, registry proxy only), fetched through the branch's ref, so its history is the same. On the macOS VM route it boots a clone of its own, so a branch with an uncached base takes two VMs in turn.
- It runs once per base commit, command and image. The result is cached in `$EMU_STATE/verify/base/<slug>.json` (the latest 64 runs) and reused by later imports, `emu verify` and other branches on the same base. A changed `verify` command or `image` key runs it again; a rebuilt image does not. A base that did not run, or whose dependency fetches failed, is not cached.
- The text reports show the base's exit status and duration. `emu review --json` carries its output too (`verify.base`).
- Beside a flagged branch, `emu task ls`, `emu task status`, `emu task result` (and `task_list`, `task_status`, `task_result`), the `state:` line of `emu review`, the branch listing of `emu ls` and the land window show the base's result: `verify flagged (base fails too)`, `flagged (base passed)`, `flagged (base timed out)`, `flagged (base could not start)` or `flagged (base not run)`. The JSON carries it as `verify_base` (the base's `verify.state`) beside the branch's `verify` (`verify_result` in `emu task result` and `emu review --json`), and the last lines of the branch's output as `verify_tail` (at most 5, blank lines left out, session text). The branch stays flagged either way: two failures that exit alike can be one environment failure the base shares and one the branch's own.

**A series' combined tree.** `emu land` with several `--branch` runs the command once more before its window opens, on the tree the whole series leaves ([Landing a commit](landing.md#landing-a-commit)).

- It is the job an import runs (same image, caps, policy inputs, registry proxy only, time limit and run key), on the backend `emu verify` uses for the repo. It runs on a stand-in commit for the last merge, which has that tree. The run is sent the series' commits as a bundle made in a throwaway repo under emu's temp directory, which borrows the repo's objects and holds `refs/emu/verify/<stand-in>` naming that commit while the run reads it. emu deletes the throwaway repo when the run ends. A killed `emu land` leaves that repo in the temp directory (`verify-repo-<pid>.*`, removed by the next `emu run` or `emu import` once the process is gone) and nothing in the repo's refs.
- Its base is the checked-out branch's tip, run and cached like any base (`$EMU_STATE/verify/base/<slug>.json`), so it runs once for every series on that tip.
- The result is kept in `$EMU_STATE/verify/combined/<slug>.json` (the latest 64) by tree and run key. A series that leaves a tree verified before, under the same run key, reuses it without a run. A run that did not happen, could not start or whose dependency fetches failed is not kept.
- With no `verify` key the window shows `not run`, and no backend is asked.

**When it does not run**, the report says so and why, and import never says it is running it. This happens with no `verify` key, or with the image not built (`emu build refresh`, `emu build NAME`), and on a Linux host with Docker not running. On the VM routes (macOS) it happens when the route is not set up, the VM slots are in use, or the VM does not come up. The import asks the backend it exported from.

A SIGINT, SIGTERM or SIGHUP during an import's verify run stops the run. That branch and every one still to run are `not run` because the import was interrupted, the import finishes with exit status 0, and the next import runs them.

**Comparing with the base's failures**: see [Comparing with the base's report](#comparing-with-the-bases-report), the only way a verify flag goes away.

**Limits.**

- The container reaches only the registry proxy, and the `verify_allow` hosts when set, and has a fresh HOME with nothing of the session's. What those do not serve must be in the image (an image extension) or vendored: git dependencies (mix `github:` and `git:` deps, Cargo git sources, npm git URLs), Go modules `proxy.golang.org` lacks (`GOPROXY`'s `direct` needs GitHub), private registries and private Hex organizations, and any other download (a Playwright browser, a build script's fetch) whose host is not listed.
- A registry outage fails the run (named as above). Branch code can encode data in the package names it asks for, which reach the upstream registries; a `dev` session can do the same, and the run holds nothing a session of the repo does not.
- The command runs agent-written files: a branch can change the scripts it calls. The import lists such changes under `REVIEW BEFORE BUILDING`.
- A docker failure to start the container (exit 125) shows as `could not start`, with the client's message in the output. On the macOS VM route an ssh that cannot reach the guest (exit 255) before the command starts does the same.
- On the macOS VM route SwiftPM, CocoaPods and Carthage fetch their dependencies from git hosts, which the run can't reach unless `verify_allow` lists them. A package with dependencies must vendor them or keep them in the checkout through `include`. A cold Xcode build counts against the time limit; the boot does not.
- The integration test `TestContainerVerifyReachesOnlyTheRegistryProxy` (`go test -tags integration ./internal/driver/docker`) covers the run's network (the registry proxy answers; a direct connection, the egress proxy, GitHub and DNS for an outside name do not) and the flag. `TestContainerVerifyReachesItsAllowedHosts` covers `verify_allow`: the listed host answers through the proxy, GitHub and a direct connection do not, and the report names the host.

**In the session.** When the repo sets `verify`, the session has `$EMU_CONTEXT/emu-verify` (`/emu-context/emu-verify`, or `/private/var/emu-context/emu-verify` on the macOS VM route), read-only and executable. Run it inside the repo's work tree.

- It takes no arguments and runs the command written beside it, never one named in the environment or the repo.
- It fetches HEAD into a clean clone beside the repo (`.emu-verify-repo` on the work volume, not `/tmp`), adds the policy `base` as `origin/<base>`, and copies the `include` paths from the working copy. It runs the command with `bash -c`, an empty scratch HOME and `EMU_VERIFY=1`, under the session's own caps, in a process group of its own.
- It stops the command at the import run's time limit (30 minutes, or `verify_timeout`, staged beside it as `verify-timeout`): `SIGTERM` to the command's process group, `SIGKILL` ten seconds later. Whatever the command leaves running in its group is ended when it ends.
- It removes the clone and the HOME when it ends. It allows one run at a time (a lock names the holder).
- Uncommitted changes are not in it.
- Unlike import's run, the session's network stays reachable, the include paths are the session's copies, and nothing is stored or reviewed.
- Its status is the command's. 124 means it was stopped at the time limit, 125 that it could not start the command (no verify command or time limit, not in a repo, another run holds the lock, a clone step failed), and 2 is a usage error.
- In-session checks are feedback; `emu import`'s run is the gate.

Design: D-118, D-145, D-148, D-181, D-186, D-188, D-191, D-413, D-530, D-531, D-532 ([DECISIONS.md](../../DECISIONS.md)).

## Comparing with the base's report

A repo whose base already fails some tests (missing tools, an environment the image lacks) can set `verify_report` next to `verify`:

```toml
[repo."/abs/path/to/repo"]
verify = "just test"
verify_report = "junit:build/junit.xml"
```

- **The key** is `FORMAT:PATH`: the test report the command writes. PATH is relative to the checkout's root (`/work/repo`) and names a file inside the checkout (no `..`, not absolute). `junit` is the only format. Only this configured format is parsed, never anything else the command prints.
- **Xcode's results.** `xcodebuild test` writes an `.xcresult` bundle, which emu does not parse. The command converts it to JUnit itself, for example with a repo script built on `xcrun xcresulttool`: `verify = "xcodebuild test -scheme App -resultBundlePath build/r.xcresult; s=$?; scripts/xcresult-junit build/r.xcresult > build/junit.xml; exit $s"`. `swift test --xunit-output build/junit.xml` writes a JUnit-style file directly. Keep the command's own exit status, as here, so the conversion can't turn a failure into a pass.
- **Getting the file out.** The container's stdout is the status channel (see Classes above).
  - With a report named, `VerifyScript` runs the command as a child with the channel closed, instead of `exec`ing it.
  - After the command exits, the script writes a marker line and the first 4 MiB + 1 byte of the file to the channel, when it is a regular file (not a symlink).
  - Nothing the command prints can stand in for a file it did not write; the file itself is the command's own content.
  - A report over 4 MiB, over 20000 tests, with a test name over 512 bytes, or that is not valid JUnit XML is refused, never partly read.
  - The exit status is the command's.
- **What it shows.** For a run that finished, emu compares it with the base's run (cached beside the base result in `$EMU_STATE/verify/base/`; `verify_report` is part of the run key). The import summary, `emu review` and `emu verify` list:
  - the failures that are new, fixed and unchanged;
  - the base's failing tests that disappeared (not in the branch's report, or skipped there).

  Each list shows its first 20 names. `--json` carries all of them under `verify.baseline` (`format`, `compared`, `reason`, `regressed`, `new`, `fixed`, `unchanged`, `disappeared`, `branch_tests`, `base_tests`, `untrusted`), while `verify.state` stays the command's own class (`failed`, `passed`, ...).
- **What it decides.**
  - A failing branch whose comparison was made, and shows no new failure and no disappeared failing test, is not flagged (`failed with exit 1, not flagged`). This is the only way a verify flag goes away, and `emu verify` then exits 0.
  - A branch that exited 0 is flagged (`VERIFY FLAGGED`) when the comparison shows a new failure or a failing test of the base gone. Deleting or skipping a failing test does not read as no new failures.
  - A renamed failing test reads as one new failure and one disappeared test, so it flags.
- **When there is no comparison**, both exit statuses are shown and a failing branch stays flagged. The line says why (`baseline: no comparison with the base: ...`). This is the case:
  - without `verify_report`;
  - when either report is missing, over the limits, malformed or lists no tests;
  - when the command exited non-zero but its report lists no failing test;
  - when the base did not run, could not start or timed out.

  A run that timed out or could not start is flagged whatever its report says.
- **The names are the session's text.** They are sanitized to one line each. In the text reports, when stdout is not a terminal, they sit between `BEGIN/END SESSION-AUTHORED VERIFY REPORT` lines, marked untrusted. `--json` marks them `"untrusted": true`.
- **Limits.**
  - The report is written by the command, which runs the branch's files. A branch can write a report that lists only the base's failures; the comparison is as honest as the test code.
  - Test identity is class and name.
  - A flag removed here is still the owner's to read: `emu review` shows the lists, and the import still lists changes to scripts for review.
  - The in-session `emu-verify` does not compare.

Design: D-056, D-148 ([DECISIONS.md](../../DECISIONS.md)).
