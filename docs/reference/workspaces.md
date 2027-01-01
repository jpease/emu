# Workspaces

A workspace is the clone a repo's sessions work in. emu keeps it between sessions, together with the repo's own HOME
(logins, tool settings, caches).

Contents:

- [Named workspaces](#named-workspaces)
- [Disk use (`emu disk`)](#disk-use-emu-disk)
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
emu disk                              # what takes disk space, and the command that frees each
emu ls                                # every workspace on both routes
emu rm [--force] [--archive DIR] [--workspace NAME] [repo|workspace]  # one repo's workspaces and HOMEs; --archive saves their commits first
emu gc --older-than 30d               # list what would go; add --delete to remove it
```

## Disk use (`emu disk`)

Start here when the disk fills. `emu disk` lists what emu keeps, its size on disk and the command that frees it. It
deletes nothing and boots nothing.

| Row | Freed by |
|---|---|
| `workspaces` (all of them, clones and HOMEs) | [`emu gc`](#removing-old-workspaces-emu-gc); `emu clean <repo>` for build output alone ([Cleaning](build-output.md#cleaning-build-output-and-home)) |
| a workspace whose source repo moved or is deleted | `emu rm --archive '<dir>' <workspace>`, which saves its commits first ([Archiving](#archiving-before-removal---archive)). `gc` keeps it and names the same command |
| each golden, trial and scratch bundle in `vm_dir` | `emu vm golden rm NAME`, or `emu reap` for a stray scratch bundle. Images that sessions or a provision need show `-` |
| `Go module cache` | nothing to do: emu keeps it under its limit |
| `lead tool profiles` (`emu host setup`, `emu lead`) | no command; shown so the total is accounted for |
| each repo's transcripts | `emu transcripts rm REPO`, or `emu gc --delete` for old ones with [`transcript_max_age`](session-record.md#keeping-transcripts-for-a-limited-time) set ([Transcripts](session-record.md#transcripts)) |

Sizes are allocated blocks. APFS and reflink clones share blocks, so deleting one can free less than its size. Docker
images and build cache of a Linux host's container route are not listed ([Reclaiming disk
space](images.md#reclaiming-disk-space)). It exits 1 when something could not be measured, after printing the rest.

## Named workspaces

A repo has one workspace of its own. `emu run --workspace NAME` gives it another, so that
[two sessions run at once](running.md#a-second-session-on-one-repo). The name is part of the workspace's slug: beside
`app-1a2b3c`, workspace `two` is `app_two-1a2b3c`. Clone, HOME, imported refs, reviewed tips, verify results, outbox and
MCP queue are its own.

`import`, `review`, `diff`, `land`, `sync`, `verify --branch`, `outbox`, `mcp log`, `queue`, `show`, `file` and `drop`,
`rm` and `clean` take `--workspace NAME`. Without it they act on the repo's own workspace. When the repo has others, a
note says so:

```text
note: using the repo's own workspace, app-1a2b3c
  others, for --workspace: two
```

- `emu land` with no `--branch` lands what is ready in every workspace, the repo's own first, then the named ones by
  name, then the tasks'. With `--branch`, `--workspace NAME` goes before the `--branch` it is for, as `--task` does.
- `emu rm REPO` leaves the named workspaces. Remove one with `emu rm --workspace NAME REPO` or `emu rm SLUG`.
- `emu gc` takes each workspace by its own age, size and unimported work.
- `emu quarantine` stops and marks all of them, and `--lift` lifts them together.
- `emu log` shows the events of all of them. An event of a named one says `workspace NAME`.
- Transcripts go to the repo's one archive.

A directory next to the repo can have the slug that a name would give, though that is unlikely: `app_two` with the same
six hash digits. emu then refuses the later of the two and names the other's path. Use another name.

## Listing workspaces

`emu ls` prints one line per workspace: route, name (the slug), size (clone and HOME together), when a session or `emu import` last used it, the work deleting it would lose, and the repo it was seeded from. When a workspace has a [name](#named-workspaces), a NAME column shows it. `emu run` and `emu import` record the repo and date in `~/.local/state/emu/workspaces/<slug>.json` (under `EMU_STATE`). A workspace not used since that record existed shows its creation date.

Below the workspaces, `ls` lists the running emu containers (when Docker is running) and, under `running VM sessions:`, each live VM session with its route, workspace and clone. A VM is live while its `emu-vm` holds the clone's lock. Last comes the [capacity](#capacity) block.

`emu ls --json` prints this shape:

```text
{"workspaces": [{"route", "workspace", "size_bytes", "last_used", "unimported": {"commits", "dirty", "unknown", "nested"}, "repo"}], "images": [{"workspace", "image", "state"}], "other_volumes": [...], "containers": [{"name", "status"}], "sessions": [{"route", "workspace", "name"}], "capacity": {...}, "complete", "notes": [...]}
```

- `size_bytes` is `null` when not measured.
- `last_used` is RFC 3339, or `null` when unknown.
- `unimported.unknown` says why the work could not be measured, else `""`.
- `unimported.nested` counts nested git repositories ([Unimported work](#unimported-work)).
- `complete` is `false` when a backend could not be listed, and `notes` say which.
- `containers` is `[]` without Docker.
- `sessions` lists live non-container sessions: each running VM (route `macos` or `linux-vm`), named after its clone (`VM <slug>-<pid>.bundle`).
- `capacity` is described [below](#capacity).

Each workspace also carries:

- `"allowed_actions": [{"action", "command"}]` ([rules](review.md#review-json-emu-review---json)): `import` (`emu import REPO`) when the workspace holds work `emu import` can bring back or that cannot be measured (`unimported.commits` above 0, `dirty`, or `unknown`), then `review` (`emu review REPO`). It is `[]` when `repo` is `""`. A task workspace's commands carry `--task NAME`.
- `"task"` and `"parent"`: for a task workspace, the task's name and the slug of the repo it belongs to ([design](../design/host-tasks.md#43-workspace)); `""` otherwise. Text `emu ls` shows `NAME of PARENT` in its TASK column.
- `"workspace_name"`: what `--workspace` takes for a [named workspace](#named-workspaces), whose `"parent"` is the repo's own slug; `""` otherwise. Its commands carry `--workspace NAME`.
- `"branches": [{"branch", "commit", "state", "verify", "verify_state", "verify_base", "verify_tail", "allowed_actions", "untrusted"}]`: where each imported branch (`refs/agent/<workspace>/*`) stands. `[]` when there are none, or the repo is unknown or gone. Text `emu ls` lists the same states under `branches`, with the base's result beside a flag: `app-1  feat  imported  verify flagged (base fails too)`.

emu computes each branch's state on the host from refs and its own records, never from session text:

| `state` | Meaning |
| --- | --- |
| `imported` | `emu review --branch` has not shown the tip |
| `reviewed` | that command showed this exact tip; a tip that moves is `imported` again |
| `published` | `emu land --push` pushed this exact tip and the remote branch held it then, by emu's record (`$EMU_STATE/published/<slug>.json`), never GitHub; a tip that moves is not published |
| `landed` | the repo's checked-out branch holds the tip (below) |
| `pushed` | that branch's upstream holds the tip the same way; never for a branch with no upstream |
| `unimported` | the branch has no imported ref; the work sits in the workspace and `emu import` is next |

The checked-out branch holds a tip in any of these cases:

- The tip is an ancestor.
- Merging it would change nothing, as after a cherry-pick or after you commit an `emu land --apply`.
- It holds the branch's commits as other commits with the same patch ids: each rebased or cherry-picked there, or one commit that squashes them, though later commits changed the same lines again. The change must be at the same place in the file.
- One commit there since their merge base changes every file the branch changes, whatever else it changes, and no later commit reverts it. It must also carry a closing line for an issue the branch's own commits close by such a line, or be a merge of the branch. This covers a squash of a version you rebased and resolved a conflict in.

Terms:

- A closing line starts a line of the message (subject, body line or trailer), after at most `* ` or `- ` as a GitHub squash lists commits: a GitHub closing keyword (`Closes`, `Fixes`, `Resolves` and their forms), `:` or spaces, then `#N`. A keyword inside a sentence (`This does not close #98`), on a quoted (`> `) or indented line, a bare `#N` and `OWNER/NAME#N` do not count.
- A merge of the branch is a subject that reads exactly `Merge branch 'NAME'`, optionally followed by ` into OTHER`, or `Merge pull request #N from OWNER/NAME`. Never when NAME is the checked-out branch's or its upstream's. A merge commit is compared with its first parent.
- Reverted: a later commit's message has `This reverts commit <id>` for it, as `git revert` writes, or its change to those files undoes it exactly. A revert reverted again still counts as reverted.
- The issue numbers come from the branch's own commits, which the session wrote: a session that writes another task's issue (or a host commit that closes the same issue and touches the same files) makes the branch read as `landed` though its change is not there. Check `emu task status NAME` before `emu task forget --landed`.

Verify fields:

- `verify` is `passed`, `flagged` (failed, timed out or could not start) or `not_run` (no verify command, no stored result for this exact tip and command, or not tried). `not_run` is never reported as `passed`.
- `verify_state` is the finer class of `emu review --json`'s `verify.state`: `not_run`, `could_not_start`, `timed_out`, `failed` or `passed`.
- `verify_base` and `verify_tail` are present only for a `flagged` tip ([The base commit](verify.md#verifying-imported-branches)). The base never clears the flag.

A branch's `allowed_actions` follow [Review JSON](review.md#review-json-emu-review---json); `verify` is listed only when the policy sets a verify command. A task workspace's carry `--task NAME` (`review`, `verify`, `land`), and a branch with no imported ref lists `import` (`emu import --task NAME REPO`). A named workspace's carry `--workspace NAME`. A workspace that is none of these lists none.

`emu review --json` carries the same `"state"`, `"verify_result"` (the `verify` above), `"verify_base"` and `"verify_tail"` on each branch. Its text report has a `state:` line.

### Capacity

The `capacity:` block of `emu ls` shows how much of each limit is in use now, over every emu instance on the host. `held by:` then names each holder with its memory. Reading it takes no slot.

| Line, and field of `capacity` | What it counts | Fields |
| --- | --- | --- |
| `machine_cap` | Running tasks and schedule ticks ([Machine cap](delegated-tasks.md#machine-cap)). | `limit`, `in_use` |
| `macos_vm_slots` | macOS VMs: sessions, verify runs, `emu vm open`, golden commands. | `limit`, `in_use` |
| `linux_vm_slots` | Linux VMs: sessions, verify runs, builds. | `limit`, `in_use` |
| `vm_mem` | Memory of all macOS, Linux and proxy VMs, in GiB ([Slots and the memory cap](linux-vm-route.md#slots-and-the-memory-cap)). | `limit_gib`, `in_use_gib` |
| `container_mem` | On a Linux host, memory of the session and verify containers, in GiB ([Memory budget](resource-limits.md#memory-budget)). | `limit_gib`, `in_use_gib` |
| `disk`, in JSON the list `disks` | Free space of each disk sessions write to, and the global `min_free`. A start needs [more than the floor](resource-limits.md#enforcement). | `name`, `free_bytes`, `min_free_bytes` |

- `holders` is a list of `{"limit", "holder", "mem_gib"}`. `limit` is the field the holder counts against. `holder` is what it wrote into its slot: the workspace, what it does, its memory and its pid.
- `mem_gib` is `null` for a task or tick, whose VM is a holder of its own, and for a VM that has not recorded its size yet. That VM is missing from `in_use_gib` too.
- A proxy VM counts against `vm_mem` alone.
- On a Linux host sessions run in containers, so the three VM fields are `null` and their lines are left out. On macOS `container_mem` is. The disk is Docker's, read through emu's proxy container. While that one does not run, `free_bytes` is `null`.
- A field that cannot be read is `null` too, and `notes` say why. `capacity` itself is `null` when the policy cannot be read.

## Unimported work

Unimported work is what `emu import` has not brought back to the host repo:

- commits that no ref of the host repo reaches, on the workspace's branches, the tags the agent made or moved, stash entries, HEAD and linked worktrees' HEADs. Imported commits sit under `refs/agent/<slug>/*`. The commit of your own [uncommitted changes](session-contents.md#uncommitted-changes) does not count.
- a seeded commit the host has since dropped from every ref.
- uncommitted changes, in the clone or a linked worktree. A file of an ignored name counts once the session stages it (`git add -f`).
- git repositories nested in the clone or a linked worktree (a test fixture made with `git init`, a scaffolder's output, a cloned dependency).

`emu import` does not bring a nested repository back. The export leaves it out and names it. A gitlink the session committed stays in the branch, without the repository's files. While a workspace holds one, `emu rm`, `emu gc --delete` and `emu run --fresh` delete it only with `--force`, also after an import. A repository in an ignored directory does not count, nor does a submodule directory without a `.git`, nor a [submodule emu seeded](session-contents.md#submodules-in-a-session) that the session left untouched.

It does not count uncommitted changes the last `emu import` brought back as `emu-wip-export` or `emu-wip-worktree/<name>`, or untracked build output (see [Build output and caches](build-output.md)).

emu measures it where export runs: in a container with no network and the volumes mounted read-only. `ls` probes each container workspace in its own container, so one repo's git filters never see another's workspace. On the macOS VM route no VM boots: emu compares the probe the last export stored with the host now.

## Worktrees in a session

A `git worktree` an agent adds belongs inside the clone, for example `git worktree add .worktrees/<name> -b wt/<name>`. The macOS VM keeps only the clone between sessions, and a container's export reads only the workspace volume (`/work`). A worktree elsewhere (`../<repo>-wt/<name>` on the VM, `/tmp` or home in a container) is not kept, and its uncommitted work is not reliably exported.

A worktree's branches import like any other. On the container and macOS VM routes, `emu import` also brings back:

- each linked worktree's uncommitted work, committed on top of its HEAD to `emu-wip-worktree/<name>` (`<name>` is its directory under `.git/worktrees`), leaving out the same build output and context paths. A clean worktree adds nothing. A detached worktree whose commits no branch holds exports its HEAD there.
- each stash entry as `emu-stash/<n>`, newest first.
- each tag the agent made or moved whose commit no branch holds, as `emu-tag/<name>`.

The clone's own `emu-wip-export` never includes a worktree inside it. These branches are rewritten at every export, so `emu-wip-worktree/*` belongs to emu.

When a worktree's directory is gone, the export output names it and still exports its committed state, then prunes its metadata (`git worktree prune`: no directory is deleted, locked worktrees are kept). A worktree that cannot be exported fails the import, naming its path.

`emu clean` and the build-size measure also cover each linked worktree's build output ([Build output and caches](build-output.md)).

## Removing workspaces

`emu rm` deletes one repo's workspace and HOME (logins, caches) on both routes, all or nothing, and prints the space freed. It asks `[y/N]` first. `--force` skips the question and also deletes unimported work. Without a terminal, `--force` is required.

It takes a repo path, a workspace name from `ls`, or a repo's basename when exactly one workspace's repo path ends in it (several are listed). A path or workspace name wins, except that a bare name that is a directory inside a larger work tree (not its root), and that also names a workspace or known repo, is refused. emu prints both readings and their commands (`emu rm ./app` or `emu rm <workspace>`), since `--force` would delete unimported work for the wrong one.

`emu rm` refuses while a session is live. Without `--force`, it also refuses while a workspace holds unimported work or its work cannot be measured (repo moved, deleted or not recorded). `emu run --fresh` applies the same check to the clone. When a session ends, `emu run` warns if the workspace holds unimported work. Nothing is imported or merged automatically.

A repo's [named workspaces](#named-workspaces) stay. Its task workspaces, quarantine marks included, go in the same removal. Before removing anything, `emu rm` refuses while one is running (`try: emu task cancel NAME REPO`) or holds unimported work (`try: emu import --task NAME REPO`). `--force` does not override that for a task. `emu rm --force WORKSPACE`, naming the task's own workspace, discards it. When the task's record names another repository than the one now at its path ([Workspace identity](#workspace-identity)), `emu import --task` refuses that work, so the refusal names `emu rm --archive '<dir>' <slug>`, as does the repo's own workspace's refusal. `emu task forget` removes chosen finished tasks under the same rules, and their imported refs once their work landed ([Delegated tasks](delegated-tasks.md)).

`emu rm` keeps the archived transcripts and ends with their number and size. `emu transcripts rm REPO` deletes them ([Transcripts](session-record.md#transcripts)).

### Archiving before removal (`--archive`)

`emu rm --archive DIR [repo|workspace]` saves the commits of every workspace the removal takes, then removes them as `emu rm --force` does:

- **What is saved.** Each workspace (the repo's own and every task's), per route, goes into `DIR/<workspace>.<route>.bundle` (for example `app-1a2b3c.container.bundle`): every branch, plus the export's commits of uncommitted work, linked worktrees, stashes and tags no branch holds. No import check runs and nothing is written into the repo. Nested git repositories are not in the bundle.
- **Readable anywhere.** On the container route the export is made with no haves, so the bundle holds the whole history with no prerequisite. For a clone with a [cut history](session-contents.md#history-depth) emu adds the rest from your repo. On the macOS VM route the bundle is the one the store kept when the session ended (an unexported clone is booted and exported first, as `emu import` does), made against the host's commits then. emu adds those commits from the repo at the recorded path when it still holds them (hooks off, fsck on, in a scratch repository that borrows the repo's objects). The completed bundle is cut off at the same limit as an export (below).
- **Incomplete bundles.** When the repo lacks those commits, or the completed bundle would exceed the limit, the store's bundle is kept as it is: `git fetch` reads it only in a clone that holds them (`git bundle verify` lists them). emu notes each such bundle when written and again after the last line, then exits 5 ([Exit codes](running.md#exit-codes)). Everything is still archived and removed.
- **Reading it back.** `git fetch DIR/<name>.bundle 'refs/heads/*:refs/archive/<name>/*'` in any clone. The bundle is the session's untrusted work: review it as an imported branch.
- **No identity check.** The repo path is not compared with the recorded repository, so it works after a history rewrite or with a new clone at the path.
- **Tasks.** Unimported task work does not refuse the removal, since it is archived. A running or in-use task still refuses.
- **All or nothing.** DIR is made when missing. Bundles are written to a directory inside DIR, and only when every export succeeded are they flushed and named in DIR by hard link (or copy), never replacing a file. DIR is flushed, then removal starts. A bundle already in DIR under a workspace's name, a failed export, or a name that cannot be given refuses the archive: nothing is removed and DIR is left as it was. Each export is capped at half of DIR's free space above 10 GiB, as an import's is.
- **Quarantine.** A quarantined workspace refuses the archive, since the export runs git in it. Discard it with `emu rm --force`, or lift the mark first.
- A workspace with no clone (HOME only) has nothing to save, and emu says so.

## Importing from a workspace

`emu import` holds the repo's workspace lock, so it is refused while a session for that repo is running or another emu command holds the repo. While writing into the repo's git directory it also holds that directory's lock (`$EMU_TMP/locks/gitdir/`), shared by linked worktrees. An import from another workspace into the same git directory, such as another task's ([docs/design/host-tasks.md](../design/host-tasks.md) section 4.3), waits and says so.

`emu import --task NAME [repo]` imports the workspace of the repo's task NAME, to `refs/agent/<task workspace>/*`, with the same checks and the same `--accept-risky` and `--accept-secrets` gates. Use it for a task that was cancelled or whose own import was refused. On success it marks the task `imported` ([Delegated tasks](delegated-tasks.md)).

## Git LFS in a session

A file whose path `.gitattributes` gives `filter=lfs` has its content in the session, with no network. The image and every macOS golden carry git-lfs.

- **Seed, `--fresh` and `emu sync`.** emu reads the LFS pointers in the seeded trees on the host: the branch's tip and, with a policy `base` (or a task's trunk), the base's. It needs no git-lfs on the host. A pointer is a blob of at most 1024 bytes in the spec's v1 format, with a `sha256` oid. emu copies each named object from the host's `.git/lfs/objects` into the workspace's, checking size and sha256.
- **The clone.** It gets `git lfs install --local --skip-smudge --skip-repo`, `lfs.url` set to `http://127.0.0.1:9/emu-lfs-off` (nothing listens there) and `lfs.locksverify=false`. A seed then runs `git lfs checkout`. A checkout or merge in the session writes content for the objects the clone holds and leaves other LFS files as pointers. Nothing is fetched or pushed.
- **Sync.** `emu sync` adds objects to the clone's store and leaves the work tree alone. Merging the synced ref writes their content.
- **Missing objects.** An object the host's store lacks, or holds with the wrong size or sha256, stays a pointer, with one note giving the count. Run `git lfs fetch` on the host, then `emu sync`.
- **Size.** emu prints the number and size of copied objects, and warns above 1 GiB, because every seed, `--fresh` and sync copies them all again.
- **Only the tips.** Objects named only by older commits are not copied, so such a file stays a pointer when an older commit is checked out.
- **Older image or golden** without git-lfs leaves the files as pointer text and says so.

On import, commits carry pointers only. The clone's filter stores a changed LFS file as a new pointer when committed, and so does the export's commit of uncommitted work.

- Once an import goes ahead, emu lists the pointers among the blobs the imported commits add and asks the workspace for the objects the host's `.git/lfs/objects` lacks (on the macOS VM route, from the stored clone without a boot).
- emu keeps an object only when its size and sha256 are its pointer's. It writes nothing else the workspace sends.
- The report says what happened, before the verify results, with a `WARNING:` line for refused entries or a failed copy. With `--json` these lines go to stderr.

  ```text
  Git LFS: the imported commits name 2 new objects: 1 copied into .git/lfs/objects (3m), 1 already there, 0 not copied (those files are pointers without content here).
  ```

- Copying never blocks an import. When the objects together exceed the bundle's free-space budget, none is copied. The next `emu import` asks again for what was not copied, until the branch lands, so import again before you land the branch or remove the workspace.
- `emu land` writes the pointers. `git lfs checkout` then writes their content from the copied objects, and `git lfs fsck` finds them.

## Removing old workspaces (`emu gc`)

`emu gc` selects workspaces last used longer ago than `--older-than` (`30d`, `12h`) and larger than `--larger-than` (`2g`), whichever are given. A workspace with unknown date or size does not match. `gc` lists matches with their space, and `--delete` removes them after a `[y/N]` question. `--force` skips the question; without a terminal, `--delete` needs it.

`gc` never deletes unimported work. Under a workspace it keeps because its source repo is gone, it prints the
`emu rm --archive` command that removes it. Workspaces that are in use, hold unimported work or cannot be measured are listed as kept; remove those with `rm --force`. On the container route the space is freed on Docker's disk, the VM file system that holds every volume.

With [`transcript_max_age`](session-record.md#keeping-transcripts-for-a-limited-time) in the policy file, `gc` also lists archived transcripts older than that, and `--delete` deletes their files.

`gc` reads each workspace's record again when its turn comes. It keeps one quarantined meanwhile (`quarantined`) and one that no longer matches `--older-than` (`used since it was listed`).

## Workspace identity

A workspace follows the repository, not only the path. Seeding records the host repo's root commit ids (`git rev-list --max-parents=0 HEAD`, sorted) in the volume's `emu.roots` label, the host record and the VM store's `meta.json`. `emu run`, `emu import` and `emu sync` compare them with the repo at the path. `emu rm <path>` compares the host record.

A different repository (a new clone where the old one was deleted, or a slug collision) is refused:

`workspace <slug> was seeded from <repo>; this is a different repository (emu rm <slug> deletes the old workspace, emu run --fresh re-clones)`

`emu rm <slug>` and `--fresh` (which clones again) still work. `emu task start` is refused too, with its own message: the old record blocks every task of the repo until `emu rm <slug>`, which also removes the repo's tasks. `emu import` cannot bring back the old workspace's or its tasks' commits, so the refusals name `emu rm --archive DIR <slug>` (or the repo's path) to save them as bundles first ([Archiving before removal](#archiving-before-removal---archive)).

When the host record names another repository than the one at the path, `--fresh` also discards that workspace's HOME (logins, tool settings, caches), as `emu clean --home` does, and its question says so. It does this for the repo's workspace on every [route](running.md#routes), and refuses when one of them cannot be read. Only once the deletion is done does the record take the new identity and forget the HOME's recorded use, the outbox's filed record and the tool-config manifest. A declined or failed `--fresh` changes nothing.

Only the host's record is compared, so a workspace whose record was lost keeps its HOME under `--fresh`.

Forks share root commits, so a fork at the same path passes the check and gets the original's clone and HOME, which `--fresh` keeps. `emu clean --home` or `emu rm` drops it.

A workspace with no recorded identity adopts the current repo's on first use, with one note.

A repo that is itself a shallow clone works too. The session gets the history the repo has. Its identity is the commits its history is cut at, and it stays the same repository while it holds them, so you can deepen it or run `git fetch --unshallow`.

- When git has dropped those commits, for example after a new shallow clone at the same path, emu refuses and names `git -C <repo> fetch --unshallow`.
- `git fetch --depth 1` cuts the history anew. `emu sync` then brings commits that share no history with the session's, and git refuses to merge them.
- On the container route, a bundle from `emu rm --archive` names commits a shallow repo lacks. Run `git fetch --unshallow` first for one that git can read elsewhere.

## Moved repos and leftover volumes

A moved repo gets a new slug, so a new workspace. The old one shows as `unknown (repo moved or deleted)`. To keep its work, move the repo back, run `emu import`, then `emu rm`, or save bundles with `emu rm --archive DIR <slug>`.

A workspace whose session left its clone unexported shows as `unknown (a session left its clone unexported; emu import recovers it)`.
While `vm_dir` is missing, for example on an unmounted volume, it shows as `unknown (a session left its clone <clone> unexported, and vm_dir is missing: <path>)`. `emu import`, `emu outbox` and `emu clean --home` refuse it until `vm_dir` is back. `emu rm` needs `--force`, which gives up the clone's work.

`ls` lists volumes not named `emu-ws-<slug>` or `emu-home-<slug>` separately. Remove them with `docker volume rm`. On the macOS VM route these entries are paths: stray session clones, scratch bundles from a provision, doctor or verify run, and other files in `vm_dir` or the workspace store. `emu reap` deletes a scratch bundle once its process is gone. No emu command removes the others, so delete the directory once no emu VM is running. `emu ls --json` lists both kinds in `other_volumes`.
