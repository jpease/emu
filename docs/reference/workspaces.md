# Workspaces

A workspace is the clone a repo's sessions work in. emu keeps it between sessions, together with the repo's own HOME
(logins, tool settings, caches).

Contents:

- [Listing workspaces](#listing-workspaces)
- [Unimported work](#unimported-work)
- [Worktrees in a session](#worktrees-in-a-session)
- [Removing workspaces](#removing-workspaces)
- [Importing from a workspace](#importing-from-a-workspace)
- [Git LFS in a session](#git-lfs-in-a-session)
- [Removing old workspaces (`emu gc`)](#removing-old-workspaces-emu-gc)
- [Workspace identity](#workspace-identity)
- [Moved repos and leftover volumes](#moved-repos-and-leftover-volumes)

```sh
emu ls                                # every workspace on both routes
emu rm [--force] [--archive DIR] [repo|workspace]  # one repo's workspaces and HOMEs; --archive saves their commits first
emu gc --older-than 30d               # list what would go; add --delete to remove it
```

## Listing workspaces

`emu ls` prints one line per workspace: its route, its name (the slug), its size (clone and HOME together), when a
session or `emu import` last used it, the work that deleting it would lose, and the repo it was seeded from. `emu run`
and `emu import` record the repo and the date in `~/.local/state/emu/workspaces/<slug>.json` (under `EMU_STATE`). A
workspace not used since that record existed shows its creation date.

Below the workspaces, `ls` lists the running emu containers (when Docker is running). Under
`running macOS VM sessions:` it lists each live VM session with its route, workspace and clone. A VM is live while its
`emu-vm` holds the clone's lock, which it does until it exits.

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, with no workspace yet:

```text
$ emu ls
no workspaces
```

`emu ls --json` prints this shape:

```text
{"workspaces": [{"route", "workspace", "size_bytes", "last_used", "unimported": {"commits", "dirty", "unknown", "nested"}, "repo"}], "images": [{"workspace", "image", "state"}], "other_volumes": [...], "containers": [{"name", "status"}], "sessions": [{"route", "workspace", "name"}], "complete", "notes": [...]}
```

- `size_bytes` is `null` when it was not measured.
- `last_used` is an RFC 3339 time, or `null` when unknown.
- `unimported.unknown` says why the work could not be measured. It is `""` otherwise.
- `unimported.nested` counts the nested git repositories, which `emu import` cannot bring back (see
  [Unimported work](#unimported-work)).
- `complete` is `false` when a backend could not be listed; `notes` say which.
- `containers` is `[]` without Docker.
- `sessions` lists the live sessions that are not containers: each running macOS VM (route `macos`), named after the
  clone it runs in (`VM <slug>-<pid>.bundle`).

Each workspace in `emu ls --json` also carries these fields:

- `"allowed_actions": [{"action", "command"}]`. It lists `import` (`emu import REPO`) when the workspace holds work
  `emu import` can bring back, or work that cannot be measured (`unimported.commits` above 0, `dirty`, or
  `unknown` set), then `review` (`emu review REPO`). It is `[]` when `repo` is `""`. For a task workspace both commands
  carry `--task NAME` (`emu import --task NAME REPO`). The field's rules are under
  [Reviewing imported work](review.md).
- `"task"` and `"parent"`. For a task workspace, these are the task's name and the slug of the repo it belongs to
  ([design](../design/host-tasks.md#43-workspace)). Both are `""` for a repo's own workspace. Text `emu ls` shows the task
  as `NAME of PARENT` in its TASK column.
- `"branches": [{"branch", "commit", "state", "verify", "verify_state", "verify_base", "verify_tail", "allowed_actions", "untrusted"}]`.
  This says where each branch imported from the workspace (`refs/agent/<workspace>/*`) stands. It is `[]` when there
  are none, or when the repo is unknown or gone. `verify_base` and `verify_tail` are present only for a flagged branch,
  as described below. Text `emu ls` lists the same states under `branches`, with the base's result
  beside a flag: `app-1  feat  imported  verify flagged (base fails too)`.

emu computes each branch's state on the host from refs and its own records, never from session text:

- `state` is one of:
  - `imported`: `emu review --branch` has not shown the tip.
  - `reviewed`: that command showed this exact tip. A tip that moves afterwards is `imported` again.
  - `published`: `emu land --push` pushed this exact tip, and the remote branch held it then. It comes from emu's
    record (`$EMU_STATE/published/<slug>.json`), never from GitHub. A tip that moves afterwards is not published.
  - `landed`: the repo's checked-out branch holds the tip. The tip is an ancestor, or merging it would change nothing,
    as after a cherry-pick or after you commit an `emu land --apply`, or the branch holds its commits as other commits
    with the same patch ids: each of the branch's own commits rebased or cherry-picked there, or one commit there that
    squashes them, though later commits changed the same lines again (see **Superseded branches** for the
    patch ids). The change must be at the same place in the file: the same lines changed elsewhere in it do not
    count. Or one commit there since their merge base carries a closing line for an issue the branch's own
    commits close by such a line, or is a merge of the branch, and changes every file the branch changes, whatever
    else it changes, and no later commit there reverts it: a squash of a version you rebased and resolved a
    conflict in.
    - A closing line starts a line of the message (the subject, a body line or a trailer), after at most `* ` or `- `
      as a GitHub squash lists the branch's commits: a GitHub closing keyword (`Closes`, `Fixes`, `Resolves` and their
      forms), `:` or spaces, then `#N`. A keyword inside a sentence (`This does not close #98`), on a quoted (`> `) or
      indented line, a bare `#N` and another repository's `OWNER/NAME#N` do not count.
    - A merge of the branch is a subject that reads exactly `Merge branch 'NAME'`, optionally followed by
      ` into OTHER`, or `Merge pull request #N from OWNER/NAME`. The name anywhere else does not count, and never when
      it is the checked-out branch's or its upstream's. A merge commit is compared with its first parent.
    - Reverted: a later commit's message has `This reverts commit <id>` for it, as `git revert` writes, or its change
      to those files undoes it exactly. A revert reverted again still counts as reverted.
    - The issue numbers come from the branch's own commits, which the session wrote: a session that writes another
      task's issue (or a host commit that closes the same issue and touches the same files) makes the branch read as
      `landed` though its own change is not there. Check `emu task status NAME` before `emu task forget --landed`.
  - `pushed`: that branch's upstream holds the tip the same way. A branch with no upstream configured is never
    `pushed`.
  - `unimported`: the branch has no imported ref. The work still sits in the workspace (`unimported` above), and
    `emu import` is its next step.
- `verify` is one of:
  - `passed`.
  - `flagged`: the verify command failed, timed out or could not start.
  - `not_run`: the policy has no verify command, there is no stored result for this exact tip and command, or emu did
    not try. `not_run` is never reported as `passed`.
- `verify_state` is the finer class that `emu review --json` names under `verify.state`: `not_run`,
  `could_not_start`, `timed_out`, `failed` or `passed`.
- `verify_base` and `verify_tail` are present only for a `flagged` tip: the base's `verify.state` (`not_run` when no
  base ran) and the last lines of the tip's output, at most 5, blank lines left out (session text). The base never
  clears the flag ([The base commit](verify.md#verifying-imported-branches)).
- `allowed_actions` lists the next valid step for the `state`, and never an override:
  - `imported` lists `review` (`emu review --branch BRANCH REPO`). It adds `verify`
    (`emu verify --branch BRANCH REPO`) when the policy sets a verify command and the tip has no result that ran.
  - `imported`, `reviewed` and `published` list `land` (`emu land --branch BRANCH REPO`, which still asks for the
    owner's confirmation), unless the verify result flags the tip.
  - `landed` and `pushed` list none.
  - A task workspace's branches carry `--task NAME`: `review` is `emu review --task NAME --branch BRANCH REPO`,
    `verify` is `emu verify --task NAME --branch BRANCH REPO` (same rule as above),
    `land` is `emu land --task NAME --branch BRANCH REPO` and, for a branch with no imported ref, `import` is
    `emu import --task NAME REPO`.
  - A workspace that is neither the repo's own nor a task's lists none.

`emu review --json` carries the same `"state"`, `"verify_result"` (the `verify` above), `"verify_base"` and
`"verify_tail"` on each branch. Its text report has a `state:` line.

Design: D-301, D-440; issues #71, #98 ([DECISIONS.md](../../DECISIONS.md)).

## Unimported work

Unimported work is what `emu import` has not brought back to the host repo yet. It counts:

- commits that no ref of the host repo reaches, on the workspace's branches, tags and stash entries, its HEAD and its
  linked worktrees' HEADs. Imported commits sit under `refs/agent/<slug>/*`.
- a seeded commit that the host has since dropped from every ref.
- uncommitted changes, in the clone or in a linked worktree.
- git repositories nested in the clone or in a linked worktree (a test fixture made with `git init`, a scaffolder's
  output, a cloned dependency).

`emu import` does not bring a nested repository back. The export leaves it out and names it; a gitlink the session
committed stays in the branch, without the repository's files. While a workspace holds one, `emu rm`, `emu gc --delete`
and `emu run --fresh` delete it only with `--force`, also after an import. A repository in an ignored directory does not
count, and neither does a submodule directory without a `.git`.

It leaves out the uncommitted changes that the last `emu import` brought back as `emu-wip-export` or
`emu-wip-worktree/<name>`, and untracked build output (see [Build output and caches](build-output.md)).

emu measures it where export runs: in a container with no network and the volumes mounted read-only. `ls` probes each
container workspace in a container of its own, so one repo's git filters never see another repo's workspace. On the
macOS VM route no VM boots: emu compares the probe the last export stored with the host as it is now.

## Worktrees in a session

A `git worktree` that an agent adds in a session belongs inside the clone, for example
`git worktree add .worktrees/<name> -b wt/<name>`. The macOS VM keeps only the clone between sessions, and a container's export reads
only the workspace volume (`/work`). A worktree elsewhere (`../<repo>-wt/<name>` on the VM; `/tmp` or home in a
container) is not kept with the workspace, and its uncommitted work is not reliably exported.

A worktree's branches are the clone's branches and import like any other. On the container and macOS VM routes,
`emu import` also brings back:

- each linked worktree's uncommitted work, committed on top of its HEAD to `emu-wip-worktree/<name>`, leaving out the
  same build output and context paths. `<name>` is the worktree's directory under `.git/worktrees`. The branch is not
  `emu-wip-export/<name>` because git cannot hold that beside `emu-wip-export`. A clean worktree adds nothing. A
  detached worktree whose commits no branch holds exports its HEAD there.
- each stash entry (`git stash`) as `emu-stash/<n>`, newest first.
- each tag whose commit no branch holds as `emu-tag/<name>`.

The clone's own `emu-wip-export` never includes a worktree inside it. These branches are rewritten at every export, so
`emu-wip-worktree/*` belongs to emu.

When a worktree's directory is gone, the export output names it and still exports its committed state. emu then prunes
its metadata (`git worktree prune`: no directory is deleted, and locked worktrees are kept). A worktree that cannot be
exported fails the import, naming its path.

On the same routes, `emu clean` and the build-size measure also cover each linked worktree's build output (see
[Build output and caches](build-output.md)).

## Removing workspaces

`emu rm` deletes one repo's workspace and HOME (logins, caches) on both routes, all or nothing, and prints the space it
freed. It asks `[y/N]` first. `--force` skips the question and also deletes unimported work. Without a terminal,
`--force` is required.

It takes one of:

- a repo path.
- a workspace name from `ls`.
- a repo's basename, when exactly one workspace's repo path ends in it. When several do, it lists them.

A path or workspace name wins, with one exception. A bare name that is a directory inside a larger work tree (not its
root), and that also names a workspace or a known repo, is refused. emu prints both readings and the command for each
(`emu rm ./app` or `emu rm <workspace>`), since `--force` would delete unimported work for the wrong one.

`emu rm` refuses while a session is live. Without `--force`, it also refuses while a workspace holds unimported work or
its work cannot be measured (repo moved, deleted or not recorded). `emu run --fresh` applies the same check to the
clone. When a session ends, `emu run` prints a warning if the workspace holds unimported work. Nothing is imported or
merged automatically.

A repo's task workspaces, their quarantine marks included, go in the same removal. Before removing anything, `emu rm`
refuses while one of them is running (`try: emu task cancel NAME REPO`) or holds work `emu import` has not brought back
(`try: emu import --task NAME REPO`). `--force` does not override that for a task. `emu rm --force WORKSPACE`, naming
the task's own workspace, discards it. When the task's record names another repository than the one now at its path
(see [Workspace identity](#workspace-identity)), `emu import --task` refuses that work, so the refusal names
`emu rm --archive '<dir>' <slug>` instead. So does the refusal of the repo's own workspace without `--force`.
`emu task forget` removes chosen finished tasks under the same rules, and their imported refs too once their work
landed (see **forget** under [Delegated tasks](../guides/delegated-tasks.md)).

`emu rm` keeps the transcripts emu archived from the repo's sessions and ends with a line giving their number and size.
`emu transcripts rm REPO` deletes them ([Transcripts](session-record.md#transcripts)).

### Archiving before removal (`--archive`)

`emu rm --archive DIR [repo|workspace]` saves the commits of every workspace the removal takes, then removes them as
`emu rm --force` does:

- **What is saved.** Each workspace's branches, the repo's own and every task's, on each route, go into
  `DIR/<workspace>.<route>.bundle` (for example `app-1a2b3c.container.bundle`). That is what `emu import` would take:
  every branch, plus the export's commits of uncommitted work, linked worktrees, stashes and tags no branch holds. No
  import check runs and nothing is written into the repo. Nested git repositories are not in the bundle.
- **Readable anywhere.** On the container route the export is made with no haves, so the bundle holds the whole
  history and names no prerequisite. On the macOS VM route the bundle is the one the store kept when the session ended
  (a clone a session left unexported is booted and exported first, as `emu import` does), made against the host's
  commits then. emu adds those commits from the repo at the recorded path when it still holds them, fetching the
  bundle (hooks off, fsck on) into a scratch repository that borrows the repo's objects and bundling that. The
  completed bundle can hold the repo's whole history, so it is cut off at the same limit as an export (below).
- **Incomplete bundles.** When the repo lacks those commits, or the completed bundle would be over the limit, the
  store's bundle is kept as it is: `git fetch` reads it only in a clone that holds them (`git bundle verify` lists
  them). emu prints a note for each such bundle when it writes it, and again after the last line, and then exits 5
  (see [Exit codes](running.md#exit-codes)). Everything is still archived and removed.
- **Reading it back.** `git fetch DIR/<name>.bundle 'refs/heads/*:refs/archive/<name>/*'` in any clone. The bundle is
  the session's work, untrusted: review it as you would an imported branch.
- **No identity check.** A repo path is not compared with the workspace's recorded repository, so
  `emu rm --archive DIR PATH` works after a history rewrite or with a new clone at the path.
- **Tasks.** A task's unimported work does not refuse the removal: it is in the archive. A running or in-use task
  still refuses it.
- **All or nothing.** DIR is made when missing. The bundles are written to a directory inside DIR. Only when every
  export has succeeded are they flushed to disk and given their names in DIR, by hard link (or, on a volume without
  them, a copy), which never replaces a file; DIR is flushed too, and the removal starts after that. A bundle already
  in DIR under a workspace's name, or a failed export, refuses the archive. If a name cannot be given, the bundles
  already placed are taken back. Either way nothing is removed and DIR is left as it was. Each export is capped at
  half of DIR's free space above 10 GiB, as an import's is.
- **Quarantine.** A quarantined workspace refuses the archive: the export runs git in it. Discard it with
  `emu rm --force`, or lift the mark first.
- A workspace with no clone (a HOME only) has nothing to save, and emu says so.

Design: D-320 ([DECISIONS.md](../../DECISIONS.md)).

## Importing from a workspace

`emu import` holds the repo's workspace lock, so it is refused while a session for that repo is running or another emu
command holds the repo. While it writes into the repo's git directory, it also holds that directory's lock
(`$EMU_TMP/locks/gitdir/`), which the repo's linked worktrees share. An import from another workspace into the same git
directory, such as another task's ([docs/design/host-tasks.md](../design/host-tasks.md) section 4.3), waits for it and
says so.

`emu import --task NAME [repo]` imports the workspace of the repo's task NAME instead of the repo's own, to
`refs/agent/<task workspace>/*`. It runs the same checks and the same `--accept-risky` gate. The owner uses it to bring
back a task that was cancelled or whose own import was refused. When it succeeds, it marks the task `imported` (see
[Delegated tasks](../guides/delegated-tasks.md)).

## Git LFS in a session

A file whose path `.gitattributes` gives `filter=lfs` has its content in the session, with no network. The
image and every macOS golden carry git-lfs.

- **Seed, `--fresh` and `emu sync`.** emu reads the Git LFS pointers in the seeded trees on the host: the branch's tip
  and, with a policy `base` (or a task's trunk), the base's. It needs no git-lfs on the host. A pointer is a blob of at
  most 1024 bytes in the spec's v1 format, with a `sha256` oid. emu copies each object they name from the host's
  `.git/lfs/objects` into the workspace's, checking its size and sha256.
- **The clone.** It gets `git lfs install --local --skip-smudge --skip-repo`, `lfs.url` set to
  `http://127.0.0.1:9/emu-lfs-off` (nothing listens there) and `lfs.locksverify=false`. A seed then runs
  `git lfs checkout`. A checkout or merge in the session writes the content of the objects the clone holds and leaves
  any other LFS file as its pointer. Nothing is fetched or pushed.
- **Sync.** `emu sync` adds the objects to the clone's store and leaves the work tree alone. Merging the synced ref
  writes their content.
- **Missing objects.** An object the host's store lacks, or holds with the wrong size or sha256, stays a pointer. emu
  prints one note with the count. `git lfs fetch` on the host, then `emu sync`, brings it in.
- **Size.** emu prints how many objects it copied and their size. It warns above 1 GiB, because every seed, `--fresh`
  and sync copies them all again.
- **Only the tips.** Objects named only by older commits are not copied. Such a file stays a pointer when an older
  commit is checked out.
- **Older image or golden.** One without git-lfs leaves the files as pointer text and says so.

On import, the commits carry pointers only. The clone's filter stores a changed LFS file as a new pointer when it is
committed, and so does the export's commit of uncommitted work.

- Once an import goes ahead, emu lists the pointers among the blobs the imported commits add. It asks the workspace for
  the objects the host's `.git/lfs/objects` lacks. On the macOS VM route they come from the stored clone, without a
  boot.
- emu keeps an object only when its size and sha256 are its pointer's. It writes nothing else the workspace sends.
- The report says what happened, before the verify results, and adds a `WARNING:` line for refused entries or a
  failed copy. With `--json` these lines go to stderr.

  ```text
  Git LFS: the imported commits name 2 new objects: 1 copied into .git/lfs/objects (3m), 1 already there, 0 not copied (those files are pointers without content here).
  ```

- Copying never blocks an import. When the objects together take more than the free-space budget of the bundle, none
  is copied. The next `emu import` asks again for what was not copied, until the branch lands, so import again before
  you land the branch or remove the workspace.
- `emu land` writes the pointers. `git lfs checkout` then writes their content from the objects import copied, and
  `git lfs fsck` finds them.

Design: D-185 ([DECISIONS.md](../../DECISIONS.md)).

## Removing old workspaces (`emu gc`)

`emu gc` selects workspaces last used longer ago than `--older-than` (`30d`, `12h`) and larger than `--larger-than`
(`2g`), whichever are given. A workspace whose date or size is unknown does not match. `gc` lists the matches with the
space they hold, and `--delete` removes them after a `[y/N]` question. `--force` skips the question; without a
terminal, `--delete` needs it.

`gc` never deletes unimported work. Workspaces that are in use, hold unimported work or cannot be measured are listed
as kept; remove those with `rm --force`. On the container route the space is freed on Docker's disk, the VM file
system that holds every volume.

`gc` reads each workspace's record again when its turn comes, so a change made while it waits for your answer counts.
It keeps a workspace quarantined meanwhile (`quarantined`) and one that no longer matches `--older-than`
(`used since it was listed`).

## Workspace identity

A workspace follows the repository, not only the path. Seeding records the host repo's root commit ids
(`git rev-list --max-parents=0 HEAD`, sorted) in the volume's `emu.roots` label, the host record and the VM store's
`meta.json`.
`emu run`, `emu import` and `emu sync` compare them with the repo at the path. `emu rm <path>` compares the host
record.

A different repository is refused. This happens with a new clone where the old one was deleted, or with a slug
collision. The message is:

`workspace <slug> was seeded from <repo>; this is a different repository (emu rm <slug> deletes the old workspace, emu run --fresh re-clones)`

`emu rm <slug>` still works, and so does `--fresh`, which clones again. `emu task start` is refused too, with its own
message: the old record blocks every task of the repo, and the step that unblocks it is `emu rm <slug>`, which also
removes the repo's tasks. `emu import` cannot bring back the old workspace's or its tasks' commits, so
`emu rm --archive DIR <slug>` (or the repo's path) saves them as bundles in DIR before removing the workspaces; the
refusals name it (see [Archiving before removal](#archiving-before-removal---archive)). When the host record
names another repository than the one at the path, `--fresh` also discards that workspace's HOME, as
`emu clean --home` does: its logins, tool settings and caches belong to the other repository. The question it asks
before deleting anything says so. Only once the deletion is done does the record take the new identity and forget the
HOME's recorded use, the outbox's filed record and the tool-config manifest. A `--fresh` that is declined or fails
changes nothing.

Only the host's record is compared, so a workspace whose record was lost keeps its HOME under `--fresh`.

Forks share root commits, so a fork at the same path passes the identity check and gets the original's clone and HOME.
`--fresh` of a fork keeps HOME, as `--fresh` of the same repository does. `emu clean --home` or `emu rm` drops it.

A workspace with no recorded identity adopts the current repo's on first use, with one note.

A shallow clone has no identity to record: git reports the commits its history is cut at as root commits, and a
session seeded from it fails at the seed. `emu run`, `emu import`, `emu sync`, `emu task start` and `emu quarantine`
refuse one before anything starts, naming `git -C <repo> fetch --unshallow`; so does `emu rm <path>` when the path
has a workspace (`emu rm <slug>` still works).

Design: D-250, D-320 ([DECISIONS.md](../../DECISIONS.md)).

## Moved repos and leftover volumes

A moved repo gets a new slug, so a new workspace. The old one shows as `unknown (repo moved or deleted)`. To keep its
work, move the repo back, run `emu import`, then `emu rm`; or save it as bundles with `emu rm --archive DIR <slug>`.

A workspace whose session left its clone unexported shows as `unknown (a session left its clone unexported; emu import recovers it)`.

`ls` lists volumes not named `emu-ws-<slug>` or `emu-home-<slug>` separately; remove them with `docker volume rm`. On
the macOS VM route these entries are paths: stray session clones, scratch bundles from a provision, doctor or verify
run, and other files in `vm_dir` or the workspace store. `emu reap` deletes a scratch bundle once its process is gone;
no emu command removes the others, so delete the directory once no emu VM is running. `emu ls --json` lists both kinds in `other_volumes`.
