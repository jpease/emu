package wsscript

// SyncScript fetches the bundle into the existing clone: $REFSPEC, and $BASE_REFSPEC when the repo's policy sets a
// base. The workspace is agent-written, so this runs in the same network-less, read-only container as the seed. With
// $LFS_TAR the host's Git LFS objects of the synced trees go into the clone's store (LFSApply); the work tree is the
// agent's and is left alone, so a merge of the synced ref smudges them.
const SyncScript = `
set -e
cd /work/repo
git -c core.hooksPath=/dev/null -c core.fsmonitor=false -c gc.auto=0 \
  fetch -q --no-tags --no-write-fetch-head /in/sync.bundle "$REFSPEC" ${BASE_REFSPEC:+"$BASE_REFSPEC"}
` + LFSApply
