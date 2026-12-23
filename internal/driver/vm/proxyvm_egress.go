package vm

import (
	"bufio"
	"context"
	"errors"
	"fmt"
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
	egressPort       = "443"            // the one port it dials: Squid's SSL_ports
	egressHeaderMax  = 16 << 10         // bytes of one CONNECT request, its headers included
	egressHeaderAge  = 10 * time.Second // to read that request
	egressAnswerWait = 5 * time.Second  // to write a refusal
	egressDialWait   = 20 * time.Second // to look the name up and connect, every try included
	egressAddrWait   = 5 * time.Second  // to connect to one address: a black-holed one must not use up egressDialWait (#153)
	egressRetryGap   = time.Second      // from a try that failed to the next
)

// errNoPublic is why a name gets 403: none of its addresses is one the forward dials.
var errNoPublic = errors.New("no public IPv4 address")

// egressServer is the supervisor's egress forward for one proxy VM.
type egressServer struct {
	ln     net.Listener
	lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)
	dial   func(ctx context.Context, network, address string) (net.Conn, error)
	head   time.Duration      // egressHeaderAge
	wait   time.Duration      // egressDialWait
	addr   time.Duration      // egressAddrWait
	gap    time.Duration      // egressRetryGap
	ctx    context.Context    // every lookup's and dial's, ended by close
	stop   context.CancelFunc // ends ctx
	wg     sync.WaitGroup
	mu     sync.Mutex
	open   map[net.Conn]struct{} // nil once closed
}

// newEgress is a forward, not yet serving, that looks names up with lookup and connects with dial.
func newEgress(lookup func(context.Context, string, string) ([]netip.Addr, error),
	dial func(context.Context, string, string) (net.Conn, error)) *egressServer {
	ctx, stop := context.WithCancel(context.Background())
	return &egressServer{lookup: lookup, dial: dial, head: egressHeaderAge, wait: egressDialWait, addr: egressAddrWait, gap: egressRetryGap,
		ctx: ctx, stop: stop, open: map[net.Conn]struct{}{}}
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
	s := newEgress(net.DefaultResolver.LookupNetIP, (&net.Dialer{}).DialContext)
	s.ln = ln
	s.wg.Add(1)
	go s.serve()
	return s, nil
}

// close stops the forward and ends every connection it carries, and every lookup and dial it waits on: a stopped
// proxy VM keeps none open.
func (s *egressServer) close() {
	_ = s.ln.Close()
	s.stop()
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
	_ = c.SetReadDeadline(time.Now().Add(s.head))
	head := &io.LimitedReader{R: c, N: egressHeaderMax}
	br := bufio.NewReader(head)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	_ = c.SetReadDeadline(time.Time{}) // the dial has its own budget, and a tunnel none
	host, status := egressTarget(req)
	var up net.Conn
	var why error
	if status == 0 {
		up, status, why = s.connect(host)
	}
	if status != 0 {
		if s.ctx.Err() != nil {
			return // closed: the boot ended, and Squid with it
		}
		reason := ""
		if why != nil {
			reason = ": " + sys.SanitizeLine(why.Error())
		}
		sys.Info("the proxy VM's egress forward refused CONNECT %s: %d %s%s", sys.SanitizeLine(req.Host), status, http.StatusText(status), reason)
		_ = c.SetWriteDeadline(time.Now().Add(egressAnswerWait)) // a peer that does not read it cannot hold the connection
		_, _ = io.WriteString(c, "HTTP/1.1 "+strconv.Itoa(status)+" "+http.StatusText(status)+"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	if !s.track(up) {
		return
	}
	defer s.untrack(up)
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
// s.wait: 403 when it has none, 502 when none answers, each with the reason. A try whose lookup fails, or whose every
// dial fails, is made again s.gap later while s.wait lasts: the host's resolver and network fail for seconds while
// the host's network changes (#139), and Squid hands its client a 502 as the answer. Each address's dial has its own
// s.addr within that, so a host with several addresses is not given up on at the first that never answers (#153).
func (s *egressServer) connect(host string) (net.Conn, int, error) {
	ctx, cancel := context.WithTimeout(s.ctx, s.wait)
	defer cancel()
	var failed error
	for n := 1; ; n++ {
		up, status, err := s.try(ctx, host)
		if status != http.StatusBadGateway {
			if up != nil && failed != nil {
				sys.Info("the proxy VM's egress forward reached %s at try %d, after: %s", host, n, sys.SanitizeLine(failed.Error()))
			}
			return up, status, err
		}
		failed = err
		gap := time.NewTimer(s.gap)
		select {
		case <-ctx.Done():
			gap.Stop()
			return nil, status, fmt.Errorf("%w (tries: %d in %s)", err, n, s.wait)
		case <-gap.C:
		}
	}
}

// try is one lookup of host and a dial of each of its public IPv4 addresses in turn, until one answers. Each dial is
// cut off after s.addr, or when ctx ends: an address whose SYN is dropped would otherwise hold ctx's whole budget and
// the host's other addresses would never be tried (#153). A dial that fails sooner, refused or without a route, moves
// on at once.
func (s *egressServer) try(ctx context.Context, host string) (net.Conn, int, error) {
	addrs, err := s.lookup(ctx, "ip4", host)
	if err != nil {
		return nil, http.StatusBadGateway, err
	}
	status, err := http.StatusForbidden, errNoPublic
	for _, a := range addrs {
		if !egressPublic(a) {
			continue
		}
		dctx, cancel := context.WithTimeout(ctx, s.addr)
		up, derr := s.dial(dctx, "tcp4", net.JoinHostPort(a.Unmap().String(), egressPort))
		cancel()
		if derr == nil {
			return up, 0, nil
		}
		status, err = http.StatusBadGateway, derr
	}
	return nil, status, err
}

// closeWrite ends c's sending side, so the other end reads EOF while c can still read.
func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}
