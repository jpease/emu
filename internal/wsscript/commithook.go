package wsscript

// CommitHookScript is emu's git hook in a session (#251, DECISIONS D-133), on both routes. emu installs it read-only,
// outside the workspace and HOME, as pre-commit when the repo's policy sets commit_hook and as commit-msg when it sets
// commit_msg_hook, beside one file per key holding that key's command line, and points core.hooksPath at the
// directory through GIT_CONFIG_COUNT. The name git runs it under picks the key. emu's own steps for that hook run
// first, then the owner's command with bash -c, with git's arguments as $1... (commit-msg: the message file). emu's
// step at pre-commit is the import pre-check of the commit being made (#281, D-143), when the session has one
// ($EMU_PRECHECK): its exit status 1 (emu import would refuse the commit) refuses the commit; a check that could not
// run is reported and holds nothing up. The owner's command runs either way. The hook's status is the command's, or
// the pre-check's when the command passed; on a failure it says what failed and that the hook is advice. It runs
// under the macOS guest's bash 3.2 too.
const CommitHookScript = `#!/bin/bash
set -u
dir=${0%/*}
hook=${0##*/}
case $hook in
  pre-commit) key=commit_hook ;;
  commit-msg) key=commit_msg_hook ;;
  *) echo "emu: error: $hook is not one of emu's git hooks" >&2; exit 2 ;;
esac
cmd=$(<"$dir/$key") || exit 2
pre=0
if [ "$hook" = pre-commit ] && [ -n "${EMU_PRECHECK:-}" ]; then
  "$EMU_PRECHECK" --staged
  pre=$?
  case $pre in
    0) ;;
    1) echo "emu: error: emu-precheck says emu import would refuse this commit (above), so git refused it" >&2 ;;
    *) echo "emu: warning: emu-precheck could not check this commit (exit $pre); that does not hold the commit up" >&2; pre=0 ;;
  esac
fi
bash -c "$cmd" "emu-$hook" "$@"
rc=$?
if [ "$rc" -ne 0 ]; then
  echo "emu: error: the repo's $key ($cmd) exited $rc, so git refused the commit; fix what it reports and commit again" >&2
elif [ "$pre" -ne 0 ]; then
  rc=$pre
fi
if [ "$rc" -ne 0 ]; then
  echo "emu: note: it is advice from the host's policy: git commit --no-verify skips it, and the owner's import and review still check the work" >&2
fi
exit "$rc"
`
