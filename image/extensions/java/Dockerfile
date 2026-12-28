# check=skip=InvalidDefaultArgInFrom
# emu image extension template: a JDK with Maven and Gradle (#475).
# Adds Eclipse Temurin, Maven and Gradle, and the settings that send both to emu's registry proxy. Each download is
# pinned in `pins` by version and by the digest its vendor publishes beside it.
# Build: emu build <name>.
ARG BASE
FROM ${BASE}
USER root

ARG JDK_VERSION
ARG JDK_SHA256_AMD64
ARG JDK_SHA256_ARM64
ARG MAVEN_VERSION
ARG MAVEN_SHA512
ARG GRADLE_VERSION
ARG GRADLE_SHA256
# MAVEN_ARGS reaches every Maven from 3.9 on, the one ./mvnw downloads included. Gradle runs the scripts in its init.d.
ENV JAVA_HOME=/opt/java \
    MAVEN_ARGS="-gs /etc/emu-maven-settings.xml"
COPY --chmod=644 emu-maven-settings.xml /etc/emu-maven-settings.xml
# HOME is /root: the version checks write caches, which in /home/agent would seed root-owned files into the HOME volume.
RUN set -eu; export HOME=/root GRADLE_USER_HOME=/tmp/gradle-home; \
    case "$(dpkg --print-architecture)" in \
      amd64) a=x64 sum="$JDK_SHA256_AMD64" ;; \
      arm64) a=aarch64 sum="$JDK_SHA256_ARM64" ;; \
      *) echo "no pinned JDK for this architecture" >&2; exit 1 ;; \
    esac; \
    major="${JDK_VERSION%%[.+]*}"; \
    file="OpenJDK${major}U-jdk_${a}_linux_hotspot_$(echo "$JDK_VERSION" | tr + _).tar.gz"; \
    d="$(mktemp -d)"; \
    curl -fsSL --retry 3 -o "$d/jdk.tgz" "https://github.com/adoptium/temurin${major}-binaries/releases/download/jdk-$(echo "$JDK_VERSION" | sed 's/+/%2B/')/$file"; \
    echo "$sum  $d/jdk.tgz" | sha256sum -c -; \
    curl -fsSL --retry 3 -o "$d/maven.tgz" "https://archive.apache.org/dist/maven/maven-3/$MAVEN_VERSION/binaries/apache-maven-$MAVEN_VERSION-bin.tar.gz"; \
    echo "$MAVEN_SHA512  $d/maven.tgz" | sha512sum -c -; \
    curl -fsSL --retry 3 -o "$d/gradle.zip" "https://github.com/gradle/gradle-distributions/releases/download/v$GRADLE_VERSION/gradle-$GRADLE_VERSION-bin.zip"; \
    echo "$GRADLE_SHA256  $d/gradle.zip" | sha256sum -c -; \
    mkdir /opt/java /opt/maven; \
    tar -xzf "$d/jdk.tgz" -C /opt/java --no-same-owner --strip-components=1; \
    tar -xzf "$d/maven.tgz" -C /opt/maven --no-same-owner --strip-components=1; \
    unzip -q "$d/gradle.zip" -d "$d"; mv "$d/gradle-$GRADLE_VERSION" /opt/gradle; \
    rm -rf "$d"; \
    chmod -R a+rX,go-w /opt/java /opt/maven /opt/gradle; \
    ln -s /opt/java/bin/* /opt/maven/bin/mvn /opt/gradle/bin/gradle /usr/local/bin/; \
    java -version; mvn --version; gradle --version; \
    rm -rf /root/.m2 /root/.gradle /tmp/gradle-home
COPY --chmod=644 emu.init.gradle /opt/gradle/init.d/emu.init.gradle
USER agent
