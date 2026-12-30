// Command emu-mcpgw is the MCP gateway (internal/mcpgw, docs/design/mcp-gateway.md). It reads its configuration from
// the first line of stdin and access tokens from the lines after it (NAME TOKEN, a later line replacing an earlier
// one), keeps the tokens in memory only, and serves the configured MCP servers at /NAME/mcp: on one TCP port in its
// own container beside a docker session, or on an owner-only Unix socket as a host process for a macOS VM session.
// It writes events (audit entries, queued calls, token requests) as JSON lines on stdout and writes no file.
//
// usage: emu-mcpgw [--port N | --socket PATH]
//
// HTTPS_PROXY must name the egress proxy. The process exits when stdin reaches end of input, so a gateway whose stdin
// is held by emu ends with the emu process that started it.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/mcpgw"
)

// Port is the gateway's TCP port in its container.
const Port = 8080

// drainFor bounds the wait for cancelled requests: emu run kills a gateway 5 seconds after it closes stdin.
const drainFor = 3 * time.Second

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "emu-mcpgw: error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	// No core file: it would hold the access tokens.
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return fmt.Errorf("setting RLIMIT_CORE to 0: %w", err)
	}
	fl := flag.NewFlagSet("emu-mcpgw", flag.ContinueOnError)
	port := fl.Int("port", Port, "TCP port to listen on")
	socket := fl.String("socket", "", "Unix socket to listen on instead of a TCP port; its directory must be owner-only")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fl.Arg(0))
	}
	egress, err := keyproxy.EgressProxy(os.Getenv)
	if err != nil {
		return err
	}
	stdin := bufio.NewReader(os.Stdin)
	cfg, err := mcpgw.ReadConfig(stdin)
	if err != nil {
		return err
	}
	tokens := mcpgw.NewTokens()
	events := mcpgw.NewEmitter(os.Stdout, mcpgw.MaxEventBytes, time.Now)
	defer events.Flush()
	g, err := mcpgw.New(cfg, tokens, events, mcpgw.Transport(egress), log.New(os.Stderr, "", log.LstdFlags|log.LUTC))
	if err != nil {
		return err
	}
	ln, err := listen(*socket, *port)
	if err != nil {
		return err
	}
	return serve(g, ln, func() error { return mcpgw.ReadTokens(stdin, cfg, tokens) })
}

// serve runs g on ln until the server fails or readTokens returns, as it does when stdin ends. It then cancels the
// requests in flight and waits for them, so that each is recorded.
func serve(g *mcpgw.Gateway, ln net.Listener, readTokens func() error) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &http.Server{Handler: g, ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	done := make(chan error, 1)
	go func() {
		done <- readTokens()
		cancel()
		_ = srv.Close()
	}()
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		err = <-done
	}
	cancel()
	if !g.Drain(drainFor) {
		err = errors.Join(err, fmt.Errorf("requests were still running %s after the end", drainFor))
	}
	return err
}

// listen opens the TCP port on all interfaces of the container, or, with socket set, a mode 600 Unix socket in a
// directory only the owner can use.
func listen(socket string, port int) (net.Listener, error) {
	if socket == "" {
		return net.Listen("tcp", ":"+strconv.Itoa(port))
	}
	fi, err := os.Stat(filepath.Dir(socket))
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() || fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s must be a directory only its owner can use (mode 700)", filepath.Dir(socket))
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}
