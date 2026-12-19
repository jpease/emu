package wsscript

// HookTrialMark starts each line of HookTrialScript's report; the rest of its output is the hooks' own.
const HookTrialMark = "@@emu-hooks@@"

// HookTrialScript is `emu doctor --task REPO --hooks` in a shell session of the repo (DECISIONS D-546): it tries the
// commit hooks emu installed for the repo's policy (CommitHookScript under core.hooksPath) on a commit that never
// reaches the workspace. $1 names the hooks to run (pre-commit, commit-msg, space-separated); the rest are the
// policy's include paths. It clones the workspace into a scratch directory, removes the clone's origin so nothing
// it runs can write back, copies the include paths in, sets a test identity, stages a one-line file and writes a
// message carrying an AI attribution trailer to .git/COMMIT_EDITMSG. It runs each hook as git would (from the work
// tree's top, commit-msg with the message file as $1, stdin closed), the commit-msg hook even after a pre-commit
// refusal, and commits with --no-verify only when every hook passed. It compares the workspace's refs, HEAD and
// status before and after, and deletes the scratch directory on exit.
//
// The report, on stdout, is lines starting with HookTrialMark: `hook NAME RC START END` (the times as $EPOCHREALTIME,
// or whole seconds where bash lacks it) followed by the last 20 lines of the hook's output and `end`; `missing NAME`
// when the hook is not installed; `message committed|refused|failed` followed by the committed message, the message
// as the hooks left it, or git's output, and `end`; `workspace unchanged|changed`; and `done`. A step that cannot run
// prints `error TEXT` instead and stops. It runs under the macOS guest's bash 3.2 too.
const HookTrialScript = `set -u
mark='` + HookTrialMark + `'
want=$1
shift
ws=$(git rev-parse --show-toplevel) || { echo "$mark error the session's working directory is not a git work tree"; exit 0; }
dir=$(git config --get core.hooksPath) || dir=
if [ -z "$dir" ]; then
  echo "$mark error the session has no core.hooksPath, so emu installed no commit hook in it"
  exit 0
fi
state() {
  git -C "$ws" for-each-ref --format='%(objectname) %(refname)'
  git -C "$ws" rev-parse -q --verify HEAD
  git -C "$ws" --no-optional-locks status --porcelain
}
before=$(state)
t=$(mktemp -d "${TMPDIR:-/tmp}/emu-hooks.XXXXXX") || { echo "$mark error cannot make a scratch directory"; exit 0; }
trap 'rm -rf "$t"' EXIT
if ! GIT_LFS_SKIP_SMUDGE=1 git clone -q "$ws" "$t/repo" >"$t/clone.out" 2>&1; then
  echo "$mark error cannot clone the workspace: $(tail -n 1 "$t/clone.out")"
  exit 0
fi
cd "$t/repo" || exit 0
git remote remove origin
for p in "$@"; do
  if [ -e "$ws/$p" ]; then
    mkdir -p "$(dirname "$p")" && cp -Rp "$ws/$p" "$(dirname "$p")/"
  fi
done
git config user.name 'emu doctor'
git config user.email 'emu-doctor@localhost'
echo 'emu doctor --hooks: a one-line change to try the commit hooks' >emu-doctor-hooks-trial.txt
git add emu-doctor-hooks-trial.txt
printf '%s\n' 'chore: try the commit hooks (emu doctor --hooks)' '' 'Co-Authored-By: Claude <noreply@anthropic.com>' >.git/COMMIT_EDITMSG
now() {
  if [ -n "${EPOCHREALTIME:-}" ]; then echo "$EPOCHREALTIME"; else date +%s; fi
}
failed=0
for h in $want; do
  case $h in
    pre-commit) set -- ;;
    commit-msg) set -- .git/COMMIT_EDITMSG ;;
    *) continue ;;
  esac
  if [ ! -x "$dir/$h" ]; then
    echo "$mark missing $h"
    failed=1
    continue
  fi
  start=$(now)
  "$dir/$h" "$@" </dev/null >"$t/$h.out" 2>&1
  rc=$?
  end=$(now)
  echo "$mark hook $h $rc $start $end"
  tail -n 20 "$t/$h.out" | awk '{ print }'
  echo "$mark end"
  [ "$rc" -eq 0 ] || failed=1
done
cp .git/COMMIT_EDITMSG "$t/msg"
if [ "$failed" -ne 0 ]; then
  echo "$mark message refused"
  awk '{ print }' "$t/msg"
elif git commit -q --no-verify -F "$t/msg" >"$t/commit.out" 2>&1; then
  echo "$mark message committed"
  git log -1 --format=%B
else
  echo "$mark message failed"
  tail -n 20 "$t/commit.out" | awk '{ print }'
fi
echo "$mark end"
cd "$ws" || exit 0
if [ "$before" = "$(state)" ]; then echo "$mark workspace unchanged"; else echo "$mark workspace changed"; fi
echo "$mark done"
`
