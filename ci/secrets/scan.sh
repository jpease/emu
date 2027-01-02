#!/usr/bin/env bash
# Scan this checkout's whole history for secrets with gitleaks and .gitleaks.toml (.github/workflows/secrets.yml; run
# it locally as ci/secrets/scan.sh). gitleaks:allow comments are ignored: only .gitleaks.toml exempts a finding.
# Anything that would leave part of the history unscanned fails. Findings are printed with the secret redacted.
set -euo pipefail

version=8.30.1 # the workflow installs this one; image/Dockerfile's GITLEAKS_VERSION

fail() {
  echo "secret scan: $1" >&2
  exit 1
}

cd "$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"

command -v gitleaks >/dev/null || fail "gitleaks $version is not installed"
found="$(gitleaks version)"
[ "$found" = "$version" ] || fail "gitleaks is $found, want $version"
[ "$(git rev-parse --is-shallow-repository)" = false ] || fail "the checkout is shallow; fetch the whole history"
# gitleaks reads it from the scanned directory and the working directory, which are both the root here.
if [ -e .gitleaksignore ]; then
  fail ".gitleaksignore is not allowed; exempt a false positive in .gitleaks.toml"
fi

# gitleaks cannot read a file name that ends in a backslash: it passes over the file, and reports no error.
names="$(mktemp)"
trap 'rm -f "$names"' EXIT
git log --all --full-history --diff-merges=first-parent --no-renames --diff-filter=d --name-only -z --format= >"$names"
if grep -z '\\$' "$names" >/dev/null; then
  fail "a file name ends in a backslash, which gitleaks cannot read"
fi

# The log options add what a plain `git log -p` leaves out: changes made in merge commits, and files that .gitattributes
# or a diff driver would show as binary or rewritten. gitleaks passes over the file --config names, by comparing the
# paths as written, so an absolute path keeps .gitleaks.toml itself in the scan.
status=0
out="$(gitleaks git --config "$PWD/.gitleaks.toml" --ignore-gitleaks-allow --redact --verbose --no-banner --no-color \
  --log-opts="--all --full-history --diff-merges=first-parent --text --no-textconv --no-ext-diff" . 2>&1)" || status=$?
printf '%s\n' "$out"
[ "$status" -eq 0 ] || fail "gitleaks found a secret or could not finish (exit $status)"
if grep -q ' ERR ' <<<"$out"; then
  fail "gitleaks reported an error"
fi
grep -Eq ' INF [1-9][0-9]* commits scanned' <<<"$out" || fail "no commits were scanned"
