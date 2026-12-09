# emu-mcpgw: the MCP gateway (cmd/emu-mcpgw, internal/mcpgw) that runs beside a docker session and holds the access
# tokens of the MCP servers the repo's policy enables. The final image holds the static binary and the CA roots only,
# and runs as a non-root user. emu build and emu up build it with emu's assets root as the context
# (Dockerfile.dockerignore limits it to the sources). The Go image is the one image/Dockerfile pins.
ARG GO_IMAGE=golang:1.27-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY internal/keyproxy internal/keyproxy
COPY internal/sys internal/sys
COPY internal/mcpgw internal/mcpgw
COPY cmd/emu-mcpgw cmd/emu-mcpgw
# The gateway uses the standard library only, so a bare module stands in for emu's go.mod.
RUN go mod init github.com/jpease/emu \
    && CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/emu-mcpgw ./cmd/emu-mcpgw

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/emu-mcpgw /emu-mcpgw
USER 65532:65532
ENTRYPOINT ["/emu-mcpgw"]
