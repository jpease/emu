package wsscript

// HomeSeedScript refreshes the policy's home_seed (#85) in the session's HOME, $1, at every session start. It reads
// /in/home.new (the paths to write, one per line), /in/home.prev (the host's record of what the last refresh placed)
// and /in/home.tar (the new copies, named by their path in HOME). Every recorded path is deleted first, so an edit
// made in a session never survives it, then each new copy is moved in and its path printed on stdout: the host
// records exactly the printed paths it asked for. Nothing is written through a symlink the session made: a symlink
// or a file in the way of a destination's parent, and a symlink at the destination, is removed and replaced (a
// failed removal fails the script). So is a file holding nothing but the guide block the image's entrypoint writes
// (point_to_guide, image/emu-entrypoint.sh), which every HOME has after its first container session. Any other regular
// file or directory the record does not name (one the tool wrote itself) is left as it is and named on stderr, and not
// printed, so the host refuses the session start. A recorded path below a symlink or a non-directory is not deleted.
// The directories above a recorded path that its deletion leaves empty go too, so that a path that was a directory can
// be placed as a file.
const HomeSeedScript = `
set -e
cd -- "$1"
` + removeFunc + `
new=()
prev=()
while IFS= read -r p; do new+=("$p"); done < /in/home.new
while IFS= read -r p; do prev+=("$p"); done < /in/home.prev
for p in "${new[@]}" "${prev[@]}"; do
  case "$p" in ''|/*|.|..|./*|../*|*/.|*/..|*/./*|*/../*) echo "emu: error: bad home_seed path: $p" >&2; exit 2 ;; esac
done
blocked() {
  local d
  d=$(dirname -- "$1")
  while [ "$d" != . ]; do
    if [ -L "$d" ] || { [ -e "$d" ] && [ ! -d "$d" ]; }; then return 0; fi
    d=$(dirname -- "$d")
  done
  return 1
}
# Every ancestor of $1 becomes a real directory: a symlink or a file in the way is removed, never followed.
mkparents() {
  local d anc=()
  d=$(dirname -- "$1")
  while [ "$d" != . ]; do anc=("$d" ${anc[@]+"${anc[@]}"}); d=$(dirname -- "$d"); done
  for d in ${anc[@]+"${anc[@]}"}; do
    if [ -L "$d" ] || { [ -e "$d" ] && [ ! -d "$d" ]; }; then rm -f -- "$d"; fi
    if [ ! -d "$d" ]; then mkdir -- "$d"; fi
    if [ ! -w "$d" ]; then chmod u+rwx "./$d"; fi
  done
}
guide_only() {
  [ -f "$1" ] && awk '
    $0 == "<!-- emu:begin -->" { skip = 1; seen = 1; next }
    skip { if ($0 == "<!-- emu:end -->") skip = 0; next }
    NF { own = 1 }
    END { exit !(seen && !skip && !own) }' < "$1"
}
for p in "${prev[@]}"; do
  if blocked "$p"; then continue; fi
  emu_rm "$p"
done
# The empty directories above each deleted path, deepest first.
for p in "${prev[@]}"; do
  if blocked "$p"; then continue; fi
  d=$(dirname -- "$p")
  while [ "$d" != . ]; do
    if [ -d "$d" ]; then
      if [ -n "$(ls -A -- "$d" 2>/dev/null || echo unreadable)" ]; then break; fi
      emu_rm "$d"
    fi
    d=$(dirname -- "$d")
  done
done
if [ ${#new[@]} -eq 0 ]; then exit 0; fi
stage=$(mktemp -d ./.emu-seed.XXXXXX)
trap 'emu_rm "$stage"' EXIT
tar -xf /in/home.tar -C "$stage" --no-same-owner
for p in "${new[@]}"; do
  mkparents "$p"
  if [ -L "$p" ] || guide_only "$p"; then rm -f -- "$p"; fi
  if [ -e "$p" ]; then
    echo "emu: note: home_seed: ~/$p is already in HOME and emu did not put it there; left as it is (remove it to seed it)" >&2
    continue
  fi
  mv -- "$stage/$p" "$p"
  printf '%s\n' "$p"
done
`
