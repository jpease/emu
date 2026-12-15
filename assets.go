// Package emu holds the files the emu binary ships with: the proxy's compose file and allowlists, the agent image's
// Dockerfile, the key forwarder's, the MCP gateway's and the Go module proxy's Dockerfiles and sources, and the macOS
// VM route's host helper. internal/config writes them to disk on use, so the binary needs no checkout.
package emu

import "embed"

// Assets is compose.yaml, image/, proxy/, vm/host/, the key forwarder's sources (cmd/emu-keyproxy/,
// internal/keyproxy/), the MCP gateway's (cmd/emu-mcpgw/, internal/mcpgw/, internal/sys/) and the Go module proxy's
// (cmd/emu-goproxy/, internal/goproxy/) as of the build. Only vm/host/ of the Swift package vm/ ships: emu-vm is built
// and installed beside emu instead. The sources ship because emu builds the forwarder's, the gateway's and the Go
// module proxy's images (image/keyproxy/Dockerfile, image/mcpgw/Dockerfile, image/goproxy/Dockerfile) from them.
//
//go:embed compose.yaml image proxy vm/host cmd/emu-keyproxy internal/keyproxy cmd/emu-mcpgw internal/mcpgw internal/sys cmd/emu-goproxy internal/goproxy
var Assets embed.FS

// ImagePin is image.pin: the published session image for the image/ assets it names, by registry digest (DECISIONS
// D-162). It is not among Assets, so a new pin changes neither asset digest.
//
//go:embed image.pin
var ImagePin string

// LinuxImagePin is linux-image.pin: the published Linux guest image for the vm/host/guest/linux assets it names, by
// manifest digest (DECISIONS D-390). Like ImagePin it is not among Assets.
//
//go:embed linux-image.pin
var LinuxImagePin string
