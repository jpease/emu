package wsscript

// TranscriptsScript writes the agent CLIs' transcripts to stdout as a tar: the files below, or at, each HOME-relative
// path ($1...: transcripts.Paths) of the HOME volume mounted at /h. No symlink is followed: one met on the way to a
// path is archived as the link it is, as are those below it, and the host leaves links out and says so. Of
// .gemini/tmp, which also holds downloads, only the chats and logs.json go. The host decides again what is a transcript.
const TranscriptsScript = `
set -euo pipefail
cd /h
found=()
for root; do
  p=.
  IFS=/ read -ra parts <<< "$root"
  for part in "${parts[@]}"; do
    p=$p/$part
    if [ -L "$p" ]; then break; fi
  done
  if [ -L "$p" ] || [ -e "$p" ]; then found+=("$p"); fi
done
[ ${#found[@]} -gt 0 ] || exec tar -cf - -T /dev/null
find -P "${found[@]}" \( -type l -o -type f ! -empty \) \
  \( ! -path './.gemini/tmp/*' -o -path './.gemini/tmp/*/chats/*' -o -path './.gemini/tmp/*/logs.json' \) -print0 |
  tar --null --no-recursion --hard-dereference -T - -cf -
`
