# Matching the host's agent CLI versions

`emu run` runs the agent CLIs (claude, codex, gemini, omp) at the versions `image/clis` pins
([Updating pins](pins.md)). `emu lead` runs the host's own CLI, which is often newer. When the two differ, `emu run`
offers to match the host's version for this host (DECISIONS D-556). This page covers what it asks, what a match
builds, and how to undo one.

Contents:

- [What emu run asks](#what-emu-run-asks)
- [What a match builds](#what-a-match-builds)
- [When a match is refused](#when-a-match-is-refused)
- [Other routes and stale artifacts](#other-routes-and-stale-artifacts)
- [Undoing a match (emu pins reset)](#undoing-a-match-emu-pins-reset)
- [After an emu upgrade](#after-an-emu-upgrade)
- [Where the override is kept](#where-the-override-is-kept)

## What emu run asks

Before a session of claude, codex, gemini or omp starts, `emu run` reads `<tool> --version` from the binary on your
`PATH`. It compares that version with the one the session would run: the pin, your override, or on the macOS VM route
the version the golden records. When they differ and a terminal is attached, it asks:

```text
claude version mismatch

  This host:     2.1.352  (/usr/local/bin/claude)
  This session:  2.1.334  (pinned and tested by emu)

  1) Use 2.1.334 (default)
  2) Use 2.1.334 and don't ask again about 2.1.352
  3) Use 2.1.352 (not tested by emu). First rebuilds
     the container image: a few minutes.

Choose [1/2/3]:
```

- **1** runs the session on the version shown.
- **2** keeps the version and records your answer for that tool and host version. A later host version is asked about
  again.
- **3** builds the host's version into the artifact this session runs, then starts the session on it. If that fails,
  emu says why and asks before it starts the session on the version it had
  ([When a match is refused](#when-a-match-is-refused)).

emu has not tested the host's version. The key forwarder refuses an `anthropic-beta` header it has not reviewed, so a
newer claude can fail at its first request. omp's settings overlay (`image/omp-settings.yml`) is written for one omp
version. If a matched version fails, undo it with [`emu pins reset`](#undoing-a-match-emu-pins-reset).

Nothing is asked, and only a warning is printed on stderr, when:

- no terminal is attached, or `--no-input` is set;
- the session clones a trial golden (`--golden NAME`).

Nothing is printed at all when the versions are equal, the host has no such command, the command on `PATH` lives
inside the repo (a `node_modules/.bin` or a direnv `PATH_add` entry: emu never runs a repo's own files), or you chose
"stop asking" for that host version. "Stop asking" therefore also silences a scheduled run's warning.

`emu task` sessions and the trial session of `emu doctor --task REPO --hooks` never check. They run what the artifact
holds.

The version check runs `<tool> --version` in an empty temporary directory that is also its HOME, with only `PATH` in
its environment and stdin closed. It reads stdout only. The answer is cached by the binary's path, size and
modification time, so an unchanged CLI is not run again. A binary under the repo, or under emu's own state and temp
directories (`$EMU_STATE`, `$EMU_TMP`, where exported workspaces live), is never run.

A version manager's shim (mise, asdf) picks its version from the current directory and HOME. Run from an empty
temporary directory with a temporary HOME, it sees neither a repo's `.tool-versions` or `.mise.toml` nor your own
configuration: it fails, and emu says nothing, or reports whatever it falls back to, which may not be the version you
run in that repo. emu does not run the shim in the repo, since that would run the repo's configuration.

## What a match builds

A match rebuilds only the artifact this session runs:

| Route | What it rebuilds |
| --- | --- |
| Container (Linux host) | The base image (`emu:latest`), then the image extension the repo's policy names, if any. |
| Linux VM (macOS) | The base image in a build VM, the repo's image extension, then the Linux golden (`emu vm golden linux`). |
| macOS VM | A new macOS golden (`emu vm golden provision`). |

The steps:

1. **Lock.** emu generates a new `package-lock.json` inside the build environment, never with the host's npm. On a
   Linux host it runs in a container of the image's pinned Node image; on macOS, in the build VM. npm starts from the
   current lock with an empty user config and `--registry=https://registry.npmjs.org/`. It runs
   `npm install --package-lock-only --ignore-scripts --before=<the matched version's publish time>`. The cutoff is that
   version's own publish time, not the 7-day cooldown of [Updating pins](pins.md): you already run the version, and
   the cutoff keeps the rest of the tree no newer than it.
2. **Summary.** emu prints what the lock changes, by package: added, removed, changed, and any new install script.
   Install scripts still do not run, except claude-code's own, as with the pinned lock.
3. **Build.** The override is written last, after everything the session needs is built:
   - **Container:** the base is built to a staging tag and each matched CLI's `--version` is run in it. Then, under a
     lock, the tag moves to `emu:latest`, the repo's image extension is rebuilt on it, and the override is written.
   - **Linux VM:** the base is built and checked in a build VM and tagged in emu's image cache, the repo's image
     extension is rebuilt, the Linux golden is made with them, and then the override is written.
   - **macOS VM:** a new golden is provisioned, its own check runs each CLI's `--version`, it is published, and then
     the override is written.

A match that fails before the override is written writes nothing and puts `emu:latest` back on the image it named.
The Linux golden and the macOS golden sessions use are replaced only when a new one is made. emu then says why and
asks before it starts a session. On the Linux VM route a match that fails before the golden is made
also puts the repo's image extension back, so sessions start on the golden there is. An extension rebuilt before
another failure reads as built on an earlier base until `emu build refresh`: on the container route, or on the Linux
VM route when the override cannot be written.

If the override cannot be written because the pins changed meanwhile (see below), a Linux or macOS golden made for
the match stays, and emu says so: the next `emu run` on that route finds it behind the pins in use and offers to
rebuild it.

Only this repo's image extension is rebuilt. Other image extensions you defined keep the CLIs they were built with
until `emu build refresh` (and, for the Linux VM route, `emu vm golden linux`); emu says so after the match.

A match costs a rebuild before the session starts: a few minutes for the container image, longer for the Linux golden,
an hour or more for a macOS golden. On the VM routes the rebuilt golden serves every repo on that route. The override
applies to the whole host, not one repo.

## When a match is refused

When a match is refused, or its build fails, emu says why and asks before it starts the session:

```text
claude 2.1.352 not matched: <why>; no session has started
Continue on claude 2.1.334? [y/N]
```

**y** starts the session on the version it had. Any other answer, an empty line or end of input included, stops
`emu run` with an error and a non-zero exit status, and no session starts.

A match is refused when:

- npm has no such version, or npm fails in the build environment;
- the new lock is not `lockfileVersion` 3, lacks an integrity value, links a package to a local path, or resolves a
  package from another registry;
- a new claude-code does not list its linux-arm64, linux-x64 and darwin-arm64 packages at its own version (its install
  script places the native binary from them);
- a new omp declares an `engines.bun` range emu cannot read, or one the pinned Bun is above;
- the pins in use changed while it built: another `emu run` (of any instance) matched a CLI, or `emu pins reset` ran.
  The match writes nothing rather than undo that; run `emu run` again to match on top of it.

When the pinned Bun is below a new omp's `engines.bun` floor, the three `@oven/bun-*` pins move to that floor, and the
`--before` cutoff becomes the later of the omp's and that Bun's publish times. The macOS golden's Bun moves with them.

## Other routes and stale artifacts

A match from one route does not rebuild the others. Each artifact is compared with the pins in use when a session next
needs it. After a match on another route, or after `emu pins reset`, that artifact is behind:

- At a terminal, `emu run` offers its rebuild: `emu build refresh` for the container image,
  `emu build refresh && emu vm golden linux` for the Linux golden, `emu vm golden provision` for the macOS golden.
- Without a terminal, the container and Linux VM routes refuse the session and name that command, as for any image
  older than the binary. The macOS VM route warns and runs the golden it has.

`emu build refresh` and `emu vm golden provision` always build from the pins in use, override included. The published
session image never carries an override, so `emu build` builds the base locally while one is active.

A macOS golden records the CLI versions it was provisioned with beside it (`<golden>.clis`). A golden provisioned
before emu recorded them is not compared.

## Undoing a match (emu pins reset)

```text
emu pins reset [TOOL...]
```

Removes the overrides of each named tool, or of every tool, along with the "stop asking" answers for those tools. It
prints what to rebuild. The next `emu run` on each route also offers that rebuild. Resetting one tool of several
suspends the others: their lock was built together, so each is offered again on its next `emu run`. With no tool
named it also removes a store emu cannot read (a hand edit, a damaged file), which otherwise refuses every build and
session, and says so.

`emu doctor` lists the active override and any override that no longer applies.

## After an emu upgrade

An override records the embedded `image/clis` it was made from. An emu whose own pins changed suspends the override
with one notice, and nothing is built from it, `emu build refresh` included. The next `emu run` of the tool offers the
match again.

An override is dropped, with a notice, once emu pins the tool at a version other than the one it pinned when you
matched, and at or past your matched version. A deliberate downgrade (the host older than the pin) stays until emu's
own pin moves.

## Where the override is kept

`$EMU_HOST_STATE/clipin/state.json` (by default `~/.local/state/emu-host-shared/clipin/state.json`): shared by every
instance, as the macOS goldens and the image cache are. It is written atomically at mode 600 under a file lock and
read strictly. A version that is not exact, or a lock that does not match its package.json, is refused with
`emu pins reset` named. The release tooling, `image.pin`, `just pins` and `just audit` never read it.
