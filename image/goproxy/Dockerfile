# emu-goproxy: the Go module proxy (cmd/emu-goproxy, internal/goproxy) that dev sessions use as GOPROXY, one shared
# container in the proxy's compose project. The final image holds the static binary and the CA roots only; compose runs
# it as the host user so it can write the bind-mounted cache. emu build and emu up build it with emu's assets root as
# the context (Dockerfile.dockerignore limits it to the sources). The Go image is the one image/Dockerfile pins.
ARG GO_IMAGE=golang:1.27-trixie@sha256:0927a69e8e51ee2a7c8a9eebd81faf0dc9b363f3192a7e84f8c9b41635565f3c

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY internal/keyproxy internal/keyproxy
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
