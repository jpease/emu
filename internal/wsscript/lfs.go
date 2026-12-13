package wsscript

// LFSOffURL is the lfs.url a clone emu sets up for Git LFS gets (#20, DECISIONS D-185): a loopback port nothing
// listens on, so git-lfs in a session or a verify run fails at once rather than fetch or push anywhere. The objects it
// reads are the ones the host copied in.
const LFSOffURL = "http://127.0.0.1:9/emu-lfs-off"

// LFSApply sets up Git LFS in the clone in the current directory from $LFS_TAR, a tar of LFS objects the host
// wrote (repo.WriteLFSTar), when it is set: the objects go into the clone's store, and a clone without the lfs filter
// gets git lfs install --local with --skip-smudge (local objects are smudged, a missing one stays its pointer and is
// never fetched) and --skip-repo (no hooks), lfs.url set to LFSOffURL and lfs.locksverify off. A clone that already
// has the filter keeps its settings. It sets lfs=1 when git-lfs is there; without git-lfs (an image or golden built
// before it) it says the files stay pointers. Bash 3.2 compatible, for the macOS guest.
const LFSApply = `
lfs=
if [ -n "${LFS_TAR:-}" ]; then
  if command -v git-lfs >/dev/null 2>&1; then
    lfsdir=$(git rev-parse --git-common-dir)/lfs/objects
    mkdir -p "$lfsdir"
    tar -xf "$LFS_TAR" -C "$lfsdir"
    if ! git config --get filter.lfs.process >/dev/null; then
      git config lfs.url ` + LFSOffURL + `
      git config lfs.locksverify false
      git lfs install --local --skip-repo --skip-smudge >/dev/null
    fi
    lfs=1
  else
    echo "emu: note: git-lfs is not installed here, so Git LFS files stay pointer text" >&2
  fi
fi
`

// LFSExportScript runs inside a network-less container with the workspace mounted read-only and writes to stdout a
// tar of the clone's Git LFS objects named on stdin, one sha256 per line: emu import asks for the objects the
// imported commits' new pointers name that the host lacks (D-185). Each entry is aa/bb/<oid>, as in the store; a line
// that is no sha256, or an object that is not a regular file there, is left out. The host checks every entry against
// its pointer, so nothing the script sends is trusted.
const LFSExportScript = `
set -eu -o pipefail
d=/work/repo/.git/lfs/objects
[ -d "$d" ] || exit 0
while IFS= read -r oid; do
  case $oid in ''|*[!0-9a-f]*) continue ;; esac
  [ ${#oid} -eq 64 ] || continue
  f=${oid:0:2}/${oid:2:2}/$oid
  if [ -f "$d/$f" ] && [ ! -L "$d/$f" ]; then printf '%s\n' "$f"; fi
done | tar -C "$d" --no-recursion -cf - -T -
`
