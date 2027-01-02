# What a session holds

What reaches a session and what stays in it between runs. The summary is in the [security model](../security.md#model).

## Workspace, credentials and volumes

### Host files never exposed

The repo is **not mounted**. The agent works on a clone seeded from a `git bundle` into the volume
`emu-ws-<repo>-<hash>`. Untracked data (large outputs, caches) is not cloned. Uncommitted changes to tracked files are
cloned only [when you ask](#uncommitted-changes).

The bundle holds one ref: the branch checked out on the host (a detached `HEAD` as `HEAD`), or `--branch NAME`. When the
repo's policy sets `base = "main"`, that branch is bundled too, so gates that compare a range of commits find a trunk.
It is written only as `refs/remotes/origin/main` and is never exported or counted as unimported work.

The bundle also carries the tags on the history of those branches, so `git describe` answers as on your host. A tag that
sits only on another branch stays out. A tag brings its name and an annotated tag's message into the session. Import
never brings these tags back; a tag the agent makes or moves can come back ([Work outside a
branch](import-controls.md#work-outside-a-branch)).

`--branch` applies to the first run or to `--fresh`. On an existing workspace it is ignored with a note.

To bring newer host commits into an existing workspace without losing its work, run `emu sync [--branch NAME] [repo]`
while no session is live. It fetches the same ref into `refs/host/<branch>` (`refs/host/HEAD` when detached) and
refreshes the base when policy sets one. It checks out and merges nothing; the agent does the merge. A repo with a
workspace on two [routes](running.md#routes) gets both synced.

`emu sync` also adds your new tags and moves the ones you moved. It keeps a tag the agent made or moved and says so. It
deletes no tag.

Untracked files reach the clone only when you name them:

| Source | Behaviour |
|---|---|
| `--include` or policy `include` | Copied at every run, and returned by import like other work. |
| Policy `context` (container and macOS VM routes) | Refreshed at every session start, git-ignored, never exported. Session edits are discarded. A commit of one blocks the import until `--accept-risky`. |
| Global policy `home_seed` (container and macOS VM routes) | Copies files from your home into the session's HOME, one way, fresh over the previous copies at every start. A session's edit reaches neither the next session nor the host. |

Credential, token, key and session stores (`.credentials.json`, `auth.json`, `.netrc`, `.ssh`, `.env*`,
`~/.config/emu`, ...) are refused before anything is copied (see [Owner config in HOME](owner-config.md)). So is a
`home_seed`, `siblings` or `context` file in which `gitleaks` finds a secret, and a history that holds one
([Secret scan of the history](#secret-scan-of-the-history)).

### Uncommitted changes

With `emu run --uncommitted`, or the repo policy key `seed_uncommitted = true`, a new clone also has the changes to
tracked files that you have not committed. emu puts them in one temporary commit by `emu <emu@localhost>` on top of the
branch.

**What goes in:**

- Each tracked file as it is in your work tree, whether you staged it or not. A file that is new and staged is tracked.
- Untracked and ignored files stay out.
- A changed file with a name on the [credential list](owner-config.md) stops the run, which names it.
- An unresolved merge conflict stops the run.
- A submodule is taken at the commit you staged.

**What it leaves alone:** your files, index, refs and reflogs do not change. The temporary commit is made outside your
repo.

**Git filters:** emu runs no clean filter, since a filter is a program your git configuration names. A changed file with
a filter is seeded as you staged it, and a note names it. For Git LFS that means:

- After `git add`, the session has the new content.
- Without it, the session has the content of the last commit or `git add`.

**Import:** `emu import` takes the temporary commit out and makes each commit on top of it anew, on your branch's
commit. The new commits keep their author, date and message. They have other ids than in the session, and no signature.

- Where a commit changes the same lines as your change, the new commit holds that file as the session has it, with your
  change in it. A note names the file.
- A session that amends or squashes the temporary commit makes your changes part of its own work.
- The host keeps the session's own commits under `refs/emu/session/<slug>/` and the temporary commit under
  `refs/emu/seed/<slug>/`. They hold your changes, so do not push them.

**Landing:** `emu land` lands these branches into a work tree with uncommitted changes, which stay uncommitted and staged
as they were ([Landing a commit](landing.md#landing-a-commit)).

Tasks and runs with `--branch` clone commits only.

### History depth

A new clone has the whole history of the seeded branch, so a file deleted long ago is still in it. The repo policy key
`seed_depth = 50` gives a new clone the last 50 commits only. A depth counts as `git fetch --depth` counts it.

- `git log`, `git blame` and `git bisect` stop at the cut. `git describe` finds only the tags within it.
- The policy `base` gets as many commits of its own. When the branch left it before the cut, git finds no merge base for
  the two, so a rebase or a `base..HEAD` range is wrong. Choose a depth that reaches back to where branches start.
- `emu import` works as with a full clone. The host's own repo joins the new commits to the full history.
- `emu sync` sends every commit made since the last seed or sync, and nothing older. Only when emu has no record of that
  commit, as after `--branch`, it sends the last 50 commits. git may then find no common history: run `emu run --fresh`.
- It applies to the first run and to `--fresh`. An existing clone keeps the history it has.
- [Submodules](#submodules-in-a-session) come with their whole history. The [verify run](verify.md) of an import has the
  whole history of the repo too.

### Secret scan of the history

emu scans the git history a session is about to get with the host's `gitleaks`. It does so when `emu run` or a task makes
a new clone, at `emu sync`, and when `emu task send --base` resets a task. A finding refuses the command before anything
is sent, and before `--fresh` discards the old clone. A session in a clone that exists gets no history, so its start
scans nothing.

**What is scanned:**

- Every commit the clone gets: those of the seeded branch, of the policy `base` and of each submodule. A tag adds none.
- A secret that a later commit deleted counts, since the clone still holds it.
- With `seed_depth`, the commits within the depth. The oldest of them brings all of its files, so all of them are
  scanned. A finding there names the commit that wrote the line, which can be older than the depth.
- The changes that `--uncommitted` or `seed_uncommitted` adds.

The rules are those of [an import's scan](import-controls.md#secret-scan). The repo's `.gitleaks.toml`,
`.gitleaksignore` and `gitleaks:allow` comments are ignored.

**What to do about a finding.** The refusal lists rule, file, line and commit, never the value.

- Rotate a real key. Everyone with the history has it, and `seed_depth` only hides it from sessions.
- For a false positive, paste the lines the refusal prints into `acknowledged_secrets` in the repo's table of the host
  policy file ([Acknowledging a finding](import-controls.md#acknowledging-a-finding)). No flag and no prompt does this. A
  task uses its repo's table.
- A finding in uncommitted changes cannot be acknowledged. Remove the secret, or commit the change and acknowledge that
  commit.

**When it cannot scan.** A scan that fails refuses too, whatever the list holds. A file whose name ends in a backslash,
anywhere in the history, fails the scan. Without `gitleaks` on `PATH`, a note says that nothing was scanned and the
command goes on.

**Each commit is scanned once.** emu keeps the findings, never a value, in `$EMU_STATE/history-scan/<repo slug>.json`
(mode 600). A later scan reads only new commits, or older ones after you raised `seed_depth`. With `seed_depth`, the
oldest commit of each new clone is scanned with all of its files. A new `gitleaks` or a new rule set starts over. A file
unused for 30 days is dropped.

**What is not scanned:**

- commit messages, author names, tag messages, and branch and tag names;
- the content of Git LFS files, of which the scan sees the pointers;
- compressed or encoded content: an archive's files, a compressed PDF stream, UTF-16 text. Every other file is scanned
  byte by byte, binary ones included, whatever its name;
- the history that the [verify runs](verify.md) of `emu import` and `emu verify` get;
- a VM you open with `emu vm open`, which holds no repo;
- a nested `.git` that `include` copies: its packed history is not read;
- a clone that an emu without this scan made. `emu run --fresh` makes a scanned one.

### Commit author

A session's clone commits as `agent <agent@localhost>`. Your `user.name` and `user.email` do not enter its configuration.

- `emu import` keeps each commit's author, so imported commits carry the author `agent`.
- `emu land` keeps that author on the commits it brings into your branch. A merge commit it makes has your identity.
- For commits under your own name, stage the changes with `emu land --apply` and commit them yourself, or rewrite or
  squash the commits.
- The repo policy key `host_git_identity = true` gives the clone your identity
  ([Repo-only keys](policy-file.md#repo-only-keys)). Set it when a commit hook or your remote checks the author's address.
- The commit emu makes of changes a session left uncommitted (`emu-wip-export`) is always by `agent`.
- The clone gets its identity when it is made. A workspace that exists keeps the one it has until `emu run --fresh`.
- The history in the clone still names the authors of the commits it holds.

### No credentials

The session gets no `~/.ssh`, no agent socket and no Keychain. Of the host's environment it gets only the terminal's
type (`TERM`, `COLORTERM`). The clone has no remote.

Provider API keys come only from `~/.config/emu/env` (mode 600), and each tool gets only its own. On the container and
macOS VM routes a per-session key forwarder holds them outside the session. The shared codex and omp logins stay on the
host. A login made inside a session is a file in the repo's HOME that the repo's sessions can read
([Logins in HOME](logging-in.md#logins-in-home)). [Logging in](logging-in.md) has the details, including encrypting the
env file.

A `[credential]` table lets the `--net dev` sessions of the repos that list it use a host token, read-only, without
holding it ([Host credentials](logging-in.md#host-credentials-credential)).

### Per-repo state

A session mounts only its own repo's workspace and HOME (`emu-home-<slug>`: logins, tool config, caches). No volume is
shared between repos, so a session cannot plant code that another repo's session runs or imports. It can plant code that
the next session of the same repo loads (see [What persists in HOME](#what-persists-in-home)).

The agent CLIs sit on the read-only root filesystem, ahead of every HOME directory on `PATH`.

| Command | Deletes |
|---|---|
| `emu rm` | Both volumes. |
| `--fresh` | The workspace, then re-clones. Keeps HOME, unless the workspace was made for another repository that once sat at the same path. Then the workspace and HOME of every route go. |
| `emu clean --home` | HOME only. |

None of them deletes the agent transcripts emu copied to the host at each session's end
([Transcripts](session-record.md#transcripts)); `emu transcripts rm` does, and `emu gc --delete` for old ones when
`transcript_max_age` is set.

## What persists in HOME

A repo's HOME (`emu-home-<slug>`, or `home.tar` in the macOS VM store) is not reset between sessions. The next session
of the same repo starts with whatever one wrote there, whatever its `--net`, tool or `--yolo`. A fork at the same path
counts as the same repository.

What persists includes:

- shell startup files (`~/.bashrc`, `~/.profile`);
- each CLI's settings, hooks, commands and MCP server definitions (`~/.claude/`, `~/.claude.json`,
  `~/.codex/config.toml`, `~/.gemini/settings.json`);
- agent memory files and `~/.gitconfig`;
- dependency caches, and toolchains installed under `~/.rustup`.

On the macOS VM route, the policy key `home_exclude` leaves chosen directories out of `home.tar`. The Photos library
macOS generates in `~/Pictures` is always left out. See the [policy file](policy-file.md).

So a session on untrusted input (`--net llm`, or GitHub text staged with `--issue`, `--pr` or `--issues`) can leave
something that a later `--net dev` session runs with wider egress. A gemini session can leave config that a later claude
session loads, though each tool still gets only its own keys.

emu narrows this in the three ways below. None of them refuses a session.

### It records history

Per repo, in the state directory (mode 600), emu records the narrowest `--net` a HOME was opened with and whether GitHub
text or `--yolo` was ever used. Opening with `dev` a HOME that saw an `llm` session or staged GitHub text prints
`this HOME was used by a session on untrusted input` and `emu clean --home`, the command that resets it.

### It lists changed config

At each session start emu lists, one line each, the shell, git and CLI config files in HOME that changed since the last
session start, leaving out what `home_seed` placed. Of `~/.claude` these are the files claude loads in a later session:
settings, instructions, rules, hooks, commands, agents and their memory, skills, output styles, workflows, scripts and
plugins. It compares names, sizes and hashes with a manifest the host keeps.
emu takes the manifest just before a session's tool starts, so files the image or emu wrote are not listed, and what the
tool changes is, from the first session on. The listing is agent-written data and is only printed.

How far the listing reaches:

- A watched directory is walked 8 levels down, up to 500 entries, shallowest first.
- A line names each watched path that holds directories at the depth limit (content unchecked) or more entries than the
  cap.
- On the first start after an upgrade that lists more files, one line per watched path counts those files, which have
  nothing to compare with. 0.6.0 walked 3 levels, and 0.6.1 did not list `~/.zlogin`, `~/.zlogout` and claude's rules,
  plugins, output styles, workflows, agent memory, scripts and status line script.
- A linked directory above a watched path is named and not followed.
- The container route names a watched path it could not list in full.
- If emu cannot read HOME for the listing, it says to treat HOME as changed.
- On the macOS VM route names match in any letter case.

It does not notice:

- edits behind a linked watched directory;
- deletions and permission changes;
- same-size edits above 1 MiB;
- edits to unwatched scripts that a watched file runs;
- claude's auto memory (`~/.claude/projects/*/memory`), which claude writes itself;
- the parts of `~/.claude/plugins` that claude or a plugin writes in normal use: `data`, `store`, `synced`, the caches
  of the plugin catalog, and the `.in_use` and `.orphaned_at` marks beside a plugin's files;
- the files that such an upgrade adds, on the first start after it.

### It restores Rust links

The image's Rust toolchain links in `~/.rustup/toolchains/<image toolchain>/bin` are restored at every container start,
so `cargo` and `rustc` stay the image's. A `rust-toolchain.toml` or `rustup default` can still select another toolchain
installed in HOME, which runs as installed. A toolchain an earlier image seeded is removed, and a default that names it
moves to the current image's.

### What emu trusts on the macOS VM route

On the macOS VM route, what emu trusts does not pass through these files:

- The egress self-check runs over the guest admin's login.
- The include, context and `home_seed` steps run as `agent` through the admin's `sudo`, with no startup file and an
  empty environment.
- A session never starts in a clone an earlier session ran in. A leftover clone is exported first.

### Resetting HOME

`emu clean --home` deletes the HOME alone (logins, tool settings, shell history, caches) and keeps the clone. The next
session starts with a new HOME. `emu rm` deletes both.

## What persists in the clone

The workspace's clone also stays from one session to the next, until `emu run --fresh` or `emu rm`. `.git/config`,
`.git/hooks`, `.git/info` and build output the workspace keeps can hold something an earlier session left. The next
session's git and build tools load it.

emu narrows this as it does for HOME, and refuses no session:

- **It records history.** For each route's clone, emu records the narrowest `--net` and whether GitHub text or `--yolo`
  was used. A `dev` session in a clone that saw an `llm` session or staged GitHub text gets a warning. The warning names
  `emu run --fresh`, and `emu clean --home` too when the HOME saw one as well. `--fresh` alone keeps HOME. For a task's
  workspace it names `emu rm <workspace>` instead, which deletes both.
- **It lists changes.** At each session start emu names `.git/config`, `.git/info/attributes`, `.git/info/exclude` and
  each file in `.git/hooks` that changed since the last session start. Attributes can name a filter that runs a command,
  and an exclude hides a file from `git status`. The limits of [the HOME listing](#it-lists-changed-config) apply. The
  `.sample` files git puts beside hooks are left out, since git never runs them.

The listing leaves out the git config and hooks of submodules, and build output.

## Contents and toolchains

### Submodules and Git LFS

- **Submodules** arrive at the commit your repo records, with their history, when your repo has a copy of that commit.
  See [Submodules in a session](#submodules-in-a-session).
- **Git LFS files** have their content when your repo has their objects. An object your repo lacks stays a pointer, and
  emu prints a note with the count. The session never fetches or pushes LFS objects, and its commits carry pointers. `emu import` copies the objects the
  imported commits add back into your repo, checked against their pointers. See
  [Git LFS in a session](workspaces.md#git-lfs-in-a-session).

### Submodules in a session

emu takes each submodule from your own copy of it: the checked-out one, or the one git keeps under `.git/modules`. It
sends the recorded commit and its history. emu does this for the seeded branch, and for the policy `base`.

- **Read-only.** The files have no write permission. `emu import` does not bring back a commit or change made in a
  submodule. `emu run` prints a note that says so.
- **No remote.** The session cannot fetch or push one. `git submodule update` works for the commits emu sent.
- **Left out.** A submodule is an empty directory, and a note names it, when your repo has no copy at the recorded
  commit. Run `git submodule update --init`, then `emu run --fresh`. The submodules of a submodule are always left out.
- **Shallow.** A shallow copy arrives with the history it has.
- **Git LFS** files in a submodule are pointers.
- **`emu sync`** sends the commits the synced branch records. It leaves the work tree alone, so the agent runs
  `git submodule update` after it merges.
- **Verify.** The runs of `emu import`, `emu verify` and `emu-verify` have the submodules your checked-out branch and
  the `base` record. One that the verified commit points elsewhere is an empty directory.
- **Unimported work.** An untouched submodule does not count. One with a change, an untracked file or a commit of the
  session counts as a [nested repository](workspaces.md#unimported-work).

### Native npm addons

On the Linux routes, an npm package without a prebuilt binary compiles in the session and in the import's verify run.
The image has the headers of its `node` in `/usr/local/include/node`, and `NPM_PACKAGE_CONFIG_NODE_GYP_NODEDIR` points
`node-gyp` at them, so nothing is downloaded from `nodejs.org`. This works with npm, pnpm, yarn and bun.

- Another `node` version that you install in HOME needs its own headers: set the variable to its prefix.
- `node-gyp` before 11.4 does not read the variable. If your repo depends on an older one, set
  `npm_config_nodedir = "/usr/local"` in its `[repo.env]` table. npm then prints a warning about that name.

### Rust toolchains

`/opt/rustup` (the image's toolchain) is read-only. Each repo has its own writable `RUSTUP_HOME` (`~/.rustup` in its
HOME volume), seeded at session start with links to the image's toolchain and a 105 MB copy of its compiler library, so
the compiler finds targets and components added there.

These install into that state through the proxy (`static.rust-lang.org`) on first use:

- a `rust-toolchain.toml` that names another channel;
- extra components (`llvm-tools-preview`) or extra targets;
- a pinned nightly
  (`rustup toolchain install nightly-YYYY-MM-DD --profile minimal --component miri --component rust-src`).

A pin equal to the image's toolchain downloads nothing. Any other pin, including an earlier image's toolchain, downloads
once per repo, roughly 0.5-1 GB on disk (more for a minimal nightly with miri). It persists in that repo's HOME and goes
with `emu rm`.

The image's `/opt` toolchain and the agent CLIs stay read-only. The image also drops group and other write from the
toolchain trees at build time (the official `rust` image ships them world-writable), so read-only does not rest on
`--read-only` alone.
