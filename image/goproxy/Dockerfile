# emu-goproxy: the Go module proxy (cmd/emu-goproxy, internal/goproxy) that dev sessions use as GOPROXY, one shared
# container in the proxy's compose project. The final image holds the static binary and the CA roots only; compose runs
# it as the host user so it can write the bind-mounted cache. emu build and emu up build it with emu's assets root as
# the context (Dockerfile.dockerignore limits it to the sources). The Go image is the one image/Dockerfile pins.
ARG GO_IMAGE=golang:1.27-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY internal/goproxy internal/goproxy
COPY cmd/emu-goproxy cmd/emu-goproxy
# The proxy uses the standard library only, so a bare module stands in for emu's go.mod.
RUN go mod init github.com/jpease/emu \
    && CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/emu-goproxy ./cmd/emu-goproxy

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/emu-goproxy /emu-goproxy
USER 65532:65532
EXPOSE 3150
ENTRYPOINT ["/emu-goproxy"]
