package vm

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jpease/emu/internal/config"
)

// muxPersist is how many seconds a shared connection's master waits for its next command before it exits by itself,
// when a session ends without closing it.
const muxPersist = "60"

// muxSocketMax is the longest control socket path ssh binds: sun_path holds 104 bytes on macOS, and ssh makes the
// socket under a name 17 bytes longer before it renames it.
const muxSocketMax = 104 - 17 - 1

// sshMux is the shared connections of workspace.in's ssh calls. Each call is its own ssh with its own command, stdin
// and exit status, but the calls of one login ride one connection (OpenSSH's ControlMaster) instead of each paying
// the TCP connect, key exchange and authentication, about 0.2 s of the 0.2-0.3 s a small call takes. The first call
// of a login opens its connection; close ends them before the tool starts.
//
// A connection is authenticated once, as the login that opened it, and a command on it runs as that login with that
// login's shell startup files, as a connection of its own would: nothing a call runs gains or loses a privilege, and
// the admin's and the agent's calls never share one, because each socket is made for exactly one login and only that
// login's calls name it (socket). The sockets are in a 0700 directory under $EMU_TMP, reachable by the host account
// that already holds both keys. A nil *sshMux gives every call its own connection.
type sshMux struct {
	dir   string
	mu    sync.Mutex
	socks map[login]string
}

// newSSHMux makes the directory for a session's shared connections. It returns nil, with nothing made, when the
// control sockets' path would be one ssh cannot bind or reads as a template ("%" and "$" expand in it).
func newSSHMux(c *config.Config) (*sshMux, error) {
	dir, err := c.MkTemp(config.TempVMSSH, 0o700)
	if err != nil {
		return nil, err
	}
	if !muxPathOK(filepath.Join(dir, "00")) {
		return nil, os.RemoveAll(dir)
	}
	return &sshMux{dir: dir, socks: map[login]string{}}, nil
}

// muxPathOK reports whether ssh binds and reads sock as the path it is: short enough, and with nothing in it ssh
// would expand or unquote.
func muxPathOK(sock string) bool {
	return len(sock) <= muxSocketMax && !strings.ContainsAny(sock, "%$~\"\\\n")
}

// socket is the control socket of l's connection, "" without a mux. Each login gets its own.
func (m *sshMux) socket(l login) string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.socks[l]
	if !ok {
		s = filepath.Join(m.dir, strconv.Itoa(len(m.socks)))
		m.socks[l] = s
	}
	return s
}

// close asks every connection to exit, then removes the directory. A login whose first call never ran has no
// connection and the request fails, which is no matter; a connection that stays is gone after muxPersist seconds.
// The requests are local to the host: they do not wait on the guest.
func (m *sshMux) close(ctx context.Context, g guest) {
	if m == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	m.mu.Lock()
	socks := make(map[login]string, len(m.socks))
	for l, s := range m.socks {
		socks[l] = s
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for l, s := range socks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = g.r.run(ctx, sshPath, sshArgs(l, g.known, g.host, sshMode{mux: s, muxExit: true}, ""), cmdIO{stdout: io.Discard, stderr: io.Discard})
		}()
	}
	wg.Wait()
	_ = os.RemoveAll(m.dir)
}
