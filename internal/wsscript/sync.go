package wsscript

// SyncScript fetches the bundle into the existing clone: $REFSPEC, $BASE_REFSPEC when the repo's policy sets a base,
// and the host's tags (syncTags). The workspace is agent-written, so this runs in the same network-less, read-only
// container as the seed. With $LFS_TAR the host's Git LFS objects of the synced trees go into the clone's store
// (LFSApply); the work tree is the agent's and is left alone, so a merge of the synced ref smudges them. Submodules the
// synced trees record get their commits the same way (SubmoduleFuncs): git submodule update checks one out after a
// merge.
//
// A branch renamed on the host to a name below or above the old one leaves a ref that blocks the new one, so those
// are deleted first.
//
// A bundle whose history is cut (cutFuncs) joins the clone's history where the clone has the commits it builds on.
//
// With $RESET, a commit the bundle holds (emu task send --base, #71, DECISIONS D-300), the clone's checked-out branch
// (or detached HEAD) is then reset to it, work tree and index too: the next session continues from the host's version
// of the work, and its untouched submodules move to the commits it records. $RESET must be a full object name (it comes from the host; checked again here). Uncommitted changes to
// tracked files and untracked files that are not ignored are first kept as one stash entry (the next export carries it
// as emu-stash/<n>, D-167), unmerged files included, so a path the reset commit tracks never overwrites one
// of them; ignored files stay. Hooks and fsmonitor stay off, as for every git command emu runs on the clone.
const SyncScript = `
set -e
` + cutFuncs + SubmoduleFuncs + `
cd /work/repo
emu_clear() { # the refs under $2 that cannot stand beside the destination of refspec $1
  local ref=${1#*:} p
  [ -n "$1" ] || return 0
  p=${ref%/*}
  while case $p in "$2"/*) true ;; *) false ;; esac; do
    if git show-ref --verify --quiet "$p"; then git -c core.hooksPath=/dev/null update-ref -d "$p"; fi
    p=${p%/*}
  done
  git for-each-ref --format='delete %(refname)' "$ref/" | git -c core.hooksPath=/dev/null update-ref --stdin
}
emu_clear "$REFSPEC" refs/host
emu_clear "${BASE_REFSPEC:-}" refs/remotes/origin
had=" $(ls .git/objects/pack | tr '\n' ' ')"
emu_join_cuts /in/sync.bundle
git -c core.hooksPath=/dev/null -c core.fsmonitor=false -c gc.auto=0 \
  fetch -q --no-tags --no-write-fetch-head /in/sync.bundle "$REFSPEC" ${BASE_REFSPEC:+"$BASE_REFSPEC"}
` + syncTags + LFSApply + `
if [ -n "${RESET:-}" ]; then
  case $RESET in *[!0123456789abcdef]*) echo "emu: error: RESET is not a commit's full object name" >&2; exit 2 ;; esac
  case ${#RESET} in 40|64) ;; *) echo "emu: error: RESET is not a commit's full object name" >&2; exit 2 ;; esac
  g() { git -c core.hooksPath=/dev/null -c core.fsmonitor=false -c gc.auto=0 "$@"; }
  g cat-file -e "$RESET^{commit}"
  # A stash refuses unmerged entries: record those files as they are on disk, conflict markers included.
  if [ -n "$(g ls-files -u)" ]; then g add -u; fi
  if ! g diff --quiet --no-ext-diff --no-textconv HEAD -- || [ -n "$(g ls-files --others --exclude-standard)" ]; then
    g stash push -q --include-untracked -m "emu: uncommitted changes and untracked files before the reset to $RESET"
    echo "emu: kept the uncommitted changes and untracked files as a stash entry before the reset (git stash list shows it)" >&2
    echo "  try: git stash pop" >&2
  fi
  g reset -q --hard "$RESET" --
  echo "emu: reset $(g symbolic-ref -q --short HEAD || echo 'the detached HEAD') to $RESET" >&2
fi
emu_bundled_submodules /in/sync.bundle "$had" "${RESET:-}" "${REFSPEC#*:}" ${BASE_REFSPEC:+"${BASE_REFSPEC#*:}"}
`
