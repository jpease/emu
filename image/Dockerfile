# Agent sandbox image: Rust, Go, Node/TypeScript, Elixir/Erlang, Python (uv) + claude/codex/gemini CLIs, and the tools
# several repos' gates share (just, cargo-nextest, cargo-deny, gitleaks, shellcheck, golangci-lint, cargo-audit,
# cargo-machete, lsof, semgrep). Per-repo tool sets go in an image extension built on this image (image/extensions/README.md).
# Linux only. Apple-platform Swift is intentionally not handled here.
# Base images are pinned by digest, the agent CLIs by a lockfile (image/clis), Hex, rebar3 and the shared tools by
# version and sha256; bump with `just pins`, docs/reference/pins.md "Updating pins".
ARG ELIXIR_IMAGE=elixir:1.20-otp-29@sha256:0395f3c3e99a7c16128010a72f0225af6a04a64d0c504b2209c115c65f7cbb3a
ARG NODE_IMAGE=node:26-trixie@sha256:dbb2466ce9312874d6fb2e7424c0b85a11ba3da17d1c322d0760c78c47d031ff
ARG GO_IMAGE=golang:1.27-trixie@sha256:0927a69e8e51ee2a7c8a9eebd81faf0dc9b363f3192a7e84f8c9b41635565f3c
ARG RUST_IMAGE=rust:1-trixie@sha256:df62ac7989cb1de3fe91497ed50fdb5148534baafcb75bdabef0a5f7b965f7a2
ARG UV_IMAGE=ghcr.io/astral-sh/uv:0.13.12@sha256:9a080616fc96583cc7014041433121eec66b0e00d255a25b4d9ba81397716fbb

FROM ${NODE_IMAGE} AS node
FROM ${GO_IMAGE} AS go
FROM ${RUST_IMAGE} AS rust
# The official image ships its toolchain world-writable (mode 777 on the rustc and cargo proxies, 666 on settings.toml).
# `--read-only` alone would then be all that stops the agent user replacing cargo or rustc, so the modes are fixed here
# and COPY carries them to the final stage (#223; TestImageHasNoWorldWritableFiles checks the built image).
RUN chmod -R go-w /usr/local/rustup /usr/local/cargo
FROM ${UV_IMAGE} AS uv

FROM ${ELIXIR_IMAGE}
ENV DEBIAN_FRONTEND=noninteractive
# apt over https: emu's proxy passes no plain HTTP, and a build VM (emu build on macOS, D-512) reaches the Debian
# archive only through it. Extensions inherit these sources.
RUN sed -i 's|http://deb.debian.org|https://deb.debian.org|g' /etc/apt/sources.list.d/debian.sources \
    && ! grep -E '^URIs:.*http://' /etc/apt/sources.list.d/debian.sources
# socat: exec relay binary for `emu run --publish` on the docker route; its only use.
# git-lfs: gives a session's Git LFS files the content the host copies in (D-185); it never fetches.
RUN apt-get update && apt-get install -y --no-install-recommends \
      git git-lfs ca-certificates curl build-essential pkg-config libssl-dev cmake clang \
      python3 python-is-python3 python3-venv python3-pip jq ripgrep fd-find less procps unzip file socat lsof \
    && ln -s "$(command -v fdfind)" /usr/local/bin/fd \
    && rm -rf /var/lib/apt/lists/*

COPY --from=go   /usr/local/go /usr/local/go
COPY --from=rust /usr/local/rustup /opt/rustup
COPY --from=rust /usr/local/cargo  /opt/cargo
COPY --from=node /usr/local/bin/node /usr/local/bin/node
# node's headers, for native npm addons (NPM_PACKAGE_CONFIG_NODE_GYP_NODEDIR below): a session cannot download them from nodejs.org.
COPY --from=node /usr/local/include/node /usr/local/include/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
COPY --from=uv   /uv /uvx /usr/local/bin/
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
 && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
 && ln -s ../lib/node_modules/corepack/dist/corepack.js /usr/local/bin/corepack

ENV RUSTUP_HOME=/opt/rustup CARGO_HOME=/opt/cargo PATH=/opt/cargo/bin:$PATH
# Self-update off: rustup's check writes beside its own binary in /opt/cargo/bin, read-only in a session, and fails
# `rustup toolchain install`. The setting reaches each repo's RUSTUP_HOME through the entrypoint's settings.toml copy.
RUN rustup component add clippy rustfmt && rustup set auto-self-update disable

# Tools shared by several repos' gates (#75, #87, #95, #179, #244; DECISIONS D-053, D-119): upstream release binaries,
# pinned by version and by sha256 per architecture, checked before anything is installed. Bumping a version means
# replacing both of its sums. cargo-audit is the glibc build (no aarch64 musl build is published). The version checks
# run with HOME=/root (golangci-lint writes ~/.cache) and the image's toolchain (cargo's rustup proxy).
ARG JUST_VERSION=1.59.0
ARG NEXTEST_VERSION=0.9.152
ARG CARGO_DENY_VERSION=0.22.2
ARG GITLEAKS_VERSION=8.30.1
ARG SHELLCHECK_VERSION=0.11.0
ARG GOLANGCI_LINT_VERSION=2.15.0
ARG CARGO_AUDIT_VERSION=0.23.0
ARG CARGO_MACHETE_VERSION=0.10.1
RUN set -eu; export HOME=/root; \
    case "$(dpkg --print-architecture)" in \
      amd64) t=x86_64 g=x64 a=amd64 \
        just=409044617b6f06517c1035e55ca38c8c856ff8b650e41bc2aa1ef82d5903a23e \
        nextest=521c5f790ed07ee69d0a88403d9d86a8c8ab27977f12fc73f22aa4e7e14a0f71 \
        deny=9f831cfb5d03a5093c0810091a7bd3b5e4724a1288cbe5718d8ce8cef2590adf \
        leaks=551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb \
        sc=b7af85e41cc99489dcc21d66c6d5f3685138f06d34651e6d34b42ec6d54fe6f6 \
        golangci=9b7fe6a6bf6334b98decf8d86b11415ea7889afdabdd1959fdce23af2a9ebcea \
        audit=b77993532b253fcbf550996d7716465ec3d734d4e74e7f87bfb65a19add0fb59 \
        machete=785d381985140ffa172246d82089adeb7f2eb9c774d961c48f77a4494023afb5 ;; \
      arm64) t=aarch64 g=arm64 a=arm64 \
        just=23871b1702bfd550fb5f901778fd4290ecf2ee034a45a889fbe96d89b188086d \
        nextest=f168dbfe9c9c3a4b247cf10d9c260f3dac90a1373f5c4b1bfd3b0b8ac8d77095 \
        deny=e35a08517fd126a360361b316af76fbbbb55e608ce765010a9b5a537851b80fd \
        leaks=e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080 \
        sc=68a8133197a50beb8803f8d42f9908d1af1c5540d4bb05fdfca8c1fa47decefc \
        golangci=b4d8f17068b35ee6060cc2f69a16fb48740d706fbba81661c318649c114a6998 \
        audit=00eff3158429b9629abe8748e971f29f99ee53d4cff54a25072cbb15167bdda8 \
        machete=32271da65eee1b52af60aad7ed34c0466d05b58988fbaeadda510bcef5765282 ;; \
      *) echo "no pinned tool binaries for $(dpkg --print-architecture)" >&2; exit 1 ;; \
    esac; \
    d="$(mktemp -d)"; gh=https://github.com; \
    fetch() { curl -fsSL --retry 3 -o "$d/$1" "$2"; echo "$3  $d/$1" | sha256sum -c -; }; \
    fetch just.tgz "$gh/casey/just/releases/download/$JUST_VERSION/just-$JUST_VERSION-$t-unknown-linux-musl.tar.gz" "$just"; \
    fetch nextest.tgz "$gh/nextest-rs/nextest/releases/download/cargo-nextest-$NEXTEST_VERSION/cargo-nextest-$NEXTEST_VERSION-$t-unknown-linux-musl.tar.gz" "$nextest"; \
    fetch deny.tgz "$gh/EmbarkStudios/cargo-deny/releases/download/$CARGO_DENY_VERSION/cargo-deny-$CARGO_DENY_VERSION-$t-unknown-linux-musl.tar.gz" "$deny"; \
    fetch gitleaks.tgz "$gh/gitleaks/gitleaks/releases/download/v$GITLEAKS_VERSION/gitleaks_${GITLEAKS_VERSION}_linux_$g.tar.gz" "$leaks"; \
    fetch shellcheck.tgz "$gh/koalaman/shellcheck/releases/download/v$SHELLCHECK_VERSION/shellcheck-v$SHELLCHECK_VERSION.linux.$t.tar.gz" "$sc"; \
    fetch golangci.tgz "$gh/golangci/golangci-lint/releases/download/v$GOLANGCI_LINT_VERSION/golangci-lint-$GOLANGCI_LINT_VERSION-linux-$a.tar.gz" "$golangci"; \
    fetch audit.tgz "$gh/rustsec/rustsec/releases/download/cargo-audit%2Fv$CARGO_AUDIT_VERSION/cargo-audit-$t-unknown-linux-gnu-v$CARGO_AUDIT_VERSION.tgz" "$audit"; \
    fetch machete.tgz "$gh/bnjbvr/cargo-machete/releases/download/v$CARGO_MACHETE_VERSION/cargo-machete-v$CARGO_MACHETE_VERSION-$t-unknown-linux-musl.tar.gz" "$machete"; \
    tar -xzf "$d/just.tgz" -C /usr/local/bin --no-same-owner just; \
    tar -xzf "$d/nextest.tgz" -C /usr/local/bin --no-same-owner cargo-nextest; \
    tar -xzf "$d/deny.tgz" -C /usr/local/bin --no-same-owner --strip-components=1 "cargo-deny-$CARGO_DENY_VERSION-$t-unknown-linux-musl/cargo-deny"; \
    tar -xzf "$d/gitleaks.tgz" -C /usr/local/bin --no-same-owner gitleaks; \
    tar -xzf "$d/shellcheck.tgz" -C /usr/local/bin --no-same-owner --strip-components=1 "shellcheck-v$SHELLCHECK_VERSION/shellcheck"; \
    tar -xzf "$d/golangci.tgz" -C /usr/local/bin --no-same-owner --strip-components=1 "golangci-lint-$GOLANGCI_LINT_VERSION-linux-$a/golangci-lint"; \
    tar -xzf "$d/audit.tgz" -C /usr/local/bin --no-same-owner --strip-components=1 "cargo-audit-$t-unknown-linux-gnu-v$CARGO_AUDIT_VERSION/cargo-audit"; \
    tar -xzf "$d/machete.tgz" -C /usr/local/bin --no-same-owner --strip-components=1 "cargo-machete-v$CARGO_MACHETE_VERSION-$t-unknown-linux-musl/cargo-machete"; \
    rm -rf "$d"; \
    chmod 755 /usr/local/bin/just /usr/local/bin/cargo-nextest /usr/local/bin/cargo-deny /usr/local/bin/gitleaks \
      /usr/local/bin/shellcheck /usr/local/bin/golangci-lint /usr/local/bin/cargo-audit /usr/local/bin/cargo-machete; \
    just --version; cargo nextest --version; cargo deny --version; gitleaks version; shellcheck --version; \
    golangci-lint --version; cargo audit --version; cargo machete --version; \
    rm -rf /root/.cache

# Hex and rebar3 are pinned: Hex by version (the CDN's index supplies its sha512), rebar3 by the release escript's
# sha512. `just pins` compares both with the newest release.
ENV MIX_HOME=/opt/mix
ARG HEX_VERSION=2.7.0
# Named EMU_REBAR3_VERSION because the elixir base image sets ENV REBAR3_VERSION: without BuildKit an ENV wins over a
# same-named ARG, and the build would fetch that version against this checksum.
ARG EMU_REBAR3_VERSION=3.28.0
ARG REBAR3_SHA512=33bbd38c624f179a507ea0db611217aa3e9d99b6e65a96cdaebd933224e73af271c4d348171698f69c907dcf4f246757c8ea925a4153048bfdb6c7c5ca0835cf
RUN mix local.hex "$HEX_VERSION" --force \
 && mix local.rebar rebar3 "https://github.com/erlang/rebar3/releases/download/$EMU_REBAR3_VERSION/rebar3" --sha512 "$REBAR3_SHA512" --force

# A build VM (emu build on macOS, D-512) passes a dev session's settings for emu's registry proxy, its only way to npm
# and PyPI; elsewhere they are unset and npm and uv use their own registries.
ARG npm_config_registry
ARG npm_config_audit
ARG UV_DEFAULT_INDEX

# Agent CLIs: installed from image/clis/package-lock.json (exact versions and integrity values for the whole tree),
# with install scripts off. @anthropic-ai/claude-code is the one package that needs its postinstall (it replaces the
# bin stub with the platform's native binary), so `npm rebuild` runs it alone. omp (@oh-my-pi/pi-coding-agent) is a
# Bun script (`#!/usr/bin/env bun`); Bun is the lock's @oven/bun-linux-<arch> package, whose binary is linked as
# /usr/local/bin/bun with no install script. The tree is root-owned and read-only in a session; the bins are linked
# ahead of the agent's own npm prefix on PATH.
COPY clis/package.json clis/package-lock.json /opt/emu-clis/
RUN set -eu; cd /opt/emu-clis; \
    npm ci --omit=dev --ignore-scripts --no-audit --no-fund; \
    npm rebuild @anthropic-ai/claude-code; \
    npm cache clean --force; \
    for b in claude codex gemini omp; do ln -s "/opt/emu-clis/node_modules/.bin/$b" "/usr/local/bin/$b"; done; \
    case "$(dpkg --print-architecture)" in arm64) bun=bun-linux-aarch64 ;; amd64) bun=bun-linux-x64 ;; *) exit 1 ;; esac; \
    ln -s "/opt/emu-clis/node_modules/@oven/$bun/bin/bun" /usr/local/bin/bun; \
    claude --version; codex --version; gemini --version; bun --version; omp --version

# semgrep: a uv venv under /opt from semgrep-requirements.txt, whose wheels are all checked by sha256 (python-dev's
# pattern). `just pins` compares the version with PyPI's. Metrics and the version check are off: the first would be
# refused by the egress proxy anyway, and the second is a request nobody reads. Registry rules (`--config auto`,
# `p/...`) need semgrep.dev, which is not on the allowlist; local rule files work.
COPY semgrep-requirements.txt /tmp/semgrep-requirements.txt
# HOME is /root: nothing here may write into /home/agent, which would seed root-owned files into every session HOME.
RUN set -eu; export HOME=/root UV_CACHE_DIR=/tmp/uv-cache; \
    uv venv --python python3 /opt/semgrep; \
    uv pip install --python /opt/semgrep/bin/python --require-hashes --no-deps -r /tmp/semgrep-requirements.txt; \
    ln -s /opt/semgrep/bin/semgrep /usr/local/bin/semgrep; \
    rm -rf /tmp/semgrep-requirements.txt /tmp/uv-cache /root/.cache; \
    chmod -R a+rX,go-w /opt/semgrep; \
    semgrep --version
ENV SEMGREP_SEND_METRICS=off \
    SEMGREP_ENABLE_VERSION_CHECK=0

RUN useradd -m -u 1000 -s /bin/bash agent \
 && mkdir -p /work && chown agent:agent /work \
 && git config --system safe.directory '*' \
 && git config --system init.defaultBranch main

# Runtime layout: root fs is read-only; /home/agent (per repo) and /work are named volumes. The agent can write
# HOME, so its bin dirs come last on PATH: nothing installed there shadows an image tool by name. The Rust tools are
# the exception: /opt/cargo/bin's rustup proxies run the toolchain under RUSTUP_HOME, in HOME, so emu-entrypoint.sh
# restores the image toolchain's bin links at every start; a rust-toolchain.toml can still select another toolchain.
# Dependency caches live in HOME and build output in /work (policy: docs/reference/build-output.md); uv's cache and
# its .venv sit on different volumes, where hardlinks fail, so it copies instead.
# node-gyp reads NPM_PACKAGE_CONFIG_NODE_GYP_NODEDIR in any case. Upper case takes it past pnpm, which drops npm_*
# variables from a build's environment.
ENV HOME=/home/agent \
    CARGO_HOME=/home/agent/.cargo \
    RUSTUP_HOME=/home/agent/.rustup \
    GOPATH=/home/agent/go \
    GOFLAGS=-buildvcs=false \
    HEX_HOME=/home/agent/.hex \
    UV_CACHE_DIR=/home/agent/.cache/uv \
    UV_LINK_MODE=copy \
    NPM_CONFIG_PREFIX=/home/agent/.npm-global \
    NPM_PACKAGE_CONFIG_NODE_GYP_NODEDIR=/usr/local \
    PATH=/usr/local/bin:/opt/cargo/bin:/usr/local/go/bin:/usr/bin:/bin:/home/agent/.cargo/bin:/home/agent/go/bin:/home/agent/.npm-global/bin
# Debian's /etc/profile resets PATH for login shells (`bash -l`, `su -`); profile.d runs after it and restores the
# image's PATH, which the entrypoint saves as EMU_IMAGE_PATH so an image extension's additions survive too. Without
# the entrypoint (a bare `docker run --entrypoint`), it falls back to this base image's PATH.
RUN printf 'PATH="${EMU_IMAGE_PATH:-%s}"\nexport PATH\n' "$PATH" > /etc/profile.d/emu-path.sh

# The entrypoint seeds the repo's writable RUSTUP_HOME with links to /opt/rustup (which stays read-only) so a pinned
# toolchain, component or target other than the image's installs into HOME over the proxy.
COPY --chmod=755 emu-entrypoint.sh /usr/local/bin/emu-entrypoint
# gemini-cli's system settings, which a session with a key held by the forwarder selects (GEMINI_CLI_SYSTEM_SETTINGS_PATH,
# internal/tool/tool.go); no other session reads it. It selects api-key auth only: folder trust is off through
# GEMINI_CLI_TRUST_WORKSPACE, which emu run sets in every Gemini session.
COPY --chmod=644 gemini-held-key.json /etc/emu-gemini-held-key.json
# omp's settings overlay, which every omp session names in PI_CONFIG_FILES (internal/tool/tool.go): no update or plugin
# check, no model discovery for providers emu does not configure.
COPY --chmod=644 omp-settings.yml /etc/emu-omp-settings.yml
# cargo's source replacement: crates.io through emu's registry proxy (#243), for every directory below /.
COPY --chmod=644 cargo-config.toml /.cargo/config.toml
# uv.lock's clean filter (driver.RegistryEnv names it in core.attributesFile): proxy URLs back to PyPI's (#243).
COPY --chmod=644 registry.gitattributes /etc/emu-registry.gitattributes
ENTRYPOINT ["/usr/local/bin/emu-entrypoint"]
USER agent
WORKDIR /work
CMD ["bash"]
