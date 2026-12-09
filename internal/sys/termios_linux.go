package sys

import "syscall"

// ioctlReadTermios is the ioctl that reads a terminal's attributes (IsTTY). The package builds for Linux because the
// MCP gateway's image (image/mcpgw/Dockerfile) compiles it.
const ioctlReadTermios = syscall.TCGETS
