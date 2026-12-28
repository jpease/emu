package wsscript

// ExportScript runs inside a network-less container and prints the bundle on stdout (diagnostics go to stderr only).
// Its arguments are the patterns that are not work (build output, built-in and the policy's build_output, then the
// policy's context paths), left out of the commit as untracked files; one the session staged is taken. Uncommitted work
// is committed onto emu-wip-export via a temporary index, leaving the working tree untouched. Each linked worktree
// (git worktree add) gets the same, with the same patterns left out, on
// emu-wip-worktree/<id> (WorktreeBranchPrefix); a detached one whose HEAD no branch reaches gets that HEAD there when
// it is clean, so its commits are kept too. Those branches are rewritten at every export, and a clean worktree on a
// branch adds none. A worktree inside another work tree is left out of that tree's commit. A worktree whose directory
// is gone (made outside the workspace) is named on stderr, its committed state still exported, and its metadata then
// pruned with git worktree prune, which deletes no directory and skips locked worktrees. A worktree that cannot be
// exported fails the export with its path named. A detached or mid-rebase HEAD of the main work tree is bundled as a
// transient branch (see headState), removed again once the bundle exists. So are the stash entries, on
// emu-stash/<n> (n counting from the newest), and each tag of the agent's (emu_own_tags) whose commit no branch holds,
// on emu-tag/<name>; a tag naming no commit, or whose name is no branch name, is left out. The two names of a detached
// or mid-rebase HEAD belong to emu: an export stopped before it removed them left one, which the next export
// overwrites. Commits that no other branch and not HEAD reaches first get the branch emu-earlier-head/<commit>, so a
// branch the agent made under such a name is not lost.
//
// A git repository nested in a work tree is named on stderr. An untracked one is left out of the commit (see emu_tree);
// a gitlink the session committed stays, without the nested repository's content.
//
// Its stdin is the host's haves, commit ids one per line, as StatusScript's. The bundle lists every branch, but packs
// only the objects that none of the haves the clone holds reach, and names the commits its new ones build on as
// prerequisites, which git bundle verify on the host requires the repo to hold; both walks ignore replace refs, so the
// prerequisites are the parents the packed commits name. The script writes the bundle itself because git bundle create
// leaves out a branch whose tip the haves reach (import would then delete that branch's ref) and refuses a bundle with
// nothing new. In a clone whose history is cut, the parents left out are prerequisites of a cut commit it packs. The pack
// is not thin: the pack the host keeps from a thin one also holds a copy of every delta base,
// which would break sys.ImportBudget's premise that it is the bundle's size.
const ExportScript = `
set -e
cd /work/repo
root=$(pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '%s\n' "$@" > "$tmp/excludes"
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_COUNT=3 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null \
       GIT_CONFIG_KEY_1=core.fsmonitor GIT_CONFIG_VALUE_1=false GIT_CONFIG_KEY_2=core.excludesFile GIT_CONFIG_VALUE_2="$tmp/excludes"
git cat-file --batch-check='%(objecttype) %(objectname)' | awk '$1=="commit"||$1=="tag"{print "^"$2}' > "$tmp/known"
` + worktreeFuncs + ownTagsFunc + `
emu_worktrees "$root" "${root%/*}" > "$tmp/worktrees"
{ cat "$tmp/excludes"; emu_nested "$root" "$tmp/worktrees"; } > "$tmp/main.excludes"
: > "$tmp/nested"
t=$(emu_tree "$tmp/index" "$tmp/main.excludes" "$tmp/nested" "$tmp/worktrees")
if [ -n "$t" ]; then
  c=$(emu_commit "$t" "WIP: uncommitted changes at export")
  git update-ref refs/heads/emu-wip-export "$c"
fi
git for-each-ref --format='delete %(refname)' refs/heads/` + WorktreeBranchPrefix + ` refs/heads/` + StashBranchPrefix + ` refs/heads/emu-tag/ | git update-ref --stdin
missing=
while IFS=$'\t' read -r id wt; do
  if [ -z "$wt" ] || [ ! -d "$wt" ]; then
    echo "emu: warning: worktree ${wt:-$id} is not in the workspace; its uncommitted changes, if any, are lost (its commits are exported)" >&2
    missing=1
  fi
  set +e
  (
    set -e
    export GIT_DIR="$root/.git/worktrees/$id"
    ref=refs/heads/` + WorktreeBranchPrefix + `$id
    git check-ref-format "$ref"
    tip=
    if [ -n "$wt" ] && [ -d "$wt" ]; then
      cd "$wt"
      export GIT_WORK_TREE="$wt"
      { cat "$tmp/excludes"; emu_nested "$wt" "$tmp/worktrees"; } > "$tmp/wt.excludes"
      rm -f "$tmp/wt.index"
      t=$(emu_tree "$tmp/wt.index" "$tmp/wt.excludes" "$tmp/nested" "$tmp/worktrees")
      if [ -n "$t" ]; then tip=$(emu_commit "$t" "WIP: uncommitted changes in worktree $wt at export"); fi
    fi
    if [ -z "$tip" ] && ! git symbolic-ref -q HEAD >/dev/null && h=$(git rev-parse -q --verify HEAD) &&
       [ -z "$(git for-each-ref --count=1 --contains "$h" refs/heads/)" ]; then
      tip=$h
    fi
    if [ -n "$tip" ]; then git update-ref "$ref" "$tip" ""; fi
  )
  rc=$?
  set -e
  if [ $rc -ne 0 ]; then echo "emu: error: cannot export worktree ${wt:-$id} (.git/worktrees/$id)" >&2; exit 1; fi
done < "$tmp/worktrees"
while IFS= read -r -d '' p; do
  printf 'emu: warning: %s is a git repository of its own; its files and history are not exported\n' "$p" >&2
done < "$tmp/nested"
if [ -n "$missing" ]; then git worktree prune; fi
headref=
if ! git symbolic-ref -q HEAD >/dev/null; then
  headref=refs/heads/emu-detached-head
  gd=$(git rev-parse --git-dir)
  if [ -d "$gd/rebase-merge" ] || [ -d "$gd/rebase-apply" ]; then headref=refs/heads/emu-rebasing-head; fi
  # What only this name still holds (a branch of the agent's, or the leftover of an earlier HEAD) keeps a branch.
  old=$(git rev-parse -q --verify "$headref") || old=
  if [ -n "$old" ] && [ -n "$(git rev-list -n 1 "$old" --not HEAD --exclude="${headref#refs/heads/}" --branches)" ]; then
    git update-ref "refs/heads/emu-earlier-head/$old" "$old"
  fi
  git update-ref "$headref" HEAD
fi
n=0
for h in $(git reflog show --format=%H refs/stash 2>/dev/null || :); do
  git update-ref "refs/heads/` + StashBranchPrefix + `$n" "$h"
  n=$((n+1))
done
emu_own_tags "$root/.git" | while IFS= read -r ref; do
  name=${ref#refs/tags/}
  h=$(git rev-parse -q --verify "$ref^{commit}") || continue
  if [ -n "$(git for-each-ref --count=1 --contains "$h" refs/heads/)" ]; then continue; fi
  git check-ref-format "refs/heads/emu-tag/$name" || continue
  git update-ref "refs/heads/emu-tag/$name" "$h"
done
emu_bundle() {
  local f
  f=$(git rev-parse --show-object-format) &&
    git for-each-ref --format='%(objectname) %(refname)' refs/heads/ > "$tmp/heads" &&
    { sed 's/ .*//' "$tmp/heads" && cat "$tmp/known"; } > "$tmp/revs" || return
  if [ "$f" = sha1 ]; then echo '# v2 git bundle'; else printf '# v3 git bundle\n@object-format=%s\n' "$f"; fi
  GIT_NO_REPLACE_OBJECTS=1 git rev-list --boundary --stdin < "$tmp/revs" | sed -n '/^-/p'
  [ "${PIPESTATUS[0]}" = 0 ] || return
  if [ -s .git/shallow ]; then
    GIT_NO_REPLACE_OBJECTS=1 git rev-list --stdin < "$tmp/revs" | grep -Fxf .git/shallow |
      while read -r f; do git cat-file commit "$f" | sed -n '/^$/q;s/^parent /-/p'; done | LC_ALL=C sort -u
  fi
  cat "$tmp/heads" && echo &&
    GIT_NO_REPLACE_OBJECTS=1 git pack-objects --stdout -q --delta-base-offset --revs < "$tmp/revs"
}
rc=0
emu_bundle || rc=$?
git for-each-ref --format='delete %(refname)' refs/heads/` + StashBranchPrefix + ` refs/heads/emu-tag/ | git update-ref --stdin
if [ -n "$headref" ]; then git update-ref -d "$headref"; fi
exit $rc
`
