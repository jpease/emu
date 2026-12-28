#!/usr/bin/env bash
# Captures one plain request from each pinned CLI and rewrites the fixtures in internal/keyproxy/testdata (see its
# README.md). Needs Docker, the session image (emu:latest, any pins: only its OS and Node are used), python3 and the
# network once, for `npm ci`. The CLIs run in a --network none container; both containers are capped.
#   internal/keyproxy/testdata/capture/run.sh            rewrite the fixtures
#   OUT=/some/dir internal/keyproxy/testdata/capture/run.sh   write them there instead
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../../.." && pwd)"
out="${OUT:-$here/..}"
image="${EMU_IMAGE:-emu:latest}"
vol="emu-cli-capture-$$"
work="$(mktemp -d)"
trap 'docker volume rm -f "$vol" >/dev/null 2>&1 || true; rm -rf "$work"' EXIT
chmod 777 "$work"
cp "$here/capture.py" "$work/"
docker volume create "$vol" >/dev/null

# Install the CLIs from image/clis' lock the way the image does.
timeout 900 docker run --rm --cpus 2 --memory 4g -u root --entrypoint bash \
    -v "$repo/image/clis:/src:ro" -v "$vol:/opt/clis" "$image" -c '
    set -eu; cd /opt/clis; cp /src/package.json /src/package-lock.json .
    npm ci --omit=dev --ignore-scripts --no-audit --no-fund
    npm rebuild @anthropic-ai/claude-code
    ./node_modules/.bin/claude --version; ./node_modules/.bin/codex --version; ./node_modules/.bin/gemini --version'

# Run each CLI once against a local listener, with no network.
timeout 600 docker run --rm --network none --cpus 1 --memory 2g --entrypoint python3 \
    -v "$work:/out" -v "$vol:/opt/clis:ro" "$image" /out/capture.py /out /opt/clis/node_modules/.bin

mkdir -p "$out"
python3 "$here/trim.py" "$work/raw-claude.json" anthropic oauth first >"$out/claude.json"
python3 "$here/trim.py" "$work/raw-codex.json" openai - last >"$out/codex.json"
python3 "$here/trim.py" "$work/raw-codex-login.json" chatgpt - last >"$out/codex-login.json"
python3 "$here/trim.py" "$work/raw-gemini.json" gemini - last >"$out/gemini.json"
python3 "$here/trim.py" "$work/raw-gemini.json" gemini - first >"$out/gemini-router.json"
echo "wrote claude.json codex.json codex-login.json gemini.json gemini-router.json to $out"
