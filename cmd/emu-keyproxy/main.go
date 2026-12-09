// Command emu-keyproxy is the provider key forwarder (internal/keyproxy). It reads one key per --provider from stdin,
// one line each in the order the flags name them, then one value per --credential the same way, keeps them in memory
// only, and serves plain HTTP to the session's CLI, which reaches it through its base-URL setting: on one TCP port in
// its own container beside a docker session, or on an owner-only Unix socket as a host process for a macOS VM
// session, whose tunnel forwards a guest port to the socket. A request under /cred/NAME/ goes to that credential's
// host; any other to the provider whose path allowlist names its path.
//
// usage: emu-keyproxy (--provider anthropic|openai|gemini|chatgpt [--auth bearer|api-key|oauth])... (--credential JSON)... [--provider-tools web_search,web_fetch,code_execution] [--allow-betas name-YYYY-MM-DD,...] [--port N | --socket PATH] [--exit-on-stdin-eof] | --version
//
// --auth applies to the --provider before it. --provider-tools names the provider-side tools the forwarder lets through
// (the host policy's provider_tools); every other one is refused, as are remote MCP servers and stored objects.
// --credential is a declared host credential (keyproxy.Credential's Spec, the policy's [credential.NAME] table without
// its value), forwarded read-only (#242). At least one --provider or --credential is required.
//
// HTTPS_PROXY must name the egress proxy. --socket's directory must be the owner's alone (no group or other access);
// the socket is made mode 0600 and removed when the forwarder exits. Once it listens, the forwarder prints one JSON
// line on stdout. With --exit-on-stdin-eof the process exits when stdin reaches end of input, so a forwarder whose
// stdin is held by emu ends with the emu process that started it.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/jpease/emu/internal/keyproxy"
)

// assets is the digest of the emu assets this forwarder was built with (just build sets it with -ldflags -X); the VM
// driver compares it with the emu binary's before it runs the forwarder.
var assets = "unknown"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(assets)
		return
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "emu-keyproxy:", err)
		os.Exit(1)
	}
}

// config is the forwarder's command line, parsed.
type config struct {
	held      heldFlags
	creds     credentialFlags
	tools     []keyproxy.ProviderTool
	betas     []string
	port      int
	socket    string
	exitOnEOF bool
}

func parseArgs(args []string) (config, error) {
	var c config
	fl := flag.NewFlagSet("emu-keyproxy", flag.ContinueOnError)
	fl.Var(providerFlag{&c.held}, "provider", "anthropic, openai, gemini or chatgpt; repeat to hold several keys")
	fl.Var(authFlag{&c.held}, "auth", "bearer, api-key or oauth (anthropic subscription token) for the --provider before it; default is the provider's usual header")
	fl.Var(&c.creds, "credential", "a host credential's declaration as JSON (name, host, header, scheme, paths, headers); repeat to hold several")
	providerTools := fl.String("provider-tools", "", "comma-separated provider-side tools to let through: web_search, web_fetch, code_execution")
	allowBetas := fl.String("allow-betas", "", "comma-separated extra anthropic-beta values to let through (name-YYYY-MM-DD)")
	fl.IntVar(&c.port, "port", keyproxy.Port, "TCP port to listen on")
	fl.StringVar(&c.socket, "socket", "", "Unix socket to listen on instead of a TCP port; its directory must be owner-only")
	fl.BoolVar(&c.exitOnEOF, "exit-on-stdin-eof", false, "exit when stdin reaches end of input")
	if err := fl.Parse(args); err != nil {
		return c, err
	}
	portSet := false
	fl.Visit(func(f *flag.Flag) { portSet = portSet || f.Name == "port" })
	switch {
	case fl.NArg() > 0:
		return c, fmt.Errorf("unexpected argument %q", fl.Arg(0))
	case len(c.held) == 0 && len(c.creds) == 0:
		return c, errors.New("no --provider or --credential")
	case portSet && c.socket != "":
		return c, errors.New("--port and --socket exclude each other")
	}
	var err error
	if c.tools, err = keyproxy.ParseProviderToolList(*providerTools); err != nil {
		return c, err
	}
	if c.betas, err = keyproxy.ParseBetaList(*allowBetas); err != nil {
		return c, err
	}
	return c, nil
}

func run(args []string) error {
	// No core file: it would hold the key.
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return fmt.Errorf("setting RLIMIT_CORE to 0: %w", err)
	}
	c, err := parseArgs(args)
	if err != nil {
		return err
	}
	egress, err := keyproxy.EgressProxy(os.Getenv)
	if err != nil {
		return err
	}
	stdin := bufio.NewReader(os.Stdin)
	if err := readKeys(c.held, c.creds, stdin); err != nil {
		return err
	}
	h, err := forwarder(c, egress)
	if err != nil {
		return err
	}
	ln, err := listen(c.socket, c.port)
	if err != nil {
		return err
	}
	return serve(h, ln, stdin, c.exitOnEOF)
}

// forwarder is the whole handler: the provider routes for c's held keys, when any, letting through its provider tools
// and extra betas, and its credentials in front of them.
func forwarder(c config, egress *url.URL) (http.Handler, error) {
	logTo := log.New(os.Stderr, "", log.LstdFlags|log.LUTC)
	var providers http.Handler
	if len(c.held) > 0 {
		var err error
		if providers, err = keyproxy.NewAllowing(c.held, c.tools, c.betas, egress, logTo); err != nil {
			return nil, err
		}
	}
	return keyproxy.Forwarder(providers, c.creds, egress, logTo)
}

// readKeys reads each held provider's key from stdin, then each credential's value, one line each, in flag order.
func readKeys(held heldFlags, creds credentialFlags, stdin *bufio.Reader) error {
	var err error
	for i := range held {
		if held[i].Key, err = keyproxy.ReadKey(stdin); err != nil {
			return fmt.Errorf("%s: %w", held[i].Provider, err)
		}
	}
	for i := range creds {
		if creds[i].Value, err = keyproxy.ReadKey(stdin); err != nil {
			return fmt.Errorf("credential %s: %w", creds[i].Name, err)
		}
	}
	return nil
}

// credentialFlags are the --credential flags in order.
type credentialFlags []keyproxy.Credential

func (f *credentialFlags) String() string { return "" }

func (f *credentialFlags) Set(s string) error {
	c, err := keyproxy.ParseCredential(s)
	if err != nil {
		return err
	}
	*f = append(*f, c)
	return nil
}

// heldFlags are the --provider and --auth flags in order: one entry per --provider, its --auth after it.
type heldFlags []keyproxy.Held

type providerFlag struct{ h *heldFlags }

func (f providerFlag) String() string { return "" }

func (f providerFlag) Set(s string) error {
	p, err := keyproxy.ParseProvider(s)
	if err != nil {
		return err
	}
	*f.h = append(*f.h, keyproxy.Held{Provider: p})
	return nil
}

type authFlag struct{ h *heldFlags }

func (f authFlag) String() string { return "" }

func (f authFlag) Set(s string) error {
	if len(*f.h) == 0 {
		return errors.New("--auth comes after the --provider it is for")
	}
	a, err := keyproxy.ParseAuth(s)
	if err != nil {
		return err
	}
	(*f.h)[len(*f.h)-1].Auth = a
	return nil
}

// serve says on stdout that the forwarder listens, then serves h on ln until the server fails or, with exitOnEOF,
// stdin reaches end of input.
func serve(h http.Handler, ln net.Listener, stdin io.Reader, exitOnEOF bool) error {
	if _, err := fmt.Fprintf(os.Stdout, "{\"listening\":%q}\n", ln.Addr().String()); err != nil {
		_ = ln.Close()
		return err
	}
	srv := keyproxy.Server(h)
	if exitOnEOF {
		go func() {
			_, _ = io.Copy(io.Discard, stdin)
			_ = srv.Close()
		}()
	}
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// listen opens the forwarder's listener: TCP port on all interfaces of its container, or, with socket set, a Unix
// socket readable and writable by the owner alone in a directory nobody else can enter. Closing the listener removes
// the socket.
func listen(socket string, port int) (net.Listener, error) {
	if socket == "" {
		return net.Listen("tcp", ":"+strconv.Itoa(port))
	}
	dir := filepath.Dir(socket)
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() || fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s must be a directory only its owner can use (mode 700)", dir)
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
