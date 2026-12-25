// Package front is the MCP front of emu's task control surface (#268, docs/design/host-tasks.md section 6.1, D-146).
// The lead tool starts it as an MCP server on stdio; it copies bytes between its stdio and the one Unix socket that
// `emu host serve` listens on, outside the lead tool's sandbox. It parses nothing and decides nothing, so it holds no
// authority of its own: inside the sandbox it needs the socket and nothing else. It imports the standard library
// only, so the binary carries none of emu's code.
package front

import (
	"errors"
	"fmt"
	"io"
	"net"
)

// Relay connects to socket and copies in to it and its answers to out. When in ends, it closes its side of the
// connection and keeps copying until the server has answered everything and closed; when the server closes first,
// Relay returns at once.
func Relay(in io.Reader, out io.Writer, socket string) error {
	conn, err := net.Dial("unix", socket)
	if err != nil {
		// The starting of it is the owner's step, so the command is a fact here; this package cannot build a try line.
		return fmt.Errorf("cannot reach emu's task control surface at %s (the owner's emu host serve, run in the repo, provides it): %w", socket, err)
	}
	defer func() { _ = conn.Close() }()
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return fmt.Errorf("%s is not a Unix socket connection", socket)
	}
	go func() {
		_, _ = io.Copy(uc, in)
		_ = uc.CloseWrite()
	}()
	if _, err := io.Copy(out, uc); err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}
