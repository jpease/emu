# Landing and pushing

`emu land` brings a reviewed, imported commit into the checked-out branch after you confirm it, or with `--push` pushes
it to a branch on your remote for a pull request.

Contents:

- [Landing a commit](#landing-a-commit)
- [Landing what is ready](#landing-what-is-ready)
- [Importing and landing in one step](#importing-and-landing-in-one-step)
- [The pull request draft of a series](#the-pull-request-draft-of-a-series)
- [Pushing a commit for a pull request](#pushing-a-commit-for-a-pull-request)

## Landing a commit

`emu land` ([design/host-tasks.md](../design/host-tasks.md) section 5.6) brings an imported commit, or an ordered series of them, into the checked-out branch. It does so only after the owner confirms it in a window of emu's own:

```sh
emu land --branch feat ~/src/app                    # merge the tip of refs/agent/<slug>/feat, hooks off
emu land --branch feat --apply ~/src/app            # stage its changes instead; you commit (and sign) them
emu land --task fix-login --branch feat ~/src/app   # a task's branch, refs/agent/<task workspace>/feat
emu land --task a --branch a --task b --branch b ~/src/app  # a series: a, then b, behind one confirmation
emu land ~/src/app                                  # every branch that is ready, as one series (see below)
emu land --new-branch ~/src/app                     # the same, into a new branch land/<issue numbers>
emu land --import ~/src/app                         # import first, then show and land every branch that is ready
emu land --push --task fix-login --branch feat ~/src/app   # push it as emu/fix-login/<sha12> instead (see below)
emu land --abort ~/src/app                          # undo a landing that was killed
```

- **The confirmation.** emu runs `emu-confirm` with a JSON document on its stdin. `just build` builds it from `vm/` with an ad hoc signature, and `just install` puts it beside emu.
  - The window shows the repo, the target branch, the mode, the full commit, the commits it brings, and the diff stat from HEAD to the tree the landing leaves.
  - It shows every list of the import report: hooks and agent config, accepted by host policy (an accepted `AGENTS.md` is listed by path, an acknowledged secret finding by file, line and rule), review before building, hidden or bidi characters, large files, CI configuration (`.github/workflows`, `.github/actions` and the repo's `ci_paths`), the issues the commits' messages close when merged (a reference after `fixes`, `closes`, `resolves` and their forms), the secret scan and the verify state (`NOT RUN` when it did not run).
  - A flagged verify shows its base's result beside the flag, such as `Verify: FAILED, flagged (base fails too)` ([The base commit](verify.md#verifying-imported-branches)). The commit stays flagged.
  - It says whether `emu review --branch` showed this commit's diff at a terminal. The window shows only the diff stat. To read the diff, run `emu review --branch NAME` (with `--task NAME` for a task's branch) to read it first. Otherwise the first line says `Diff not read: nobody ran emu review --branch on this commit at a terminal.` and the authentication prompt reads `land unread commit <sha12> (merge)`. It warns and does not refuse.
  - Everything the session wrote is shown escaped, under a heading that marks it untrusted. None of it is used in the window's own words or in the authentication prompt.
  - The Confirm button asks LocalAuthentication for Touch ID, or the login password when Touch ID is unavailable or you pick the password.
  - Cancel, closing the window, or no answer within 15 minutes lands nothing.
- **A series.** Give `--branch` more than once. Each `--task NAME` names the task of the `--branch` after it; with a single `--branch`, `--task` may also come after it. `--workspace NAME` does the same for a [named workspace](workspaces.md#named-workspaces). The window does not show that name, so emu prints it before the window opens: `From workspace two branch feat (<sha12>)`.
  - The one window lists the commits in order with their tasks, then shows each as above (with its diff stat from the tree the ones before it leave), so a flag is shown at its commit. It ends with the combined diff stat and verify.
  - emu works every merge out before the window opens, each on the ones before it. It refuses the series when one conflicts, changes nothing or adds a path the work tree holds.
  - **Combined verify.** Two branches that pass alone can fail together. So emu runs the repo's `verify` on the tree the whole series leaves, as `emu import` runs it on a branch: same backend, network (registry proxy and `verify_allow`), run key and time limit ([Verify](verify.md#verifying-imported-branches)).
    - The window says `Combined verify (the tree all N commits leave): passed`, `flagged (base passed)` (or another base result) or `not run` (also with no `verify` key), with its detail and last output in the untrusted pane.
    - A flag does not block the landing. To fix it, a worker rebases the branches (`emu task start NAME --base BRANCH --prompt "rebase onto ..."`), and the merges stay emu's own.
    - It runs before the window opens and outside the lock, so an import into the repo is not held up. The trees are checked again under the lock when each commit lands.
    - It runs on a stand-in commit for the last merge, bundled from a throwaway repo under emu's temp directory that borrows the repo's objects and holds `refs/emu/verify/<stand-in>`. emu deletes it afterwards. The repo's own refs never change. A killed `emu land` leaves only that repo (`verify-repo-<pid>.*`), which the next `emu run` or `emu import` removes once the process is gone.
    - The result is kept in `$EMU_STATE/verify/combined/<slug>.json` (the latest 64) by tree and run key, and reused for the same tree. A run that did not happen, could not start or whose dependency fetches failed is not kept. The base is the checked-out tip, run and cached like any base.
    - `emu land --json` carries it as `combined_verify` ([JSON output](running.md#json-output)).
  - The confirmation covers exactly the commits shown, in that order. An answer naming any other list lands nothing.
  - The commits land one at a time, each with every check below made again. The first one refused or failed stops the series: earlier ones stay landed and recorded, later ones are not attempted. emu prints which, with the `emu land` that lands the rest behind a new confirmation.
  - After a commit that moves a checked-out submodule the series goes on. `emu land` leaves the submodule's checkout, and you run `git submodule update` afterwards.
  - A series merges. `--apply` takes a single `--branch`.
  - The control surface asks for one branch per `task_land_request`. While two or more requests are open, it returns `emu land REPO`, which plans the series itself ([below](#landing-what-is-ready)).
- **Nothing skips it.** `emu land` takes no `--yes` or `--force`, does not ask at a terminal and reads no environment variable for it. `--no-input` does not skip the window. A missing helper refuses: `error: emu-confirm beside emu: ...`. The confirmation is the review a landing needs, so a tip `emu review --branch` never showed may land.
- **On a Linux host** `emu land` always refuses, since `emu-confirm` is a macOS window. Nothing stands in for it.
  - The refusal's `try:` line is the merge command `emu review --branch` prints, with hooks, filters and merge drivers off. Read the diff first, then run it yourself.
  - For a series the line merges each commit in order. With `--new-branch` it makes that branch first.
  - It always merges, also when you asked for `--apply`. A refused `--push` names no command.
- **Refusals.** Nothing changes when:
  - the branch is already in the checked-out branch;
  - HEAD is not on a branch;
  - the host tree has a staged or unstaged change (but see [below](#landing-over-uncommitted-changes)), or a merge, rebase, cherry-pick or revert in progress;
  - the work tree already holds a file (untracked or ignored) at a path the landing adds;
  - a file the landing changes is marked `assume-unchanged` or `skip-worktree` (`git update-index`) and differs from the checked-out commit, an edit `git status` does not show;
  - the commit conflicts with the branch (checked with `git merge-tree`, which writes nothing). A file one of your merge drivers would merge counts as a conflict;
  - the repo or the task's workspace is quarantined.

  After the window closes, emu checks again, under the lock, that:

  - the imported tip is still the commit shown (`error: feat moved to <sha12> after the confirmation, which showed <sha12>; nothing landed`);
  - the checked-out branch has not moved;
  - the tree is still clean, or your uncommitted changes still go on top;
  - the paths the landing adds are still free;
  - no marked file it changes holds local edits.
- **Merge and apply.**
  - Merge runs `git merge --no-edit --no-verify <commit>` with `core.hooksPath=/dev/null` and `core.fsmonitor=false`. It fast-forwards or makes a merge commit, and signs, as your git configuration says.
  - `--apply` runs `git read-tree -m -u HEAD <tree>`: HEAD stays, and the index and work tree hold the result, staged.
  - Either way, the result's tree is checked against the one worked out before the window opened.
- **Filters and merge drivers.** Every git command of a landing that merges, writes or hashes files (`merge`, `merge-tree`, `read-tree -u`, and the `checkout-index` of `--abort`) runs with your filters and merge drivers off, as the printed merge command does ([Merging safely](import-controls.md#merging-safely)).
  - A git-lfs file lands as its pointer. `git lfs checkout` writes its content from `.git/lfs/objects`, where `emu import` copied the objects the session added ([Git LFS in a session](workspaces.md#git-lfs-in-a-session)), and fetches only an object that is not there.
  - After the merge or apply, emu hashes every landed regular file with those drivers off. It refuses, putting the landing back, unless each is its blob, byte for byte or once git's own conversions are taken back. A file the sparse checkout leaves out is not written and not hashed.
  - A driver whose name holds `=` can't be named by `git -c`, so `emu land`, `emu import` and `emu review --branch` refuse while one is defined.
  - The status checks around a landing keep your filters on (the clean-tree check before it, a rerun's completeness check, an undo's final check). They read files through your `clean` filters, as your next `git status` does; turning them off would show git-lfs files as modified.
- **Record.** The landing is a `land` task action in the session record, with the branch, commit, mode (`merge` or `apply`) and `confirmed` (`touch_id` or `password`).
  - `emu log` shows it, for example `land via terminal branch feat 0123456789ab apply confirmed touch_id` for the repo's own branch, which has no task name.
  - Each commit of a series has its own line, whose `series` field lists every commit the confirmation covered, in order (`emu log` adds `series <sha12>,<sha12>,...`).
- **Journal and recovery.** Before it changes anything, `emu land` writes `$EMU_STATE/land/<hash>.json` (one per work tree) with the branch and its commit before, the commit, the resulting tree, the mode and every path the landing changes. It is removed once the landing is recorded.
  - If `emu land` is killed, `emu land --abort` moves the branch back (only from the landing's own merge or fast-forward), forgets a merge in progress, and puts each of those paths back as the old commit has it, in the index and the work tree. It removes the ones the landing added and the directories only they needed. It never follows a symlink. It leaves other paths alone, their staged changes included.
  - An undo refuses, changing nothing, while a file of yours is in the way of one it has to write back: a file where that path needs a directory, or one in a directory standing at the path.
  - It never throws away a later commit. When the landing is in the branch and you have committed on top, `--abort` refuses, and a rerun of `emu land` (any `--branch`) records the landing and removes the journal.
  - A rerun records a landing that had completed, in place or built on: a merge whose commit is in the branch, or an `--apply` whose staged result was checked, once the branch has gained commits. It undoes one that had not completed, then lands again behind a new confirmation. Only the landing's own paths decide whether it had completed, so your changes to other files do not count.
  - The branch may be neither where the landing began nor where it ended (you committed before the merge ran, reset to before it, or switched branch), or you have a merge, cherry-pick or revert of your own in progress. Then nothing can be put back: a rerun refuses and names `emu land --abort`, which prints what it drops, drops the journal and changes no ref, index or file.
  - A journal file that holds no landing (empty, as a power loss can leave one; not JSON; a ref that is not a branch, an id that is not 40 or 64 hex digits, or a path outside the work tree) is removed with a note by `emu land` and `--abort` alike, and `emu land` goes ahead.
  - In a series, the journal is the commit being landed. `--abort` and a rerun deal with that commit alone, and say which commits landed and which need a new `emu land`.
- **Lock.** While it works out and does the landing, `emu land` holds the lock every import into the repo's git directory takes, without waiting: `error: an import or a landing into <repo> is running; run emu land again once it has finished`. It is not held while the window waits.
- **Not done.** A landing pushes nothing. `git push` stays yours, so the repo's pre-push gate runs on the host; `emu land --push` (below) is the one push emu makes. A lead agent with a shell can still run `git merge` itself or replace the helper, so the confirmation binds only an agent confined by the [lock-down profile](host-agents.md#the-lead-agents-lock-down-profile).

### Landing over uncommitted changes

`emu land` lands into a work tree with uncommitted changes when every branch comes from a session
[seeded with them](session-contents.md#uncommitted-changes). It merges. `--apply` still needs a clean tree.

- A file the landing leaves alone is not touched, in the work tree or the index.
- In a file you both changed, your change goes on top of the landed version. It stays unstaged or staged as it was.
- Where the session changed the same lines as you, the landed commit holds the file with both. Your change is then
  committed, unless you changed the file again since the clone.
- A change of yours that does not go on top refuses the landing before anything is written. So does a change to a file
  with a git filter, or to a symlink, that the landing changes too.
- `emu land --abort` puts the files, their bytes and what was staged back as they were.

## Landing what is ready

`emu land [--json] [--new-branch] [repo]`, with no `--branch`, plans the series itself from emu's own state and opens one window for it. The window, the checks under the lock, the journal and the record work as above, for exactly the planned list, in order.

- **Upstream first.** When the checked-out branch has an upstream, emu fetches it as `--push` does (that branch alone, into its remote-tracking ref, no tags, hooks off). If the branch is behind, emu refuses and plans nothing, since on a stale base work a merged pull request already holds reads as landable or conflicting: `error: main in <repo> is 3 commit(s) behind its upstream origin/main; ...`, `try: git -C <repo> pull --ff-only`. An upstream on the repo itself (`remote = .`) is read without a fetch. One given as a URL or path is fetched by commit, writing no ref.
- **What it takes.** Every branch imported from the repo's own workspace, its [named ones](workspaces.md#named-workspaces) and its tasks whose state is `imported` or `reviewed`. It leaves out, each with a reason:

  | Reason | Meaning |
  | --- | --- |
  | `landed`, `pushed`, `published` | the checked-out branch, its upstream or a pull request holds it |
  | `unchanged` | still at a commit its task was seeded with ([Imported branches and conflicts](delegated-tasks.md#imported-branches-and-conflicts)) |
  | `superseded` | another task's branch holds its work, as `emu task conflicts` finds it |
  | `task_queued`, `task_running` | its task has not finished |
  | `flagged_base_passed` | verify flagged it and its base passed, so the failure is its own |
  | `quarantined` | its task's workspace is quarantined (a quarantined repo refuses) |
  | `unreadable` | its task's branches could not be read |
  | `uncommitted_snapshot` | a commit the export made from uncommitted or stashed changes (`emu-wip-export`, `emu-wip-worktree/*`, `emu-stash/*`), which the session may since have dropped (`--branch` still lands it) |
  | `conflict`, `changes_nothing` | see **Conflicts** |

- **Flagged branches.** A flagged branch whose base failed too, timed out, could not start or has no result is in the series. The window shows its base result and last output lines. It stays flagged: only a `verify_report` comparison clears a flag.
- **Order.** The repo's own branches first, then each task's in the order the tasks finished (the last state emu recorded, ties by task name), each task's branches in name order. A branch whose tip holds another candidate's tip goes after that one.
- **Conflicts.** emu works the merges out as for any series. A branch that conflicts with the checked-out branch, or with one planned before it, is left out with its conflicting paths, and the others are worked out without it. So is one that changes nothing once the ones before it land, or is already in the checked-out branch. For a task's branch emu names the fix: `emu task send NAME --base BRANCH --text 'rebase onto BRANCH and resolve the conflicts with it' REPO`, where BRANCH is the branch landed into. Any other refusal (a dirty tree, a file at a path a landing adds) refuses the whole. An explicit `--branch` series refuses a conflict.
- **Before the window** emu lists, one line each in words, the left-out branches that need you: a conflict (with a `fix:` line; with `--new-branch` see below), a flag whose base passed, a queued or running task, a quarantined or unreadable one, a snapshot of uncommitted or stashed changes. The rest are one line of counts. `--json` keeps every entry, with its reason code.

  ```text
  Left out of the series:
    task i212 branch fix-ci (0123456789ab): it conflicts with task i205 branch i205 (89abcdef0123), planned before it in .github/workflows/ci.yml
      fix: emu task send i212 --base main --text 'rebase onto main and resolve the conflicts with it' /Users/me/src/app
    task i214 branch docs (456789abcdef): verify flagged it and its base passed: the failure is its own
  Also left out: 6 pushed, 7 unchanged.
  ```

  With none that needs you, it is the count alone: `Left out of the series: 6 pushed, 7 unchanged.`
- **Nothing to land.** emu lists the left-out branches that need you, then `Nothing to land in <repo>: 2 landed, 1 of a running task.` with a count for every reason (`no imported branch` when there is none), and exits 0.
- **`--new-branch`.** Lands into a new branch `land/<numbers>`: the issue numbers the planned tasks' records hold (`emu task start --issue`, `task_start`'s `issues`), ascending and once each, then the name of each planned task that has none, joined by `-` (`land/205-210`, `land/205-fix-login`). The repo's own workspace adds no part; its branches alone make `land/<sha12>` of the first commit. A name over 100 bytes keeps the first parts that fit and ends in `-and-N-more` (30 issues from 1001 give `land/1001-1002-...-1016-and-14-more`). It works with an explicit `--branch` series too.
  - A conflict's `fix:` line names the new branch as its base, so emu prints it after the landing, once the branch exists. A cancelled window, or a landing of nothing, prints no `fix:` line.
  - A branch of that name, or one above or below it such as `land` or `land/205-210/x`, refuses as soon as the series is planned, before the combined verify and the window, naming it: `error: <repo> already has a branch land/205-210, which emu land --new-branch creates; nothing landed`.
  - The window names the new branch. It is made only once you confirm, under the lock, at the commit the window showed, with `git update-ref` and `git symbolic-ref`: no checkout, no hook, index and work tree unchanged. A cancelled window, or a refusal before it, changes nothing.
  - When the series lands nothing (first commit refused), emu switches back and deletes the branch. Once a commit landed, the new branch stays checked out, and the branch it was made from is unchanged.
  - If `emu land` is killed mid-landing, the journal is on the new branch: `emu land --abort` puts it back at the commit it was made from and leaves it checked out. `git switch <old branch>` and `git branch -d land/...` remove it.
- **JSON.** `--json` prints the series document, with `left_out`: `[{"task", "workspace_name", "branch", "commit", "reason", "detail", "paths", "fix"}]`, marked untrusted, since branch names and paths are the sessions'. `fix` is the `emu task send` action of a conflict (`"owner_step": true`), else `null`. With nothing to land the document has `"landed": []`. A refusal prints only its message. An explicit series carries `"left_out": []`.
- **What chooses.** Only refs and emu's records: branch states, task records (state, seed, finish time, issues), the reviewed, published and verify records, and the quarantine. Nothing a session wrote picks a branch, its order or the new branch's name.
- `--apply` and `--push` take a single `--branch`. `emu land --push` with no `--branch` is a usage error.

## Importing and landing in one step

`emu land --import [--workspace NAME] [--new-branch] [repo]` takes a session's work from the workspace to the checked-out branch. A yes to
`Review and land now?` at the end of a session runs it too. It does the following, in order:

1. It runs `emu import` for the repo's own workspace, or the one `--workspace` names, with every check and no override.
2. It plans the series as [above](#landing-what-is-ready), with the ready branches of every workspace and task.
3. It prints each planned branch as `emu review --branch` does, through your pager at a terminal. The window then says
   that those diffs were read. Without a terminal it says that they were not.
4. It opens the one window for the series. The window is the only confirmation.

It stops, and no branch of yours changes, when:

- the import is blocked. No ref is written;
- verify flags a branch of the workspace it imported, whatever its base did. A snapshot of uncommitted changes does not
  count, since this command never lands one. To land a flagged branch, name it with `emu land --branch`;
- the host tree has uncommitted changes the session [was not seeded with](#landing-over-uncommitted-changes), or anything
  else on the list of [refusals](#landing-a-commit) applies;
- you cancel the window.

After the import the refs under `refs/agent/` stay, so `emu review` and `emu land` work on them later. On a Linux host
the command ends with the refusal that names the merge command.

It takes no `--branch`, `--apply`, `--push` or `--json`.

## The pull request draft of a series

Once a series of two or more commits has landed whole, `emu land` writes a pull request body to `$EMU_STATE/land/pr-<branch>.md` and prints the two commands that push the branch and open the pull request:

```text
Pull request body drafted in /Users/me/.local/state/emu/land/pr-land-205-210-5dd9579c373c.md. Read it first: its commit subjects, paths and changeset lines are the sessions' text.
To push the branch (your pre-push hooks run) and open the pull request:
  git push -u origin land/205-210
  gh pr create --base main --head land/205-210 --title 'Land #205, #210' --body-file /Users/me/.local/state/emu/land/pr-land-205-210-5dd9579c373c.md
```

The file name is the branch name with each `/` made `-` and each other byte outside letters, digits, `.`, `_` and `-` made `_`, cut to 200 bytes. When that changes or shortens the name, it ends in `-` and the first 12 hex digits of the SHA-256 of the raw branch name, so `land/205-210` and `land-205-210` get different drafts.

When the push remote is a fork, not the repository the base is in, the `gh pr create` line names both: `gh pr create --repo org/app --base main --head me:land/205-210 --title ... --body-file ...`.

- **emu runs neither.** It pushes nothing and opens no pull request: your `git push` runs the repo's pre-push hooks, which stay the gate.
- **No draft** for a single commit, or for a series that stopped (`emu land` exits 1). The next series into the same branch replaces the draft.
- **A draft that cannot be written** does not fail the landing: emu prints `warning: the series landed, but its pull request draft <path> was not written: <error>` on stderr and exits 0. `--json` then has `"pr_draft": null` and that text in `pr_draft_error`.
- **The push remote** is the one `git push` would use: `branch.<branch>.pushRemote`, then `remote.pushDefault`, then `branch.<branch>.remote`. A `--new-branch` branch has none, so the branch it was made from supplies them. With none set it is `origin`. A remote of `.` counts as unset.
- **The base** (`--base`) is the upstream branch of the branch the series started from (the checked-out one, or the one `--new-branch` branched from; `branch.<name>.merge` on a remote). With no upstream, or one on the repo itself, `--base` is left out and gh picks the default branch. When the series landed into a branch that is its own upstream (`main` tracking `origin/main`), emu prints the `git push` and says there is no pull request to open from it; `--new-branch` avoids that.
- **A fork.** emu compares owner and name, without case, of the push remote's and the base remote's URLs (`git remote get-url`, so `insteadOf` applies; forms `https://HOST/OWNER/NAME`, `ssh://git@HOST/OWNER/NAME`, `git@HOST:OWNER/NAME`). When they differ, the line carries `--repo OWNER/NAME` of the base (`HOST/OWNER/NAME` off github.com) and `--head OWNER:BRANCH`. When a URL is not one of those forms, or the hosts differ, emu keeps the plain line and prints `Note: emu cannot tell whether remote X is a fork of the repository of remote Y ...`, which is `pr_draft`'s `note` in `--json` (`""` otherwise). With no base there is nothing to compare.
- **The title** is `Land` and the issues of the landed tasks, then the name of each landed task that has none (`Land #205, #210, fix-login`). For the repo's own workspace's commits alone it is `Land N commits`.
- **The draft** holds, in this order:
  - a `Closes #N` line for each issue the landed tasks' records hold, ascending and once each. Nothing a session wrote adds one. Those numbers are issues of the repo's `issues_repo`, so emu writes `Closes OWNER/NAME#N`, and names them the same way in the title, unless the URL of the base's remote names that repository on the policy's `gh_host`. That includes a series with no base;
  - the combined verify;
  - **Breaking changes**: each commit with a conventional subject marked breaking (`feat(x)!:`, `fix!:`), and each changeset whose text starts with `**Breaking:**`;
  - **Package changes with no changeset**: each commit that changes a package's files and adds no changeset, with those packages;
  - **Files more than one commit changes**: each path two or more landed commits change, once, with those commits. A commit's files are those its merge changes in the tree the commits before it leave;
  - then each commit, by its task (or branch, for the repo's own workspace) and first 12 hex digits, with the subject of every commit it brings (oldest first), the changesets it adds (package bumps, `breaking`, first line) or `No changeset`, and its verify state as the window showed it (`passed`, `not run`, `flagged (base fails too)`).
- **Changesets** are the `.changeset/*.md` files a commit adds, other than `.changeset/README.md`. emu reads bumps from the front matter between the first two `---` lines (`'<package>': major|minor|patch`, quoted or not) and reads no file over 64 KiB. A **package** is a directory below the repo's top with a `package.json` in the tree the series leaves; a file belongs to the nearest one above it. A repo without `.changeset/` gets no changeset lines and no package section.
- **Session text** (commit subjects, paths, package names, changeset lines) is sanitized as in `emu review` and shown as a code span whose backtick fence is longer than any backtick run inside it. GitHub renders none of it as a link, mention, issue reference, emoji or HTML, so only emu's own `Closes` lines close an issue. A comment at the top of the file, hidden on GitHub, says so. Read the draft before you run `gh pr create`.
- **JSON.** `--json` adds `pr_draft_error` (`""` unless a draft could not be written) and `pr_draft` (`null` when there is no draft): `{"path", "title", "head", "base", "remote", "push", "pr_create", "note", "closes", "closes_repo", "shared_files", "commits", "changesets", "combined_verify", "combined_verify_base", "untrusted": true}`. `push` and `pr_create` are actions (`{"action", "command", "owner_step": true}`); `pr_create` is `null` when the branch is its own upstream. `base` is `""` when there is none. Each of `commits` is `{"commit", "task", "branch", "issues", "subjects", "breaking", "breaking_subject", "changesets": [{"path", "bumps": [{"package", "bump"}], "breaking", "summary"}], "packages_without_changeset", "verify", "verify_base"}`; `shared_files` is `[{"path", "commits"}]`.

## Pushing a commit for a pull request

`emu land --push [--workspace NAME | --task NAME] --branch B [repo]` ([design/pr-landing.md](../design/pr-landing.md) section 6) pushes one reviewed commit to a branch emu names on your remote, after the same kind of confirmation, so CI runs on it and you open the pull request. It changes nothing in the host tree. A series stays local, and `--push` takes no `--apply` or `--new-branch`.

```toml
[repo."/Users/me/src/app"]
push_remote = "origin"      # a remote in the host repo's .git/config
push_repo = "me/app"        # the GitHub repository it must reach, on gh_host (github.com by default)
```

- **Off unless set.** With `push_remote` or `push_repo` unset, `--push` refuses and names the policy file, and `task_land_request` returns only the local `owner_step`. With both, it also returns `owner_step_push`, `emu land --push --task NAME --branch B REPO`. You choose, and the window says which it is. `emu host serve` never pushes.
- **Names.** The commit is pushed by its full object name to `refs/heads/emu/<task>/<sha12>` (`emu/land/<sha12>` for the repo's own workspace and named ones). The session's branch name reaches no argument, ref or URL.
- **The base** is the checked-out branch's upstream, which must be on `push_remote` (`branch.<name>.remote` and `.merge`). emu fetches it alone (`git fetch --no-tags <remote> +refs/heads/<base>:refs/remotes/<remote>/<base>`, hooks off) and measures the push against it.
- **Refusals before the window.** Nothing is pushed and no window opens when:
  - the remote's effective fetch or push URL (`git remote get-url --all` and `--push --all`, after `insteadOf` and `pushInsteadOf`) is not exactly one URL, or does not name `push_repo` on `gh_host` as `https://<host>/<owner>/<name>[.git]`, `ssh://git@<host>/<owner>/<name>[.git]` or `git@<host>:<owner>/<name>[.git]`;
  - the push would add a commit that a ref of yours outside `refs/agent/` and `refs/emu/` holds (branch, tag, other remote-tracking ref, stash) and the remote base lacks: push the base first, or land locally. Tracking refs for the remote's `emu/` branches do not count, since they hold only what an earlier confirmed push published. So a commit stacked on an earlier push, or the same tip after you deleted its remote branch, can be pushed;
  - a commit changes CI configuration (`.github/workflows`, `.github/actions` or a `ci_paths` path) without `push_allow_ci_changes = true`: an `on: push` workflow comes from the pushed commit. A local action elsewhere, or a script a workflow runs, counts only when `ci_paths` lists it ([Repo-only keys](policy-file.md#repo-only-keys));
  - a commit adds a Git LFS pointer: git-lfs uploads objects from its pre-push hook, which does not run;
  - the commit is already in the base, the branch is not imported, or the repo or task is quarantined.
- **The window** says, in emu-confirm's own words, `Push commit <sha> to <owner/name> on <host> as branch emu/...`, with the remote, its push URL and the base. It lists every commit the push adds, the diff stat from the merge base, and every flag list, with the CI configuration first under `Runs in CI with the repository's secrets when pushed`. When the diff was not read, its first line says so and that pushing publishes the commit and runs CI on it. The prompt reads `push unread commit <sha12> to <owner/name>`.
- **After the window,** under the import lock, emu checks again the quarantine, the imported tip, the URLs and the base, fetches again, and refuses unless the push adds exactly the commits shown. Then it runs `git -c core.hooksPath=/dev/null -c core.fsmonitor=false push --no-verify --porcelain --recurse-submodules=no --no-follow-tags <remote> <commit>:refs/heads/emu/<task>/<sha12>`, with your credential helper or ssh agent. It never forces, never pushes another branch and never deletes a remote branch. The repo's pre-push hook does not run, because it would run scripts the branch may have changed. CI on the remote is the gate after your confirmation. To keep the local gate, land locally and push yourself.
- **Output.** emu prints the remote branch and commit, the compare URL `https://<host>/<owner>/<name>/compare/<base>...emu/<task>/<sha12>?expand=1`, and that `gh pr merge NUMBER --match-head-commit <commit>` merges only if the pull request's head is still that commit. `--json` adds `pushed` ([JSON output](running.md#json-output)).
- **Record and state.** The push is a `land` line with mode `push`, `push_repo` and `remote_ref` (`emu log`: `land via terminal branch feat 0123456789ab push confirmed touch_id to me/app emu/land/0123456789ab`). The branch reads `published` until you merge on GitHub and fetch, then `pushed`. A later `emu land --push` of the same tip checks the URLs, then prints the push again without a window while the remote branch still holds it. If the branch is gone, it is a new push behind a new confirmation.
- **Journal.** The push uses the landing journal, with mode `push` and the steps `started` and `pushed`. A rerun after a kill first checks the remote's URLs as a push does, and that the push URL is the one the push went to. If not, it refuses and keeps the journal without asking the remote, since the question runs with your credentials. Then it asks the remote (`git ls-remote <remote> refs/heads/emu/...`):

  | Remote says | Rerun |
  | --- | --- |
  | a branch holding the commit | records it with no new window |
  | no branch | drops the journal; the push needs a new confirmation |
  | another commit there | refuses and names `emu land --abort` |
  | cannot be asked | refuses and keeps the journal |

  `emu land --abort` drops the journal and prints the remote branch if it exists (asking only when the URL check passes). It changes nothing on the remote: removing a published branch is yours.
- **What a pushed branch gets.** Every workflow that runs branch code hands it what the job has, before any merge. emu cannot see your GitHub settings. Advice it cannot check:
  - Keep deployment and cloud secrets in environments with required reviewers and deployment branch rules that exclude `emu/**`.
  - Give `emu/**` branches no secrets: `branches-ignore: ['emu/**']` on `on: push` workflows that use any (this holds while the branch cannot edit workflows, which `push_allow_ci_changes` decides).
  - Make the default workflow token read-only, set `permissions:` per workflow, and use `persist-credentials: false` with `actions/checkout`.
  - Never interpolate event text (commit messages, author names, branch names, pull request titles and bodies) into `run:`; pass it through `env:`.
  - Do not use `pull_request_target` to check out or run a head's code.
  - Add a ruleset on `emu/**` that lets only you create and update those branches and keeps workflow tokens from pushing to them. Delete head branches automatically after merge.
