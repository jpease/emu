package wsscript

// HomeWatchScript lists the tool-config files in HOME ($1) for the host's manifest (internal/homewatch), at every
// container session start: for each file or symlink under the watched paths ($2...; directories at most 3 levels
// deep, at most 500 entries each: homewatch.MaxEntries) one NUL-terminated record, kind TAB digest TAB size TAB
// path, path relative to HOME.
// kind is f (digest: sha256 of the content, "-" above 1 MiB) or l (digest: sha256 of the link's target and a
// newline). A path holding more entries prints the first 500 and then the record t TAB - TAB entries found TAB path,
// so the host can say the manifest was cut. Nothing is followed or written; a missing path prints nothing.
const HomeWatchScript = `
cd -- "$1" || exit 0
shift
for root; do
  n=0
  while IFS= read -r -d '' p; do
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
  done < <(find "$root" -maxdepth 3 \( -type f -o -type l \) -print0 2>/dev/null)
  if [ "$n" -gt 500 ]; then
    printf 't\t-\t%s\t%s\0' "$n" "$root"
  fi
done
`
