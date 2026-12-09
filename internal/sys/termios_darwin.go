package sys

import "syscall"

// ioctlReadTermios is the ioctl that reads a terminal's attributes (IsTTY).
const ioctlReadTermios = syscall.TIOCGETA
