#!/usr/bin/env bash
# Registers the runner against the repo with a short-lived token, then runs it. A new container registers (--replace);
# a `docker restart` reuses the stored credentials. A stop unregisters the runner on a best-effort basis.
set -euo pipefail

: "${RUNNER_URL:?RUNNER_URL is required (https://github.com/OWNER/REPO)}"
: "${RUNNER_TOKEN:?RUNNER_TOKEN registration token is required}"
RUNNER_NAME="${RUNNER_NAME:-emu-linux-$(hostname)}"
RUNNER_LABELS="${RUNNER_LABELS:-self-hosted,linux,ARM64}"

graceful_stop() {
    ./config.sh remove --token "${RUNNER_TOKEN}" >/dev/null 2>&1 || true
    exit 0
}
trap graceful_stop INT TERM

if [[ ! -f .runner ]]; then
    ./config.sh --unattended --replace --url "${RUNNER_URL}" --token "${RUNNER_TOKEN}" \
        --name "${RUNNER_NAME}" --labels "${RUNNER_LABELS}" --work _work
fi

# In the background so the trap can fire.
./run.sh "$@" &
wait $!
