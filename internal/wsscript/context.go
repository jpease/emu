package wsscript

// ContextScript refreshes the policy's context paths in the clone at every session start. Its arguments are the
// paths to copy, "--", then the paths the previous refresh copied (the host's record); /in/ctx.tar holds the new
// copies. Every path named is deleted first, so an edit made in a session never survives it, then the new copies
// are moved in and the clone's .git/info/exclude gets one block naming exactly them, so git status, git add -A and
// the export script's commit never see them. A path in the new list that the clone tracks (the agent ran git add -f)
// is refreshed the same way, leaving the index and HEAD alone, and a line says so: the next import blocks until the
// workspace stops tracking it. A tracked path dropped from the list is no longer context and is left as it is.
// It runs with hooks and fsmonitor off in a network-less container, like clean, because the clone's git config is
// agent-written.
const ContextScript = `
set -e
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null \
       GIT_CONFIG_KEY_1=core.fsmonitor GIT_CONFIG_VALUE_1=false
cd /work/repo
` + removeFunc + `
new=()
while [ $# -gt 0 ] && [ "$1" != -- ]; do new+=("$1"); shift; done
[ $# -eq 0 ] || shift
shopt -s nocasematch
for p in "${new[@]}" "$@"; do
  case "$p" in ''|/*|..|../*|*/..|*/../*|.git|.git/*|*/.git|*/.git/*) echo "emu: error: bad context path: $p" >&2; exit 2 ;; esac
done
shopt -u nocasematch
tracked() { [ -n "$(git ls-files -- ":(literal)$1")" ]; }
is_new() { local q; for q in "${new[@]}"; do [ "$q" = "$1" ] && return 0; done; return 1; }
for p in "$@" "${new[@]}"; do
  if tracked "$p"; then
    if is_new "$p"; then
      echo "emu: warning: context $p is tracked in the workspace; its copy was replaced with the host's, and the next import blocks until the workspace stops tracking it (emu run --fresh re-clones)" >&2
    else
      echo "emu: note: $p is tracked in the workspace and no longer context; left as it is" >&2
      continue
    fi
  fi
  emu_rm "$p"
done
stage=$(mktemp -d /work/.context.XXXXXX)
trap 'emu_rm "$stage"' EXIT
if [ ${#new[@]} -gt 0 ]; then tar -xf /in/ctx.tar -C "$stage" --no-same-owner; fi
for p in "${new[@]}"; do
  d=./$(dirname -- "$p")
  mkdir -p -- "$d"
  if [ ! -L "$d" ] && [ ! -w "$d" ]; then chmod u+rwx "$d"; fi
  # A directory without write permission cannot be moved to another parent.
  if [ -d "$stage/$p" ] && [ ! -L "$stage/$p" ]; then chmod u+rwx "$stage/$p"; fi
  mv -- "$stage/$p" "$p"
done
ex=.git/info/exclude
mkdir -p .git/info
{
  if [ -f "$ex" ]; then sed '/^# emu context: begin$/,/^# emu context: end$/d' "$ex"; fi
  if [ ${#new[@]} -gt 0 ]; then
    echo '# emu context: begin'
    printf '/%s\n' "${new[@]}"
    echo '# emu context: end'
  fi
} > "$ex.emu-new"
mv -f "$ex.emu-new" "$ex"
`
