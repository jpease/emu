# Iterating on a repo

A repo's workspace persists. A second `emu run` resumes it with the clone, commits and HOME, and nothing is seeded again.

- Commits you made on the host since the seed are not in the workspace. `emu sync [repo]` fetches the host's
  checked-out branch into `refs/host/` in the workspace without changing the workspace's branch. `--branch NAME`
  fetches NAME instead. It is refused while a session is live. `refs/host/` holds the last synced state of a name, and
  a branch renamed to `name/x` or back replaces the old ref.
- Uncommitted host changes are not cloned, on the first run or after `--fresh`. Commit them first, or see
  [Starting from uncommitted changes](#starting-from-uncommitted-changes).
- A resumed `emu run` does not bring them in either. It prints a `note:` when the host tree has uncommitted changes.
  Commit them, then run `emu sync`.
- `emu run --fresh` throws the workspace away and clones it again, after asking. It is refused while a session is live
  or while the workspace holds commits that `emu import` hasn't brought back. `--force` discards those too.

When host HEAD has moved since the seed or last sync, `emu run` prints a `note:` naming both commits and the commands
above. This note ignores uncommitted changes, which have their own. It is silent without a record of the workspace and
after `--branch`.

It is also silent when the workspace has every new commit:

- HEAD went back to a commit the workspace has.
- `emu land` brought the workspace's own branches back, by fast-forward or merge commit.

A commit you make yourself gives the note. That includes the commit after `emu land --apply`.

`--branch NAME` applies only to the first run or to `--fresh`. On an existing workspace emu ignores it and says so.

While a session runs, `emu diff` in another terminal shows what it has changed so far
([A running session](../reference/review.md#a-running-session)).

A typical loop: `emu run`, a yes to `Review and land now?` at its end, then `emu sync` (or `emu run --fresh`) before the
next run. After a no, `emu land --import` does the same later. `emu import`, `emu review` and `emu land --branch NAME`
are its separate steps.

## Starting from uncommitted changes

`emu run --uncommitted` clones the checked-out branch with your uncommitted changes to tracked files. Use it to hand
half-done work to an agent. The policy key `seed_uncommitted = true` does it for every new clone of a repo.

- Staged and unstaged changes both go in. Untracked files stay out, and a note names them. Run `git add` on a new file to
  take it along.
- It applies to the first run or to `--fresh`. Later changes of yours do not reach the session.
- `emu import` brings the session's commits without your changes.
- `emu land` lands them while your changes are still uncommitted. Your changes stay uncommitted.

When the agent changes the same lines as you, its commit cannot be told apart from your change. The import then brings
that file with both, and a note names it. After you land it, your change to that file is committed as part of the
agent's commit.

If you changed those lines again since the clone, `emu land` refuses and names the files. Commit or stash your changes,
then merge by hand. [What the seed holds](../reference/session-contents.md#uncommitted-changes) has the details.
