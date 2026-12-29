package wsscript

// WatchTarScript writes a tar of the watched paths ($2...) of a tree ($1: HOME or the clone) in a VM route's guest to
// stdout, for the host's manifest (homewatch.FromTar): members are named ./PATH as home.tar names them, and a linked
// directory above a watched path is a member itself. Names match in any letter case, since the macOS guest's volume
// folds it, and the host's reading decides. No watched path is over three names deep. It runs with the tools of both
// guests (Bash 3.2, BSD and GNU find and tar). Nothing is followed or written.
const WatchTarScript = `
set -e -o pipefail
cd -- "$1"
shift
m=()
for p; do
  m+=(-o -ipath "./$p")
  while [[ $p == */* ]]; do
    p=${p%/*}
    m+=(-o -ipath "./$p" -type l)
  done
done
{ /usr/bin/find . -maxdepth 3 \( -path ./Library -o -path ./work -o -path ./.emu \) -prune -o \( "${m[@]:1}" \) -print0 2>/dev/null || :; } |
  COPYFILE_DISABLE=1 /usr/bin/tar --no-xattrs --null -T - -cf -
`

// WatchScript lists the watched files of a tree ($1: HOME or the clone) for the host's manifest (internal/homewatch), at
// every container session start: for each file or symlink under the watched paths ($2...; directories at most 8 levels deep:
// homewatch.MaxDepth; at most 500 entries each: homewatch.MaxEntries) one NUL-terminated record, kind TAB digest TAB
// size TAB path, path relative to $1. kind is f (digest: sha256 of the content, "-" above 1 MiB) or l (digest: sha256
// of the link's target and a newline). A watched path below a linked directory prints the l record of the outermost
// such directory instead. Entries come shallowest first, then by name bytes. A path holding more entries prints the
// first 500 and then the record t TAB - TAB entries found TAB path, so the host can say the manifest was cut. A path
// holding a directory 8 levels down, whose content is not listed, also prints d TAB - TAB 0 TAB path. A path find
// cannot list, in part or whole, also prints u TAB - TAB 0 TAB path. Nothing is followed or written, no mode is
// changed; a missing path prints nothing, and a $1 it cannot enter fails the script.
const WatchScript = `
cd -- "$1" || exit 1
shift
for root; do
  up=$root
  link=
  shut=
  while [[ $up == */* ]]; do
    up=${up%/*}
    [ -L "$up" ] && link=$up
    [ -d "$up" ] && [ ! -x "$up" ] && shut=$up
  done
  if [ -n "$link" ]; then
    printf 'l\t%s\t0\t%s\0' "$(readlink -- "$link" | sha256sum | cut -d' ' -f1)" "$link"
    continue
  fi
  if [ -n "$shut" ]; then
    printf 'u\t-\t0\t%s\0' "$shut"
    continue
  fi
  [ -e "$root" ] || [ -L "$root" ] || continue
  last=0
  [ -d "$root" ] && [ ! -L "$root" ] && last=8
  n=0
  unlisted=
  while IFS= read -r -d '' p; do
    if [ -z "$p" ]; then
      unlisted=1
      continue
    fi
    n=$((n + 1))
    [ "$n" -gt 500 ] && continue
    if [ -L "$p" ]; then
      printf 'l\t%s\t0\t%s\0' "$(readlink -- "$p" | sha256sum | cut -d' ' -f1)" "$p"
    elif [ -f "$p" ]; then
      s=$(stat -c %s -- "$p")
      d=-
      [ "$s" -le 1048576 ] && d=$(sha256sum < "$p" | cut -d' ' -f1)
      printf 'f\t%s\t%s\t%s\0' "$d" "$s" "$p"
    fi
  done < <(for ((depth = 0; depth <= last; depth++)); do
    find "$root" -mindepth "$depth" -maxdepth "$depth" \( -type f -o -type l \) -print0 2>/dev/null | LC_ALL=C sort -z
    [ "${PIPESTATUS[0]}" -eq 0 ] || printf '\0'
  done)
  if [ -n "$unlisted" ]; then
    printf 'u\t-\t0\t%s\0' "$root"
  fi
  if [ "$n" -gt 500 ]; then
    printf 't\t-\t%s\t%s\0' "$n" "$root"
  fi
  if [ "$last" -eq 8 ] && [ -n "$(find "$root" -mindepth 8 -maxdepth 8 -type d -print -quit 2>/dev/null)" ]; then
    printf 'd\t-\t0\t%s\0' "$root"
  fi
done
`
