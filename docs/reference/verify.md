# Verify: checking imported branches

A repo's `verify` key has `emu import` run the repo's own checks against each imported branch, and `verify_report`
compares the result with the base's report.

Contents:

- [Finding a command (`emu verify --suggest`)](#finding-a-command-emu-verify---suggest)
- [Verifying imported branches](#verifying-imported-branches)
- [Comparing with the base's report](#comparing-with-the-bases-report)

## Finding a command (`emu verify --suggest`)

`emu verify --suggest [repo]` proposes a `verify` command from the repo's `justfile`:

```text
[repo."/abs/path/to/repo"]
verify = "just check"
```

- It takes the `check` recipe, or `test` when there is no `check`. A recipe with a required parameter does not count.
- It reads the `justfile` of the commit `HEAD` points at. It does not follow `import` or `mod`, and does not read CI
  workflows.
- The lines go to stdout. Stderr says which recipe they come from and where in `policy.toml` they go.
- emu runs nothing from the repo and writes nothing. A session can edit the `justfile`, so read the recipe before you
  paste the lines.
- With no `justfile` or no such recipe, it prints an error and exits 1.

The run happens in the session image or VM, so `just` and what the recipe calls must be there.

## Verifying imported branches

A repo's `verify` policy key names a command that `emu import` runs against each imported branch after it has written the refs. Use it for checks that execute the repo's own code, such as a gate or a lint run:

```toml
[repo."/abs/path/to/repo"]
verify = "just check-repo"
```

**Where it runs (container route).** A container from the repo's session image: `emu-NAME:latest` when the repo's `image` or `apt` key is set, else the base image.

- `docker run --rm` with the export container's hardening (`--cap-drop ALL`, `no-new-privileges`, read-only root, `--user 1000:1000`), on a network of its own.
- `--cpus`, `--memory` and `--shm-size` come from the repo's `cpus`, `mem` and `shm`, as for its sessions (no flags). The run is pinned to a CPU set as a session is ([Session environment and resources](environment.md#session-environment-and-resources)).
- `--pids-limit 2048`, and a time limit of 30 minutes or the repo's `verify_timeout` (`5m` to `4h`).
- The container carries the `emu.deadline` label, so `emu reap` stops it if `emu import` is gone.
- There are no provider keys, and none of a session's volumes. `/work` and HOME are new anonymous volumes, removed with the container.
- Those volumes have no size limit. emu kills the run when free space on Docker's disk drops below the repo's `min_free` (10 GiB when unset), as it does a session, and reports it as not run. `emu reap` enforces the floor if `emu import` is gone.
- emu starts the proxy first. When it can't (or refuses to restart it while sessions are live), there is no run and the report says why.
- No host path is mounted except, read-only:
  - `/seed`: a temporary directory holding one pack of HEAD's and the base branch's history with its tags and [submodules](session-contents.md#submodules-in-a-session), made once per import;
  - `/in`: a temporary directory with the include tar and the host's Git LFS objects of the commit's tree, copied and checked as a seed copies them ([Git LFS in a session](workspaces.md#git-lfs-in-a-session)) and installed before the checkout;
  - each sibling's staged copy.

**What it gets from policy.** The run gets what a session of the repo gets from the host's policy and files, never from the branch:

- the repo's `include` paths, copied over the checkout from the host repo, so a gitignored `vendor/` is there;
- its `[repo.env]` table, as environment variables;
- its `siblings`, read-only, at the same container paths;
- its `base` branch as `refs/remotes/origin/<base>`, set to the host branch's commit, so `git log origin/main..HEAD` works;
- its `shm` as `--shm-size` (1 GiB when unset; Docker's 64 MiB breaks Chromium).

An include path or sibling the host refuses (missing, or holding credentials) means no run, with the reason. The command is a host-authored `bash -c` line, so a repo whose image holds its environment links it in the command: `verify = "ln -s /opt/venv .venv && just check"`.

**Its network** (on the macOS VM route, see below). The run's only network is one emu makes for it, `emu-verify-...-vnet`, whose only other member is `emu-goproxy`, the read-only registry proxy. There is no web proxy and no key forwarder on it, and the proxy refuses the run its [GitHub route](allowlist.md#github).

- It is internal, takes a /28 from a slice of the `dev` pool that no session uses, and carries the run's `emu.deadline` label. emu removes it when the run ends, and `emu reap` removes one a killed import left.
- The run gets a `dev` session's registry settings (see [npm, PyPI and crates.io](allowlist.md#npm-pypi-and-cratesio), [Maven, RubyGems and NuGet](allowlist.md#maven-rubygems-and-nuget) and [Go modules](allowlist.md#go-modules)), plus `RUSTUP_DIST_SERVER=http://emu-goproxy:3150/rustup`. cargo uses the image's source replacement. `[repo.env]` overrides any of them.
- So the command installs from the committed lockfile: `npm ci`, `pnpm install --frozen-lockfile`, `cargo build --locked`, `mix deps.get`, a `rust-toolchain.toml` pin through rustup. With the `java`, `ruby` or `dotnet` image extension also `mvn verify`, `gradle check`, `bundle install && bundle exec rake` and `dotnet test`. HOME has no caches, so each run downloads again, from the proxy's cache where it can.
- Package caches and a pinned toolchain land in HOME. They take space on Docker's disk and do not count against the run's memory.
- uv has no mirror setting: `uv sync` rewrites `uv.lock` to the proxy's URLs in the run's throwaway checkout. Use `uv sync`, not `uv sync --locked` or `--frozen`.
- Downloads share the proxy's 10 GiB cache and 8 concurrent downloads with the sessions.

**Hosts for the run.** A repo's `verify_allow` lists other hosts the run may reach, such as the CDN a test suite downloads a browser from. It is off by default.

```toml
[repo."/abs/path/to/repo"]
verify = "just check-repo"
verify_allow = ["cdn.example.com"]
```

- The run's network is then `emu-verify-...-vhnet`, and emu's proxy (Squid) joins it beside `emu-goproxy`. The run gets a `dev` session's proxy settings (`HTTPS_PROXY=http://emu-proxy:3129` and the rest, with `NO_PROXY` naming both proxies).
- The proxy serves the verify runs' slice of the `dev` pool on its `dev` listener alone, and no class rule names it. The run's subnet gets those hosts as a session's subnet gets its repo's `allow_dev` ([Hosts for one repo](allowlist.md#hosts-for-one-repo)): from when the network exists until the run ends, applied with `squid -k reconfigure`. So the run reaches only the listed hosts and the registry proxy: no host of `allow-dev.txt`, no GitHub unless listed, no key forwarder.
- A listed host follows the rules of any allowlisted host: port 443, by name, never a private address.
- The hosts are part of the run key, and the import summary, `emu review` and `emu review --json` (`hosts`) name them.
- A listed host is one the branch's code can send data to. If you list GitHub, the code could push to it with a token it finds. The run holds none of a session's tokens.

**Where it runs (macOS VM route).** The same command runs in a throwaway clone of the newest golden, booted for the run.

- The clone is `vm_dir/verify-PID.bundle`, named after the `emu import` or `emu verify` process. emu stops and deletes it however the run ends. `emu reap` deletes one a killed process left (see [Leftover scratch bundles](../apple.md#leftover-scratch-bundles)).
- It takes one of the two VM slots. With both in use it is not run: `verify not run: no VM slot: both macOS VM slots are in use (...)`, naming the holders and the `emu verify` command that runs it again. It is not run either while the host's [memory pressure](linux-vm-route.md#memory-pressure) is critical. `emu import` never waits for a slot.
- The VM gets the repo's `mem` and `cpus`.
- The repo's `min_free` (10 GiB when unset) is the run's free-space floor. Below it on `vm_dir`'s or the state directory's volume, the run is not started. emu-vm stops a VM that takes `vm_dir`'s volume below it, and the run is reported as not run.
- The command runs as `agent` in a fresh repository at `~/work/repo` in the guest, with the same script, seed, bundle, Git LFS objects and policy inputs (`siblings` at a session's guest paths, `~/work/NAME` beside the repo included). There is no `/dev/shm` to size. HOME is the golden's: nothing of a session's `home.tar` goes in, and the workspace store is neither read nor written.
- Its only network is the tunnel's forward of the guest's `127.0.0.1:3131` to emu's registry proxy, with the same registry settings. Nothing listens at the guest's proxy port, and there is no key forwarder and no MCP gateway.
- Before anything is sent in, a self-check over the guest admin's login confirms that the guest's pf filter is loaded, direct internet, the host's ssh and DNS and the proxy port fail, and the registry proxy answers. `emu run`'s watch of `vm-pf` and of the tunnel runs too. A run whose confinement is lost is not run.
- With `verify_allow`, the tunnel also forwards the guest's proxy port, `127.0.0.1:3128`, to its VM slot's verify listener (`vm0-verify` at 3170 or `vm1-verify` at 3171), which allows those hosts alone. The slot's entry is set before the tunnel opens and dropped after it closes. The self-check then requires a host off the list (`github.com`, or `example.invalid` when `github.com` is listed) to be refused there.
- The time limit starts when the command's ssh starts. Cloning, booting, the identity check and sending the inputs have a separate limit of 15 minutes. A VM not up within it is not run, with the reason. At the time limit emu ends the agent's processes in the guest.
- A run that fails because of emu before the command (golden missing, VM not booting, failed self-check) is `not run`, with the reason and `emu vm doctor` to try. A failure inside the script (bundle, fetch, checkout, include copy) is `could_not_start`.
- The registry proxy sees every VM's tunnel as the host, so a failed dependency fetch is not counted (`fetch_errors` stays 0).

On the Linux VM route a run is the same in a throwaway `vm_dir/linux-verify-PID.bundle` of the Linux golden, with one
difference: the command runs in a container of the golden's copy of the repo's image (the session image, or
its `image` extension), as a session's tool does ([Linux VM route](linux-vm-route.md#linux-vm-route)), so it has the container
route's toolset, PATH and `/dev/shm` (the repo's `shm`).

**How the branch gets there.**

- Once per import (or `emu verify`), if a run is needed, the host packs the history of its HEAD and of the policy `base` branch into a temporary directory (hooks off).
- For each run, the host runs `git bundle create - refs/agent/<slug>/<branch> ^<HEAD> ^<base>` (hooks and `fsmonitor` off) into the container's stdin: a thin bundle of the branch's own commits.
- The container makes a fresh repository at `/work/repo` with `/seed/objects` as an alternate object store, fetches the bundle, checks out exactly the imported commit under the branch's name and runs the command there with `bash -c`.
- `git log` works through the seed's history, and `git describe` finds the host's tags on it. There is no remote. A new tag on the host does not make a kept result run again. The command can read the history of the host's HEAD and base branch and its own branch's commits, and no other imported branch.
- Nothing from the repo runs on the host.

**What it reports.** The import summary, `emu review` and `emu review --json` show the exit status, the duration, whether it timed out, and the last 8 KiB of output (text reports show its last 20 lines), sanitized.

- A non-zero exit, a timeout or a run that could not start flags the branch (`VERIFY FAILED`, `VERIFY TIMED OUT`, `VERIFY COULD NOT START`).
- A flag never blocks the import and never changes which refs are written.
- A failed or timed-out run during which the registry proxy answered a request with a 5xx (upstream failed, or the proxy was too busy) adds `dependency fetch failed (N upstream errors)` under the flag, and JSON carries `fetch_errors`. emu counts these from the proxy's own log, by the run's network address, never from the output. The flag stands, and the next import runs it again instead of reusing the result. A registry's 404 is not counted.

**Classes.** A result is `passed`, `failed`, `timed_out` or `could_not_start`.

- emu's own script reports whether the command started. It sends the command's output to stderr and keeps stdout as a status channel. It writes one line there after emu's steps (receive the bundle, fetch, check out, extract the include copy) succeed, and closes it before running the command.
- A run whose container ended without that line is `could_not_start`: docker did not start the container (exit 125, a failed `docker run` client), or a step of emu's failed (git's 128). On the macOS VM route an ssh that cannot reach the guest (exit 255) before the command starts does the same.
- The command's output and exit status can't change that class. A started command that exits 125, 126, 127 or 128 is `failed`.
- A `could_not_start` run flags the branch and says "the command never ran, so this is not a test failure". It shows the steps' output. The next import runs it again, and no base is run beside it.
- A command that exits 126 or 127 is `failed`, with a hint that the status usually means a missing program or one that can't execute; `emu verify` runs it again to check.
- No class removes a flag. The raw output and exit status are stored as they were, `-1` for a client that never ran.

**When it runs.** A result is stored per commit, with the commit's tree, in `$EMU_STATE/verify/<slug>.json` (default `~/.local/state/emu/verify/`).

- A tip that already has a result for the same run key reuses it ("kept from an earlier import"), unless its dependency fetches failed.
- So does a tip with the tree of a commit that has one, such as the same change signed again or committed after `emu land --apply`. The report says "kept from an earlier import of a commit with the same tree". `emu review` shows it as run `on <commit12> (same tree)`, and JSON names that commit in the verify object's `from`.
- A moved branch, an earlier "not run" or "could not start", or a changed run key runs again.
- An import that cannot run verify keeps the earlier result that ran for the same commit and run key, with its flag. The report shows that result and why this import could not run verify.
- The run key is the `verify` value, the `image` or `apt` key, the policy inputs above (`include`, `[repo.env]`, `siblings`, `base`, `shm`, `verify_timeout`, `verify_allow`) as the policy states them, and the run's network. The contents of an included path or sibling are not part of it. Rebuilding the image does not change it. Raising the time limit runs a timed-out commit again. A result stored by an emu whose verify had no network runs again once. A repo that sets neither `verify_timeout` nor `verify_allow` keeps its stored results. A branch or base result whose report was refused for a test name over 512 bytes runs again once.
- Each import rewrites the file to hold only the current branch tips. `emu review` shows a result only for the branch's current commit, or one with its tree, under the current run key. Otherwise it says there is none.
- The base commit's results are kept under the same key.

**Without an import.** `emu verify [--json] [--workspace NAME | --task NAME] [--branch NAME] [repo]` runs the same job (same image, caps, network and hosts, time limit).

- It runs against the commit HEAD points at, or with `--branch` the imported branch `refs/agent/<slug>/NAME`. Uncommitted changes are not in it.
- `--workspace NAME` (which needs `--branch`) runs against the branch of that [named workspace](workspaces.md#named-workspaces), and stores the result with it.
- `--task NAME` (which needs `--branch`) runs against `refs/agent/<task slug>/NAME`. The result is stored under the task's slug, so `emu task result` and `emu review --task` show it.
- It prints the result with all kept output. It exits 1 when the result flags the commit, whatever the command's own status was (`exit N` in the output and JSON). With `--json` it prints one document instead (see [Exit codes](running.md#exit-codes)).
- The result goes to the same file, marked `"manual": true` (`emu review` says `manual run`). It replaces the earlier result for that commit only. An import never reuses it in place of a run.
- With no `verify` key, or the image extension not built, it stops with `error:` and `try:` lines. On a Linux host, so does Docker not running. On the VM routes, so does a route not set up, slots in use or a VM that does not come up: `verify not run: ...` and a `try:` line.

**The base commit.** Next to each result that ran, emu shows the same command's result on the branch's base, so an existing failure is not mistaken for a regression: `base 3a06cefbe3dc: exit 1 too (3.2s; information only, the branch stays flagged)`.

- It is information only unless the repo sets `verify_report` ([Comparing with the base's report](#comparing-with-the-bases-report)). Without it, a branch that fails or times out stays flagged whatever the base did, and a failing base never turns a failing branch into "not new": two failures that exit alike can be one environment failure the base shares and one the branch's own.
- The base of an imported branch (at import, in `emu review` and with `emu verify --branch`) is its merge base with the host's HEAD when the result was produced.
- The base of `emu verify` on HEAD is HEAD's merge base with the repo's policy `base` branch or, with no `base` key, with `origin/HEAD`. With neither, when HEAD is already in that branch, or with no common history, the base is "not run" with the reason.
- The base runs the same job as the branch, fetched through the branch's ref, so its history is the same. On the macOS VM route it boots a clone of its own, so a branch with an uncached base takes two VMs in turn.
- It runs once per base commit, command and image, cached in `$EMU_STATE/verify/base/<slug>.json` (the latest 64 runs) and reused by later imports, `emu verify` and other branches on that base. A changed `verify` command or `image` key runs it again; a rebuilt image does not. A base that did not run, or whose dependency fetches failed, is not cached.
- Text reports show the base's exit status and duration. `emu review --json` carries its output too (`verify.base`).
- Beside a flagged branch, `emu task ls`, `status` and `result` (and `task_list`, `task_status`, `task_result`), `emu review`'s `state:` line, `emu ls` and the land window show `flagged (base fails too)`, `(base passed)`, `(base timed out)`, `(base could not start)` or `(base not run)`. JSON carries `verify_base` (the base's `verify.state`) beside the branch's `verify` (`verify_result` in `emu task result` and `emu review --json`), and `verify_tail` (the last lines of the branch's output, at most 5, blank lines left out, session text).

**Sending a failure back.** emu can hand a flagged branch back to the agent that wrote it.

- For a task, the policy key `task_verify_retries` has the runner resume the conversation by itself ([Sending a failed verify back](delegated-tasks.md#sending-a-failed-verify-back)).
- For your own sessions, `emu import` prints an `emu run` command under `to send the failure back to the agent:`. It resumes the latest conversation of the tool the repo ran last (claude, codex or omp), names the command and its exit status, and points the agent at `emu-verify` for the output. emu starts nothing itself.
- Neither happens when the command could not start or a dependency fetch failed.
- Neither happens for a snapshot of uncommitted or stashed changes: `emu-wip-export`, `emu-wip-worktree/*` and `emu-stash/*`.

**A series' combined tree.** `emu land` with several `--branch` runs `verify` once more on the tree the whole series leaves ([Landing a commit](landing.md#landing-a-commit)).

**When it does not run**, the report says so and why, and import never says it is running it: no `verify` key; image not built (`emu build refresh`, `emu build NAME`); on a Linux host, Docker not running; on the VM routes, route not set up, VM slots in use or VM not coming up. The import asks the backend it exported from.

A SIGINT, SIGTERM or SIGHUP during an import's verify run stops it. That branch and every one still to run are `not run` because the import was interrupted, the import exits 0, and the next import runs them. One with an earlier result that ran keeps that result.

**Comparing with the base's failures**: see [Comparing with the base's report](#comparing-with-the-bases-report), the only way a verify flag goes away.

**Limits.**

- What the registry proxy and `verify_allow` hosts do not serve must be in the image (an image extension) or vendored: git dependencies (mix `github:` and `git:` deps, Cargo git sources, npm git URLs), Go modules `proxy.golang.org` lacks (`GOPROXY`'s `direct` needs GitHub), private registries and private Hex organizations, and any other download (a Playwright browser, a build script's fetch) whose host is not listed.
- A registry outage fails the run. Branch code can encode data in the package names it asks for, which reach the upstream registries. A `dev` session can do the same, and the run holds nothing a session of the repo does not.
- The command runs agent-written files: a branch can change the scripts it calls. The import lists such changes under `REVIEW BEFORE BUILDING`.
- On the macOS VM route SwiftPM, CocoaPods and Carthage fetch their dependencies from git hosts, which the run can't reach unless `verify_allow` lists them. A package with dependencies must vendor them or keep them in the checkout through `include`. A cold Xcode build counts against the time limit, and the boot does not.

**In the session.** When the repo sets `verify`, the session has `$EMU_CONTEXT/emu-verify` (`/emu-context/emu-verify`, or `/private/var/emu-context/emu-verify` on the macOS VM route), read-only and executable. Run it inside the repo's work tree.

- It takes no arguments and runs the command written beside it, never one named in the environment or the repo.
- It fetches HEAD into a clean clone beside the repo (`.emu-verify-repo` on the work volume, not `/tmp`), adds the policy `base` as `origin/<base>` and the seeded submodules, and copies the `include` paths from the working copy. Uncommitted changes are not in it.
- It runs the command with `bash -c`, an empty scratch HOME and `EMU_VERIFY=1`, under the session's own caps, in a process group of its own.
- The command starts with the import run's registry settings, `RUSTUP_DIST_SERVER` included, and with no web proxy and none of the session's git and [GitHub](allowlist.md#github) settings. So a fetch from GitHub or another host outside the registries fails here as it does at import. `[repo.env]` overrides the registry settings, as at import.
- With `verify_allow`, the command keeps the session's web proxy.
- In an `llm` session without the repo's `llm_registry` it says before the command that the command cannot install dependencies.
- At the import run's time limit (staged beside it as `verify-timeout`) it sends `SIGTERM` to the group, and `SIGKILL` ten seconds later. Whatever is left in the group is ended when the command ends.
- It removes the clone and HOME when it ends. It allows one run at a time (a lock names the holder).
- These differences from import's run remain:
  - The session's network stays reachable. A process can set the web proxy again and reach the session's hosts. On the macOS VM route every `zsh` the command starts sets it, from `/etc/zshenv`.
  - With `verify_allow`, the command reaches every host the session reaches. Import's run reaches the listed hosts only.
  - An `llm` session reaches the registry proxy only with [`llm_registry`](allowlist.md#registries-for-llm-sessions), and no `verify_allow` host its own allowlist lacks. Import's run reaches both.
  - `GOPROXY` has no `direct`. With GitHub in `verify_allow`, a fetch from it fails here in a session whose own list lacks it, and can pass at import.
  - The session's other variables stay set, such as `CARGO_BUILD_JOBS`.
  - With `docker` and no `verify_docker`, the command reaches the session's Docker engine.
  - With declared [services](linux-vm-route.md#services-a-repo-declares) it reaches those of the session, with the data the
    agent left in them.
  - On the macOS VM route HOME is empty. Import's run has the golden's HOME.
  - The include paths are the session's copies, and nothing is stored or reviewed.
- Its status is the command's. 124: stopped at the time limit. 125: it could not start the command (no verify command, time limit or environment file, outside a repo, another run holds the lock, a clone step failed). 2: usage error.
- In-session checks are feedback. `emu import`'s run is the gate.

## Comparing with the base's report

A repo whose base already fails some tests (missing tools, an environment the image lacks) can set `verify_report` next to `verify`:

```toml
[repo."/abs/path/to/repo"]
verify = "just test"
verify_report = "junit:build/junit.xml"
```

- **The key** is `FORMAT:PATH`: the test report the command writes. PATH is relative to the checkout's root (`/work/repo`) and names a file inside it (a relative path with no `..`). `junit` is the only format. Nothing else the command prints is parsed.
- **Xcode's results.** emu does not parse the `.xcresult` bundle `xcodebuild test` writes. The command converts it to JUnit, for example with a repo script built on `xcrun xcresulttool`: `verify = "xcodebuild test -scheme App -resultBundlePath build/r.xcresult; s=$?; scripts/xcresult-junit build/r.xcresult > build/junit.xml; exit $s"`. `swift test --xunit-output build/junit.xml` writes a JUnit-style file directly. Keep the command's own exit status, as here, so the conversion can't turn a failure into a pass.
- **Getting the file out.** With a report named, emu runs the command as a child with the status channel closed. After it exits, emu's script writes a marker line and the first 4 MiB + 1 byte of the file to the channel, when it is a regular file (not a symlink). Nothing the command prints can stand in for a file it did not write. The file's content is the command's own.
  - A report over 4 MiB, over 20000 tests, or that is not valid JUnit XML is refused, never partly read.
  - A test identity (class and name) over 512 bytes is shortened to its start and a hash of the whole identity, so the report still compares and long names stay separate tests.
  - The exit status is the command's.
- **What it shows.** For a finished run, emu compares it with the base's run (cached beside the base result in `$EMU_STATE/verify/base/`; `verify_report` is part of the run key). The import summary, `emu review` and `emu verify` list:
  - the failures that are new, fixed and unchanged;
  - the base's failing tests that disappeared (not in the branch's report, or skipped there).

  Each list shows its first 20 names. `--json` carries all under `verify.baseline` (`format`, `compared`, `reason`, `regressed`, `new`, `fixed`, `unchanged`, `disappeared`, `branch_tests`, `base_tests`, `untrusted`), while `verify.state` stays the command's own class.
- **What it decides.**
  - A failing branch whose comparison was made, and shows no new failure and no disappeared failing test, is not flagged (`failed with exit 1, not flagged`). This is the only way a verify flag goes away, and `emu verify` then exits 0.
  - Every step that can fail the command must write a testcase to the report (see Limits below).
  - A branch that exited 0 is flagged (`VERIFY FLAGGED`) when the comparison shows a new failure or a failing test of the base gone, so deleting or skipping a failing test does not read as no new failures.
  - A renamed failing test reads as one new failure and one disappeared test, so it flags.
- **When there is no comparison**, both exit statuses are shown, a failing branch stays flagged and the line says why (`baseline: no comparison with the base: ...`):
  - without `verify_report`;
  - when either report is missing, over the limits, malformed or lists no tests;
  - when the command exited non-zero but its report lists no failing test;
  - when the base did not run, could not start or timed out.

  A run that timed out or could not start is flagged whatever its report says.
- **The names are the session's text.** They are sanitized to one line each. In text reports, when stdout is not a terminal, they sit between `BEGIN/END SESSION-AUTHORED VERIFY REPORT` lines, marked untrusted. `--json` marks them `"untrusted": true`.
- **Limits.**
  - The report is written by the command, which runs the branch's files. A branch can write a report that lists only the base's failures. The comparison is as honest as the test code.
  - Test identity is class and name.
  - Every step that can fail the command must write a testcase to the report. When another step's test fails, the comparison ignores the exit status, so a later step with no testcase of its own can fail without flagging a branch whose base fails a test too.
  - A removed flag is still yours to read: `emu review` shows the lists, and the import still lists changes to scripts for review.
  - The in-session `emu-verify` does not compare.

**A wrapper for two steps.** Set `verify = "sh scripts/verify.sh"` and `verify_report = "junit:build/junit.xml"`.
The test command writes the file with `</testsuites>` as its last line.
The wrapper runs every step, since a step it stops before is not in the report.

```sh
#!/bin/sh
# scripts/verify.sh: run the tests, then lint, and record lint as a testcase of build/junit.xml.
just test
tests=$?
just lint
lint=$?
report=build/junit.xml
if [ "$lint" -eq 0 ]; then
  lint_case='  <testcase classname="lint" name="lint"/>'
else
  lint_case="  <testcase classname=\"lint\" name=\"lint\"><failure message=\"exit $lint\"/></testcase>"
fi
sed '$d' "$report" > "$report.tmp" && printf '%s\n</testsuites>\n' "$lint_case" >> "$report.tmp" && mv "$report.tmp" "$report"
[ "$tests" -eq 0 ] && [ "$lint" -eq 0 ]
```
