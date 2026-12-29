# Matching the host's agent CLI versions

`emu run` runs the agent CLIs (claude, codex, gemini, omp) at the versions `image/clis` pins
([Updating pins](pins.md)). `emu lead` runs the host's own CLI, which is often newer. When the two differ, `emu run`
offers to match the host's version for this host.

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
  4) Use 2.1.334 and never ask about host versions

Choose [1/2/3/4]:
```

- **1** runs the session on the version shown.
- **2** keeps the version and records your answer for that tool and host version. A later host version is asked about
  again.
- **3** builds the host's version into the artifact this session runs, then starts the session on it
  ([When a match is refused](#when-a-match-is-refused)).
- **4** keeps the version and writes `cli_match = "keep"` into `policy.toml`. When emu cannot edit the file, it prints
  the line to add and starts the session.

With `cli_match = "keep"` in the [policy file](policy-file.md#global-only-keys), `emu run` neither runs the host's CLI
nor asks or warns about its version, for every tool and repo. An override you already have stays in use, and a stale
image or golden is still offered its rebuild. The default is `"ask"`.

emu has not tested the host's version. The key forwarder refuses an `anthropic-beta` header it has not reviewed, so a
newer claude can fail at its first request. omp's settings overlay (`image/omp-settings.yml`) is written for one omp
version. If a matched version fails, undo it with [`emu pins reset`](#undoing-a-match-emu-pins-reset).

| Situation | Result |
|---|---|
| No terminal, `--no-input`, or a trial golden (`--golden NAME`) | A warning on stderr only. |
| Versions equal; no such command on the host; the command on `PATH` lives inside the repo (emu never runs a repo's own files); you chose "stop asking" for that host version (this also silences scheduled runs); `cli_match = "keep"` | Nothing. |
| `emu task` sessions and the `emu doctor --task REPO --hooks` trial session | Never checked; they run what the artifact holds. |

The check runs `<tool> --version` in an empty temporary directory that is also its HOME, with only `PATH` in its
environment and stdin closed, and reads stdout only. The answer is cached until the binary's path, size or modification
time changes. A command that is a symlink to a file of another name, as a mise shim is, is run every time. A binary
under the repo or under `$EMU_STATE` or `$EMU_TMP` is never run.

A version manager's shim (mise, asdf) therefore sees neither the repo's `.tool-versions` or `.mise.toml` nor your
configuration: emu says nothing, or reports the shim's fallback version.

## What a match builds

A match rebuilds only the artifact this session runs:

| Route | What it rebuilds |
| --- | --- |
| Container (Linux host) | The base image (`emu:latest`), then the image extension the repo's policy names, if any. |
| Linux VM (macOS) | The base image in a build VM, the repo's image extension and the others the Linux golden holds, then the Linux golden (`emu vm golden linux`). |
| macOS VM | A new macOS golden (`emu vm golden provision`). |

The steps:

1. **Lock.** emu generates a new `package-lock.json` inside the build environment (a container of the pinned Node image
   on Linux, the build VM on macOS), never with the host's npm. It starts from the current lock with an empty user config,
   the public npm registry, `--ignore-scripts` and `--before` in place of the 7-day cooldown of [Updating pins](pins.md):
   you already run that version. The cutoff is when the last of that version and its linux-arm64, linux-x64 and
   darwin-arm64 packages was published.
2. **Summary.** emu prints what the lock changes by package, and any new install script. Install scripts still do not
   run, except claude-code's own.
3. **Build.** Everything the session needs is built and each matched CLI's `--version` checked. The override is written
   last. On the Linux VM route that includes the golden; on the macOS VM route, a new golden.

A match that fails before the override is written writes nothing and puts `emu:latest` back on the image it named. A
golden is replaced only when a new one is made. On the Linux VM route a failure before the golden is made also restores
the image extensions it rebuilt. An extension rebuilt before another failure (container route, or a Linux VM override
that cannot be written) reads as built on an earlier base until `emu build refresh`.

If the override cannot be written because the pins changed meanwhile, a golden made for the match stays, and emu says so:
the next `emu run` on that route offers to rebuild it.

On the container route only this repo's image extension is rebuilt. Your other extensions keep their CLIs until
`emu build refresh`, and emu says so.

On the Linux VM route the new golden serves the other repos too, so a match also rebuilds each extension the current
golden holds. If one cannot be rebuilt, the match is refused, the golden is kept and emu names the extension. The
rebuild `emu run` offers for a golden behind the pins does the same. An extension whose definition you removed is left
out.

A match takes a few minutes for the container image, longer for the Linux golden and an hour or more for a macOS golden.
On the VM routes the golden serves every repo on that route. The override applies to the whole host.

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
- a new claude-code, codex or omp does not list its linux-arm64, linux-x64 and darwin-arm64 packages at its own
  version, or the new lock lacks one;
- a new omp declares an `engines.bun` range emu cannot read, or one the pinned Bun is above;
- the pins in use changed while it built: another `emu run` (of any instance) matched a CLI, or `emu pins reset` ran.
  The match writes nothing rather than undo that; run `emu run` again to match on top of it.

When the pinned Bun is below a new omp's `engines.bun` floor, the three `@oven/bun-*` pins move to that floor, and the
`--before` cutoff also covers that Bun's publish times. The macOS golden's Bun moves with them.

## Other routes and stale artifacts

A match from one route does not rebuild the others. Each artifact is compared with the pins in use when a session next
needs it, including after `emu pins reset`.

| Route | Rebuild offered at a terminal | Without a terminal |
|---|---|---|
| Container | `emu build refresh` | Refused, naming the command. |
| Linux VM | `emu build refresh && emu vm golden linux` | Refused, naming the command. |
| macOS VM | `emu vm golden provision` | Warns and runs the golden it has. |

`emu build refresh` and `emu vm golden provision` always build from the pins in use, override included. The published
session image never carries an override, so `emu build` builds the base locally while one is active. A macOS golden
provisioned before emu recorded CLI versions (`<golden>.clis`) is not compared.

## Undoing a match (emu pins reset)

```text
emu pins reset [TOOL...]
```

Removes the overrides and "stop asking" answers of each named tool, or of every tool. It prints what to rebuild, and the
next `emu run` on each route offers it. Resetting one tool of several suspends the others (their lock was built
together), so each is offered again on its next `emu run`. With no tool named it also removes a store emu cannot read,
which otherwise refuses every build and session.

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
