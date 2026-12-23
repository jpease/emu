package vm

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// How emu reaches a Linux guest (DECISIONS D-565). Its VM has no network device. emu-vm run makes an owner-only Unix
// socket for the VM (--ssh-socket) and hands each client a connection to the guest's sshd on vsock port 22; ssh takes it
// through its ProxyCommand, emu-vm ssh-connect. The socket is one VM's alone, so no lease, no neighbour check, no
// bridge and no host pf rules are involved. A macOS guest keeps its NIC and all of those.

// endpoint is where the guest of a VM emu booted is reached: a macOS guest at the leased address of its NIC's MAC, a
// Linux guest through via, the ProxyCommand of its VM's socket, with name for messages.
type endpoint struct {
	mac       string
	name, via string
}

func (e endpoint) String() string {
	if e.via != "" {
		return e.name
	}
	return normMAC(e.mac)
}

// sshSocketName is a Linux VM's ssh socket in its directory.
const sshSocketName = "ssh.sock"

// newSSHSocket is the path for a Linux VM's ssh socket in a fresh 0700 directory under $EMU_TMP, which the caller
// removes once the VM has stopped.
func newSSHSocket(c *config.Config) (string, error) {
	dir, err := c.MkTemp(config.TempVMSock, 0o700)
	if err != nil {
		return "", err
	}
	sock, err := helperSocket(dir, sshSocketName, "Linux VM")
	if err != nil {
		_ = os.RemoveAll(dir)
	}
	return sock, err
}

// sshSocketArgs are emu-vm run's flags that make sock.
func sshSocketArgs(sock string) []string { return []string{"--ssh-socket", sock} }

// linuxEndpoint is the guest of the VM that emu-vm at exe runs from bundle with its ssh socket at sock.
func linuxEndpoint(exe, sock, bundle string) endpoint {
	return endpoint{name: filepath.Base(bundle), via: sshVia(exe, sock)}
}

// sshVia is the ProxyCommand that takes a connection from sock: a shell command line in which ssh expands "%".
func sshVia(exe, sock string) string {
	return strings.ReplaceAll(remoteCommand(exe, "ssh-connect", sock), "%", "%%")
}

// sshEnv is the environment of every ssh emu starts. ssh runs a ProxyCommand with $SHELL, whose startup files (zsh
// reads ~/.zshenv even for -c) could write into the socket the command answers on.
func sshEnv() []string { return append(os.Environ(), "SHELL=/bin/sh") }

// vsockFile marks a Linux bundle whose guest answers ssh on vsock: emu vm golden linux writes it once the guest's first
// boot has shown that the image has the unit (firstBoot), and every clone carries it.
const vsockFile = "SSHOverVsock"

func sshOverVsock(bundle string) bool { return exists(filepath.Join(bundle, vsockFile)) }

func markSSHOverVsock(bundle string) error {
	return os.WriteFile(filepath.Join(bundle, vsockFile), nil, 0o600)
}

// noVsockWhy says why no VM boots from a golden or build bundle made before Linux VMs lost their network device.
func noVsockWhy(bundle string) string {
	return filepath.Base(bundle) + " was made from a Linux image that answers ssh only over a network device, which emu's Linux VMs no longer have"
}

// checkVsock refuses such a bundle, naming the command that makes a new one.
func checkVsock(bundle string) error {
	if sshOverVsock(bundle) {
		return nil
	}
	return sys.Refuse(noVsockWhy(bundle), "emu vm golden linux")
}

// checkVsockClone refuses to recover such a session clone: nothing of this emu's reaches its guest, and the clone, which
// holds the session's work, stays for the emu that made it.
func checkVsockClone(clone string) error {
	if sshOverVsock(clone) {
		return nil
	}
	return sys.Errorf("%s; its work is still in it: export it with the emu that made it, 0.5.0 or a later build from before this change, by running that emu's emu import on the repo",
		noVsockWhy(clone))
}

// linuxUplinks defines the shell function uplinks ROOT, which prints a line for each thing in a Linux guest that leads
// out of it (D-565), read under ROOT ("" in a guest): an interface with a device behind it (a NIC; the loopback and
// Docker's bridges and veths have none), and a default route. It prints one too when it cannot look.
const linuxUplinks = `uplinks() {
  if ! [ -e "$1/sys/class/net/lo" ] || ! [ -r "$1/proc/net/route" ]; then echo "its interfaces and routes cannot be read"; return 0; fi
  for i in "$1"/sys/class/net/*; do
    if [ -e "$i/device" ] || [ -L "$i/device" ]; then echo "the network device ${i##*/}"; fi
  done
  while read -r dev dst _ _ _ _ _ mask _; do
    if [ "$dst/$mask" = 00000000/00000000 ]; then echo "a default route on $dev"; fi
  done <"$1/proc/net/route"
  if ! [ -r "$1/proc/net/ipv6_route" ]; then return 0; fi
  while read -r dst len _ _ _ _ _ _ _ dev _; do
    if [ "$dst/$len" = 00000000000000000000000000000000/00 ] && [ "$dev" != lo ]; then echo "an IPv6 default route on $dev"; fi
  done <"$1/proc/net/ipv6_route"
}`
