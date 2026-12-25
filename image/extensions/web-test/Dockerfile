# check=skip=InvalidDefaultArgInFrom
# emu image extension template: web test tooling for a full-stack repo with a browser suite (#75).
# Adds Chromium (Firefox and WebKit on request: PLAYWRIGHT_BROWSERS in `pins`) with Playwright's system libraries, a
# PostgreSQL server the session starts itself (emu-pg; no Docker socket), pnpm, dotenvx, goose, ast-grep, nc and rsync.
# just, gitleaks, golangci-lint and lsof come from the base image.
# Every download happens here, at build time, pinned in `pins`; set the versions there to the repo's own pins
# (mise.toml, packageManager, @playwright/test, the compose file's postgres tag) before building.
# Build: emu build <name>. Runtime user, read-only root and HOME volume are the base image's.
ARG BASE
ARG PLAYWRIGHT_NODE_IMAGE

# Stage 1: Playwright's browser download. Playwright up to 1.59 extracts its archives with a yauzl that hangs forever
# on Node 24.16 and later (#177; the base image's Node is 26), so the download runs on the Node 22 LTS image from
# `pins`. `timeout` turns any other stall into a build failure that says so.
FROM ${PLAYWRIGHT_NODE_IMAGE} AS playwright-browsers
# No default: on macOS emu's build VM reaches npm only through the registry proxy this names (docs/reference/images.md).
ARG PLAYWRIGHT_VERSION
ARG npm_config_registry
ARG PLAYWRIGHT_BROWSERS
ENV PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright
RUN set -eu; \
    export HOME=/root npm_config_cache=/tmp/npm-cache; \
    browsers=""; \
    for b in $(echo "$PLAYWRIGHT_BROWSERS" | tr ',' ' '); do \
      case "$b" in chromium|firefox|webkit) browsers="$browsers $b" ;; *) echo "PLAYWRIGHT_BROWSERS: $b is not chromium, firefox or webkit" >&2; exit 1 ;; esac; \
    done; \
    [ -n "$browsers" ] || { echo "PLAYWRIGHT_BROWSERS is empty" >&2; exit 1; }; \
    rc=0; timeout 900 npx -y --ignore-scripts "playwright@$PLAYWRIGHT_VERSION" install $browsers || rc=$?; \
    if [ "$rc" -ne 0 ]; then \
      echo "playwright@$PLAYWRIGHT_VERSION install$browsers failed (exit $rc; 124 = over 15 minutes, a stalled download or extraction)" >&2; \
      exit "$rc"; \
    fi; \
    chmod -R a+rX "$PLAYWRIGHT_BROWSERS_PATH"

# Stage 2: the extension proper, on the base image.
FROM ${BASE}
USER root

# PostgreSQL from the PGDG apt repository (the Debian release's own is older), its signing key checked by sha256. No
# cluster is created here: emu-pg creates one in HOME on first use.
ARG POSTGRES_MAJOR
ARG PGDG_ASC_SHA256
RUN set -eu; \
    codename="$(. /etc/os-release && echo "$VERSION_CODENAME")"; \
    curl -fsSL --retry 3 -o /tmp/pgdg.asc https://www.postgresql.org/media/keys/ACCC4CF8.asc; \
    echo "$PGDG_ASC_SHA256  /tmp/pgdg.asc" | sha256sum -c -; \
    install -d /usr/share/postgresql-common/pgdg /etc/postgresql-common; \
    mv /tmp/pgdg.asc /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc; \
    echo "deb [signed-by=/usr/share/postgresql-common/pgdg/apt.postgresql.org.asc] https://apt.postgresql.org/pub/repos/apt $codename-pgdg main" \
      > /etc/apt/sources.list.d/pgdg.list; \
    echo 'create_main_cluster = false' > /etc/postgresql-common/createcluster.conf; \
    apt-get update; \
    apt-get install -y --no-install-recommends "postgresql-$POSTGRES_MAJOR" netcat-openbsd rsync; \
    rm -rf /var/lib/apt/lists/*; \
    "/usr/lib/postgresql/$POSTGRES_MAJOR/bin/postgres" --version
ENV PG_MAJOR=${POSTGRES_MAJOR} \
    PATH=/usr/lib/postgresql/${POSTGRES_MAJOR}/bin:${PATH}
COPY --chmod=755 emu-pg /usr/local/bin/emu-pg

# Chromium (and its headless shell) from the download stage, and the system libraries Playwright installs through apt
# (install-deps downloads nothing but its npm package). The browsers live read-only in /opt/ms-playwright; the repo's
# @playwright/test must be the same version, or the session looks for another browser build (see
# image/extensions/README.md). npm's cache goes to /tmp, not HOME.
# No default: on macOS emu's build VM reaches npm only through the registry proxy this names (docs/reference/images.md).
ARG PLAYWRIGHT_VERSION
ARG npm_config_registry
ARG PLAYWRIGHT_BROWSERS
ENV PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright
COPY --from=playwright-browsers /opt/ms-playwright /opt/ms-playwright
RUN set -eu; \
    export HOME=/root npm_config_cache=/tmp/npm-cache NPM_CONFIG_PREFIX=/usr/local; \
    browsers=""; \
    for b in $(echo "$PLAYWRIGHT_BROWSERS" | tr ',' ' '); do \
      case "$b" in chromium|firefox|webkit) browsers="$browsers $b" ;; *) echo "PLAYWRIGHT_BROWSERS: $b is not chromium, firefox or webkit" >&2; exit 1 ;; esac; \
    done; \
    [ -n "$browsers" ] || { echo "PLAYWRIGHT_BROWSERS is empty" >&2; exit 1; }; \
    timeout 900 npx -y --ignore-scripts "playwright@$PLAYWRIGHT_VERSION" install-deps $browsers; \
    rm -rf /tmp/npm-cache /root/.npm /var/lib/apt/lists/*

# Release binaries, each checked against its pinned sha256 for this architecture. HOME is /root here: a version check
# that writes a cache in /home/agent would seed root-owned directories into the HOME volume.
ARG PNPM_VERSION
ARG PNPM_SHA256_AMD64
ARG PNPM_SHA256_ARM64
ARG DOTENVX_VERSION
ARG DOTENVX_SHA256_AMD64
ARG DOTENVX_SHA256_ARM64
ARG GOOSE_VERSION
ARG GOOSE_SHA256_AMD64
ARG GOOSE_SHA256_ARM64
ARG AST_GREP_VERSION
ARG AST_GREP_SHA256_AMD64
ARG AST_GREP_SHA256_ARM64
RUN set -eu; export HOME=/root; \
    arch="$(dpkg --print-architecture)"; \
    case "$arch" in \
      amd64) x=x86_64 n=x64 gs=x86_64 ;; \
      arm64) x=aarch64 n=arm64 gs=arm64 ;; \
      *) echo "no pinned tool binaries for $arch" >&2; exit 1 ;; \
    esac; \
    pick() { if [ "$arch" = amd64 ]; then echo "$1"; else echo "$2"; fi; }; \
    d="$(mktemp -d)"; gh=https://github.com; \
    fetch() { curl -fsSL --retry 3 -o "$d/$1" "$2"; echo "$3  $d/$1" | sha256sum -c -; }; \
    fetch pnpm.tgz "$gh/pnpm/pnpm/releases/download/v$PNPM_VERSION/pnpm-linux-$n.tar.gz" "$(pick "$PNPM_SHA256_AMD64" "$PNPM_SHA256_ARM64")"; \
    fetch dotenvx.tgz "$gh/dotenvx/dotenvx/releases/download/v$DOTENVX_VERSION/dotenvx-$DOTENVX_VERSION-linux-$x.tar.gz" "$(pick "$DOTENVX_SHA256_AMD64" "$DOTENVX_SHA256_ARM64")"; \
    fetch goose "$gh/pressly/goose/releases/download/v$GOOSE_VERSION/goose_linux_$gs" "$(pick "$GOOSE_SHA256_AMD64" "$GOOSE_SHA256_ARM64")"; \
    fetch ast-grep.zip "$gh/ast-grep/ast-grep/releases/download/$AST_GREP_VERSION/app-$x-unknown-linux-gnu.zip" "$(pick "$AST_GREP_SHA256_AMD64" "$AST_GREP_SHA256_ARM64")"; \
    mkdir -p /opt/pnpm; \
    tar -xzf "$d/pnpm.tgz" -C /opt/pnpm --no-same-owner; \
    ln -s /opt/pnpm/pnpm /usr/local/bin/pnpm; \
    tar -xzf "$d/dotenvx.tgz" -C /usr/local/bin --no-same-owner ./dotenvx; \
    install -m 755 "$d/goose" /usr/local/bin/goose; \
    unzip -q -o "$d/ast-grep.zip" ast-grep -d /usr/local/bin; \
    rm -rf "$d"; \
    chmod -R a+rX /opt/pnpm; \
    chmod 755 /usr/local/bin/dotenvx /usr/local/bin/ast-grep; \
    pnpm --version; dotenvx --version; goose --version; ast-grep --version

USER agent
