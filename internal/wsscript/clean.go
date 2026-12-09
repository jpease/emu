package wsscript

// CleanScript deletes the untracked files matching the patterns before "--" in the clone and in each of its linked
// worktrees (git worktree add), anchored at each tree's root, and the HOME-relative directories after "--". The
// patterns are the ones export and status leave out, so it removes nothing that counts as work and never a tracked
// path. A worktree it cannot reach is named on stderr (see emu_buildout). It runs where export does, in a network-less
// container with git's hooks and fsmonitor off, because git on the workspace runs agent-controlled config.
const CleanScript = `
set -e
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null \
       GIT_CONFIG_KEY_1=core.fsmonitor GIT_CONFIG_VALUE_1=false
` + worktreeFuncs + `
patterns=()
while [ $# -gt 0 ] && [ "$1" != -- ]; do patterns+=("$1"); shift; done
[ $# -eq 0 ] || shift
if [ -d /work/repo/.git ] && [ ${#patterns[@]} -gt 0 ]; then
  cd /work/repo
  root=$(pwd -P)
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  printf '%s\n' "${patterns[@]}" > "$tmp/excludes"
  emu_worktrees "$root" "${root%/*}" > "$tmp/worktrees"
  while IFS= read -r -d '' p; do rm -rf -- "$p"; done < <(emu_buildout "$tmp/worktrees" "$tmp/excludes" "$tmp/list" "$root")
fi
for d in "$@"; do
  case "$d" in ''|/*|*..*) echo "bad directory: $d" >&2; exit 2 ;; esac
  if [ -e "$HOME/$d" ]; then chmod -R u+w "$HOME/$d"; rm -rf -- "$HOME/$d"; fi
done
`
