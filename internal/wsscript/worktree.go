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
// is compared with the empty tree. It asks git status for untracked files itself, whatever status.showUntrackedFiles says in
// the clone. An untracked repository inside the work tree is left out of the tree, and its absolute path is appended
// to file $3, NUL-terminated; so is the path of a gitlink whose directory holds a .git, which stays in the tree. A
// linked worktree of list $4 (emu_worktrees' output) is never listed there: it gets a branch of its own. Pathspecs
// leave the repositories out because a ! rule of the repo's .gitignore outranks the excludes file.
//
// The paths the session staged count although an ignore rule names them (git add -f): emu_staged puts the ones HEAD
// lacks into index $1, and git add -A then takes each as the work tree has it. A staged file no longer in the work tree
// is not in the tree.
//
// emu_staged adds to index $1, which holds HEAD's tree $2, the paths the session's index has staged and $2 lacks, and
// the unmerged ones, each at one of its stages. A gitlink is left out: emu_tree treats the repository there.
//
// emu_report_repo appends path $1, NUL-terminated, to file $2, unless it is a linked worktree of list $3 or a
// submodule the host seeded with nothing of the session's in it (emu_untouched_submodule).
//
// emu_commit commits tree $1 with message $2 onto HEAD (no parent when HEAD is unborn) and prints it.
//
// emu_buildout prints, NUL-separated and absolute, the untracked paths matching the patterns in file $2 in the main
// work tree $4 and in every worktree of list $1 (emu_worktrees' output), each pattern anchored at that tree's own
// root. $3 is a scratch file. git does not descend into a worktree nested in another tree, so each path belongs to
// one tree's pass. A worktree whose directory is not there or whose files git cannot list is named on stderr and
// skipped. A path that holds a worktree of the list (one under an ignored directory) is named on stderr and left
// out, so none of that worktree's tracked files is touched; its own pass covers its output.
const worktreeFuncs = SubmoduleFuncs + `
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
emu_report_repo() {
  local w
  while IFS=$'\t' read -r _ w; do
    if [ "$w" = "$1" ]; then return 0; fi
  done < "$3"
  if emu_untouched_submodule "$1"; then return 0; fi
  printf '%s\0' "$1" >> "$2"
}
emu_staged() {
  local m p mode
  git diff-index --cached -z --no-renames --diff-filter=A "$2" > "$1.new" || return 1
  git ls-files -u -z > "$1.unmerged" || return 1
  {
    while IFS= read -r -d '' m && IFS= read -r -d '' p; do
      m=${m#* }; mode=${m%% *}; m=${m#* }; m=${m#* }
      if [ "$mode" != 160000 ]; then printf '%s %s\t%s\0' "$mode" "${m%% *}" "$p"; fi
    done < "$1.new"
    while IFS= read -r -d '' m; do
      p=${m#*$'\t'}; mode=${m%% *}; m=${m#* }
      if [ "$mode" != 160000 ]; then printf '%s %s\t%s\0' "$mode" "${m%% *}" "$p"; fi
    done < "$1.unmerged"
  } > "$1.add" || return 1
  GIT_INDEX_FILE=$1 git update-index --add --replace -z --index-info < "$1.add"
}
emu_tree() {
  local head t p top
  local -a skip
  skip=()
  top=$(pwd -P)
  t=$(GIT_CONFIG_VALUE_2=$2 git status --porcelain --untracked-files=normal) || return 1
  if head=$(git rev-parse -q --verify 'HEAD^{tree}'); then
    GIT_INDEX_FILE=$1 git read-tree HEAD || return 1
  else
    head=$(git hash-object -t tree /dev/null) || return 1
    GIT_INDEX_FILE=$1 git read-tree --empty || return 1
  fi
  GIT_CONFIG_VALUE_2=$2 GIT_INDEX_FILE=$1 git ls-files -o -z --exclude-standard > "$1.others" || return 1
  while IFS= read -r -d '' p; do
    case $p in
      */)
        p=${p%/}
        skip+=(":(top,exclude,literal)$p")
        emu_report_repo "$top/$p" "$3" "$4" || return 1
        ;;
    esac
  done < "$1.others"
  GIT_INDEX_FILE=$1 git ls-files -s -z > "$1.staged" || return 1
  while IFS= read -r -d '' p; do
    case $p in
      "160000 "*)
        p=${p#*$'\t'}
        if [ -e "$p/.git" ]; then emu_report_repo "$top/$p" "$3" "$4" || return 1; fi
        ;;
    esac
  done < "$1.staged"
  [ -n "$t" ] || return 0
  emu_staged "$1" "$head" || return 1
  GIT_CONFIG_VALUE_2=$2 GIT_INDEX_FILE=$1 git add -A -- . ${skip[@]+"${skip[@]}"} || return 1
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
      echo "emu: note: worktree ${wt:-$id} is not in the workspace; its build output, if any, is not cleaned" >&2
      continue
    fi
    if ! (
      if [ "$id" != . ]; then export GIT_DIR="$4/.git/worktrees/$id" GIT_WORK_TREE="$wt"; fi
      cd "$wt" && git ls-files -o -i --exclude-from="$2" --directory -z
    ) > "$3"; then
      echo "emu: warning: cannot list the build output of worktree $wt; it is not cleaned" >&2
      continue
    fi
    while IFS= read -r -d '' p; do
      p=$wt/${p%/}
      skip=
      while IFS=$'\t' read -r _ w; do
        case $w/ in "$p"/*) skip=1 ;; esac
      done < "$1"
      if [ -n "$skip" ]; then
        echo "emu: note: $p holds a worktree; it is not cleaned" >&2
      else
        printf '%s\0' "$p"
      fi
    done < "$3"
  done < <(printf '.\t%s\n' "$4"; cat "$1")
}
`
