package sys

import "syscall"

// ioctlReadTermios is the ioctl that reads a terminal's attributes (IsTTY). The package builds for Linux because the
// MCP gateway's image (image/mcpgw/Dockerfile) compiles it.
const ioctlReadTermios = syscall.TCGETS

// ioctlWriteTermios is the ioctl that sets a terminal's attributes (MakeRaw).
const ioctlWriteTermios = syscall.TCSETS
