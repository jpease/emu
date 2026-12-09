package wsscript

// SyncScript fetches the bundle into the existing clone: $REFSPEC, and $BASE_REFSPEC when the repo's policy sets a
// base. The workspace is agent-written, so this runs in the same network-less, read-only container as the seed.
const SyncScript = `
set -e
git -C /work/repo -c core.hooksPath=/dev/null -c core.fsmonitor=false -c gc.auto=0 \
  fetch -q --no-tags --no-write-fetch-head /in/sync.bundle "$REFSPEC" ${BASE_REFSPEC:+"$BASE_REFSPEC"}
`
