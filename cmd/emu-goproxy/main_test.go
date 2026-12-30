package main

import (
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"testing"

	"github.com/jpease/emu/internal/goproxy"
)

// The image route and the port with GitHub for every client are served only where their port is set: the Docker stack,
// whose container is on session networks, sets neither.
func TestHandlersServeOnlyThePortsGiven(t *testing.T) {
	u := &url.URL{Scheme: "http", Host: "upstream.invalid"}
	p := goproxy.New(goproxy.Config{Modules: u, SumDB: u, CacheDir: t.TempDir(), Log: io.Discard,
		Images: []goproxy.ImageRegistry{{Name: "docker.io", API: u}}})
	for _, tc := range []struct {
		name string
		p    ports
		want []int
	}{
		{"the Docker stack", ports{main: 3150}, []int{3150}},
		{"the proxy VM", ports{main: 3150, images: 3248, gitHub: 3249}, []int{3150, 3248, 3249}},
	} {
		hs, err := handlers(p, tc.p)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := slices.Sorted(maps.Keys(hs)); !slices.Equal(got, tc.want) {
			t.Errorf("%s listens on %v, want %v", tc.name, got, tc.want)
		}
		for port, h := range hs {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v2/", nil))
			if images := w.Code == http.StatusOK; images != (port == tc.p.images) {
				t.Errorf("%s: /v2/ on port %d = %d", tc.name, port, w.Code)
			}
		}
	}
	for _, same := range []ports{{main: 1, images: 1}, {main: 1, gitHub: 1}, {main: 1, images: 2, gitHub: 2}} {
		if _, err := handlers(p, same); err == nil {
			t.Errorf("%+v: two listeners on one port", same)
		}
	}
}

// The health check asks the image route only where it is served, and there fails without it.
func TestProbe(t *testing.T) {
	u := &url.URL{Scheme: "http", Host: "upstream.invalid"}
	p := goproxy.New(goproxy.Config{Modules: u, SumDB: u, CacheDir: t.TempDir(), Log: io.Discard,
		Images: []goproxy.ImageRegistry{{Name: "docker.io", API: u}}})
	serve := func(h http.Handler) int {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
		n, err := strconv.Atoi(port)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	main, images := serve(p), serve(p.Images())
	for _, tc := range []struct {
		name string
		p    ports
		ok   bool
	}{
		{"no image route", ports{main: main}, true},
		{"an image route", ports{main: main, images: images}, true},
		{"an image route that is not served", ports{main: main, images: main}, false},
	} {
		if err := probe(tc.p); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}
