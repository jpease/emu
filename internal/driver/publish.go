package driver

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/jpease/emu/internal/sys"
)

// The session addresses: each live session that publishes ports gets its own loopback address, so its pages
// have their own cookie host. Never 127.0.0.1 (localhost's cookie jar) and never a wildcard address.
const (
	firstSessionAddr = 2
	lastSessionAddr  = 254
)

// CheckPort refuses a port to publish outside 1-65535.
func CheckPort(n int) error {
	if n < 1 || n > 65535 {
		return sys.Errorf("%d is not a TCP port (1-65535)", n)
	}
	return nil
}

// ParsePort reads one --publish port.
func ParsePort(flag, v string) (int, error) {
	n, err := strconv.Atoi(v)
	if err != nil || CheckPort(n) != nil {
		return 0, sys.Errorf("%s needs a TCP port (1-65535), got %q", flag, v)
	}
	return n, nil
}

// PublishPorts is the session's ports to publish: the repo's policy publish, then the --publish ports it lacks.
func (o *RunOptions) PublishPorts() []int {
	out := slices.Clone(o.RepoPublish)
	for _, p := range o.Publish {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// Published is a session's published ports: each guest port at the same port of the session's own loopback
// address, and nowhere else. The zero value publishes nothing.
type Published struct {
	Addr  string // 127.0.0.N, N >= 2
	Ports []int
}

// URLs are the published ports as a browser opens them.
func (p Published) URLs() []string {
	out := make([]string, len(p.Ports))
	for i, port := range p.Ports {
		out[i] = "http://" + net.JoinHostPort(p.Addr, strconv.Itoa(port))
	}
	return out
}

// Banner is the start banner's line for the published ports; "" when none.
func (p Published) Banner() string {
	if len(p.Ports) == 0 {
		return ""
	}
	return "previews: " + strings.Join(p.URLs(), " ") +
		" (pages the agent controls: open them in a separate browser profile)"
}

// PublishLease holds a session address until Release; no other session gets it meanwhile. The hold is a flock on
// <dir>/publish-<addr>, so the kernel lets go when emu run dies, and a reaped session's address needs no cleanup.
type PublishLease struct {
	Published
	f *os.File
}

// Release frees the address for the next session. The route must have removed its bindings first.
func (l *PublishLease) Release() { _ = l.f.Close() }

// Probe binds addr:port and lets it go, to learn whether a session can publish port there.
type Probe func(addr string, port int) error

// ProbeLoopback is the host's Probe.
func ProbeLoopback(addr string, port int) error {
	l, err := net.Listen("tcp4", net.JoinHostPort(addr, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	return l.Close()
}

// LeasePublish leases the first session address no live session holds and where every port is free; locks is the
// directory of emu's lock files. An address that is not configured on the host fails the lease with the command
// that configures it: emu never falls back to another address, 127.0.0.1 included.
func LeasePublish(locks string, ports []int, probe Probe) (*PublishLease, error) {
	if err := os.MkdirAll(locks, 0o700); err != nil {
		return nil, err
	}
	for n := firstSessionAddr; n <= lastSessionAddr; n++ {
		addr := "127.0.0." + strconv.Itoa(n)
		f, err := os.OpenFile(filepath.Join(locks, "publish-"+addr), os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, err
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			_ = f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				continue
			}
			return nil, sys.Errorf("cannot lease %s: %v", addr, err)
		}
		busy, err := firstBusy(addr, ports, probe)
		if err != nil || busy != 0 {
			_ = f.Close()
			if err != nil {
				return nil, err
			}
			sys.Info("note: %s:%d is in use; trying the next session address", addr, busy)
			continue
		}
		return &PublishLease{Published: Published{Addr: addr, Ports: slices.Clone(ports)}, f: f}, nil
	}
	return nil, sys.Errorf("no session address is free to publish on: 127.0.0.%d to 127.0.0.%d are held by live sessions or have a port in use",
		firstSessionAddr, lastSessionAddr)
}

// firstBusy probes each port at addr and returns the first one in use; 0 when all are free. An address the host has
// not configured is an error naming the fix; macOS configures only 127.0.0.1 on lo0.
func firstBusy(addr string, ports []int, probe Probe) (int, error) {
	for _, p := range ports {
		err := probe(addr, p)
		switch {
		case err == nil:
		case errors.Is(err, syscall.EADDRINUSE):
			return p, nil
		case errors.Is(err, syscall.EADDRNOTAVAIL):
			return 0, sys.Refuse(fmt.Sprintf("%s, this session's address for its published ports, is not configured on the loopback interface (macOS configures only 127.0.0.1); emu publishes nowhere else", addr),
				"sudo ifconfig lo0 alias "+addr+" up")
		default:
			return 0, sys.Errorf("cannot publish on %s: %v", net.JoinHostPort(addr, strconv.Itoa(p)), err)
		}
	}
	return 0, nil
}
