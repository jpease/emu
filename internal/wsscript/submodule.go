package wsscript

// SubmoduleFuncs set up the submodules a seed carries (#471, DECISIONS D-732). They run under the macOS guest's bash
// 3.2 and with set -u.
//
// The commit of each submodule, with its history, is in the object store of the clone: it came in the clone's own
// bundle (repo.MakeBundle). A submodule gets the git directory git would give it, .git/modules/<name>, whose object
// store borrows the clone's. Its paths are relative, since the workspace is mounted elsewhere for the status probe. It
// has no remote. .git/modules/<name>/emu-seeded lists the commits the host sent. The file is in the agent's reach, like
// emu-host-tags: an edit only hides the agent's own work from its owner.
//
// emu_submodules gives each submodule that commit $1 records, and whose commit the store holds, its git directory, in
// the clone at the current directory. File $2 lists the commits whose parents the host lacked. With $3 it checks them
// out too: an empty or missing directory is filled, and one that holds an untouched seeded submodule moves to the
// recorded commit. Any other directory is left alone. The files are made read-only: a change to them stays behind.
//
// emu_untouched_submodule succeeds when the work tree $1 is a seeded submodule with nothing of the session's in it: no
// change, no untracked file the excludes do not name, and no commit the host did not send.
//
// emu_keep_packs keeps git gc from pruning the submodules' commits, which no ref of the clone reaches: it marks the
// packs that are not in the list $1 (file names between spaces).
//
// emu_bundled_submodules is all of it for bundle $1, once the clone fetched it. $2 is emu_keep_packs' list. The
// submodules of HEAD are checked out with $3, and those of the commits $4... only get their git directories. A failure is
// a warning, since the rest of the clone is in by then.
const SubmoduleFuncs = `
emu_ups() { printf '%s' "$1" | sed 's,[^/]*/,../,g; s,[^/]*$,../,'; }
emu_untouched_submodule() (
  unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES
  export GIT_OPTIONAL_LOCKS=0
  [ -f "$1/.git" ] && cd "$1" && d=$(git rev-parse --absolute-git-dir) && [ -s "$d/emu-seeded" ] || exit 1
  t=$(git -c core.fsmonitor=false status --porcelain --untracked-files=normal) && [ -z "$t" ] || exit 1
  t=$({ echo HEAD; sed 's/^/^/' "$d/emu-seeded"; } | git rev-list -n 1 --all --stdin) && [ -z "$t" ]
)
emu_submodule_name() {
  local e
  git config -z --blob "$1:.gitmodules" --get-regexp '^submodule\..*\.path$' 2>/dev/null |
    while IFS= read -r -d '' e; do
      if [ "${e#*$'\n'}" = "$2" ]; then e=${e%%$'\n'*}; e=${e#submodule.}; printf '%s' "${e%.path}"; break; fi
    done
}
emu_submodules() {
  local e p o n d up
  while IFS= read -r -d '' e; do
    case $e in "160000 "*) ;; *) continue ;; esac
    p=${e#*$'\t'} o=${e%%$'\t'*} o=${o##* }
    git cat-file -e "$o^{commit}" 2>/dev/null || continue
    n=$(emu_submodule_name "$1" "$p")
    case /$n/$p/ in *//*|*/./*|*/../*|*$'\n'*) continue ;; esac
    d=.git/modules/$n up=$(emu_ups "$n")
    if [ ! -e "$d" ]; then
      git init -q --bare --template= --object-format="$(git rev-parse --show-object-format)" "$d" &&
        git config -f "$d/config" core.bare false || return 1
      git config -f "$d/config" user.name "$(git config user.name || echo agent)"
      git config -f "$d/config" user.email "$(git config user.email || echo agent@localhost)"
      git config -f "$d/config" commit.gpgsign false
      mkdir -p "$d/objects/info"
      printf '../../%sobjects\n' "$up" > "$d/objects/info/alternates"
      : > "$d/emu-seeded"
    fi
    [ -f "$d/emu-seeded" ] || continue
    if [ -s "$2" ]; then cat "$2" >> "$d/shallow"; LC_ALL=C sort -u -o "$d/shallow" "$d/shallow"; fi
    echo "$o" >> "$d/emu-seeded"
    LC_ALL=C sort -u -o "$d/emu-seeded" "$d/emu-seeded"
    git --git-dir="$d" --work-tree=. -c core.hooksPath=/dev/null update-ref "refs/host/$o" "$o" && git config "submodule.$n.active" true || return 1
    if [ -z "$3" ] || [ -L "$p" ]; then continue; fi
    if [ -e "$p/.git" ]; then
      emu_untouched_submodule "$p" || continue
    else
      mkdir -p "$p" && [ -z "$(ls -A "$p")" ] || continue
      git config -f "$d/config" core.worktree "../../$up$p" || return 1
      printf 'gitdir: %s.git/modules/%s\n' "$(emu_ups "$p")" "$n" > "$p/.git"
    fi
    git -C "$p" -c core.hooksPath=/dev/null update-ref --no-deref HEAD "$o" &&
      git -C "$p" -c core.hooksPath=/dev/null -c core.fsmonitor=false reset -q --hard || return 1
    find "$p" -type f ! -path "$p/.git" -exec chmod a-w {} +
  done < <(git ls-tree -r -z --full-tree "$1")
}
emu_keep_packs() {
  local k
  for k in .git/objects/pack/pack-*.pack; do
    case "$1" in *" ${k##*/} "*) ;; *) if [ -e "$k" ]; then : > "${k%.pack}.keep"; fi ;; esac
  done
}
emu_bundled_submodules() {
  local heads shallow rev worktree
  heads=$(mktemp) && shallow=$(mktemp) && git bundle list-heads "$1" > "$heads"
  if grep -q ' refs/emu/submodule/' "$heads"; then
    emu_keep_packs "$2"
    sed -n 's,^\([0-9a-f]*\) refs/emu/shallow/.*,\1,p' "$heads" > "$shallow"
    worktree=$3
    shift 3
    for rev in "$@"; do
      [ -n "$rev" ] || continue
      emu_submodules "$rev" "$shallow" "" || echo "emu: warning: a submodule could not be set up" >&2
    done
    if [ -n "$worktree" ]; then
      emu_submodules HEAD "$shallow" 1 || echo "emu: warning: a submodule could not be set up" >&2
    fi
  fi
  rm -f "$heads" "$shallow"
}
`
