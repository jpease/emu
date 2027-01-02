# Development tasks. Install just: https://github.com/casey/just
set shell := ["bash", "-eu", "-o", "pipefail", "-c"]

# Machine-local recipes (git-ignored)
import? 'private.just'

# Scripts that run as root on the host or in the macOS VM guest; they stay Bash (system bash 3.2 compatible).
scripts := "vm/host/vm-pf vm/host/install.sh vm/host/guest/admin-setup.sh vm/host/guest/provision.sh vm/host/guest/agent.sh vm/host/guest/linux/build.sh vm/host/guest/linux/provision.sh vm/host/guest/linux/guest.sh image/emu-entrypoint.sh image/extensions/web-test/emu-pg scripts/preflight.sh ci/secrets/scan.sh ci/secrets/rules.sh"

# Signing identity for the macOS binaries. "-" (the default) signs ad hoc. The release workflow sets EMU_SIGN_IDENTITY to
# a Developer ID Application identity, which also gets the hardened runtime and a secure timestamp.
sign_id := env("EMU_SIGN_IDENTITY", "-")
sign_opts := if sign_id == "-" { "" } else { "--options runtime --timestamp" }

default:
    @just --list

# Check the tools, then build every binary (see bins).
build: preflight (bins justfile_directory())

# Build bin/emu, bin/emu-taskctl (the MCP front a lead agent's tool starts for emu host serve), bin/emu-vm,
# bin/emu-confirm (emu land's confirmation window) and bin/emu-precheck-<os>-<arch>, the import pre-check emu mounts
# into a session (#281): one static binary per session platform (linux containers on either architecture, the macOS VM
# guest), each bound to bin/emu by its SHA-256, which emu checks before it mounts one. So bin/emu is signed before the
# pre-checks are built: signing it later would change that hash.
# Refuses a CHECKOUT that contains a single quote (#230): bins puts the path inside single quotes in its -ldflags value,
# and go's -ldflags parser splits on them, so the build would fail. A dependency of bins, so it runs before any build.
check-checkout checkout:
    #!/usr/bin/env bash
    case {{quote(checkout)}} in
      *"'"*) echo "bins: the checkout path contains a single quote, which go's -ldflags parser cannot read; build from a checkout whose path has none (#230)" >&2; exit 1 ;;
    esac

# Build all the binaries without the tool check (the release workflow runs this). With CHECKOUT, the path of this
# source checkout, bin/emu records it (-ldflags -X, before it is signed and hashed into the pre-checks), so `emu doctor`
# can say when it is behind that checkout (D-550). `build` passes it; a bare `just bins`, which is what the release
# workflow runs, records none, so a release binary never names a CI runner's directory. A CHECKOUT with a single quote is
# refused first (check-checkout), so `build` fails there too.
bins checkout="": (check-checkout checkout) emu-vm emu-confirm (go-bins checkout)

# What `bins` builds without emu-vm and emu-confirm, which need Swift: all a Linux host needs, where `bin/emu install`
# then copies them into ~/.local/bin. The Linux release tarballs and the integration recipes of a Linux host use it.
# Build the Go binaries alone, on any host.
go-bins checkout="": (check-checkout checkout)
    checkout={{quote(checkout)}}; ld=""; [ -z "$checkout" ] || ld="-X 'github.com/jpease/emu/internal/cli.sourceCheckout=$checkout'"; go build -ldflags "$ld" -o bin/emu ./cmd/emu
    [ "{{sign_id}}" = "-" ] || codesign -f -s "{{sign_id}}" {{sign_opts}} bin/emu
    go build -o bin/emu-taskctl ./cmd/emu-taskctl
    sum="$({ sha256sum bin/emu 2>/dev/null || shasum -a 256 bin/emu; } | cut -d' ' -f1)"; for p in linux-arm64 linux-amd64 darwin-arm64; do CGO_ENABLED=0 GOOS="${p%-*}" GOARCH="${p#*-}" go build -ldflags "-X main.emu=$sum" -o "bin/emu-precheck-$p" ./cmd/emu-precheck; done
    [ "{{sign_id}}" = "-" ] || for f in emu-taskctl emu-precheck-darwin-arm64; do codesign -f -s "{{sign_id}}" {{sign_opts}} "bin/$f"; done

# Check go, just, Swift/Xcode, docker and ~/.local/bin on PATH, and say what is missing, before anything compiles.
# `build` (so `install`) runs it first.
preflight:
    scripts/preflight.sh

# Same check as preflight, under the name a new user looks for.
doctor: preflight

# Build bin/emu-vm (the VM tool in vm/), signed with the virtualization entitlement (ad hoc unless EMU_SIGN_IDENTITY is
# set). It is signed under a temporary name and renamed into place, so a running emu-vm keeps its binary.
emu-vm:
    swift build --package-path vm -c release
    mkdir -p bin
    cp "$(swift build --package-path vm -c release --show-bin-path)/emu-vm" bin/emu-vm.new
    codesign -f -s "{{sign_id}}" {{sign_opts}} -i emu-vm --entitlements vm/emu-vm.entitlements bin/emu-vm.new
    mv -f bin/emu-vm.new bin/emu-vm

# Build bin/emu-confirm (emu land's confirmation window, in vm/), signed under its own identifier (ad hoc unless
# EMU_SIGN_IDENTITY is set); it needs no entitlement. Signed under a temporary name and renamed into place, as emu-vm is.
emu-confirm:
    swift build --package-path vm -c release --product emu-confirm
    mkdir -p bin
    cp "$(swift build --package-path vm -c release --show-bin-path)/emu-confirm" bin/emu-confirm.new
    codesign -f -s "{{sign_id}}" {{sign_opts}} -i emu-confirm bin/emu-confirm.new
    mv -f bin/emu-confirm.new bin/emu-confirm

# Print bin/emu-vm's signature and entitlements; fails when it lacks com.apple.security.virtualization.
vm-check:
    codesign -dv bin/emu-vm
    codesign -d --entitlements - bin/emu-vm
    codesign -d --entitlements - --xml bin/emu-vm | grep -q com.apple.security.virtualization || { echo "bin/emu-vm lacks com.apple.security.virtualization" >&2; exit 1; }

# Build the Linux guest image offline from the pinned inputs (vm/host/guest/linux/build.sh, docs/design/vm-driver.md 10)
# in one privileged arm64 container capped at 2 CPUs and 4 GB, as the release workflow does on its runner. OUT gets
# disk.tar.xz, manifest, packages and assets; BASE, a local copy of the pinned Debian tarball, saves the download.
# Try the result with emu vm golden linux --file OUT/disk.tar.xz.
# Build the Linux guest image locally (one capped, privileged Docker container).
linux-image out base="":
    #!/usr/bin/env bash
    set -euo pipefail
    assets="$(go run ./ci/image-assets emu-linux)"
    mkdir -p {{quote(out)}}
    out="$(cd {{quote(out)}} && pwd)"
    args=(-v "$PWD:/src:ro" -v "$out:/out")
    base_arg=""
    if [ -n {{quote(base)}} ]; then
      args+=(-v "$(cd "$(dirname {{quote(base)}})" && pwd)/$(basename {{quote(base)}}):/base.tar.xz:ro")
      base_arg=/base.tar.xz
    fi
    docker run --rm --name emu-linux-image --privileged --cpus 2 --memory 4g "${args[@]}" \
      debian:trixie@sha256:3cda3ca472ce45507a5109c6a3907093e24d9ae67d55954c9a07a45665dafba2 bash -c \
      'apt-get -qq update && DEBIAN_FRONTEND=noninteractive apt-get -qq install -y --no-install-recommends ca-certificates curl gpg fdisk mount e2fsprogs util-linux xz-utils >/dev/null && /src/vm/host/guest/linux/build.sh /out "$0" $1' "$assets" "$base_arg"

# Unit tests of emu-vm's argument parsing, stop logic and locks, and of emu-confirm's document checks and wording; they
# boot no VM and open no window.
vm-test:
    swift test --package-path vm

# vm-test when Swift is installed (part of `check`); says so when it is not.
vm-test-if-swift:
    #!/usr/bin/env sh
    if command -v swift >/dev/null 2>&1; then
        exec swift test --package-path vm
    fi
    echo "swift is not installed; skipping vm-test."

# Copies, not symlinks: launchd runs the reaper from ~/.local/bin, so it never executes from the repo's volume.
# Build, then run bin/emu install: copy emu and its binaries into ~/.local/bin; (re)load the LaunchAgent running `emu reap`.
install: build
    "{{justfile_directory()}}/bin/emu" install

# Boots out the com.emu.reap LaunchAgent and deletes it and the binaries in ~/.local/bin (with emu-keyproxy and
# emu-mcpgw, which an emu before D-511 installed), after listing them and asking (dry-run: only list; yes: no
# question). It leaves emu's Docker objects, state, cache, config, Keychain item and the VM route's pf helper (`sudo emu
# vm uninstall`); docs/install.md, "Uninstalling", has the order and the commands.
# Undo `install`: remove the reaper LaunchAgent and the binaries (`just uninstall dry-run` only lists them).
uninstall mode="":
    #!/usr/bin/env bash
    set -euo pipefail
    case "{{mode}}" in ""|dry-run|yes) ;; *) echo "usage: just uninstall [dry-run|yes]" >&2; exit 2 ;; esac
    label=com.emu.reap
    plist="$HOME/Library/LaunchAgents/$label.plist"
    bin="$HOME/.local/bin"
    found=()
    for f in emu emu-vm emu-confirm emu-taskctl emu-precheck-linux-arm64 emu-precheck-linux-amd64 emu-precheck-darwin-arm64 emu-keyproxy emu-mcpgw; do
      if [ -e "$bin/$f" ] || [ -L "$bin/$f" ]; then found+=("$bin/$f"); fi
    done
    echo "This removes:"
    echo "  LaunchAgent $label (loaded or not) and $plist"
    for f in ${found[@]+"${found[@]}"}; do echo "  $f"; done
    if [ -x /usr/local/libexec/emu-vm/vm-pf ]; then
      echo
      echo "The VM route's pf helper is installed and stays; remove it with emu vm uninstall, before this recipe deletes emu."
    fi
    [ "{{mode}}" != dry-run ] || exit 0
    if [ "{{mode}}" != yes ]; then
      if [ ! -t 0 ]; then echo "Not a terminal: run just uninstall yes to remove these." >&2; exit 1; fi
      read -r -p "Remove them? [y/N] " answer
      case "$answer" in y|Y|yes) ;; *) echo "Nothing removed."; exit 1 ;; esac
    fi
    launchctl bootout "gui/$(id -u)/$label" 2>/dev/null || true
    rm -f "$plist"
    for f in ${found[@]+"${found[@]}"}; do rm -f "$f"; done
    echo "Removed. emu's Docker objects, state, cache, config and Keychain item remain: docs/install.md, Uninstalling."

# go test prints a failure where its package ran, far above the end of a long run, so a failed run names the failing
# tests and packages again last, where a caller that keeps only the end of the output (#546) still has them.
test:
    #!/usr/bin/env bash
    set -euo pipefail
    log="$(mktemp "${TMPDIR:-/tmp}/emu-test.XXXXXX")"
    trap 'rm -f "$log"' EXIT
    rc=0
    go test ./... 2>&1 | tee "$log" || rc=$?
    if [ "$rc" != 0 ]; then
      printf '\n===== go test failed (status %s) =====\n' "$rc"
      grep -E '^( *--- FAIL|FAIL|panic:|fatal error:|# )' "$log" || echo "no failing test or package is named in the output"
    fi
    exit "$rc"

# The images the docker package's integration tests run, built in this host's Docker for their own emu instances
# (internal/testinstance: "it" and "it2", or EMU_IT_INSTANCE alone with its own EMU_PORT_BASE and EMU_NET_POOL_*).
# BUILDX_BUILDER may name a capped docker-container builder. On a Linux host emu builds them: the session image and its
# helpers (pulled when image.pin pins this checkout's sources) and the shell-prompt extension one test of "it" needs,
# always on Docker's own builder, as a docker-container builder cannot see the local base image. The second instance's
# are the same images under its own names: Docker has every layer already, so it builds and pulls nothing again.
# Build the integration tests' images; run it before `just integration` and after a change to image/.
[linux]
integration-images: go-bins
    #!/usr/bin/env bash
    set -euo pipefail
    unset EMU_IMAGE
    cfg="$(mktemp -d "${TMPDIR:-/tmp}/emu-it-images.XXXXXX")"
    trap 'rm -rf "$cfg"' EXIT
    mkdir "$cfg/images"
    cp -R image/extensions/shell-prompt "$cfg/images/"
    export EMU_CONFIG="$cfg" EMU_INSTANCE="${EMU_IT_INSTANCE:-it}"
    if [ -z "${EMU_IT_INSTANCE:-}" ]; then
      export EMU_PORT_BASE=4128 EMU_NET_POOL_LLM=172.31.64.0/18 EMU_NET_POOL_DEV=172.31.128.0/18 EMU_NET_POOL_MCP=172.31.192.0/18
    fi
    bin/emu build base
    env -u BUILDX_BUILDER bin/emu build shell-prompt
    if [ -z "${EMU_IT_INSTANCE:-}" ]; then
      EMU_INSTANCE=it2 EMU_PORT_BASE=5128 EMU_NET_POOL_LLM=172.28.64.0/18 EMU_NET_POOL_DEV=172.28.128.0/18 \
        EMU_NET_POOL_MCP=172.28.192.0/18 bin/emu build base
    fi

# On macOS `emu build` puts images in emu's own cache, not in Docker (D-512), so this runs the docker build it runs on a
# Linux host, with an active agent CLI override too (D-556). The tests that run on macOS build the helper image they
# need themselves.
# Build the integration tests' image; run it before `just integration` and after a change to image/.
[macos]
integration-images:
    #!/usr/bin/env bash
    set -euo pipefail
    unset EMU_IMAGE
    EMU_INSTANCE="${EMU_IT_INSTANCE:-it}" go run ./ci/image-assets -build

# Opt-in: starts real containers and, on macOS, VM sessions (needs Docker, `just integration-images` and, for the VM
# tests, the macOS VM route set up: emu vm install and a golden image). The docker and proxy packages run as their own
# emu instance (internal/testinstance): EMU_INSTANCE=it, EMU_PORT_BASE=4128, EMU_NET_POOL_LLM/DEV/MCP=172.31.64.0/18,
# 172.31.128.0/18, 172.31.192.0/18, EMU_IMAGE=emu-it.emu:latest, and EMU_STATE and EMU_TMP in a scratch directory,
# whatever the environment says. So an installed emu keeps running untouched. The docker package's tests of the
# container route need a Linux host (D-512): on macOS it skips them and lists them at the end.
# Run the integration tests this host can run: containers, proxy and VMs on macOS.
[macos]
integration: build
    go test -tags integration -count=1 -timeout 15m -v ./internal/driver/docker ./internal/driver/vm ./internal/proxy

# The linux workflow's integration job runs this. No test is skipped here: one that cannot run fails. A full passing
# run writes verified.json into the default instance's state, the only thing it touches there.
# Two processes run at once, each a part of the tests (EMU_IT_PART, internal/testinstance) as an emu instance of its
# own: "keys" as it2, with the proxy package, as its tests mostly wait; "rest" as it. TestLinuxRecipeRunsEveryTestOnce
# reads the `start` lines. EMU_IT_PART=keys or rest runs that part alone, as each of CI's runners does, and
# EMU_IT_SHARD=I/N then runs one share of it. With
# EMU_IT_INSTANCE there is one instance, so one process runs everything. The logs are
# printed whole once both have ended. The run also fails when a container or network of the tests is left, which it
# lists and removes; an interrupt stops both processes and removes what they had.
# Run the integration tests this host can run: the container route and proxy on Linux.
[linux]
integration: go-bins
    #!/usr/bin/env bash
    set -euo pipefail
    instances="${EMU_IT_INSTANCE:-it|it2}"
    run="$(mktemp -d "${TMPDIR:-/tmp}/emu-it-run.XXXXXX")"
    trap 'rm -rf "$run"' EXIT
    export EMU_IT_RUN="$run"
    only="${EMU_IT_PART:-all}"
    # A shard of every part at once would leave tests out of a run that looks whole.
    [[ -z ${EMU_IT_SHARD:-} || $only != all ]] || { echo "integration: EMU_IT_SHARD needs EMU_IT_PART" >&2; exit 1; }
    parts=()
    pids=()
    start() { # PART PACKAGE...
      local part="$1"
      shift
      [[ $only == all || $part == "$only" || $part == all ]] || return 0
      EMU_IT_PART="$part" go test -tags integration -count=1 -timeout 45m -v "$@" </dev/null >"$run/$part.log" 2>&1 &
      pids+=("$!")
      parts+=("$part")
    }
    print_logs() {
      local part
      for part in "${parts[@]}"; do
        printf '\n===== integration tests: %s =====\n' "$part"
        cat "$run/$part.log"
      done
    }
    # The tests' containers, then networks, as "KIND NAME" lines: the instances' by label or name (compose's have no
    # label), and the ones the tests give fixed names.
    left() {
      {
        docker ps -a --format 'container {{{{.Names}} {{{{.Label "emu.instance.name"}}' &&
          docker network ls --format 'network {{{{.Name}} {{{{.Label "emu.instance.name"}}'
      } | awk -v own="$instances" '$2 ~ ("^emu-(" own ")-") || $3 ~ ("^(" own ")$") || $2 ~ /^emu-(keytest|mcptest|proxytest)-/ { print $1, $2 }'
    }
    remove() { # what left printed
      local kind name
      while read -r kind name; do
        if [ "$kind" = container ]; then docker rm -f -v "$name"; else docker network rm "$name"; fi </dev/null >/dev/null 2>&1 || true
      done <<<"$1"
    }
    # The watcher of a session a test killed may take a minute (startGrace) to remove the session's network.
    check_left() {
      local found
      for _ in {1..90}; do
        found="$(left)" || { echo "cannot list what the tests left in Docker" >&2; return 1; }
        [ -n "$found" ] || return 0
        sleep 1
      done
      printf 'FAIL: the tests left these behind (removing them now):\n%s\n' "$found" >&2
      remove "$found"
      return 1
    }
    # A session that is starting can make one more container or network after its test died, so stop is done only once
    # three looks in a row find nothing.
    # shellcheck disable=SC2329 # the traps below run it
    stop() { # EXIT-STATUS
      trap '' INT TERM HUP
      local pid found="" clean=0
      echo "integration: interrupted; stopping the tests and removing their containers and networks" >&2
      for pid in "${pids[@]}"; do kill -TERM -- "-$pid" 2>/dev/null || true; done
      until wait; do :; done # a second signal, sent before the first was handled, cuts it short
      print_logs
      for _ in {1..60}; do
        found="$(left)" || { echo "cannot list what the tests left in Docker" >&2; break; }
        if [ -n "$found" ]; then
          clean=0
          remove "$found"
        else
          clean=$((clean + 1))
          [ "$clean" -lt 3 ] || break
        fi
        sleep 1
      done
      [ -z "$found" ] || printf 'still there:\n%s\n' "$found" >&2
      exit "$1"
    }
    trap 'stop 130' INT
    trap 'stop 143' TERM
    trap 'stop 129' HUP
    # Job control gives each process a group of its own, which stop signals whole: go test does not pass SIGTERM on to
    # the test binary. Without it bash would also start them ignoring SIGINT, and the tests' emu would inherit that.
    set -m
    if [ -n "${EMU_IT_INSTANCE:-}" ]; then
      start all ./internal/driver/docker ./internal/proxy
    else
      start keys ./internal/driver/docker ./internal/proxy
      start rest ./internal/driver/docker
    fi
    set +m
    [ "${#pids[@]}" -gt 0 ] || { echo "integration: no part is called EMU_IT_PART=$only" >&2; exit 1; }
    echo "integration: running ${parts[*]}; the output follows when all have ended"
    rc=0
    results=()
    for i in "${!pids[@]}"; do
      if wait "${pids[i]}"; then
        results+=("${parts[i]}: passed")
      else
        results+=("${parts[i]}: FAILED (exit status $?)")
        rc=1
      fi
    done
    print_logs
    check_left || rc=1
    printf '\n'
    printf 'integration tests, %s\n' "${results[@]}"
    exit "$rc"

# N traced starts (default 20) of a no-op tool, `emu --no-input run shell <repo> -- true`, on the route's fixture
# repo, after one warm-up run reported apart as the cold start. The fixture is $TRACE_REPO_CONTAINER or
# $TRACE_REPO_MACOS (export it in private.just). The traces, meta.json (the fixture's path and size), runs.jsonl (load1
# at each run's start and end, whether `emu reap` ran) and report.txt go to
# ${TRACE_DIR:-<EMU_STATE's parent>/emu-traces}/<date>-<label>/, 0700 (emu refuses a trace inside EMU_STATE). Refuses
# while load1 is above the core count or another emu session or VM runs, unless FORCE=1.
# Measure session start (#294) on a route: container or macos. macOS only.
trace-start route n="20" label="": build
    go run ./internal/tracereport start -route {{quote(route)}} -n {{quote(n)}} -label {{quote(label)}} -emu bin/emu

# Report on trace files (EMU_TRACE): per-span distributions, the critical path through session.start, slack, coverage.
[positional-arguments]
trace-report +files:
    go run ./internal/tracereport "$@"

vet:
    go vet ./...

lint-go:
    golangci-lint run ./...

# Syntax-check the root-owned scripts and the image's scripts with the system bash
syntax:
    for f in {{scripts}}; do /bin/bash -n "$f" || exit 1; done

# shellcheck at error severity for the remaining Bash (tighten when its warnings are cleaned up). The scripts embedded in
# internal/wsscript are checked by that package's test, which `go test` runs.
lint-sh:
    shellcheck -S error -s bash {{scripts}}

# Validate the compose file parses (part of `check`); says so and skips when docker is not installed, as in an emu
# session (#244).
config:
    #!/usr/bin/env sh
    if command -v docker >/dev/null 2>&1; then
        exec docker compose config -q
    fi
    echo "docker is not installed; skipping config."

# Format the codebase in place
format:
    gofmt -w .

# Check formatting without modifying files
fmt-check:
    #!/usr/bin/env sh
    files="$(gofmt -l .)"
    if [ -n "$files" ]; then
        printf '%s\n' "$files"
        exit 1
    fi

# All linters
lint: lint-go lint-sh

# In a linked git worktree, link the main checkout's git-ignored .raven/git-hooks (and .raven/config.toml, which the
# commit-msg hook reads) so the worktree runs the same pre-commit, commit-msg and pre-push hooks. Safe to repeat; touches
# only this worktree's .raven/; refuses in the main checkout.
worktree-setup:
    #!/usr/bin/env bash
    set -euo pipefail
    top=$(git rev-parse --show-toplevel)
    common=$(cd "$top" && cd "$(git rev-parse --git-common-dir)" && pwd -P)
    if [ "$(cd "$top" && cd "$(git rev-parse --git-dir)" && pwd -P)" = "$common" ]; then
        echo "worktree-setup: this is the main checkout, which has the hooks already; run it in a linked worktree (git worktree add ...)" >&2
        exit 1
    fi
    main=$(dirname "$common")
    [ -d "$main/.raven/git-hooks" ] || { echo "worktree-setup: $main/.raven/git-hooks does not exist; nothing to link" >&2; exit 1; }
    mkdir -p "$top/.raven"
    for f in git-hooks config.toml; do
        [ -e "$main/.raven/$f" ] || continue
        if [ -L "$top/.raven/$f" ] && [ "$(readlink "$top/.raven/$f")" = "$main/.raven/$f" ]; then
            echo "worktree-setup: .raven/$f already linked"
        elif [ -e "$top/.raven/$f" ] || [ -L "$top/.raven/$f" ]; then
            echo "worktree-setup: .raven/$f exists here and is not the link to the main checkout's; left alone" >&2
        else
            ln -s "$main/.raven/$f" "$top/.raven/$f"
            echo "worktree-setup: linked .raven/$f"
        fi
    done

# Fast static checks for the pre-commit hook: no tests, which `check` runs before the code is pushed.
check-fast: vet lint-go syntax lint-sh fmt-check staged-build

# Build and vet what is staged, not the working tree: the pre-commit hook runs check-fast on the working tree, which
# passes a partial commit whose unstaged half it needs. The index is exported to a scratch directory and checked there.
# The directory is new on every run, and Go's build cache keys a package by its directory unless -trimpath leaves the
# path out, so without it each commit recompiles the whole module.
staged-build:
    #!/usr/bin/env bash
    set -euo pipefail
    if git diff --cached --quiet; then exit 0; fi
    tmp="$(mktemp -d "${TMPDIR:-/tmp}/emu-staged.XXXXXX")"
    trap 'rm -rf "$tmp"' EXIT
    git checkout-index -a --prefix="$tmp/"
    cd "$tmp"
    go vet -trimpath ./...
    files="$(gofmt -l .)"
    if [ -n "$files" ]; then printf 'staged but not gofmt-ed:\n%s\n' "$files"; exit 1; fi

# Record the commit `check` starts from, so its last line credits the pre-push
# stamp only when the run ends on that same commit with a clean tree.
_verify-begin:
    @h=.raven/git-hooks/lib/with-verified-cache.sh; [ -f "$h" ] || h="$(git worktree list --porcelain 2>/dev/null | sed -n '1s/^worktree //p')/$h"; [ -f "$h" ] && sh "$h" --begin check "$PPID" || true

# Full local verification (also run by the pre-push hook).
# A successful run credits the pre-push stamp too, so a manual `just check`
# right before pushing skips a redundant rerun in the hook.
check: _verify-begin check-fast test fmt-check config vm-test-if-swift
    @h=.raven/git-hooks/lib/with-verified-cache.sh; [ -f "$h" ] || h="$(git worktree list --porcelain 2>/dev/null | sed -n '1s/^worktree //p')/$h"; [ -f "$h" ] && sh "$h" --finish check "$PPID" || true

# Read-only: compare each pinned image digest and tool version with upstream (registry, npm and GitHub queries; builds
# nothing), and the Linux guest image's inputs (image.env) with Debian's and Docker's (curl, gpg when installed). A
# newer release counts only once it is PINS_COOLDOWN_DAYS old (default 7); a newer one still inside that window is
# noted and does not make a pin "behind". Exits 1 when a pin is behind the newest release past the window, or an
# image.env digest, snapshot or key no longer matches what upstream publishes.
# Bump procedure: docs/reference/pins.md, "Updating pins".
pins:
    #!/usr/bin/env bash
    set -euo pipefail
    days="${PINS_COOLDOWN_DAYS:-7}"
    cutoff="$(date -u -d "$days days ago" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -v-"$days"d +%Y-%m-%dT%H:%M:%SZ)"
    rc=0
    digest() { docker buildx imagetools inspect "$1" | awk '/^Digest:/{print $2; exit}'; }
    # The newest stable version published before the cutoff.
    npm_eligible() { npm view "$1" time --json | jq -r --arg c "$cutoff" 'to_entries | map(select((.key | test("^[0-9]+\\.[0-9]+\\.[0-9]+$")) and .value < $c)) | map(.key) | sort_by(split(".") | map(tonumber)) | last'; }
    gh_eligible() { gh api "repos/$1/releases?per_page=30" --jq "[.[] | select(.prerelease == false and .draft == false and .published_at < \"$cutoff\")] | first | .tag_name"; }
    # report NAME PIN ELIGIBLE LATEST: one line; sets rc when a release past the window is newer than the pin.
    report() {
      local name="$1" pin="$2" eligible="${3#v}" latest="${4#v}" state=current
      if [ "$(printf '%s\n%s\n' "$pin" "$eligible" | sort -V | tail -1)" = "$pin" ]; then
        [ "$latest" = "$pin" ] || state="current (newer $latest is under $days days old)"
      else
        state="behind: $eligible"; rc=1
      fi
      printf '%-52s %s %s\n' "$name" "$pin" "$state"
    }
    # compose.yaml's images built by emu (image: ${...}) are not pulled, so they have no upstream digest.
    refs="$({ sed -n 's/^ARG [A-Z_]*_IMAGE=//p' image/Dockerfile image/keyproxy/Dockerfile image/mcpgw/Dockerfile image/goproxy/Dockerfile; sed -n '/image: [$]/!s/^ *image: //p' compose.yaml; })"
    for ref in $refs; do
      name="${ref%@*}"; pinned="${ref#*@}"
      case "$name" in
        ghcr.io/astral-sh/uv:*)
          # pinned to a version tag, so compare versions
          report "${name%:*}" "${name##*:}" "$(gh_eligible astral-sh/uv)" "$(gh api repos/astral-sh/uv/releases/latest -q .tag_name)" ;;
        *)
          repo="${name%%:*}"; tag="${name##*:}"; ns=library
          if [[ "$repo" == */* ]]; then ns="${repo%/*}"; repo="${repo##*/}"; fi
          updated="$(curl -fsS "https://hub.docker.com/v2/repositories/$ns/$repo/tags/$tag" | jq -r .last_updated)"
          if [ "$(digest "$name")" = "$pinned" ]; then state=current
          elif [[ "$updated" < "$cutoff" ]]; then state="behind: the tag points at a newer digest"; rc=1
          else state="current (the tag's newer digest, pushed ${updated%%T*}, is under $days days old)"; fi
          printf '%-52s %s\n' "$name" "$state" ;;
      esac
    done
    for pkg in @anthropic-ai/claude-code @openai/codex @google/gemini-cli @oh-my-pi/pi-coding-agent @oven/bun-linux-aarch64 @oven/bun-linux-x64 @oven/bun-darwin-aarch64; do
      pin="$(jq -r --arg p "$pkg" '.dependencies[$p] // .optionalDependencies[$p]' image/clis/package.json)"
      report "$pkg" "$pin" "$(npm_eligible "$pkg")" "$(npm view "$pkg" version)"
    done
    report hex "$(sed -n 's/^ARG HEX_VERSION=//p' image/Dockerfile)" "$(gh_eligible hexpm/hex)" "$(gh api repos/hexpm/hex/releases/latest -q .tag_name)"
    report rebar3 "$(sed -n 's/^ARG EMU_REBAR3_VERSION=//p' image/Dockerfile)" "$(gh_eligible erlang/rebar3)" "$(gh api repos/erlang/rebar3/releases/latest -q .tag_name)"
    report semgrep "$(sed -n 's/^semgrep==\([0-9.]*\) .*/\1/p' image/semgrep-requirements.txt)" \
      "$(curl -fsS https://pypi.org/pypi/semgrep/json | jq -r --arg c "$cutoff" '[.releases | to_entries[] | select((.key | test("^[0-9]+\\.[0-9]+\\.[0-9]+$")) and (.value | length) > 0 and .value[0].upload_time_iso_8601 < $c)] | map(.key) | sort_by(split(".") | map(tonumber)) | last')" \
      "$(curl -fsS https://pypi.org/pypi/semgrep/json | jq -r .info.version)"
    # The macOS golden's built-in Node (golden_tools.go, DECISIONS D-690) is the version of the image's pinned Node, at
    # the digest nodejs.org publishes for its darwin-arm64 release.
    golden_tools=internal/driver/vm/golden_tools.go
    golden_node="$(sed -n 's/^[[:space:]]*nodeVersion *= "\(.*\)"$/\1/p' "$golden_tools")"
    image_node="$(docker buildx imagetools inspect "$(sed -n 's/^ARG NODE_IMAGE=//p' image/Dockerfile)" --format '{{{{json .Image}}' \
      | jq -r '."linux/arm64".config.Env[] | select(startswith("NODE_VERSION=")) | ltrimstr("NODE_VERSION=")')"
    if [ "$golden_node" = "$image_node" ]; then state=current; else state="behind: the image's Node is $image_node"; rc=1; fi
    printf '%-52s %s %s\n' "macOS golden: node" "$golden_node" "$state"
    sum="$({ curl -fsSL "https://nodejs.org/dist/v$golden_node/SHASUMS256.txt" || true; } | awk -v f="node-v$golden_node-darwin-arm64.tar.gz" '$2 == f { print $1 }')"
    if [ "$sum" = "$(sed -n 's/^[[:space:]]*nodeSHA256 *= "\(.*\)"$/\1/p' "$golden_tools")" ]; then state="as in nodejs.org's SHASUMS256.txt"
    else state="wrong: nodejs.org's SHASUMS256.txt has ${sum:-no line for it}"; rc=1; fi
    printf '%-52s %s\n' "macOS golden: node sha256" "$state"
    # The Linux guest image's inputs (vm/host/guest/linux/image.env, DECISIONS D-390).
    . vm/host/guest/linux/image.env
    # The Debian base: one directory per dated build, YYYYMMDD-N, which counts once its date is before the cutoff's.
    build="${DEBIAN_URL%/*}"; build="${build##*/}"
    builds="$(curl -fsSL "${DEBIAN_URL%/*/*}/" | sed -nE 's|.*href="([0-9]{8}-[0-9]+)/".*|\1|p' | sort -uV)"
    [ -n "$builds" ] || { echo "no dated build listed at ${DEBIAN_URL%/*/*}/" >&2; exit 1; }
    report "linux image: debian base" "$build" \
      "$(printf '%s\n' "$builds" | awk -v c="${cutoff%%T*}" 'substr($0, 1, 4) "-" substr($0, 5, 2) "-" substr($0, 7, 2) < c' | tail -n 1)" \
      "$(printf '%s\n' "$builds" | tail -n 1)"
    # Debian publishes only the tarball's sha512; build.sh checks its sha256 and disk.raw's.
    sha512="$({ curl -fsSL "${DEBIAN_URL%/*}/SHA512SUMS" || true; } | awk -v f="${DEBIAN_URL##*/}" '$2 == f { print $1 }')"
    if [ "$sha512" = "$DEBIAN_SHA512" ]; then state="as in Debian's SHA512SUMS"
    else state="wrong: Debian's SHA512SUMS has ${sha512:-no line for ${DEBIAN_URL##*/}}"; rc=1; fi
    printf '%-52s %s\n' "linux image: debian base sha512" "$state"
    # The snapshot the added packages come from is taken on or after the base's build date.
    if [[ "${DEBIAN_SNAPSHOT%%T*}" < "${build%%-*}" ]]; then state="behind: older than the base build $build"; rc=1; else state=current; fi
    printf '%-52s %s %s\n' "linux image: debian snapshot" "$DEBIAN_SNAPSHOT" "$state"
    # Docker's repository key, as build.sh checks it: exactly one primary key, the pinned one.
    if command -v gpg >/dev/null 2>&1; then
      gnupg="$(mktemp -d)"
      fprs="$(curl -fsSL "$DOCKER_KEY_URL" | GNUPGHOME="$gnupg" gpg --batch --quiet --show-keys --with-colons | awk -F: '$1 == "pub" { p = 1; next } $1 == "fpr" && p { print $10; p = 0 }')"
      rm -rf "$gnupg"
      if [ "$fprs" = "$DOCKER_KEY_FPR" ]; then state=current; else state="changed: $DOCKER_KEY_URL holds $(printf '%s' "$fprs" | tr '\n' ' ')"; rc=1; fi
    else
      state="not checked: gpg is not installed"
    fi
    printf '%-52s %s %s\n' "linux image: docker repository key" "$DOCKER_KEY_FPR" "$state"
    # Docker's packages: the versions in the repository's trixie arm64 index, each dated by its .deb's Last-Modified.
    docker_index="$(curl -fsSL "$DOCKER_REPO/dists/trixie/stable/binary-arm64/Packages")"
    # docker_report PACKAGE PIN: report() with the newest version whose .deb was published before the cutoff.
    docker_report() {
      local versions v file modified eligible=""
      versions="$(printf '%s\n' "$docker_index" | awk -v want="$1" 'BEGIN { RS = ""; FS = "\n" } {
        p = v = f = ""
        for (i = 1; i <= NF; i++) {
          if ($i ~ /^Package: /) p = substr($i, 10); else if ($i ~ /^Version: /) v = substr($i, 10); else if ($i ~ /^Filename: /) f = substr($i, 11)
        }
        if (p == want) print v, f
      }' | sort -V)"
      [ -n "$versions" ] || { echo "$1 is not in $DOCKER_REPO's trixie arm64 index" >&2; exit 1; }
      # Newest first, down to the pin.
      while read -r v file; do
        [ "$(printf '%s\n%s\n' "$2" "$v" | sort -V | tail -n 1)" != "$2" ] || break
        modified="$(curl -fsSLI "$DOCKER_REPO/$file" | tr -d '\r' | awk -F': ' 'tolower($1) == "last-modified" { m = $2 } END { print m }')"
        modified="$(LC_ALL=C jq -rn --arg d "$modified" '$d | strptime("%a, %d %b %Y %H:%M:%S GMT") | strftime("%Y-%m-%dT%H:%M:%SZ")')"
        if [[ "$modified" < "$cutoff" ]]; then eligible="$v"; break; fi
      done < <(printf '%s\n' "$versions" | sort -rV)
      report "linux image: $1" "$2" "$eligible" "$(printf '%s\n' "$versions" | tail -n 1 | cut -d' ' -f1)"
    }
    docker_report docker-ce "$DOCKER_CE_VERSION"
    docker_report docker-ce-cli "$DOCKER_CE_VERSION"
    docker_report containerd.io "$CONTAINERD_VERSION"
    docker_report docker-buildx-plugin "$DOCKER_BUILDX_VERSION"
    docker_report docker-compose-plugin "$DOCKER_COMPOSE_VERSION"
    exit $rc

# Report known advisories in what emu ships, not only in go.mod: the Go module graph and every lockfile under the repo
# (image/clis' package-lock.json among them), then the built emu image (Debian packages, the npm trees, the Go, Rust and
# Node toolchains) and the Squid image. An image that is not built or pulled is skipped with a note.
#
# Deliberately NOT a dependency of `check`: an audit depends on what advisories
# were published overnight, so as a gate it would fail an unchanged commit. See
# the Advisory Triage section of the `raven-dependency-update` skill.
# Report-only: never fails the shell. osv-scanner reads go.mod and the lockfiles, not the Swift package in vm/.
audit:
    #!/usr/bin/env sh
    if ! command -v osv-scanner >/dev/null 2>&1; then
        echo "osv-scanner is not installed; skipping the dependency audit."
        echo "Install: https://google.github.io/osv-scanner/installation/"
        exit 0
    fi
    # Documented exit codes: 0 clean, 1-126 result-related (findings),
    # 127 general error, 128 nothing scannable, 129-255 other errors.
    report() {
        what="$1"; status="$2"
        if [ "$status" -eq 0 ]; then
            echo "$what: no known advisories."
        elif [ "$status" -ge 1 ] && [ "$status" -le 126 ]; then
            echo "$what: advisories reported above. Classify each one before remediating"
            echo "(see the raven-dependency-update skill); this is not a gate."
        elif [ "$status" -eq 128 ]; then
            echo "$what: nothing scannable."
        else
            echo "$what: osv-scanner exited $status without completing the scan." >&2
        fi
    }
    osv-scanner scan source -r .
    report "source (go.mod, lockfiles)" $?
    squid="$(sed -n 's/^ *image: *\(ubuntu\/squid[^ ]*\)$/\1/p' compose.yaml)"
    for img in "${EMU_IMAGE:-emu:latest}" "$squid"; do
        if [ -z "$img" ] || ! docker image inspect "$img" >/dev/null 2>&1; then
            echo "image ${img:-squid}: not built or pulled here; skipping (emu build refresh, emu up)."
            continue
        fi
        osv-scanner scan image "$img"
        report "image $img" $?
    done
    exit 0

# Report known vulnerabilities in the Go code emu builds, by call path (govulncheck), against the toolchain pinned in
# go.mod. Report-only like audit and, like it, not a dependency of `check`.
vuln:
    #!/usr/bin/env sh
    if ! command -v govulncheck >/dev/null 2>&1; then
        echo "govulncheck is not installed; skipping."
        echo "Install: go install golang.org/x/vuln/cmd/govulncheck@latest"
        exit 0
    fi
    govulncheck ./...
    status=$?
    if [ "$status" -ne 0 ]; then
        echo "govulncheck exited $status: vulnerabilities reported above, or the run failed. This is not a gate."
    fi
    exit 0
