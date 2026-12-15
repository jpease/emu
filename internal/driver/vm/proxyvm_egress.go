package vm

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// The proxy VM's way out (D-466). Like every guest, the proxy VM gets no pass rule in the host's pf (vm-pf), and its own
// filter lets nothing out of the uplink: root in any guest gets no direct egress. Squid sends every request its rules
// allow to its one parent (proxy.VMSquidConf), the guest's proxyEgressGuest, which the relay's ssh forwards (-R) to an
// owner-only Unix socket of the supervisor's; the supervisor dials the request's host with the host's own network, as
// the owner. It gives Squid what the host's pf rule for the proxy VM gave it before, and no more: a CONNECT to port 443
// of a host name, to the name's public IPv4 addresses (not in egressNonPublic), which it looks up itself and dials by
// address. The allowlists, the IP-literal refusal and the rest stay Squid's (D-012); what they refuse never gets here.

// egressNonPublic are the IPv4 ranges the forward never dials: unspecified, private, shared, loopback, link-local,
// IETF protocol assignments, documentation, benchmarking, multicast and reserved.
var egressNonPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/3"),
}

// egressPublic reports whether the forward may dial a: an IPv4 address outside egressNonPublic.
func egressPublic(a netip.Addr) bool {
	a = a.Unmap()
	if !a.Is4() {
		return false
	}
	for _, p := range egressNonPublic {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// The forward's limits.
const (
	egressPort      = "443"            // the one port it dials: Squid's SSL_ports
	egressHeaderMax = 16 << 10         // bytes of one CONNECT request, its headers included
	egressHeaderAge = 10 * time.Second // to read that request
	egressDialWait  = 20 * time.Second // to look the name up and connect
)

// egressServer is the supervisor's egress forward for one proxy VM.
type egressServer struct {
	ln     net.Listener
	lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)
	dial   func(ctx context.Context, network, address string) (net.Conn, error)
	wg     sync.WaitGroup
	mu     sync.Mutex
	open   map[net.Conn]struct{} // nil once closed
}

// startEgress serves the forward on the Unix socket sock, made mode 600, with the host's resolver and network.
func startEgress(sock string) (*egressServer, error) {
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	s := &egressServer{ln: ln, lookup: net.DefaultResolver.LookupNetIP, dial: (&net.Dialer{}).DialContext,
		open: map[net.Conn]struct{}{}}
	s.wg.Add(1)
	go s.serve()
	return s, nil
}

// close stops the forward and ends every connection it carries: a stopped proxy VM keeps none open.
func (s *egressServer) close() {
	_ = s.ln.Close()
	s.mu.Lock()
	for c := range s.open {
		_ = c.Close()
	}
	s.open = nil
	s.mu.Unlock()
	s.wg.Wait()
}

// track records c among the open connections, or closes it and reports false once the forward is closed.
func (s *egressServer) track(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open == nil {
		_ = c.Close()
		return false
	}
	s.open[c] = struct{}{}
	return true
}

func (s *egressServer) untrack(c net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open != nil {
		delete(s.open, c)
	}
	_ = c.Close()
}

func (s *egressServer) serve() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if !s.track(c) {
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer s.untrack(c)
			s.serveConn(c)
		}()
	}
}

// serveConn reads one CONNECT request from Squid, connects to its host, answers 200 and carries the bytes both ways;
// any other request gets an error status and the connection ends. The upstream's end of data reaches Squid as its
// own (a half close), and Squid's end closes the upstream: Squid ends a tunnel whole when either side does.
func (s *egressServer) serveConn(c net.Conn) {
	_ = c.SetDeadline(time.Now().Add(egressHeaderAge))
	head := &io.LimitedReader{R: c, N: egressHeaderMax}
	br := bufio.NewReader(head)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	host, status := egressTarget(req)
	var up net.Conn
	if status == 0 {
		up, status = s.connect(host)
	}
	if status != 0 {
		sys.Info("the proxy VM's egress forward refused CONNECT %s: %d %s", sys.SanitizeLine(req.Host), status, http.StatusText(status))
		_, _ = io.WriteString(c, "HTTP/1.1 "+strconv.Itoa(status)+" "+http.StatusText(status)+"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	if !s.track(up) {
		return
	}
	defer s.untrack(up)
	_ = c.SetDeadline(time.Time{})
	if _, err := io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	head.N = math.MaxInt64 // the tunnel's bytes, the ones br already holds first
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(up, br)
		_ = up.Close()
	}()
	_, _ = io.Copy(c, up)
	closeWrite(c)
	<-done
}

// egressTarget is the host of a CONNECT to egressPort of a host name, or the status that refuses req.
func egressTarget(req *http.Request) (string, int) {
	if req.Method != http.MethodConnect {
		return "", http.StatusMethodNotAllowed
	}
	host, port, err := net.SplitHostPort(req.Host)
	if err != nil || port != egressPort || !hostName(host) {
		return "", http.StatusForbidden
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return "", http.StatusForbidden
	}
	return host, 0
}

// connect looks host up and connects to port egressPort of its first public IPv4 address that answers, within
// egressDialWait: 403 when it has none, 502 when none answers.
func (s *egressServer) connect(host string) (net.Conn, int) {
	ctx, cancel := context.WithTimeout(context.Background(), egressDialWait)
	defer cancel()
	addrs, err := s.lookup(ctx, "ip4", host)
	if err != nil {
		return nil, http.StatusBadGateway
	}
	status := http.StatusForbidden
	for _, a := range addrs {
		if !egressPublic(a) {
			continue
		}
		status = http.StatusBadGateway
		if up, err := s.dial(ctx, "tcp4", net.JoinHostPort(a.Unmap().String(), egressPort)); err == nil {
			return up, 0
		}
	}
	return nil, status
}

// closeWrite ends c's sending side, so the other end reads EOF while c can still read.
func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}
