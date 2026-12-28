package wsscript

// The clone's .git/emu-host-tags lists every tag value the host sent, "<object> <refname>" one per line (#470,
// DECISIONS D-610). Seed writes it and sync adds to it. A tag in the clone at a value listed there is the host's, so
// sync may move it, and export and status leave it out. Any other tag is the agent's. The file is in the agent's reach,
// like the tags: an edit only decides which of its own tags the agent exports. Tag names reach the scripts only as
// data in git's output, which holds one ref per line because a ref name has no space or control character.

// hostTagsList prints the tags of the current repository as the record has them.
const hostTagsList = `git for-each-ref --format='%(objectname) %(refname)' refs/tags`

// ownTagsFunc is emu_own_tags, which prints the refname of each tag of the current repository that is not the host's,
// by the record in the git directory $1.
const ownTagsFunc = `
emu_own_tags() {
  local sent=$1/emu-host-tags
  [ -f "$sent" ] || sent=/dev/null
  ` + hostTagsList + ` |
    awk 'FILENAME == ARGV[1] { sent[$0]; next } !($0 in sent) { print $2 }' "$sent" -
}
`

// syncTags brings the tags of /in/sync.bundle into the clone in the current directory: new ones, and the ones whose
// value there is the host's. It names each tag it leaves because the agent made or moved it. A tag git cannot write
// (its name is a directory of another tag's) is a warning: the synced branch is in by then.
const syncTags = `
tags=$(mktemp -d)
trap 'rm -rf "$tags"' EXIT
sent=.git/emu-host-tags
[ -f "$sent" ] || : > "$sent"
git bundle list-heads /in/sync.bundle | awk '$2 ~ /^refs\/tags\//' > "$tags/host"
` + hostTagsList + ` > "$tags/now"
awk '
  FILENAME == ARGV[1] { sent[$0]; next }
  FILENAME == ARGV[2] { now[$2] = $1; next }
  !($2 in now) || ((now[$2] " " $2) in sent) { if (now[$2] != $1) print "+" $2 ":" $2; next }
  now[$2] != $1 {
    if (!kept++) print "emu: note: kept tags the session made or moved; the host has others of these names" > "/dev/stderr"
    print "  " substr($2, 11) > "/dev/stderr"
  }
' "$sent" "$tags/now" "$tags/host" > "$tags/refspecs"
if [ -s "$tags/refspecs" ]; then
  git -c core.hooksPath=/dev/null -c core.fsmonitor=false -c gc.auto=0 \
    fetch -q --no-tags --no-write-fetch-head --stdin /in/sync.bundle < "$tags/refspecs" ||
    echo "emu: warning: some of the host's tags were not updated" >&2
fi
LC_ALL=C sort -u -o "$sent" "$sent" "$tags/host"
`
