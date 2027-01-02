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
left in HOME (see [What persists in HOME](../security.md#what-persists-in-home)).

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

On the macOS VM route `DerivedData` is where the golden points Xcode's DerivedData, and `.cache/swiftpm` is SwiftPM's
shared cache ([Apple projects](../apple.md#how-a-session-works)).

Rust's toolchain state (`~/.rustup`, seeded from the image) is also per repo, in HOME. It counts in `ls` and goes with
`rm` ([Rust toolchains](session-contents.md#rust-toolchains)).

## How the patterns match

A leading `/` anchors a pattern at the repo root, so a source directory with the same name deeper in the tree is never
taken for build output. A root-anchored pattern is also anchored at every directory that holds one of the language's
markers: `engine/Cargo.toml` adds `/engine/target/`.

For a detected language, the untracked files under its build-output directories:

- are not part of `emu import`'s `emu-wip-export` commit.
- do not count as unimported work for `ls`, `rm` and `gc`.
- cannot be named by `--include` or the policy's `include`. Build them in the sandbox instead.

Tracked files below those directories still export and still count, and so do files the session staged there
(`git add -f`).

Some generated state has no marker, such as `output/`, a `.venv/` built by a script, or `.moon/cache/`. Declare it per
repo in the [policy file](policy-file.md) with `build_output = ["/output/", "/.venv/", "/.moon/cache/"]`. Each entry is a
gitignore directory pattern ending in `/`. A leading `/` anchors it at the repo root, and is required when the pattern
has more than one directory. Without it, the pattern matches at any depth (`logs/`).

emu reads these patterns from the host's policy file only, never from the repo, and treats them like the table's.
`emu policy show` prints detected patterns as `build_output [...] # default` and declared ones as `# policy [repo]`.

## Cleaning build output and HOME

```sh
emu clean [--home | --caches | --lang NAME[,NAME]...] [--force] [repo|workspace]
```

`emu clean` deletes that build output on both routes. `--caches` also deletes the HOME directories in the table; logins
and tool config stay. It names the languages of the repo's tracked files, or those given with `--lang` (which a
workspace of a moved repo needs), plus the repo's policy `build_output` when the repo is known.

It asks `[y/N]` first; `--force` skips the question, and is required without a terminal. It refuses while a session is
live, deletes nothing that export would carry, and prints the workspace size before and after.

On the container and macOS VM routes, `clean` also deletes the build output in each linked worktree (`git worktree add`
in a session), anchored at that worktree's root, and the build-size measure counts it. A worktree whose directory is not
in the workspace is named and left alone. A build-output directory that holds a worktree (`git worktree add target/x`)
is named, kept whole and not counted; its worktree's own output is still deleted.

`clean --home` deletes the repo's HOME instead: the volume `emu-home-<slug>`, or the macOS VM store's `home.tar` with its
`home_seed` record. Logins, tool settings, shell history, caches and anything an earlier session left for the next one go;
the clone and its unimported work stay. It asks
the same way, naming what is lost, and refuses while a session is live, or on the macOS VM route while a stopped clone
is unrecovered (`emu import` first). It also clears the host's record of how that HOME was used and its tool-config
manifest (see [What persists in HOME](../security.md#what-persists-in-home)). It takes no `--caches` or `--lang`.

## Size warnings

Nothing deletes build output automatically. `emu run` measures the repo's build output and HOME caches (what
`clean --caches` would delete) at session start and warns when they exceed `--max-build` (default 5g; a whole number with
an m, g or t suffix, bare = MiB, greater than zero). A measurement that fails is reported and does not stop the session.

- **Container route.** The measurement runs in the background, and the start waits at most 2 seconds for it. A later
  warning prints after the tool exits. A measurement still running when the session ends is dropped.
- **macOS VM route.** Session start measures the caches only. The guest measures the build output at the start of the
  export, so output above `--max-build` warns at the session's end. A failed measurement prints one line, and the export
  goes on.

On the macOS VM route the export also warns when the stored `home.tar` is larger than `--max-home` (default 1g, bound like
`--max-build`; `0` turns it off). A large HOME adds roughly 7 (few large files) to 29 s (many small ones) per GiB per
session ([measurements](../measurements/session-start-baseline.md#home-size-2026-12-08-376)). The warning names the size,
the limit, and `emu clean --caches` or the policy key `home_exclude` as remedies. It never fails or delays the export.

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
anyway. The host's `gitleaks` also scans the files, and the warning lists each secret by file, line and rule. A path that
holds more than 64 MiB is not scanned, and a note says so. `include` is your explicit choice, and it returns with an
import. `context` and `siblings` refuse such names instead, and `siblings` refuses a
[secret](owner-config.md#secret-scan-of-copied-files) too.

Each run re-tars and re-copies the paths. A 613 MB `vendor/` took about 1 s on the host and a 654 MB staging tar in
`$EMU_TMP`.

## Agent instructions kept out of git (`context`)

The policy key `context = ["AGENTS.md", ".claude"]` (container and macOS VM routes) is for untracked agent
instructions that the host keeps out of git, for example in `.git/info/exclude`. Each path:

- must exist and must not be tracked on the host.
- must not overlap an include path.
- must be a literal name (no `*`, `?`, `[` or `\`).
- must not match the `home_seed` deny list or be a nested `.git`, and nor may anything below it (refused, naming the
  file).
- must hold no secret that `gitleaks` finds (refused, naming the file, line and rule;
  [Secret scan of copied files](owner-config.md#secret-scan-of-copied-files)).

The paths get the same resolve-twice and symlink checks as `include`.

At every session start emu deletes the clone's previous copies and copies the host's in. It writes the paths to a
marked block of the clone's `.git/info/exclude`, so `git status` stays clean and `git add -A` never stages them. Export
and the unimported-work measure leave them out even if the session edits that file, so an edit that is neither staged
nor committed never reaches an import.

A session that force-adds a context path (`git add -f`), committed or only staged, is caught at import instead. Any
change at or below a context entry blocks with `context <entry>: committed in the session`. Only `--accept-risky` lets
it through; `accept_risky_paths` does not.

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

  All files together are capped at the `home_seed` limit (64 MiB). `gitleaks` must find
  [no secret](owner-config.md#secret-scan-of-copied-files) in them. Any of these refuses `emu run` before anything is
  copied, naming the path.
- **Placement, container route.** The clone is `/work/repo`, so `../../you/scripts` lands at `/you/scripts`. emu copies on
  the host (`$EMU_STATE/siblings/<slug>`, rebuilt at every start, deleted by `emu rm`) and bind-mounts the copy read-only
  into the session's container only, so export, status and clean containers never see it. A path under `/work`, `/home`,
  `/tmp`, `/usr` or another top-level directory of the image, or `/emu-context`, is refused. The root sits two levels
  below `/`, so use `../../NAME`.
  - One exception: `../NAME` lands at `/work/NAME`, a read-only bind mount nested in the workspace volume (see "Beside the
    repo" below). Docker leaves an empty `NAME` directory there when the entry is later dropped.
- **Placement, macOS VM route.** The clone is `/Users/agent/work/repo`, so `../../you/scripts` lands at
  `/Users/agent/you/scripts` and `../../../you/scripts` at `/Users/you/scripts`.
  - The guest admin's `sudo` installs the copy as root with every write bit dropped, after deleting what the last session
    installed.
  - The agent can hide the copy by renaming a parent it owns. emu puts it back at the next start.
  - The installer never follows a symbolic link. Below the agent's home every parent must be root-owned; missing ones are
    created as root. A parent the agent replaced makes the session start fail, naming the path.
  - These are refused: a path outside `/Users`, one under `/Users/Shared` (writable by every account), the agent's own
    home, startup files (`~/.*`), `~/Library`, `~/emu-outbox`, and `~/work` except `~/work/NAME`.
  - Root-owned entries at the top of the agent's home are left out of `home.tar`, so a sibling is never kept in the store,
    in `repo.tar` or in the export.
- **Beside the repo.** `../NAME` lands at `/work/NAME` in a container and `/Users/agent/work/NAME` in the VM, so a repo
  that symlinks to `../../tools/x` from a script two levels down resolves it. It is refused when `NAME` is a name emu uses
  in the workspace (compared without case): `repo`, `.seed`, `.context*`, `.emu-verify-repo`, `.emu-verify-home`,
  `.emu-verify.lock` or `emu-verify.bundle`. Anything deeper in `/work` or `~/work` is refused. In the VM the copy is
  root-owned and read-only inside the agent's own `~/work`. Export, status, clean, the build-output size, `emu-verify`'s
  clone and `emu import` never carry it. `emu import`'s verify container mounts it at the same `/work/NAME`.

- **Lifetime.** emu copies the directories afresh at every session start, so a session's changes (it can make none) and
  the host's edits are both replaced. They are never exported or imported. `emu policy show` lists the entries
  (`siblings ../../you/scripts # policy [repo]`).
- **A repo that is deeper or shallower on the host** than the session's `/work/repo` still gets the same relative
  position. `../../x` is `/x` in a container however deep the repo is on the host. A symlink in the repo that climbs
  above the session's root reaches `/` (the container) or `/Users` (the VM), as on any file system.
