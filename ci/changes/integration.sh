#!/usr/bin/env bash
# Print integration=false when every file this run changes is documentation, else integration=true (linux.yml's
# `changes` job, which says what documentation is). Anything it cannot tell prints true. Reads EVENT, BEFORE, FORCED,
# REPO and GH_TOKEN, in a checkout with full history.
set -euo pipefail

run() {
  echo "running integration: $1" >&2
  echo "integration=true"
  exit 0
}

case "${EVENT:-}" in
  pull_request)
    # The checkout is the pull request's merge commit; its first parent is the base.
    git rev-parse -q --verify 'HEAD^2' >/dev/null || run "HEAD is not a merge commit"
    base='HEAD^1'
    ;;
  push)
    # All zeros for a new branch.
    base="${BEFORE:-}"
    [[ $base == *[!0]* ]] || run "no previous commit"
    [[ ${FORCED:-} == false ]] || run "forced push"
    # A push cancels the run before it, so what that run had to test is tested here unless it passed.
    passed="$(gh api "repos/$REPO/actions/workflows/linux.yml/runs?head_sha=$base&event=push&status=success" | jq -r .total_count)" ||
      run "cannot read the previous run"
    [[ $passed =~ ^[1-9][0-9]*$ ]] || run "no passing run of $base"
    ;;
  *) run "event '${EVENT:-}'" ;;
esac

# Without rename detection a renamed file is listed under both names. git quotes unusual paths, which then match nothing.
files="$(git diff --no-renames --name-only "$base" HEAD --)" || run "cannot list the changes since $base"
[[ -n $files ]] || run "no changed files"
while IFS= read -r f; do
  case "$f" in
    DECISIONS.md | README.md | CHANGELOG.md | CONTRIBUTING.md | SECURITY.md | CODE_OF_CONDUCT.md) ;;
    docs/*.md) ;;
    *) run "$f is not documentation" ;;
  esac
done <<<"$files"
echo "skipping integration: only documentation changed" >&2
echo "integration=false"
