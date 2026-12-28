package wsscript

// StatusScript runs with the clone's work tree in $EMU_REPO, mounted read-only, in a network-less container (see
// probeDriver), and the host's haves on stdin; its arguments are export's patterns (build output and the policy's
// context paths), which export leaves out and so do not count as work. A base ref (refs/remotes/origin/<base>) is
// neither a branch nor HEAD, so its commits are never counted.
// Its first line is the tree export would commit to emu-wip-export ("-" when the work tree matches HEAD), built in a
// scratch index and object directory so the workspace is not written. Then a line "worktree <tree>" for each linked
// worktree with uncommitted work, the tree export would commit to its emu-wip-worktree/<id> branch; the workspace is
// mounted elsewhere than in the session, so a worktree path under the session's /work/ is read under $EMU_REPO's
// parent, and a worktree whose directory is gone counts no uncommitted work, as export can take none from it. A line
// "nested <count>" follows when the work trees hold git repositories of their own, which export does not take (see
// emu_tree); only the count is printed, as a path with a newline could forge a line. The rest are the commits on the
// workspace's branches, the agent's tags (emu_own_tags), stash entries, HEAD (none when HEAD is unborn) and the linked
// worktrees' HEADs that none of the haves it holds reach; export bundles the stash entries and the agent's tags no
// branch holds, so an import clears them.
// It exits 3 when the workspace holds no finished clone.
const StatusScript = `
set -e
cd "$EMU_REPO" 2>/dev/null && [ -d .git ] || exit 3
root=$(pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '%s\n' "$@" > "$tmp/excludes"
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_COUNT=3 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null \
       GIT_CONFIG_KEY_1=core.fsmonitor GIT_CONFIG_VALUE_1=false GIT_CONFIG_KEY_2=core.excludesFile GIT_CONFIG_VALUE_2="$tmp/excludes" \
       GIT_OPTIONAL_LOCKS=0
` + worktreeFuncs + ownTagsFunc + `
emu_worktrees "$root" "${root%/*}" > "$tmp/worktrees"
heads=()
while IFS=$'\t' read -r id wt; do
  if h=$(GIT_DIR="$root/.git/worktrees/$id" git rev-parse -q --verify HEAD); then heads+=("$h"); fi
done < "$tmp/worktrees"
git cat-file --batch-check='%(objecttype) %(objectname)' | awk '$1=="commit"||$1=="tag"{print "^"$2}' > "$tmp/known"
git reflog show --format=%H refs/stash > "$tmp/stashes" 2>/dev/null || :
at=HEAD
git rev-parse -q --verify HEAD >/dev/null || at=
emu_own_tags "$root/.git" >> "$tmp/known"
git rev-list --branches $at "${heads[@]}" $(cat "$tmp/stashes") --stdin < "$tmp/known" > "$tmp/new"
mkdir "$tmp/objects"
export GIT_OBJECT_DIRECTORY="$tmp/objects" GIT_ALTERNATE_OBJECT_DIRECTORIES="$root/.git/objects"
{ cat "$tmp/excludes"; emu_nested "$root" "$tmp/worktrees"; } > "$tmp/main.excludes"
: > "$tmp/nested"
tree=$(emu_tree "$tmp/index" "$tmp/main.excludes" "$tmp/nested" "$tmp/worktrees")
echo "${tree:--}"
while IFS=$'\t' read -r id wt; do
  if [ -z "$wt" ] || [ ! -d "$wt" ]; then continue; fi
  { cat "$tmp/excludes"; emu_nested "$wt" "$tmp/worktrees"; } > "$tmp/wt.excludes"
  rm -f "$tmp/wt.index"
  t=$(cd "$wt" && export GIT_DIR="$root/.git/worktrees/$id" GIT_WORK_TREE="$wt" && emu_tree "$tmp/wt.index" "$tmp/wt.excludes" "$tmp/nested" "$tmp/worktrees")
  if [ -n "$t" ]; then echo "worktree $t"; fi
done < "$tmp/worktrees"
n=$(LC_ALL=C tr -dc '\000' < "$tmp/nested" | wc -c)
if [ $((n)) -gt 0 ]; then echo "nested $((n))"; fi
cat "$tmp/new"
`
