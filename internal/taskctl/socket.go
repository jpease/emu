package taskctl

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	toolpkg "github.com/jpease/emu/internal/tool"
)

// maxSocketPath is the longest Unix socket path macOS takes: sun_path holds 104 bytes with the terminating NUL.
const maxSocketPath = 103

// socketDir is where the control sockets live: $EMU_STATE/host, owner-only. emu writes there and the lead tool's
// sandbox profile allows only connecting to one socket in it, never writing, so a confined agent cannot replace it.
func socketDir(c *config.Config) string { return filepath.Join(c.StateDir, "host") }

// Endpoint names the surface of the repo whose slug is s: <slug> for emu host serve (lead ""), <slug>.<tool> for the
// emu lead of that tool. Each lead tool has its own, and its sandbox may connect to no other, so a confined agent
// cannot choose the tool its tasks default to.
func Endpoint(s repo.Slug, lead toolpkg.Tool) string {
	if lead == "" {
		return s.String()
	}
	return s.String() + "." + string(lead)
}

// SocketPath is the control socket of Endpoint(s, lead): $EMU_STATE/host/<endpoint>.sock.
func SocketPath(c *config.Config, s repo.Slug, lead toolpkg.Tool) string {
	return filepath.Join(socketDir(c), Endpoint(s, lead)+".sock")
}

// lockedListener is the socket's listener together with the lock that makes its server the repo's only one.
type lockedListener struct {
	net.Listener
	lock *os.File
}

func (l lockedListener) Close() error {
	err := l.Listener.Close()
	_ = l.lock.Close()
	return err
}

// Listen opens the control socket of Endpoint(s, lead), mode 600 in a mode 700 directory. One server per endpoint:
// it holds $EMU_STATE/host/<endpoint>.lock while it listens, refuses while another holds it, and replaces a socket left
// by a server that died. Closing the listener removes the socket and releases the lock.
func Listen(c *config.Config, s repo.Slug, lead toolpkg.Tool) (net.Listener, error) {
	dir := socketDir(c)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil, sys.Errorf("%s must be a directory, not a link", dir)
	}
	path := SocketPath(c, s, lead)
	if len(path) > maxSocketPath {
		return nil, sys.Errorf("the control socket path %s is %d bytes, longer than the %d a Unix socket takes; set EMU_STATE to a shorter directory",
			path, len(path), maxSocketPath)
	}
	lock, err := os.OpenFile(filepath.Join(dir, Endpoint(s, lead)+".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, sys.RefuseNoTry(fmt.Sprintf("another emu host serve already serves this repo on %s", path))
		}
		return nil, fmt.Errorf("lock %s: %w", lock.Name(), err)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		_ = lock.Close()
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		_ = lock.Close()
		return nil, err
	}
	return lockedListener{Listener: ln, lock: lock}, nil
}
