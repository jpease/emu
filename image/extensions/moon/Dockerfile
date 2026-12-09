# check=skip=InvalidDefaultArgInFrom
# emu image extension template: the moon task runner (#179).
# Adds moon (upstream glibc build) for repos whose justfile or gate runs `moon run ...` (wlf-cli). cargo, nextest,
# cargo-deny, cargo-audit and cargo-machete, which that repo's moon tasks call, come from the base image. Download
# pinned in `pins` by version and sha256.
# Build: emu build --image <name>.
ARG BASE
FROM ${BASE}
USER root

ARG MOON_VERSION
ARG MOON_SHA256_AMD64
ARG MOON_SHA256_ARM64
# HOME is /root: moon writes ~/.moon on every run, which in /home/agent would seed root-owned files into the HOME volume.
RUN set -eu; export HOME=/root; \
    case "$(dpkg --print-architecture)" in \
      amd64) x=x86_64 sum="$MOON_SHA256_AMD64" ;; \
      arm64) x=aarch64 sum="$MOON_SHA256_ARM64" ;; \
      *) echo "no pinned moon binary for this architecture" >&2; exit 1 ;; \
    esac; \
    d="$(mktemp -d)"; \
    curl -fsSL --retry 3 -o "$d/moon.txz" "https://github.com/moonrepo/moon/releases/download/v$MOON_VERSION/moon_cli-$x-unknown-linux-gnu.tar.xz"; \
    echo "$sum  $d/moon.txz" | sha256sum -c -; \
    tar -xJf "$d/moon.txz" -C /usr/local/bin --no-same-owner --strip-components=1; \
    rm -rf "$d"; \
    chmod 755 /usr/local/bin/moon; \
    moon --version; rm -rf /root/.moon
USER agent
