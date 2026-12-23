# Iterating on a repo

A repo's workspace is a clone that persists. A second `emu run` on the same repo resumes it: the agent keeps the clone,
its commits and its HOME, and nothing is seeded again. Three things to know:

- Commits you made on the host since the seed are not in the workspace. `emu sync [repo]` fetches the host's
  checked-out branch into `refs/host/` in the workspace without changing the workspace's branch; `--branch NAME`
  fetches NAME instead. It is refused while a session is live. `refs/host/` holds the last synced state of a name, and
  a branch renamed to `name/x` or back replaces the old ref.
- Uncommitted host changes are never cloned, on the first run or after `--fresh`. Commit them first.
- `emu run --fresh` throws the workspace away and clones it again, after asking. It is refused while a session is live
  or while the workspace holds commits that `emu import` hasn't brought back. `--force` discards those too.

When the host's HEAD has moved since the workspace was seeded or last synced, `emu run` prints a `note:` line naming both
commits and the two commands above. The check reads only the host repo. It stays silent when emu has no record of the
workspace, after `--branch`, and when HEAD went back to a commit the workspace already has. It doesn't cover
uncommitted changes.

`--branch NAME` applies only to the first run or to `--fresh`. On an existing workspace emu ignores it and says so.

A typical loop: `emu run`, `emu import`, `emu review`, `emu land --branch NAME`, then `emu sync` (or `emu run --fresh`)
before the next run.
