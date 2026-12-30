// Command emu-goproxy is emu's Go module proxy (internal/goproxy, #237): the one shared container emu-goproxy in the
// proxy's compose project, which sessions reach as GOPROXY. It serves the module proxy protocol, the checksum
// database and the package registries on --port, and on --image-port, when set, the read-only image route, whose root is
// the registry API's /v2/ (DECISIONS D-430). Only the proxy VM sets it, as its sessions' Docker engines alone use it.
// --port serves GitHub read-only to the clients in the networks EMU_GOPROXY_GITHUB_CLIENTS lists, separated by commas,
// and --github-port, when set, serves what --port does and GitHub to every client (D-711).
// It caches under --cache and fetches only through the egress proxy HTTPS_PROXY names (Squid's goproxy listener).
//
// usage: emu-goproxy [--port N] [--image-port N] [--github-port N] [--cache DIR] | --check [--port N] [--image-port N]
//
// --check asks the proxy on 127.0.0.1 whether it serves the checksum database on --port and, when --image-port is set,
// the registry API there, and exits 0 when each answers 200: the container's health check, which needs no shell in the
// image.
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
	var ps ports
	fl.IntVar(&ps.main, "port", goproxy.Port, "TCP port to listen on")
	fl.IntVar(&ps.images, "image-port", 0, "TCP port of the image route; 0 for none")
	fl.IntVar(&ps.gitHub, "github-port", 0, "TCP port that serves GitHub to every client; 0 for none")
	dir := fl.String("cache", "/cache", "the cache directory")
	check := fl.Bool("check", false, "probe the proxy on 127.0.0.1 and exit")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fl.Arg(0))
	}
	if *check {
		return probe(ps)
	}
	egress, err := egressProxy(os.Getenv("HTTPS_PROXY"))
	if err != nil {
		return err
	}
	if err := checkWritable(*dir); err != nil {
		return err
	}
	cfg := goproxy.Default(*dir, egress)
	if cfg.GitHubClients, err = prefixes(os.Getenv("EMU_GOPROXY_GITHUB_CLIENTS")); err != nil {
		return fmt.Errorf("EMU_GOPROXY_GITHUB_CLIENTS: %w", err)
	}
	hs, err := handlers(goproxy.New(cfg), ps)
	if err != nil {
		return err
	}
	errs := make(chan error, len(hs))
	for p, h := range hs {
		srv := &http.Server{Addr: ":" + strconv.Itoa(p), Handler: h, ReadHeaderTimeout: 10 * time.Second}
		go func() { errs <- srv.ListenAndServe() }()
	}
	return <-errs // any listener failing ends the process, and the container restarts
}

// ports are the TCP ports to listen on; images and gitHub are 0 where the image route and GitHub for every client are not
// served.
type ports struct{ main, images, gitHub int }

// handlers are proxy's handlers by the port of ps each listens on.
func handlers(proxy *goproxy.Server, ps ports) (map[int]http.Handler, error) {
	hs := map[int]http.Handler{ps.main: proxy}
	for _, l := range []struct {
		port int
		h    http.Handler
	}{{ps.images, proxy.Images()}, {ps.gitHub, proxy.WithGitHub()}} {
		if l.port == 0 {
			continue
		}
		if hs[l.port] != nil {
			return nil, fmt.Errorf("--port %d, --image-port %d and --github-port %d must differ", ps.main, ps.images, ps.gitHub)
		}
		hs[l.port] = l.h
	}
	return hs, nil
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

// probe is the health check: the proxy answers its checksum database support, and the image route, where ps has one, its
// API root, with 200.
func probe(ps ports) error {
	urls := []string{"http://127.0.0.1:" + strconv.Itoa(ps.main) + "/sumdb/sum.golang.org/supported"}
	if ps.images != 0 {
		urls = append(urls, "http://127.0.0.1:"+strconv.Itoa(ps.images)+"/v2/")
	}
	c := http.Client{Timeout: 3 * time.Second}
	for _, u := range urls {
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
