# check=skip=InvalidDefaultArgInFrom
# emu image extension template: an audio-plugin Rust workspace (#87).
# Adds the native headers nih-plug style crates link even without an editor (ALSA, JACK, OpenGL, X11/XCB, xkbcommon)
# and python3-dev for Python C extensions (pyworld). cargo-nextest, cargo-deny, just and gitleaks come from the base
# image. The packages come from the base image's Debian release at build time, like the base image's own apt line.
# Build: emu build --image <name>.
ARG BASE
FROM ${BASE}
USER root
RUN set -eu; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
      libasound2-dev libjack-jackd2-dev libgl-dev libx11-xcb-dev libxcb1-dev libxcb-dri2-0-dev libxcb-icccm4-dev \
      libxcursor-dev libxkbcommon-dev libxcb-shape0-dev libxcb-xfixes0-dev python3-dev; \
    rm -rf /var/lib/apt/lists/*; \
    pkg-config --exists alsa jack gl x11-xcb xcb xcursor xkbcommon; \
    ls /usr/include/python3*/Python.h
USER agent
