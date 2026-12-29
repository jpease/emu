# check=skip=InvalidDefaultArgInFrom
# emu image extension template: Ruby with Bundler (#475).
# Builds Ruby from its source release, since ruby-lang.org publishes no Linux binaries, and adds the RubyGems defaults
# that send gem and Bundler to emu's registry proxy. The download is pinned in `pins` by version and by the sha256 its
# vendor publishes. The headers stay in the image, so gems with native extensions compile in a session.
# Build: emu build <name>.
ARG BASE
FROM ${BASE}
USER root

ARG RUBY_VERSION
ARG RUBY_SHA256
# Gems install into HOME, since the image is read-only in a session. Their commands come last on PATH, so none replaces
# a tool of the image.
ENV GEM_HOME=/home/agent/.gems \
    PATH=$PATH:/home/agent/.gems/bin
# rustc, from the image's toolchain, lets configure include the YJIT compiler.
RUN set -eu; export HOME=/root RUSTUP_HOME=/opt/rustup; unset GEM_HOME; \
    apt-get update; \
    apt-get install -y --no-install-recommends libyaml-dev libffi-dev zlib1g-dev; \
    rm -rf /var/lib/apt/lists/*; \
    d="$(mktemp -d)"; \
    curl -fsSL --retry 3 -o "$d/ruby.tgz" "https://cache.ruby-lang.org/pub/ruby/${RUBY_VERSION%.*}/ruby-$RUBY_VERSION.tar.gz"; \
    echo "$RUBY_SHA256  $d/ruby.tgz" | sha256sum -c -; \
    tar -xzf "$d/ruby.tgz" -C "$d" --no-same-owner --strip-components=1; \
    ( cd "$d"; ./configure --prefix=/usr/local --disable-install-doc; make -j "$(nproc)"; make install ); \
    rm -rf "$d" /root/.cache; \
    ruby --version; bundle --version; \
    ruby -e 'require "openssl"; require "psych"; require "fiddle"; require "zlib"'
# COPY gives a directory it makes the mode of the file, and only root could then enter it.
RUN mkdir -p /usr/local/lib/ruby/site_ruby/rubygems/defaults
COPY --chmod=644 operating_system.rb /usr/local/lib/ruby/site_ruby/rubygems/defaults/operating_system.rb
USER agent
