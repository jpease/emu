#!/usr/bin/env bash
# Builds the runner image and launches one capped self-hosted runner container for this repo, or removes it.
#   ci/linux-runner/register.sh            build and (re)launch
#   ci/linux-runner/register.sh --remove   deregister and delete the container
# Needs Docker and `gh` authenticated with admin on the repo (it mints the registration and removal tokens).
# Caps: RUNNER_CPUS (default 2) and RUNNER_MEMORY (default 4g). Only for a private repo: a self-hosted runner on a
# public repo runs a fork's pull request code on this machine. No workflow targets it (#335); never point a
# pull_request workflow at it.
set -euo pipefail

dir="$(cd "$(dirname "$0")" && pwd)"
name=emu-linux-runner
image=emu-linux-runner:latest
arch=arm64
repo="$(gh repo view --json nameWithOwner -q .nameWithOwner)"

if [[ "${1:-}" == "--remove" ]]; then
    if [[ "$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null)" == true ]]; then
        token="$(gh api -X POST "repos/${repo}/actions/runners/remove-token" -q .token)"
        docker exec "$name" ./config.sh remove --token "$token"
    fi
    docker rm -f "$name" >/dev/null 2>&1 || true
    echo "removed; verify at https://github.com/${repo}/settings/actions/runners"
    exit 0
fi

if [[ "$(gh repo view --json isPrivate -q .isPrivate)" != true ]]; then
    echo "error: ${repo} is public; a self-hosted runner there would run a fork's pull request code on this machine" >&2
    exit 1
fi

release="$(gh api repos/actions/runner/releases/latest)"
version="$(jq -r .tag_name <<<"$release" | sed 's/^v//')"
sha="$(jq -r .body <<<"$release" | sed -n "s/.*<!-- BEGIN SHA linux-${arch} -->\\([0-9a-f]\\{64\\}\\)<!-- END SHA linux-${arch} -->.*/\\1/p")"
[[ -n "$version" && -n "$sha" ]] || { echo "error: could not read the runner release and its SHA-256" >&2; exit 1; }

docker build -t "$image" --build-arg "RUNNER_VERSION=$version" --build-arg "RUNNER_SHA256=$sha" \
    --build-arg "RUNNER_ARCH=$arch" "$dir"
token="$(gh api -X POST "repos/${repo}/actions/runners/registration-token" -q .token)"
docker rm -f "$name" >/dev/null 2>&1 || true
docker run -d --name "$name" --restart unless-stopped \
    --cpus "${RUNNER_CPUS:-2}" --memory "${RUNNER_MEMORY:-4g}" \
    -e RUNNER_URL="https://github.com/${repo}" -e RUNNER_TOKEN="$token" -e RUNNER_NAME="$name" \
    -v emu-linux-runner-work:/actions-runner/_work \
    "$image" >/dev/null
echo "launched ${name}; logs: docker logs -f ${name}; runners: https://github.com/${repo}/settings/actions/runners"
