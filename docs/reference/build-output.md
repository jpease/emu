# Build output and caches

Build output stays in the workspace, and downloaded dependencies stay in the repo's own HOME. Nothing is shared between
repos: the agent can write all of it, and a shared cache would let one repo's session plant inputs for another's.

Contents:

- [How the patterns match](#how-the-patterns-match)
- [Cleaning build output and HOME](#cleaning-build-output-and-home)
- [Size warnings](#size-warnings)
- [Extra paths in the clone (`include`)](#extra-paths-in-the-clone-include)
- [Agent instructions kept out of git (`context`)](#agent-instructions-kept-out-of-git-context)
- [Sibling directories (`siblings`)](#sibling-directories-siblings)

Both persist between sessions of a repo, so a repeat session reuses compiled dependencies, and anything else a session
left in HOME (see [What persists in HOME](../concepts.md#what-persists-in-home)).

- `--fresh` clones the workspace again, so it rebuilds its output. It keeps HOME's caches, unless the workspace was
  another repository's.
- `clean --home` deletes HOME and keeps the clone.
- `rm` deletes both.

emu finds the languages from the host repo's tracked marker files, at the root or one directory down, never from the
workspace.

| Language | Marker files | Build output in the clone | Caches in HOME |
|---|---|---|---|
| Rust | `Cargo.toml` | `/target/` | `.cargo/registry`, `.cargo/git`, `.rustup` (cleared too; the entrypoint reseeds it next session) |
| Node | `package.json` | `node_modules/` | `.npm` |
| Swift | `Package.swift` | `/.build/`, `/build/`, `DerivedData*/`, `*.xcresult/`, `*.xcodeproj/` | `DerivedData`, `SourcePackages`, `.cache/swiftpm` (Apple route) |
| Elixir | `mix.exs` | `/_build/`, `/deps/` | `.hex`, `.cache/rebar3` |
| Go | `go.mod` | none | `go/pkg/mod`, `.cache/go-build` |
| Python | `pyproject.toml`, `requirements.txt`, `setup.py`, `uv.lock` | `/.venv/`, `__pycache__/` | `.cache/uv` |

Rust's toolchain state is also per repo, in HOME. `~/.rustup` holds links to the image's toolchain and a 105 MB copy
of its compiler library, plus whatever a session installs (a pinned channel, components, targets, a nightly with
`miri`). The image's entrypoint (`image/emu-entrypoint.sh`) seeds it. It counts in `ls` and goes with `rm`. A repo that
pins a toolchain other than the image's grows it by that toolchain's size (hundreds of MB to over 1 GB) at the first
session, downloaded through the proxy.

## How the patterns match

A leading `/` anchors a pattern at the repo root, so a source directory with the same name deeper in the tree is never
taken for build output. A root-anchored pattern is also anchored at every directory that holds one of the language's
markers: `engine/Cargo.toml` adds `/engine/target/`. The table is `CachePolicy` in `internal/repo/buildcache.go`.

For a detected language, the untracked files under its build-output directories:

- are not part of `emu import`'s `emu-wip-export` commit.
- do not count as unimported work for `ls`, `rm` and `gc`.
- cannot be named by `--include` or the policy's `include`. Build them in the sandbox instead.

Tracked files below those directories still export and still count.

Some generated state has no marker, such as `output/`, a `.venv/` built by a script, or `.moon/cache/`. Declare it per
repo in the [policy file](policy-file.md) with `build_output = ["/output/", "/.venv/", "/.moon/cache/"]`. Each entry is a
gitignore directory pattern ending in `/`. A leading `/` anchors it at the repo root, and is required when the pattern
has more than one directory. Without it, the pattern matches at any depth (`logs/`).

emu reads these patterns from the host's policy file only, never from the repo. It treats them exactly like the
table's patterns: `--max-build` measures them, `clean` deletes them, the export and unimported work leave them out, and
`--include` refuses them. `emu policy show` prints the detected patterns as a `build_output [...] # default` array and the
declared ones as `# policy [repo]`.

## Cleaning build output and HOME

```sh
emu clean [--home | --caches | --lang NAME[,NAME]...] [--force] [repo|workspace]
```

`emu clean` deletes that build output on both routes. `--caches` also deletes the HOME directories in the table;
logins and tool config stay. It names the languages of the repo's tracked files, or those given with `--lang` (which a
workspace of a moved repo needs), plus the repo's policy `build_output` when the repo is known.

It asks `[y/N]` first; `--force` skips the question, and is required without a terminal. It refuses while a session is
live, deletes nothing that export would carry, and prints the workspace size before and after.

On the container and macOS VM routes, `clean` also deletes the build output in each linked worktree (`git worktree add`
in a session), with each pattern anchored at that worktree's root. The build-size measure below counts it too, so the
two agree.

- A worktree whose directory is not in the workspace is named in the output and left alone.
- A build-output directory that holds a worktree (`git worktree add target/x`) is named, kept whole and not counted.
  Its worktree's own output is still deleted.

`clean --home` deletes the repo's HOME instead, on both routes: the volume `emu-home-<slug>`, or the macOS VM store's
`home.tar` with its `home_seed` record. Logins, tool settings, shell history, caches and anything an earlier session
left for the next one go. The clone and its unimported work stay.

`clean --home` asks the same way, naming what is lost, and refuses while a session is live. On the macOS VM route it
also refuses while a stopped clone has not been recovered into the store (`emu import` first). It clears the host's
record of how that HOME was used and its tool-config manifest (see
[What persists in HOME](../concepts.md#what-persists-in-home)). It takes no `--caches` or `--lang`.

## Size warnings

Nothing deletes build output automatically. Instead, `emu run` measures the repo's build output and HOME caches (what
`clean --caches` would delete) at session start. It prints a warning when they exceed `--max-build`. The default is 5g,
bound like `--min-free`: a whole number with an m, g or t suffix (bare = MiB), greater than zero. A measurement that
fails is reported and does not stop the session.

- **Container route.** The measurement runs in the background while the session starts, and the start waits at most 2
  seconds for it. A warning that is ready by then prints before the tool; a later one prints after the tool exits. A
  measurement still running when the session ends is dropped, with no warning.
- **macOS VM route.** Session start measures the caches only, because the clone holds no build output yet. The guest
  measures the build output at the start of the export, before it is removed, so output a session left above
  `--max-build` warns at the session's end. A measurement that fails prints one line, and the export goes on.

On the macOS VM route the export also warns when the `home.tar` it stored is larger than `--max-home`. The default is
1g, bound like `--max-build` except that `0` turns it off. The warning is one `warning:` line naming:

- the size and the limit.
- the roughly 7 to 29 s per GiB per session that a large HOME adds: about 7 for a few large files, about 29 for many
  small ones (measured, see [session-start-baseline.md](../measurements/session-start-baseline.md#home-size-2026-12-08-376)).
- `emu clean --caches` or the policy key `home_exclude` as the remedies.

This check reads the stored file's size, asks the guest nothing, and never fails or delays the export. The container
route has no such warning.

Free space with `clean`, or with `gc --larger-than` for whole workspaces. `--min-free` still stops a session when its
disk fills.

## Extra paths in the clone (`include`)

`--include PATH` copies an untracked or ignored path into the workspace. It is repeatable, relative to the repo root,
and never `.git`. emu resolves the path when it parses the command line and again right before the copy. If it then
reaches a different file (replaced, or turned into a symlink out of the repo), `emu run` refuses and copies nothing.
The remaining window is one lookup before `tar` reads the path.

The policy key `include = ["vendor"]` in a repo's table works the same way at every `emu run`, before the `--include`
paths. A flag adds to it, and a path named by both is copied once.

If the path, or a file or directory below it, matches the `home_seed` deny list (see
[Owner config in HOME](owner-config.md)) or is a nested `.git`, `emu run` prints a warning naming it and copies it
anyway. `include` is your explicit choice, and it returns with an import. `context` and `siblings` refuse such paths
instead.

Each run re-tars and re-copies the paths. For a `vendor/` of 613 MB in 19,053 files, the host side took about 1 s and a
654 MB staging tar in `$EMU_TMP`. The copy into the volume was not measured.

## Agent instructions kept out of git (`context`)

The policy key `context = ["AGENTS.md", ".claude"]` (container and macOS VM routes) is for untracked agent
instructions that the host keeps out of git, for example in `.git/info/exclude`. Each path:

- must exist and must not be tracked on the host.
- must not overlap an include path.
- must be a literal name (no `*`, `?`, `[` or `\`).
- must not match the `home_seed` deny list or be a nested `.git`, and nor may anything below it (refused, naming the
  file).

The paths get the same resolve-twice and symlink checks as `include`.

At every session start emu deletes the clone's previous copies and copies the host's in. It writes the paths to a
marked block of the clone's `.git/info/exclude`, so `git status` stays clean and `git add -A` never stages them. Export
and the unimported-work measure leave them out even if the session edits that file, so an uncommitted edit never
reaches an import.

A session that force-adds a context path (`git add -f`) and commits it is caught at import instead. Any change at or
below a context entry blocks with `context <entry>: committed in the session`. Only `--accept-risky` lets it through;
`accept_risky_paths` does not.

Edits a session makes to a context path are discarded at the next start, tracked or not; edit the host's copy instead.
A tracked path is replaced in the work tree with a warning naming it, and the next import blocks until the workspace
stops tracking it (`emu run --fresh` clones again).

Removing a path from the list removes its copy at the next start. `emu sync` does not copy context. On the macOS VM
route the copies wait in the host store, and the guest applies them at the session's start.

## Sibling directories (`siblings`)

Some repos symlink helpers into a sibling checkout, for example `scripts/gate.sh -> ../../../you/scripts/gate.sh`. A
commits-only clone finds nothing there. The repo-only policy key `siblings = ["../../you/scripts"]` (container and
macOS VM routes) lists host directories, each relative to the repo root. A session gets a read-only copy of each at the
same position relative to the session's repo root, so the repo's relative symlinks resolve.

- **Entries.** Each entry must:
  - resolve, on the host, outside the repo (a name that starts with `..` once cleaned), and not be the repo or a
    directory that holds it.
  - exist and be a directory. Its `.git` is skipped, never copied.
  - hold no symlink that leaves it.
  - hold no file or directory on the `home_seed` deny list (credentials, tokens, keys, `.env`, session stores). This
    covers the entry's own directory name too, so `../.kube` is refused.
  - hold nothing of emu's own (its config, state and temp directories).
  - not land on or inside another entry.

  All files together are capped at the `home_seed` limit (64 MiB). Any of these refuses `emu run` before anything is
  copied, naming the path.
- **Placement, container route.** The clone is `/work/repo`, so `../../you/scripts` lands at `/you/scripts`. emu makes
  the copy on the host in its state directory (`$EMU_STATE/siblings/<slug>`, rebuilt at every start, deleted by
  `emu rm`). It bind-mounts the copy read-only at that path, into the session's container only. The copy lies outside
  the workspace and HOME volumes, so the export, status and clean containers never see it. A path under `/work`,
  `/home`, `/tmp`, `/usr` or another top-level directory of the image, or `/emu-context`, is refused. The root sits two
  levels below `/`, so use `../../NAME`.
  - One exception: `../NAME` lands at `/work/NAME`, beside the clone. The copy is a read-only bind mount nested in the
    workspace volume, in the session's container only. Docker leaves an empty `NAME` directory in the volume when the
    entry is later dropped. See "Beside the repo" below.
- **Placement, macOS VM route.** The clone is `/Users/agent/work/repo`, so `../../you/scripts` lands at
  `/Users/agent/you/scripts` and `../../../you/scripts` at `/Users/you/scripts`.
  - The guest admin's `sudo` installs the copy as root with every write bit dropped. It first deletes the paths the
    last session installed (the host's record, `siblings.applied` in the store).
  - The copy is root-owned and read-only, but the agent can hide it by renaming a parent it owns. emu puts it back at
    the next start.
  - The installer walks each path from `/Users` one component at a time and never follows a symbolic link. Below the
    agent's home every parent must be root-owned; missing ones are created as root. A parent the agent replaced makes
    the session start fail, naming the path.
  - These are refused: a path outside `/Users`, one under `/Users/Shared` (writable by every account), the agent's own
    home, startup files (`~/.*`), `~/Library`, `~/emu-outbox`, and `~/work` except `~/work/NAME` (see "Beside the
    repo" below).
  - Root-owned entries at the top of the agent's home are left out of `home.tar`, so a sibling there is never kept in
    the store. It is outside `repo.tar` and the export too.
- **Beside the repo.** `../NAME` lands at `/work/NAME` in a container and `/Users/agent/work/NAME` in the VM, next to
  the clone, so a repo that symlinks to `../../tools/x` from a script two levels down resolves it. It is refused when
  `NAME` is a name emu uses in the workspace: `repo`, `.seed`, `.context*`, `.emu-verify-repo`, `.emu-verify-home`,
  `.emu-verify.lock` or `emu-verify.bundle` (compared without case). Anything deeper in `/work` or `~/work` is
  refused. In the VM the copy is root-owned and read-only inside the agent's own `~/work`, installed and removed like
  the others (`siblings.applied`). Export, status, clean, the build-output size, `emu-verify`'s clone and `emu import`
  never carry it: they read the clone `repo`, not its neighbours, and `repo.tar` and `home.tar` leave `~/work` out
  except for `repo`. `emu import`'s verify container mounts it at the same `/work/NAME`.
- **Lifetime.** emu copies the directories afresh at every session start, so a session's changes (it can make none) and
  the host's edits are both replaced. They are never exported or imported. `emu policy show` lists the entries
  (`siblings ../../you/scripts # policy [repo]`).
- **A repo that is deeper or shallower on the host** than the session's `/work/repo` still gets the same relative
  position. `../../x` is `/x` in a container however deep the repo is on the host. A symlink in the repo that climbs
  above the session's root reaches `/` (the container) or `/Users` (the VM), as on any file system.
