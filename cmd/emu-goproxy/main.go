// Command emu-goproxy is emu's Go module proxy (internal/goproxy, #237): the one shared container emu-goproxy in the
// proxy's compose project, which sessions reach as GOPROXY. It serves the module proxy protocol, the checksum
// database and the package registries on --port, and the read-only image route, whose root is the registry API's
// /v2/, on --image-port (DECISIONS D-430), which refuses clients in the network EMU_GOPROXY_NO_IMAGES names (D-641).
// --port serves GitHub read-only to the clients in the networks EMU_GOPROXY_GITHUB_CLIENTS lists, separated by commas,
// and --github-port, when set, serves what --port does and GitHub to every client (D-711).
// It caches under --cache and fetches only through the egress proxy HTTPS_PROXY names (Squid's goproxy listener).
//
// usage: emu-goproxy [--port N] [--image-port N] [--github-port N] [--cache DIR] | --check [--port N] [--image-port N]
//
// --check asks the proxy on 127.0.0.1 whether it serves the checksum database on --port and the registry API on
// --image-port, and exits 0 when both answer 200: the container's health check, which needs no shell in the image.
package main

import (
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/goproxy"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "emu-goproxy: error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fl := flag.NewFlagSet("emu-goproxy", flag.ContinueOnError)
	port := fl.Int("port", goproxy.Port, "TCP port to listen on")
	imagePort := fl.Int("image-port", goproxy.ImagePort, "TCP port of the image route")
	gitHubPort := fl.Int("github-port", 0, "TCP port that serves GitHub to every client; 0 for none")
	dir := fl.String("cache", "/cache", "the cache directory")
	check := fl.Bool("check", false, "probe the proxy on 127.0.0.1 and exit")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fl.Arg(0))
	}
	if *port == *imagePort || *gitHubPort == *port || *gitHubPort == *imagePort {
		return fmt.Errorf("--port %d, --image-port %d and --github-port %d must differ", *port, *imagePort, *gitHubPort)
	}
	if *check {
		return probe(*port, *imagePort)
	}
	egress, err := egressProxy(os.Getenv("HTTPS_PROXY"))
	if err != nil {
		return err
	}
	if err := checkWritable(*dir); err != nil {
		return err
	}
	cfg := goproxy.Default(*dir, egress)
	if v := os.Getenv("EMU_GOPROXY_NO_IMAGES"); v != "" {
		if cfg.NoImages, err = netip.ParsePrefix(v); err != nil {
			return fmt.Errorf("EMU_GOPROXY_NO_IMAGES: %w", err)
		}
	}
	if cfg.GitHubClients, err = prefixes(os.Getenv("EMU_GOPROXY_GITHUB_CLIENTS")); err != nil {
		return fmt.Errorf("EMU_GOPROXY_GITHUB_CLIENTS: %w", err)
	}
	proxy := goproxy.New(cfg)
	handlers := map[int]http.Handler{*port: proxy, *imagePort: proxy.Images()}
	if *gitHubPort != 0 {
		handlers[*gitHubPort] = proxy.WithGitHub()
	}
	errs := make(chan error, len(handlers))
	for p, h := range handlers {
		srv := &http.Server{Addr: ":" + strconv.Itoa(p), Handler: h, ReadHeaderTimeout: 10 * time.Second}
		go func() { errs <- srv.ListenAndServe() }()
	}
	return <-errs // any listener failing ends the process, and the container restarts
}

// prefixes parses networks separated by commas; "" is none.
func prefixes(list string) ([]netip.Prefix, error) {
	if list == "" {
		return nil, nil
	}
	var out []netip.Prefix
	for s := range strings.SplitSeq(list, ",") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// egressProxy is the HTTP proxy every upstream request leaves through, required: the proxy reaches its upstreams no
// other way.
func egressProxy(v string) (*url.URL, error) {
	if v == "" {
		return nil, errors.New("HTTPS_PROXY is not set; the Go module proxy egresses only through the egress proxy")
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return nil, fmt.Errorf("HTTPS_PROXY %q is not an http:// proxy URL", v)
	}
	return u, nil
}

// checkWritable fails at start, not at the first download, when the cache directory cannot take a file.
func checkWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".tmp-probe-*")
	if err != nil {
		return fmt.Errorf("cache directory %s is not writable: %w", filepath.Clean(dir), err)
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		return err
	}
	return os.Remove(name)
}

// probe is the health check: the proxy on port answers its checksum database support, and the image route on
// imagePort its API root, with 200.
func probe(port, imagePort int) error {
	c := http.Client{Timeout: 3 * time.Second}
	for _, u := range []string{
		"http://127.0.0.1:" + strconv.Itoa(port) + "/sumdb/sum.golang.org/supported",
		"http://127.0.0.1:" + strconv.Itoa(imagePort) + "/v2/",
	} {
		resp, err := c.Get(u)
		if err != nil {
			return err
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("probe %s: HTTP %d", u, resp.StatusCode)
		}
	}
	return nil
}
