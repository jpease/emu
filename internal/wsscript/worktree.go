package wsscript

// WorktreeBranchPrefix is where export puts a linked worktree's state (`git worktree add` in a session): branch
// emu-wip-worktree/<id>, <id> being the worktree's name under .git/worktrees. It cannot be emu-wip-export/<id>:
// git refuses a ref that is also a directory of refs, and the main work tree keeps emu-wip-export.
const WorktreeBranchPrefix = "emu-wip-worktree/"

// StashBranchPrefix is where export puts the stash entries: branch emu-stash/<n>, n counting from the newest.
const StashBranchPrefix = "emu-stash/"

// worktreeFuncs are the shell functions export, status, clean and size share, so all see the same trees. They run
// under the macOS guest's bash 3.2 too, with /work/ moved by the VM driver.
//
// emu_worktrees prints "<id> TAB <path>" for every linked worktree of the repo at $1 (a resolved path), read from
// its admin directory under .git/worktrees, not from the worktree, whose .git file names the session's paths. A path
// under the session's workspace (/work/) is moved to $2, where that workspace is here; a relative one (git worktree
// add --relative-paths) is resolved against the admin directory; an existing one is resolved with pwd -P. The path is
// empty when git recorded none.
//
// emu_nested prints anchored exclude patterns for the linked worktrees of list $2 that lie inside the work tree at
// $1: git sees such a worktree as an embedded repository and git add -A would commit it as a gitlink. Each worktree
// gets its own branch instead.
//
// emu_tree prints the tree export commits for the work tree git is pointed at, built with index $1 and excludes file
// $2 (core.excludesFile is GIT_CONFIG_KEY_2 in both scripts), or nothing when it matches HEAD's tree. An unborn HEAD
// is compared with no tree.
//
// emu_commit commits tree $1 with message $2 onto HEAD (no parent when HEAD is unborn) and prints it.
//
// emu_buildout prints, NUL-separated and absolute, the untracked paths matching the patterns in file $2 in the main
// work tree $4 and in every worktree of list $1 (emu_worktrees' output), each pattern anchored at that tree's own
// root. $3 is a scratch file. git does not descend into a worktree nested in another tree, so each path belongs to
// one tree's pass. A worktree whose directory is not there or whose files git cannot list is named on stderr and
// skipped. A path that holds a worktree of the list (one under an ignored directory) is named on stderr and left
// out, so none of that worktree's tracked files is touched; its own pass covers its output.
const worktreeFuncs = `
emu_worktrees() {
  local a p
  for a in "$1"/.git/worktrees/*; do
    [ -d "$a" ] || continue
    p=$(cat "$a/gitdir" 2>/dev/null) || p=
    p=${p%/.git}
    case $p in
      '') ;;
      /work/*) p=$2/${p#/work/} ;;
      /*) ;;
      *) p=$a/$p ;;
    esac
    if [ -n "$p" ] && [ -d "$p" ]; then p=$(CDPATH= cd "$p" && pwd -P); fi
    printf '%s\t%s\n' "${a##*/}" "$p"
  done
}
emu_nested() {
  local id p
  while IFS=$'\t' read -r id p; do
    case $p in "$1"/*) printf '/%s/\n' "$(printf '%s' "${p#"$1"/}" | sed 's/[][*?\\ ]/\\&/g')" ;; esac
  done < "$2"
}
emu_tree() {
  local head t
  t=$(GIT_CONFIG_VALUE_2=$2 git status --porcelain) || return 1
  [ -n "$t" ] || return 0
  if head=$(git rev-parse -q --verify 'HEAD^{tree}'); then
    GIT_INDEX_FILE=$1 git read-tree HEAD || return 1
  else
    head=
    GIT_INDEX_FILE=$1 git read-tree --empty || return 1
  fi
  GIT_CONFIG_VALUE_2=$2 GIT_INDEX_FILE=$1 git add -A || return 1
  t=$(GIT_INDEX_FILE=$1 git write-tree) || return 1
  [ "$t" = "$head" ] || echo "$t"
}
emu_commit() {
  local p=
  if git rev-parse -q --verify HEAD >/dev/null; then p=HEAD; fi
  git -c user.name=agent -c user.email=agent@localhost commit-tree "$1" ${p:+-p "$p"} -m "$2"
}
emu_buildout() {
  local id wt p w skip
  while IFS=$'\t' read -r id wt; do
    if [ -z "$wt" ] || [ ! -d "$wt" ]; then
      echo "emu: worktree ${wt:-$id} is not in the workspace; its build output, if any, is not cleaned" >&2
      continue
    fi
    if ! (
      if [ "$id" != . ]; then export GIT_DIR="$4/.git/worktrees/$id" GIT_WORK_TREE="$wt"; fi
      cd "$wt" && git ls-files -o -i --exclude-from="$2" --directory -z
    ) > "$3"; then
      echo "emu: cannot list the build output of worktree $wt; it is not cleaned" >&2
      continue
    fi
    while IFS= read -r -d '' p; do
      p=$wt/${p%/}
      skip=
      while IFS=$'\t' read -r _ w; do
        case $w/ in "$p"/*) skip=1 ;; esac
      done < "$1"
      if [ -n "$skip" ]; then
        echo "emu: $p holds a worktree; it is not cleaned" >&2
      else
        printf '%s\0' "$p"
      fi
    done < "$3"
  done < <(printf '.\t%s\n' "$4"; cat "$1")
}
`
