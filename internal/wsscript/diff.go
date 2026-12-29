package wsscript

// Exit statuses of DiffScript besides 0, a diff that is complete.
const (
	DiffNoClone = 3 // the workspace holds no finished clone
	DiffNoSeed  = 4 // the clone does not record the commit it was seeded at
	DiffLate    = 5 // stopped at the time limit; what was read until then is on stdout
)

// DiffScript prints the work in the clone of a running session against its seed: for the main work tree, and each
// linked one with work of its own, the commits since the seed and one diff from there to the files on disk, untracked
// ones included; then what it leaves out, which is the branches no work tree has checked out and the git repositories
// inside a work tree. Its arguments are the size limit of its stdout in bytes, the time limit in seconds, the host
// commit the clone was last seeded or synced at ("" when unknown), then export's patterns. All it prints is the
// session's text.
//
// The seed is the newest commit HEAD shares with what the host gave the clone: the commit git clone checked out, by
// HEAD's reflog, the recorded one, and the refs of emu sync and the policy's base.
//
// The session's tool is at work in the same clone, so the script writes nothing there and takes no lock of git's. It
// reads through a copy of each work tree's index, into which it adds the untracked and the unmerged paths with the
// empty blob for content: git then reads those files from disk and stores none. A path deleted meanwhile is left out.
//
// The work runs as a job with a process group of its own, which ends with the script. bash 3.2 compatible.
const DiffScript = `
set -e
limit=$1 secs=$2 synced=$3
shift 3
cd /work/repo 2>/dev/null && [ -d .git ] || exit 3
root=$(pwd -P)
tmp=$(mktemp -d)
job= timer=
cleanup() {
  for g in $job $timer; do kill -KILL -- "-$g" 2>/dev/null || :; done
  rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 143' HUP INT TERM
printf '%s\n' "$@" > "$tmp/excludes"
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_COUNT=3 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null \
       GIT_CONFIG_KEY_1=core.fsmonitor GIT_CONFIG_VALUE_1=false GIT_CONFIG_KEY_2=core.excludesFile GIT_CONFIG_VALUE_2="$tmp/excludes" \
       GIT_OPTIONAL_LOCKS=0 GIT_NO_REPLACE_OBJECTS=1
` + worktreeFuncs + `
emu_seeds() {
  local c
  c=$(git reflog show --format='%H %gs' HEAD 2>/dev/null | tail -n 1)
  case $c in *' clone: '*) echo "${c%% *}" ;; esac
  if [ -n "$synced" ]; then echo "$synced"; fi
  git for-each-ref --format='%(objectname)' refs/host/ refs/remotes/origin/
}
emu_index() { # copies the work tree's index to $1 and adds the paths git diff would leave out
  local p blob
  rm -f "$1" "$1.add"
  p=$(git rev-parse --git-path index)
  if [ -f "$p" ]; then cp -p "$p" "$1"; fi
  blob=$(git hash-object -w -t blob /dev/null) || return
  GIT_INDEX_FILE=$1 git ls-files -o -z --exclude-standard > "$1.others" || return
  GIT_INDEX_FILE=$1 git ls-files -u -z > "$1.unmerged" || return
  {
    while IFS= read -r -d '' p; do
      case $p in
        */) emu_report_repo "$(pwd -P)/${p%/}" "$tmp/nested" "$tmp/worktrees" ;;
        *) printf '100644 %s 0\t%s\0' "$blob" "$p" ;;
      esac
    done < "$1.others"
    while IFS= read -r -d '' p; do
      case $p in '160000 '*) ;; *) printf '100644 %s 0\t%s\0' "$blob" "${p#*$'\t'}" ;; esac
    done < "$1.unmerged"
  } > "$1.add"
  GIT_INDEX_FILE=$1 git update-index --add --replace -z --index-info < "$1.add"
}
emu_show() { # $1 names the work tree, "" for the main one, which is shown without work too
  local head at base= log
  if head=$(git rev-parse -q --verify HEAD); then
    base=$(git merge-base "$head" "${seeds[@]}" | head -n 1)
    log=$(git --no-pager log --no-color --no-show-signature --no-notes --max-count=200 --format='%h %s' "$head" --not "${base:-${seeds[0]}}")
  else
    log=
  fi
  base=${base:-${seeds[0]}}
  { cat "$tmp/excludes"; emu_nested "$(pwd -P)" "$tmp/worktrees"; } > "$tmp/tree.excludes"
  export GIT_CONFIG_VALUE_2="$tmp/tree.excludes"
  emu_index "$tmp/index" || return
  export GIT_INDEX_FILE="$tmp/index"
  set -- "$1" --no-color --no-ext-diff --no-textconv --submodule=short --ignore-submodules=dirty
  if git diff --quiet "${@:2}" "$base" -- && [ -z "$log" ]; then
    if [ -z "$1" ]; then echo "no commits or changes since the seed, $(git rev-parse --short=12 "$base")"; fi
    return 0
  fi
  at=$(git symbolic-ref -q --short HEAD) || at="a detached HEAD"
  if [ -n "$1" ]; then printf '\n== worktree %s\n' "$1"; fi
  printf '== commits on %s since the seed\n%s\n' "$at" "${log:-none}"
  printf '\n== diff %s..files on disk\n' "$(git rev-parse --short=12 "$base")"
  git --no-pager diff "${@:2}" --stat --stat-count=100 --patch "$base" --
}
emu_unshown() { # the branches with commits that no work tree shown and no seed reaches, and the nested repositories
  local ref n p
  git for-each-ref --format='%(refname)' refs/heads/ > "$tmp/branches"
  while IFS= read -r ref; do
    n=$(git rev-list --count "$ref" --not "${seeds[@]}" "${heads[@]}")
    if [ "$n" != 0 ]; then echo "branch ${ref#refs/heads/}: $n commit(s)"; fi
  done < "$tmp/branches"
  while IFS= read -r -d '' p; do echo "a git repository of its own: $p"; done < "$tmp/nested"
}
emu_diff() {
  local s id wt h rest
  seeds=() heads=()
  while IFS= read -r s; do
    if s=$(git rev-parse -q --verify "$s^{commit}"); then seeds+=("$s"); fi
  done < <(emu_seeds)
  if [ ${#seeds[@]} = 0 ]; then return 4; fi
  mkdir "$tmp/objects"
  export GIT_ALTERNATE_OBJECT_DIRECTORIES="$root/.git/objects" GIT_OBJECT_DIRECTORY="$tmp/objects"
  emu_worktrees "$root" "${root%/*}" > "$tmp/worktrees"
  : > "$tmp/nested"
  if h=$(git rev-parse -q --verify HEAD); then heads+=("$h"); fi
  (emu_show "") || return
  while IFS=$'\t' read -r id wt; do
    if [ -z "$wt" ] || [ ! -d "$wt" ]; then continue; fi
    if h=$(GIT_DIR="$root/.git/worktrees/$id" git rev-parse -q --verify HEAD); then heads+=("$h"); fi
    (cd "$wt" && export GIT_DIR="$root/.git/worktrees/$id" GIT_WORK_TREE="$wt" && emu_show "$wt") || return
  done < "$tmp/worktrees"
  rest=$(emu_unshown)
  if [ -n "$rest" ]; then printf '\n== not shown\n%s\n' "$rest"; fi
}
set -m
(
  set +e
  { emu_diff; echo $? > "$tmp/rc"; } | head -c "$limit"
) &
job=$!
(sleep "$secs"; : > "$tmp/late"; kill -KILL -- "-$job") </dev/null >/dev/null 2>&1 &
timer=$!
disown "$timer" # bash reports the end of a job it knows on stderr
set +m
wait "$job" 2>/dev/null || :
if [ -e "$tmp/late" ]; then exit 5; fi
[ -s "$tmp/rc" ] || exit 0 # head ended it at the size limit
rc=$(cat "$tmp/rc")
if [ "$rc" = 141 ]; then exit 0; fi
exit "$rc"
`
