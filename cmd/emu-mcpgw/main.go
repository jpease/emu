// Command emu-mcpgw is the MCP gateway (internal/mcpgw, docs/design-mcp-gateway.md). It reads its configuration from
// the first line of stdin and access tokens from the lines after it (NAME TOKEN, a later line replacing an earlier
// one), keeps the tokens in memory only, and serves the configured MCP servers at /NAME/mcp: on one TCP port in its
// own container beside a docker session, or on an owner-only Unix socket as a host process for a macOS VM session.
// It writes events (audit entries, queued calls, token requests) as JSON lines on stdout and writes no file.
//
// usage: emu-mcpgw [--port N | --socket PATH] | --version
//
// HTTPS_PROXY must name the egress proxy. The process exits when stdin reaches end of input, so a gateway whose stdin
// is held by emu ends with the emu process that started it.
package main

import (
	"bufio"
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

// assets is the digest of the emu assets this gateway was built with (set with -ldflags -X).
var assets = "unknown"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(assets)
		return
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "emu-mcpgw:", err)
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
	srv := &http.Server{Handler: g, ReadHeaderTimeout: 10 * time.Second}
	done := make(chan error, 1)
	go func() {
		done <- mcpgw.ReadTokens(stdin, cfg, tokens)
		_ = srv.Close()
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-done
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
