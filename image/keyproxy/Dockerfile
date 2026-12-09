# emu-keyproxy: the provider key forwarder (cmd/emu-keyproxy, internal/keyproxy) that runs beside a session and holds
# its provider key. The final image holds the static binary and the CA roots only, and runs as a non-root user.
# emu build and emu up build it with emu's assets root as the context (Dockerfile.dockerignore limits it to the sources).
# The Go image is the one image/Dockerfile pins.
ARG GO_IMAGE=golang:1.27-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY internal/keyproxy internal/keyproxy
COPY cmd/emu-keyproxy cmd/emu-keyproxy
# The forwarder uses the standard library only, so a bare module stands in for emu's go.mod.
RUN go mod init github.com/jpease/emu \
    && CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/emu-keyproxy ./cmd/emu-keyproxy

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/emu-keyproxy /emu-keyproxy
USER 65532:65532
ENTRYPOINT ["/emu-keyproxy"]
