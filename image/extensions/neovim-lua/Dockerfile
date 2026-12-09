# check=skip=InvalidDefaultArgInFrom
# emu image extension template: a Neovim plugin's gate toolset (#179).
# Adds neovim (upstream build), Lua 5.4, luarocks, busted, luacheck and stylua. Neovim, stylua and the luarocks source
# are pinned in `pins` by version and sha256; the rocks are pinned by version and fetched from luarocks.org at build
# time (luarocks does not check a hash for them). Build: emu build --image <name>.
ARG BASE
FROM ${BASE}
USER root

RUN set -eu; \
    apt-get update; \
    apt-get install -y --no-install-recommends lua5.4 liblua5.4-dev unzip; \
    rm -rf /var/lib/apt/lists/*

ARG NEOVIM_VERSION
ARG NEOVIM_SHA256_AMD64
ARG NEOVIM_SHA256_ARM64
ARG STYLUA_VERSION
ARG STYLUA_SHA256_AMD64
ARG STYLUA_SHA256_ARM64
ARG LUAROCKS_VERSION
ARG LUAROCKS_SHA256
ARG BUSTED_VERSION
ARG LUACHECK_VERSION
# HOME is /root: nvim and luarocks create ~/.cache, ~/.config and ~/.local, which in /home/agent would seed root-owned
# directories into the HOME volume.
RUN set -eu; export HOME=/root; \
    arch="$(dpkg --print-architecture)"; \
    case "$arch" in \
      amd64) n=x86_64 s=x86_64 nsum="$NEOVIM_SHA256_AMD64" ssum="$STYLUA_SHA256_AMD64" ;; \
      arm64) n=arm64 s=aarch64 nsum="$NEOVIM_SHA256_ARM64" ssum="$STYLUA_SHA256_ARM64" ;; \
      *) echo "no pinned binaries for $arch" >&2; exit 1 ;; \
    esac; \
    d="$(mktemp -d)"; gh=https://github.com; \
    fetch() { curl -fsSL --retry 3 -o "$d/$1" "$2"; echo "$3  $d/$1" | sha256sum -c -; }; \
    fetch nvim.tgz "$gh/neovim/neovim/releases/download/v$NEOVIM_VERSION/nvim-linux-$n.tar.gz" "$nsum"; \
    fetch stylua.zip "$gh/JohnnyMorganz/StyLua/releases/download/v$STYLUA_VERSION/stylua-linux-$s.zip" "$ssum"; \
    fetch luarocks.tgz "https://luarocks.org/releases/luarocks-$LUAROCKS_VERSION.tar.gz" "$LUAROCKS_SHA256"; \
    mkdir /opt/nvim; \
    tar -xzf "$d/nvim.tgz" -C /opt/nvim --strip-components=1 --no-same-owner; \
    ln -s /opt/nvim/bin/nvim /usr/local/bin/nvim; \
    unzip -q -o "$d/stylua.zip" -d /usr/local/bin stylua; \
    chmod 755 /usr/local/bin/stylua; \
    tar -xzf "$d/luarocks.tgz" -C "$d"; \
    (cd "$d/luarocks-$LUAROCKS_VERSION" && ./configure --with-lua=/usr --with-lua-include=/usr/include/lua5.4 --lua-version=5.4 >/dev/null && make >/dev/null && make install >/dev/null); \
    luarocks install busted "$BUSTED_VERSION"; \
    luarocks install luacheck "$LUACHECK_VERSION"; \
    rm -rf "$d" /root/.cache /root/.luarocks; \
    nvim --version | head -1; stylua --version; luarocks --version | head -1; busted --version; luacheck --version | head -1

USER agent
