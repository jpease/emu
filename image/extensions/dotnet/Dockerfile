# check=skip=InvalidDefaultArgInFrom
# emu image extension template: the .NET SDK (#475).
# Adds the SDK and the NuGet configuration that sends a restore to emu's registry proxy. The download is pinned in `pins`
# by version and by the sha512 its vendor publishes.
# Build: emu build <name>.
ARG BASE
FROM ${BASE}
USER root

ARG DOTNET_SDK_VERSION
ARG DOTNET_SHA512_AMD64
ARG DOTNET_SHA512_ARM64
# RestoreConfigFile is the MSBuild property that names the one NuGet configuration a restore reads.
ENV DOTNET_ROOT=/opt/dotnet \
    DOTNET_CLI_TELEMETRY_OPTOUT=1 \
    DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=1 \
    DOTNET_NOLOGO=1 \
    RestoreConfigFile=/etc/emu-nuget.config \
    PATH=$PATH:/home/agent/.dotnet/tools
COPY --chmod=644 emu-nuget.config /etc/emu-nuget.config
# libicu-dev brings the ICU library of the image's Debian release, which .NET loads for its cultures.
# HOME is /root: dotnet writes there on its first run, which in /home/agent would seed root-owned files into the HOME volume.
RUN set -eu; export HOME=/root; \
    case "$(dpkg --print-architecture)" in \
      amd64) a=x64 sum="$DOTNET_SHA512_AMD64" ;; \
      arm64) a=arm64 sum="$DOTNET_SHA512_ARM64" ;; \
      *) echo "no pinned .NET SDK for this architecture" >&2; exit 1 ;; \
    esac; \
    apt-get update; \
    apt-get install -y --no-install-recommends libicu-dev; \
    rm -rf /var/lib/apt/lists/*; \
    d="$(mktemp -d)"; \
    curl -fsSL --retry 3 -o "$d/dotnet.tgz" "https://builds.dotnet.microsoft.com/dotnet/Sdk/$DOTNET_SDK_VERSION/dotnet-sdk-$DOTNET_SDK_VERSION-linux-$a.tar.gz"; \
    echo "$sum  $d/dotnet.tgz" | sha512sum -c -; \
    mkdir /opt/dotnet; \
    tar -xzf "$d/dotnet.tgz" -C /opt/dotnet --no-same-owner; \
    rm -rf "$d"; \
    chmod -R a+rX,go-w /opt/dotnet; \
    ln -s /opt/dotnet/dotnet /usr/local/bin/dotnet; \
    dotnet --info; \
    rm -rf /root/.dotnet /root/.nuget /root/.local/share/NuGet /tmp/NuGetScratch* /tmp/.dotnet
USER agent
