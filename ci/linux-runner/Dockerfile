# A self-hosted GitHub Actions runner for this repo's Linux job: Go 1.27 plus the Actions runner agent, running
# as an unprivileged user (a root runner makes tests that check directory permissions see every path as writable).
# Build and launch it with ci/linux-runner/register.sh, which supplies the release version, its SHA-256 and a
# short-lived registration token.
FROM golang:1.27

ARG RUNNER_VERSION
ARG RUNNER_SHA256
ARG RUNNER_ARCH=arm64

RUN test -n "${RUNNER_VERSION}" && test -n "${RUNNER_SHA256}" \
    && useradd --create-home --uid 1001 runner \
    && mkdir -p /actions-runner/_work \
    && curl -fsSL -o /tmp/runner.tar.gz \
        "https://github.com/actions/runner/releases/download/v${RUNNER_VERSION}/actions-runner-linux-${RUNNER_ARCH}-${RUNNER_VERSION}.tar.gz" \
    && echo "${RUNNER_SHA256}  /tmp/runner.tar.gz" | sha256sum -c - \
    && tar xzf /tmp/runner.tar.gz -C /actions-runner \
    && rm /tmp/runner.tar.gz \
    && apt-get update \
    && /actions-runner/bin/installdependencies.sh \
    && rm -rf /var/lib/apt/lists/* \
    && chown -R runner:runner /actions-runner

COPY entrypoint.sh /usr/local/bin/runner-entrypoint.sh
USER runner
WORKDIR /actions-runner
ENTRYPOINT ["/usr/local/bin/runner-entrypoint.sh"]
