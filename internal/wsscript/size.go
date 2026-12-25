package wsscript

// SizeScript prints the KiB taken by the untracked files matching the patterns before "--" in the clone and its
// linked worktrees and by the HOME-relative directories after it: what CleanScript would delete, found by the same
// emu_buildout. Same sandboxing and arguments as CleanScript; the worktrees it cannot reach are not reported, clean
// names them.
const SizeScript = `
set -e
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null \
       GIT_CONFIG_KEY_1=core.fsmonitor GIT_CONFIG_VALUE_1=false
` + worktreeFuncs + `
patterns=()
while [ $# -gt 0 ] && [ "$1" != -- ]; do patterns+=("$1"); shift; done
[ $# -eq 0 ] || shift
total=0
add() { local k; k=$(du -sk -- "$1" 2>/dev/null | cut -f1); total=$((total + ${k:-0})); }
if [ -d /work/repo/.git ] && [ ${#patterns[@]} -gt 0 ]; then
  cd /work/repo
  root=$(pwd -P)
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  printf '%s\n' "${patterns[@]}" > "$tmp/excludes"
  emu_worktrees "$root" "${root%/*}" > "$tmp/worktrees"
  while IFS= read -r -d '' p; do add "$p"; done < <(emu_buildout "$tmp/worktrees" "$tmp/excludes" "$tmp/list" "$root" 2>/dev/null)
fi
for d in "$@"; do
  case "$d" in ''|/*|*..*) echo "emu: error: bad directory: $d" >&2; exit 2 ;; esac
  if [ -e "$HOME/$d" ]; then add "$HOME/$d"; fi
done
echo "$total"
`
