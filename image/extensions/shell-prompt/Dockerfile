# check=skip=InvalidDefaultArgInFrom
# emu image extension template: a shell-prompt project's gate toolset (#95).
# Adds fish 4.x (upstream static build; Debian's is older), zsh, actionlint, prek, starship, and the
# x86_64-pc-windows-gnu Rust target with the mingw-w64 C toolchain for Windows cargo checks. shellcheck, cargo-audit,
# cargo-machete, lsof, cargo-nextest, cargo-deny, just and gitleaks come from the base image. Every release download
# is pinned in `pins` by version and sha256; the Rust target is the base image's toolchain's, verified by rustup
# against the channel manifest. Build: emu build --image <name>.
ARG BASE
FROM ${BASE}
USER root

RUN set -eu; \
    apt-get update; \
    apt-get install -y --no-install-recommends zsh xz-utils gcc-mingw-w64-x86-64-posix; \
    rm -rf /var/lib/apt/lists/*; \
    x86_64-w64-mingw32-gcc --version >/dev/null

# Into the image's read-only toolchain in /opt/rustup. A repo's HOME seeded from an image without the target keeps its
# own links until `rustup target add x86_64-pc-windows-gnu` in a session brings it in (image/extensions/README.md).
RUN RUSTUP_HOME=/opt/rustup CARGO_HOME=/opt/cargo rustup target add x86_64-pc-windows-gnu \
 && chmod -R a+rX /opt/rustup

ARG FISH_VERSION
ARG FISH_SHA256_AMD64
ARG FISH_SHA256_ARM64
ARG ACTIONLINT_VERSION
ARG ACTIONLINT_SHA256_AMD64
ARG ACTIONLINT_SHA256_ARM64
ARG PREK_VERSION
ARG PREK_SHA256_AMD64
ARG PREK_SHA256_ARM64
ARG STARSHIP_VERSION
ARG STARSHIP_SHA256_AMD64
ARG STARSHIP_SHA256_ARM64
# HOME is /root: fish and prek create ~/.config, ~/.local and ~/.cache, which in /home/agent would seed root-owned
# directories into the HOME volume.
RUN set -eu; export HOME=/root; \
    arch="$(dpkg --print-architecture)"; \
    case "$arch" in \
      amd64) x=x86_64 g=amd64 ;; \
      arm64) x=aarch64 g=arm64 ;; \
      *) echo "no pinned tool binaries for $arch" >&2; exit 1 ;; \
    esac; \
    pick() { if [ "$arch" = amd64 ]; then echo "$1"; else echo "$2"; fi; }; \
    d="$(mktemp -d)"; gh=https://github.com; \
    fetch() { curl -fsSL --retry 3 -o "$d/$1" "$2"; echo "$3  $d/$1" | sha256sum -c -; }; \
    fetch fish.txz "$gh/fish-shell/fish-shell/releases/download/$FISH_VERSION/fish-$FISH_VERSION-linux-$x.tar.xz" "$(pick "$FISH_SHA256_AMD64" "$FISH_SHA256_ARM64")"; \
    fetch actionlint.tgz "$gh/rhysd/actionlint/releases/download/v$ACTIONLINT_VERSION/actionlint_${ACTIONLINT_VERSION}_linux_$g.tar.gz" "$(pick "$ACTIONLINT_SHA256_AMD64" "$ACTIONLINT_SHA256_ARM64")"; \
    fetch prek.tgz "$gh/j178/prek/releases/download/v$PREK_VERSION/prek-$x-unknown-linux-musl.tar.gz" "$(pick "$PREK_SHA256_AMD64" "$PREK_SHA256_ARM64")"; \
    fetch starship.tgz "$gh/starship/starship/releases/download/v$STARSHIP_VERSION/starship-$x-unknown-linux-musl.tar.gz" "$(pick "$STARSHIP_SHA256_AMD64" "$STARSHIP_SHA256_ARM64")"; \
    tar -xJf "$d/fish.txz" -C /usr/local/bin --no-same-owner fish; \
    ln -s fish /usr/local/bin/fish_indent; \
    ln -s fish /usr/local/bin/fish_key_reader; \
    tar -xzf "$d/actionlint.tgz" -C /usr/local/bin --no-same-owner actionlint; \
    tar -xzf "$d/prek.tgz" -C /usr/local/bin --no-same-owner --strip-components=1 "prek-$x-unknown-linux-musl/prek"; \
    tar -xzf "$d/starship.tgz" -C /usr/local/bin --no-same-owner starship; \
    rm -rf "$d"; \
    chmod 755 /usr/local/bin/fish /usr/local/bin/actionlint /usr/local/bin/prek /usr/local/bin/starship; \
    fish --version; fish_indent --version; actionlint -version; prek --version; starship --version

USER agent
