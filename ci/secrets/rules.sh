#!/usr/bin/env bash
# Write internal/importer/gitleaks.toml, the secret rules of emu's scans and of ci/secrets/scan.sh: gitleaks' default
# rules at the version scan.sh pins, without the paths they exempt and with the value exemptions below.
# With --check, fail when the file differs from that. Needs the network. After a gitleaks bump, change sha256 to the new
# version's config/gitleaks.toml, run this and review the diff.
set -euo pipefail

sha256=e163e53b9e7e8a8511e77271e2b323ed057759542a6d988258afe3a1fa329caf
rules=internal/importer/gitleaks.toml

fail() {
  echo "secret rules: $1" >&2
  exit 1
}

case "$#:${1-}" in
  0: | 1:--check) ;;
  *) fail "usage: ci/secrets/rules.sh [--check]" ;;
esac

cd "$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
version="$(sed -n 's/^version=\([0-9.]*\).*/\1/p' ci/secrets/scan.sh)"
[ -n "$version" ] || fail "ci/secrets/scan.sh names no gitleaks version"

up="$(mktemp)"
license="$(mktemp)"
new="$(mktemp)"
trap 'rm -f "$up" "$license" "$new"' EXIT
fetch() {
  curl -q --fail --silent --show-error --location --proto =https --max-time 60 -o "$2" \
    "https://raw.githubusercontent.com/gitleaks/gitleaks/v$version/$1" || fail "cannot download gitleaks $version's $1"
}
fetch config/gitleaks.toml "$up"
fetch LICENSE "$license"
found="$(shasum -a 256 "$up")"
[ "${found%% *}" = "$sha256" ] || fail "gitleaks $version's config/gitleaks.toml has the SHA-256 ${found%% *}, want $sha256"

# The exemptions are allowlists of their rules: gitleaks drops the targetRules of a file that another one extends, as
# .gitleaks.toml does this one.
go_sum="$(
  cat <<'TOML'
# Added by emu: a go.sum line, which holds the public hash of a module version.
[[rules.allowlists]]
regexTarget = "line"
regexes = [
    '''^\s*[\w.~/-]+ v[0-9][\w.+-]*(?:/go\.mod)? h1:[A-Za-z0-9+/]{43}=\s*$''',
]
TOML
)"
own_regex="$(
  cat <<'TOML'
# Added by emu: the regex above, in this file.
[[rules.allowlists]]
regexTarget = "line"
regexes = [
    '''^\s*regex = \x27{3}bedrock[-]api-key-YmVkcm9jay5hbWF6b25hd3MuY29t\x27{3}\s*$''',
]
TOML
)"

{
  echo "# The default rules of gitleaks $version (https://github.com/gitleaks/gitleaks, config/gitleaks.toml), changed by emu:"
  echo "# no path is exempt, and the marked value exemptions are added. Written by ci/secrets/rules.sh; do not edit."
  echo "#"
  sed -e 's/^/# /' -e 's/ *$//' "$license"
  echo
  # An allowlist that names paths is dropped, except that the global one, which also passes values, loses its paths only.
  go_sum="$go_sum" own_regex="$own_regex" awk '
    function flush() {
      if (!(paths && rule)) printf "%s", block
      block = ""; paths = 0; rule = 0
    }
    function add() {
      if (id == "generic-api-key") print ENVIRON["go_sum"] "\n"
      if (id == "aws-amazon-bedrock-api-key-short-lived") print ENVIRON["own_regex"] "\n"
      id = ""
    }
    /^# TODO: change to \[\[allowlists\]\]$/ { next }
    /^\[/ { flush() }
    /^\[\[rules\]\]$/ { add() }
    /^id = "/ { split($0, q, "\""); id = q[2] }
    /^\[allowlist\]$/ { $0 = "[[allowlists]]"; global = 1 }
    /^\[\[rules/ { global = 0 }
    /^\[\[rules\.allowlists\]\]$/ { rule = 1 }
    /^$/ && rule { flush() }
    /^paths = \[$/ { paths = 1; skip = 1 }
    !(skip && global) { block = block $0 "\n" }
    /^\]$/ { skip = 0 }
    END { flush(); add() }
  ' "$up"
} >"$new"
if grep -Eq '^[[:space:]]*paths[[:space:]]*=' "$new"; then
  fail "a path exemption is left; gitleaks $version writes its allowlists in another form"
fi
[ "$(grep -c '^# Added by emu: ' "$new")" = 2 ] || fail "gitleaks $version lacks a rule that emu adds an exemption to"

if [ "${1-}" = --check ]; then
  diff -u "$rules" "$new" || fail "$rules is not what ci/secrets/rules.sh writes for gitleaks $version"
  echo "secret rules: $rules matches gitleaks $version"
else
  cat "$new" >"$rules"
fi
