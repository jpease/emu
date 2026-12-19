# Landing and pushing

`emu land` brings a reviewed, imported commit into the checked-out branch after you confirm it, or with `--push` pushes
it to a branch on your remote for a pull request.

Contents:

- [Landing a commit](#landing-a-commit)
- [Pushing a commit for a pull request](#pushing-a-commit-for-a-pull-request)

## Landing a commit

`emu land` ([design/host-tasks.md](../design/host-tasks.md) section 5.6) brings an imported commit, or an ordered series of them, into the checked-out branch. It does so only after the owner confirms it in a window of emu's own:

```sh
emu land --branch feat ~/src/app                    # merge the tip of refs/agent/<slug>/feat, hooks off
emu land --branch feat --apply ~/src/app            # stage its changes instead; you commit (and sign) them
emu land --task fix-login --branch feat ~/src/app   # a task's branch, refs/agent/<task workspace>/feat
emu land --task a --branch a --task b --branch b ~/src/app  # a series: a, then b, behind one confirmation
emu land --push --task fix-login --branch feat ~/src/app   # push it as emu/fix-login/<sha12> instead (see below)
emu land --abort ~/src/app                          # undo a landing that was killed
```

- **The confirmation.** emu runs `emu-confirm` with a JSON document on its stdin. `just install` installs it beside emu; it is built from `vm/` and signed ad hoc by `just build`.
  - The window shows the repo, the branch the commit lands into, the mode, the full commit, the commits it brings, and the diff stat of the landing (from HEAD to the tree the landing leaves).
  - It also shows every list of the import report: hooks and agent config, accepted by host policy (so an accepted `AGENTS.md` is listed by path), review before building, hidden or bidi characters, large files, CI configuration (`.github/workflows`, `.github/actions` and the repo's `ci_paths`), the issues the commits' messages close when merged (a reference after `fixes`, `closes`, `resolves` and their forms), the secret scan and the verify state (`NOT RUN` when it did not run).
  - A flagged verify shows its base's result beside the flag: `Verify: FAILED, flagged (base fails too)` or `flagged (base passed)` (also `base timed out`, `base could not start`, `base not run`). The base is the branch's merge base with HEAD ([The base commit](verify.md#verifying-imported-branches)). It is shown, never counted: the commit stays flagged.
  - It says whether `emu review --branch` showed this commit's diff at a terminal. The window itself shows the diff stat, not the diff. When the diff was not shown, the window's first line says `Diff not read: nobody ran emu review --branch on this commit at a terminal.` and the authentication prompt reads `land unread commit <sha12> (merge)`. It warns and does not refuse.
  - Everything the session wrote is shown escaped, under a heading that marks it untrusted. None of it is used in the window's own words or in the authentication prompt.
  - The Confirm button asks LocalAuthentication for Touch ID, or for the login password when Touch ID is unavailable or the owner picks the password.
  - Cancel, closing the window, or no answer within 15 minutes lands nothing.
- **A series.** Give `--branch` more than once. Each `--task NAME` names the task of the `--branch` after it; with a single `--branch` it may also come after it.
  - The one window lists the commits in order with their tasks. It then shows each one as above (its commits, its diff stat from the tree the ones before it leave, every flag list, the secret scan and verify), so a flag on one commit is shown at that commit. It ends with the combined diff stat and the combined verify.
  - emu works every merge out before the window opens, each on the ones before it. It refuses the series when one conflicts, changes nothing or adds a path the work tree holds.
  - **Combined verify.** Each branch was verified alone at import, so two branches that pass alone can still fail together. Once the merges are worked out, emu runs the repo's `verify` on the tree the whole series leaves, as `emu import` runs it on a branch: the same backend, no network but the registry proxy (and `verify_allow`), the same run key and time limit ([Verify](verify.md#verifying-imported-branches)).
    - The window says `Combined verify (the tree all N commits leave): passed`, `flagged (base passed)` (or another base, as above) or `not run`, and shows its detail and last output under the combined diff stat, in the untrusted pane. With no `verify` key it says `not run`.
    - A flagged combined verify flags the series, as a flagged branch flags its commit; it does not block the landing. emu does not resolve it: a worker rebases the branches (`emu task start NAME --base BRANCH --prompt "rebase onto ..."`), and the merges stay emu's own.
    - It runs before the window opens and outside the lock, so an import into the repo is not held up meanwhile. The trees are checked again under the lock when each commit lands. While it runs, `refs/emu/verify/<stand-in>` names the commit it runs on; emu deletes it afterwards.
    - A series whose tree was verified before, under the same run key, reuses that result without a run. The base, the checked-out tip, runs once and is cached like every base.
    - `emu land --json` carries it as `combined_verify` ([JSON output](running.md#json-output)).
  - The confirmation covers exactly the commits it showed, in that order. An answer naming any other list lands nothing.
  - The commits then land one at a time, each with every check below made again for it. The first one refused or failed stops the series: the ones before it stay landed and recorded, and the ones after it are not attempted. emu prints which, with the `emu land` that lands the rest behind a new confirmation.
  - A series merges; `--apply` takes a single `--branch`.
  - The control surface asks for one branch per `task_land_request`. The owner can join the `emu land` commands it returns into one series.
- **Nothing skips it.** `emu land` takes no `--yes` or `--force`, does not ask at a terminal and reads no environment variable for it. `--no-input` does not skip the window. A missing helper refuses: `error: emu-confirm beside emu: ...`. The confirmation is the review a landing needs, so a tip `emu review --branch` never showed may land.
- **Refusals.** Nothing changes when:
  - the branch is already in the checked-out branch;
  - HEAD is not on a branch;
  - the host tree has a staged or unstaged change, or a merge, rebase, cherry-pick or revert in progress;
  - the work tree already holds a file (untracked or ignored) at a path the landing adds;
  - the commit conflicts with the branch (`git merge-tree`, which writes nothing; a file one of your merge drivers would merge counts as a conflict);
  - the repo or the task's workspace is quarantined.

  After the window closes, emu checks again, under the lock, that the imported tip is still the commit the window showed (`error: feat moved to <sha12> after the confirmation, which showed <sha12>; nothing landed`), that the checked-out branch has not moved, and that the tree is still clean.
- **Merge and apply.**
  - Merge runs `git merge --no-edit --no-verify <commit>` with `core.hooksPath=/dev/null` and `core.fsmonitor=false`. It fast-forwards or makes a merge commit as the repo's git configuration says, and signs it if that configuration signs commits.
  - `--apply` runs `git read-tree -m -u HEAD <tree>`: HEAD stays, and the index and work tree hold the result, staged.
  - Either way, the result's tree is checked against the one worked out before the window opened.
- **Filters and merge drivers.** The landed `.gitattributes` is the session's. It picks which of your filters and merge drivers git runs on the landed files, git-lfs's smudge included (which fetches from the URL the landed `.lfsconfig` names).
  - So every git command of a landing that merges, writes or hashes files (`merge`, `merge-tree`, `read-tree -u`, and the `checkout-index` of `--abort`) runs with each filter and merge driver your git config defines, in any scope, turned off: `filter.<name>.smudge=`, `.clean=`, `.process=` and `.required=false`, and `merge.<name>.driver=false`. The last makes a file that driver would merge a conflict.
  - Each landed file is written as committed, and a git-lfs file as its pointer. `git lfs checkout` writes its content from `.git/lfs/objects`, where `emu import` copied the objects the session added ([Git LFS in a session](workspaces.md#git-lfs-in-a-session)), and fetches only an object that is not there.
  - After the merge or apply, emu hashes every landed regular file as `git add` would with those drivers off. It refuses, putting the landing back, unless each is its blob.
  - A driver whose name holds `=` can't be named by `git -c`, so `emu land`, `emu import` and `emu review --branch` refuse while one is defined.
  - The merge command that `emu import` and `emu review --branch` print carries the same settings.
  - The status checks around a landing keep your filters on: the clean-tree check before it, the completeness check of a rerun and the final check of an undo. They read the landed files through your `clean` filters, as your next `git status` does; turning them off would show git-lfs files as modified.
- **Record.** The landing is a `land` task action in the session record, with the branch, the commit, the mode (`merge` or `apply`) and `confirmed` (`touch_id` or `password`).
  - `emu log` shows it, for example `land via terminal branch feat 0123456789ab apply confirmed touch_id` for the repo's own branch, which has no task name.
  - Each commit of a series has its own line. Its `series` field lists every commit the confirmation covered, in order (`emu log` adds `series <sha12>,<sha12>,...`). So the record shows what one confirmation covered and which of it landed.
- **Journal and recovery.** Before it changes anything, `emu land` writes `$EMU_STATE/land/<hash>.json` (one per work tree). The journal holds the branch and its commit before, the commit, the resulting tree, the mode, and every path the landing changes. It is removed once the landing is recorded.
  - If `emu land` is killed, `emu land --abort` moves the branch back (only from the landing's own merge or fast-forward), forgets a merge in progress and resets the index. It writes each of those paths back from the old commit, removing the ones the landing added and the directories only they needed. It never follows a symlink and leaves every other file alone.
  - It never throws away a later commit. When the landing is in the branch and you have committed on top of it, `--abort` refuses, and a rerun of `emu land` (any `--branch`) records the landing and removes the journal instead.
  - A rerun records a landing that had completed, in place or built on: a merge whose commit is in the branch, or an `--apply` whose staged result was checked, once the branch has gained commits. A rerun undoes a landing that had not completed, and then lands again behind a new confirmation.
  - The branch may be neither where the landing began nor where it ended (you committed before the merge ran, reset to before it, or switched branch). Then nothing can be put back: a rerun refuses and names `emu land --abort`, which drops the journal after printing what it drops and changes no ref, index or file.
  - Some journal files hold no landing: empty (as a power loss can leave one), not JSON, or with a ref that is not a branch, an id that is not 40 or 64 hex digits, or a path outside the work tree. `emu land` and `--abort` alike remove such a file with a note, and `emu land` goes ahead.
  - In a series, the journal is the commit being landed. `--abort` and a rerun deal with that commit alone, and say which commits of the series landed and which need a new `emu land`.
- **Lock.** While it works out the landing and while it does it, `emu land` holds the lock every import into the repo's git directory takes, without waiting: `error: an import or a landing into <repo> is running; run emu land again once it has finished`. The lock is not held while the window waits for the owner.
- **Not done.** A landing pushes nothing. `git push` stays the owner's, so the repo's pre-push gate runs on the host; `emu land --push` (below) is the one push emu makes. A lead agent with a shell can still run `git merge` itself or replace the helper, so the confirmation binds only an agent confined by the lock-down profile ([above](host-agents.md#the-lead-agents-lock-down-profile)).

Design: D-123, D-138, D-147, D-149, D-150, D-157, D-194, D-530, D-531, D-532 ([DECISIONS.md](../../DECISIONS.md)).

## Pushing a commit for a pull request

`emu land --push [--task NAME] --branch B [repo]` ([design/pr-landing.md](../design/pr-landing.md) section 6) pushes one reviewed commit to a branch emu names on your remote, after the same kind of confirmation, so CI runs on it and you open the pull request. It changes nothing in the host tree. A series stays local, and `--push` takes no `--apply`.

```toml
[repo."/Users/me/src/app"]
push_remote = "origin"      # a remote in the host repo's .git/config
push_repo = "me/app"        # the GitHub repository it must reach, on gh_host (github.com by default)
```

- **Off unless set.** With `push_remote` or `push_repo` unset, `--push` refuses and names the policy file, and `task_land_request` returns only the local `owner_step`. With both, it also returns `owner_step_push`, `emu land --push --task NAME --branch B REPO`. You choose; the window says which it is. `emu host serve` never pushes.
- **Names.** The commit is pushed by its full object name to `refs/heads/emu/<task>/<sha12>` (`emu/land/<sha12>` for the repo's own workspace). The session's branch name reaches no argument, ref or URL.
- **The base** is the checked-out branch's upstream, which must be on `push_remote` (`branch.<name>.remote` and `.merge`). emu fetches it alone (`git fetch --no-tags <remote> +refs/heads/<base>:refs/remotes/<remote>/<base>`, hooks off) and measures the push against it.
- **Refusals before the window.** Nothing is pushed and no window opens when:
  - the remote's effective fetch or push URL (`git remote get-url --all` and `--push --all`, after `insteadOf` and `pushInsteadOf`) is not exactly one URL, or does not name `push_repo` on `gh_host` as `https://<host>/<owner>/<name>[.git]`, `ssh://git@<host>/<owner>/<name>[.git]` or `git@<host>:<owner>/<name>[.git]`;
  - the push would add a commit that a ref of yours outside `refs/agent/` holds (a branch, a tag, another remote-tracking ref, the stash) and the remote base lacks: push the base first, or land locally. The tracking refs git push leaves for the remote's `emu/` branches do not count: they hold only what an earlier confirmed push published, so a commit stacked on an earlier push, or the same tip after you deleted its remote branch, can be pushed;
  - a commit changes CI configuration (`.github/workflows`, `.github/actions` or a `ci_paths` path) and the repo does not set `push_allow_ci_changes = true`: an `on: push` workflow comes from the pushed commit. A local action elsewhere, or a script a workflow runs, counts only when `ci_paths` lists it ([Repo-only keys](policy-file.md#repo-only-keys));
  - a commit adds a Git LFS pointer: git-lfs uploads objects from its pre-push hook, which does not run;
  - the commit is already in the base, the branch is not imported, or the repo or task is quarantined.
- **The window** says, in emu-confirm's own words, `Push commit <sha> to <owner/name> on <host> as branch emu/...`, with the remote, its push URL and the base. It lists every commit the push adds, the diff stat from the merge base, and every flag list, with the CI configuration first under `Runs in CI with the repository's secrets when pushed`. When the diff was not read, its first line says so and that pushing publishes the commit and runs CI on it; the prompt reads `push unread commit <sha12> to <owner/name>`.
- **After the window,** under the import lock, emu checks again the quarantine, the imported tip, the URLs and the base, fetches again, and refuses unless the commits the push adds are exactly the ones shown. Then it runs `git -c core.hooksPath=/dev/null -c core.fsmonitor=false push --no-verify --porcelain --recurse-submodules=no --no-follow-tags <remote> <commit>:refs/heads/emu/<task>/<sha12>`, with your credential helper or ssh agent. It never forces, never pushes the base or another branch, and never deletes a remote branch. The repo's pre-push hook does not run: it would run scripts the branch may have changed. CI on the remote is the gate after your confirmation; to keep the local gate, land locally and push yourself.
- **Output.** emu prints the remote branch and the commit, the compare URL `https://<host>/<owner>/<name>/compare/<base>...emu/<task>/<sha12>?expand=1`, and that `gh pr merge NUMBER --match-head-commit <commit>` merges only if the pull request's head is still that commit. `--json` adds `pushed` ([JSON output](running.md#json-output)).
- **Record and state.** The push is a `land` line with mode `push`, `push_repo` and `remote_ref` (`emu log`: `land via terminal branch feat 0123456789ab push confirmed touch_id to me/app emu/land/0123456789ab`). The branch reads `published` until you merge on GitHub and fetch, then `pushed`. A later `emu land --push` of the same tip checks the remote's URLs as a push does, then prints the push again without a window while the remote branch still holds it; if the branch is gone, it is a new push behind a new confirmation.
- **Journal.** The push uses the landing journal, with mode `push` and the steps `started` and `pushed`. A rerun after a kill first checks the remote's URLs as a push does, and that the push URL is the one the push went to; if not, it refuses and keeps the journal without asking the remote, since the question runs with your credentials. Then it asks the remote (`git ls-remote <remote> refs/heads/emu/...`): a branch holding the commit is recorded with no new window; no branch drops the journal and the push needs a new confirmation; another commit there refuses and names `emu land --abort`; a remote that cannot be asked refuses and keeps the journal. `emu land --abort` drops the journal and prints the remote branch if it exists (asking the remote only when the URL check passes). It changes nothing on the remote: removing a published branch is yours.
- **What a pushed branch gets.** Every workflow that runs branch code hands it what the job has, before any merge. emu cannot see your GitHub settings. Advice it cannot check:
  - Keep deployment and cloud secrets in environments with required reviewers and deployment branch rules that exclude `emu/**`.
  - Give `emu/**` branches no secrets: `branches-ignore: ['emu/**']` on `on: push` workflows that use any (this holds while the branch cannot edit workflows, which `push_allow_ci_changes` decides).
  - Make the default workflow token read-only, set `permissions:` per workflow, and use `persist-credentials: false` with `actions/checkout`.
  - Never interpolate event text (commit messages, author names, branch names, pull request titles and bodies) into `run:`; pass it through `env:`.
  - Do not use `pull_request_target` to check out or run a head's code.
  - Add a ruleset on `emu/**` that lets only you create and update those branches and keeps workflow tokens from pushing to them; delete head branches automatically after merge.

Design: D-194 ([DECISIONS.md](../../DECISIONS.md)).
