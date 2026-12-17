#!/usr/bin/env bash
# Prints the CHANGELOG.md section of a release, without its heading, for `gh release create --notes-file`.
# Usage: scripts/release-notes.sh TAG [CHANGELOG]
# TAG is v0.5.0 or 0.5.0; CHANGELOG defaults to CHANGELOG.md at the repo root.
# Exits 1 with a message when the file or the section is missing or has no text, so a tag cannot ship without notes.
set -u

if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
  echo "usage: release-notes.sh TAG [CHANGELOG]" >&2
  exit 2
fi

version=${1#v}
changelog=${2:-$(dirname "$0")/../CHANGELOG.md}

if [ ! -f "$changelog" ]; then
  echo "release-notes: $changelog does not exist" >&2
  exit 1
fi

# The section runs from its "## [VERSION]" heading to the next "## [" heading or the link definitions at the bottom.
notes=$(awk -v version="$version" '
  index($0, "## [" version "]") == 1 { inside = 1; next }
  inside && (index($0, "## [") == 1 || $0 ~ /^\[[^]]*\]: /) { exit }
  inside && $0 ~ /^[[:space:]]*$/ { blanks++; next }
  inside { if (printed) for (; blanks > 0; blanks--) print ""; blanks = 0; printed = 1; print }
' "$changelog")

if [ -z "$notes" ]; then
  echo "release-notes: $changelog has no \"## [$version]\" section with text; add the release's notes before tagging v$version" >&2
  exit 1
fi

printf '%s\n' "$notes"
