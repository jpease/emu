package vm

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// egressFake is an egress forward whose names and network are the test's: lookups answer from addrs, and each dial
// records its address and hands the test the far end of a pipe. It gives up on a name after a second, trying again
// every 10 ms.
type egressFake struct {
	s      *egressServer
	dialed chan string
	far    chan net.Conn
}

func newEgressFake(addrs map[string][]string, dialErr error) *egressFake {
	f := &egressFake{dialed: make(chan string, 8), far: make(chan net.Conn, 8)}
	f.s = newEgress(
		func(_ context.Context, network, host string) ([]netip.Addr, error) {
			if network != "ip4" {
				return nil, errors.New("not ip4")
			}
			var out []netip.Addr
			for _, a := range addrs[host] {
				out = append(out, netip.MustParseAddr(a))
			}
			if len(out) == 0 {
				return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
			}
			return out, nil
		},
		func(_ context.Context, network, address string) (net.Conn, error) {
			select {
			case f.dialed <- network + " " + address:
			default: // a dial that fails again and again: the test reads the first ones
			}
			if dialErr != nil {
				return nil, dialErr
			}
			near, far := net.Pipe()
			f.far <- far
			return near, nil
		})
	f.s.wait, f.s.gap = time.Second, 10*time.Millisecond
	return f
}

// request sends req to a fresh connection of the forward and returns the client's end with the status line read.
func (f *egressFake) request(t *testing.T, req string) (net.Conn, *bufio.Reader, string) {
	t.Helper()
	client, server := net.Pipe()
	go func() {
		defer func() { _ = server.Close() }()
		f.s.serveConn(server)
	}()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(client, req); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(client)
	line, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("%q: no status line: %v", req, err)
	}
	return client, br, strings.TrimSpace(line)
}

// The egress forward (D-466) dials nothing Squid's old pf rule did not allow: only a CONNECT to port 443 of a host
// name, and only to that name's public IPv4 addresses; it refuses the rest without dialling.
func TestEgressRefuses(t *testing.T) {
	f := newEgressFake(map[string][]string{
		"inside.example": {"10.1.2.3", "127.0.0.1", "169.254.169.254", "100.64.0.1", "192.168.64.1"},
		"v6only.example": {"::ffff:10.0.0.1"},
	}, nil)
	for _, tc := range []struct{ req, want string }{
		{"GET http://github.com/ HTTP/1.1\r\nHost: github.com\r\n\r\n", "HTTP/1.1 405 Method Not Allowed"},
		{"CONNECT github.com:80 HTTP/1.1\r\nHost: github.com:80\r\n\r\n", "HTTP/1.1 403 Forbidden"},
		{"CONNECT 140.82.121.4:443 HTTP/1.1\r\nHost: 140.82.121.4:443\r\n\r\n", "HTTP/1.1 403 Forbidden"},
		{"CONNECT [2606:4700::1111]:443 HTTP/1.1\r\nHost: [2606:4700::1111]:443\r\n\r\n", "HTTP/1.1 403 Forbidden"},
		{"CONNECT inside.example:443 HTTP/1.1\r\nHost: inside.example:443\r\n\r\n", "HTTP/1.1 403 Forbidden"},
		{"CONNECT v6only.example:443 HTTP/1.1\r\nHost: v6only.example:443\r\n\r\n", "HTTP/1.1 403 Forbidden"},
		{"CONNECT missing.example:443 HTTP/1.1\r\nHost: missing.example:443\r\n\r\n", "HTTP/1.1 502 Bad Gateway"},
	} {
		c, _, got := f.request(t, tc.req)
		_ = c.Close()
		if got != tc.want {
			t.Errorf("%q: %q, want %q", tc.req, got, tc.want)
		}
	}
	select {
	case d := <-f.dialed:
		t.Errorf("a refused request dialled %s", d)
	default:
	}
}

// An allowed CONNECT dials the name's public address alone, by address, answers 200 and carries the bytes both ways,
// including what Squid sent right behind the request.
func TestEgressTunnels(t *testing.T) {
	f := newEgressFake(map[string][]string{"github.com": {"10.9.9.9", "140.82.121.4"}}, nil)
	c, br, got := f.request(t, "CONNECT github.com:443 HTTP/1.1\r\nHost: github.com:443\r\n\r\nhello")
	defer func() { _ = c.Close() }()
	if got != "HTTP/1.1 200 Connection established" {
		t.Fatalf("status %q", got)
	}
	if d := <-f.dialed; d != "tcp4 140.82.121.4:443" {
		t.Errorf("dialled %s", d)
	}
	far := <-f.far
	_ = far.SetDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 5)
	if _, err := io.ReadFull(far, buf); err != nil || string(buf) != "hello" {
		t.Errorf("upstream read %q, %v", buf, err)
	}
	if _, err := io.WriteString(far, "world"); err != nil {
		t.Fatal(err)
	}
	_ = far.Close()
	if blank, _ := br.ReadString('\n'); blank != "\r\n" {
		t.Errorf("the 200's end: %q", blank)
	}
	rest := make([]byte, 5)
	if _, err := io.ReadFull(br, rest); err != nil || string(rest) != "world" {
		t.Errorf("client read %q, %v", rest, err)
	}
}

// The host's resolver and network fail for seconds while the host's network changes (#139): a lookup or a dial that
// fails is tried again, and the CONNECT gets its tunnel instead of a 502.
func TestEgressRetriesTransientFailure(t *testing.T) {
	for _, tc := range []struct {
		name               string
		badLookup, badDial int32
	}{
		{"lookup", 2, 0},
		{"dial", 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEgressFake(map[string][]string{"github.com": {"140.82.121.4"}}, nil)
			lookup, dial := f.s.lookup, f.s.dial
			var lookups, dials atomic.Int32
			f.s.lookup = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
				if lookups.Add(1) <= tc.badLookup {
					return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
				}
				return lookup(ctx, network, host)
			}
			f.s.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
				if dials.Add(1) <= tc.badDial {
					return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.EADDRNOTAVAIL}
				}
				return dial(ctx, network, address)
			}
			c, _, got := f.request(t, "CONNECT github.com:443 HTTP/1.1\r\nHost: github.com:443\r\n\r\n")
			defer func() { _ = c.Close() }()
			if got != "HTTP/1.1 200 Connection established" {
				t.Fatalf("status %q", got)
			}
			if d := <-f.dialed; d != "tcp4 140.82.121.4:443" {
				t.Errorf("dialled %s", d)
			}
		})
	}
}

// A dial that fails everywhere is a 502.
func TestEgressUnreachable(t *testing.T) {
	f := newEgressFake(map[string][]string{"github.com": {"140.82.121.4"}}, errors.New("connection refused"))
	c, _, got := f.request(t, "CONNECT github.com:443 HTTP/1.1\r\nHost: github.com:443\r\n\r\n")
	_ = c.Close()
	if got != "HTTP/1.1 502 Bad Gateway" {
		t.Errorf("status %q", got)
	}
}

// Closing the forward (the proxy VM's boot ends) ends its open tunnels at once.
func TestEgressCloseEndsTunnels(t *testing.T) {
	dir, err := os.MkdirTemp("", "eg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "egress.sock")
	fake := newEgressFake(map[string][]string{"github.com": {"140.82.121.4"}}, nil)
	s := fake.s
	if s.ln, err = net.Listen("unix", sock); err != nil {
		t.Fatal(err)
	}
	s.wg.Add(1)
	go s.serve()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, "CONNECT github.com:443 HTTP/1.1\r\nHost: github.com:443\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	if resp, err := http.ReadResponse(br, nil); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT: %v, %v", resp, err)
	}
	far := <-fake.far
	s.close()
	_ = far.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := far.Read(make([]byte, 1)); err == nil {
		t.Error("the upstream connection is still open after close")
	}
	if _, err := br.ReadByte(); err == nil {
		t.Error("Squid's connection is still open after close")
	}
}
