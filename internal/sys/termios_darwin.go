package sys

import "syscall"

// ioctlReadTermios is the ioctl that reads a terminal's attributes (IsTTY).
const ioctlReadTermios = syscall.TIOCGETA

// ioctlWriteTermios is the ioctl that sets a terminal's attributes (MakeRaw).
const ioctlWriteTermios = syscall.TIOCSETA
