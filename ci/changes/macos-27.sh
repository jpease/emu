#!/usr/bin/env bash
# Print macos_27=false when no file this pull request changes can behave differently under the macOS 27 SDK, else
# macos_27=true (macos.yml's `changes` job, which names the paths). Anything it cannot tell prints true. Reads EVENT, in
# a checkout that holds the merge commit's parents.
set -euo pipefail

run() {
  echo "running macos-27: $1" >&2
  echo "macos_27=true"
  exit 0
}

[[ ${EVENT:-} == pull_request ]] || run "event '${EVENT:-}'"
# The checkout is the pull request's merge commit; its first parent is the base.
git rev-parse -q --verify 'HEAD^2' >/dev/null || run "HEAD is not a merge commit"

# Without rename detection a renamed file is listed under both names. git quotes unusual paths.
files="$(git diff --no-renames --name-only 'HEAD^1' HEAD --)" || run "cannot list the changes"
[[ -n $files ]] || run "no changed files"
while IFS= read -r f; do
  case "$f" in
    vm/* | internal/driver/vm/* | justfile | .github/workflows/*) run "$f changed" ;;
    \"*) run "$f has an unusual name" ;;
  esac
done <<<"$files"
echo "skipping macos-27: no change can behave differently under the macOS 27 SDK" >&2
echo "macos_27=false"
