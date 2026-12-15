package vm

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

// The proxy VM's names (D-462). A Linux guest has no resolver (D-392), and vmnet's own DNS forwarder (192.168.64.1:53)
// answered nothing on the host this was built on; a listener of emu's on the host's network would meet the macOS
// application firewall. So the supervisor answers the proxy VM's DNS itself, with the host's own resolver, on an
// owner-only Unix socket that the relay's ssh forwards the guest's 127.0.0.1:3129 to (-R). In the guest a small relay
// (proxyDNSRelay, run by the guest's Python, as a transient unit with a dynamic user) takes the Squid container's
// UDP questions, which the guest's filter sends to it, and asks them over that TCP forward. The answers are A and AAAA
// for host names only, which is all Squid asks: no other type, no zone transfer, no recursion of its own.

// dnsTTL is the time to live of every answer: short, so a name's change reaches Squid soon.
const dnsTTL = 30

// dnsMaxUDP bounds every answer: the guest's relay returns it as one UDP datagram without EDNS0. Addresses that do not
// fit are left out.
const dnsMaxUDP = 512

// dnsServer is the supervisor's DNS service for one proxy VM.
type dnsServer struct {
	ln     net.Listener
	lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)
	wg     sync.WaitGroup
}

// startDNS answers DNS over TCP on the Unix socket sock, made mode 600, with the host's resolver.
func startDNS(sock string) (*dnsServer, error) {
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	s := &dnsServer{ln: ln, lookup: net.DefaultResolver.LookupNetIP}
	s.wg.Add(1)
	go s.serve()
	return s, nil
}

func (s *dnsServer) close() {
	_ = s.ln.Close()
	s.wg.Wait()
}

func (s *dnsServer) serve() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() { _ = c.Close() }()
			s.serveConn(c)
		}()
	}
}

// serveConn answers the length-prefixed questions of one TCP connection until it is idle for 10 s.
func (s *dnsServer) serveConn(c net.Conn) {
	for {
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		var l [2]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return
		}
		q := make([]byte, binary.BigEndian.Uint16(l[:]))
		if _, err := io.ReadFull(c, q); err != nil {
			return
		}
		a := s.answer(q)
		if a == nil {
			return
		}
		binary.BigEndian.PutUint16(l[:], uint16(len(a)))
		if _, err := c.Write(append(l[:], a...)); err != nil {
			return
		}
	}
}

// DNS codes.
const (
	dnsTypeA     = 1
	dnsTypeAAAA  = 28
	dnsClassIN   = 1
	dnsNoError   = 0
	dnsServFail  = 2
	dnsNXDomain  = 3
	dnsNotImp    = 4
	dnsRefused   = 5
	dnsQR        = 0x8000
	dnsRD        = 0x0100
	dnsRA        = 0x0080
	dnsOpcodeMax = 0x7800
)

// dnsQuestion is a parsed query: its ID, RD flag, question section as sent, name, type and class.
type dnsQuestion struct {
	id       uint16
	rd       bool
	section  []byte
	name     string
	qtype    uint16
	qclass   uint16
	standard bool
}

// parseDNS reads a query with exactly one question; ok is false for anything else (a response, a malformed message),
// which gets no answer.
func parseDNS(m []byte) (q dnsQuestion, ok bool) {
	if len(m) < 12 {
		return q, false
	}
	flags := binary.BigEndian.Uint16(m[2:4])
	if flags&dnsQR != 0 || binary.BigEndian.Uint16(m[4:6]) != 1 {
		return q, false
	}
	q.id, q.rd, q.standard = binary.BigEndian.Uint16(m[0:2]), flags&dnsRD != 0, flags&dnsOpcodeMax == 0
	i := 12
	var labels []string
	for {
		if i >= len(m) {
			return q, false
		}
		n := int(m[i])
		i++
		if n == 0 {
			break
		}
		if n > 63 || i+n > len(m) {
			return q, false // compression pointers and long labels are not a question's
		}
		labels = append(labels, string(m[i:i+n]))
		i += n
	}
	if i+4 > len(m) {
		return q, false
	}
	q.qtype, q.qclass = binary.BigEndian.Uint16(m[i:i+2]), binary.BigEndian.Uint16(m[i+2:i+4])
	q.section, q.name = m[12:i+4], strings.Join(labels, ".")
	return q, true
}

// hostName reports whether name is a DNS host name: letters, digits, hyphens and underscores in dot-separated labels,
// at most 253 bytes.
func hostName(name string) bool {
	if name == "" || len(name) > 253 {
		return false
	}
	for _, l := range strings.Split(name, ".") {
		if l == "" {
			return false
		}
		for _, r := range l {
			if !hostNameRune(r) {
				return false
			}
		}
	}
	return true
}

// hostNameRune reports whether r may be in a host name's label.
func hostNameRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_'
}

// answer is the response to query m, at most dnsMaxUDP bytes, or nil for a message that gets none.
func (s *dnsServer) answer(m []byte) []byte {
	limit := dnsMaxUDP
	q, ok := parseDNS(m)
	if !ok {
		return nil
	}
	switch {
	case !q.standard:
		return dnsReply(q, dnsNotImp, nil, limit)
	case q.qclass != dnsClassIN || (q.qtype != dnsTypeA && q.qtype != dnsTypeAAAA) || !hostName(q.name):
		return dnsReply(q, dnsRefused, nil, limit)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	network, other := "ip4", "ip6"
	if q.qtype == dnsTypeAAAA {
		network, other = "ip6", "ip4"
	}
	addrs, err := s.lookup(ctx, network, q.name)
	if err != nil {
		var de *net.DNSError
		if !errors.As(err, &de) || !de.IsNotFound {
			return dnsReply(q, dnsServFail, nil, limit)
		}
		// A name with addresses of the other family only has no data of this type; it is not a missing name.
		if alt, aerr := s.lookup(ctx, other, q.name); aerr == nil && len(alt) > 0 {
			return dnsReply(q, dnsNoError, nil, limit)
		}
		return dnsReply(q, dnsNXDomain, nil, limit)
	}
	return dnsReply(q, dnsNoError, addrs, limit)
}

// dnsReply is the response to q with rcode and the addresses of q's type among addrs, as many as fit in limit.
func dnsReply(q dnsQuestion, rcode uint16, addrs []netip.Addr, limit int) []byte {
	var rrs [][]byte
	size := 12 + len(q.section)
	for _, a := range addrs {
		a = a.Unmap()
		var data []byte
		switch {
		case q.qtype == dnsTypeA && a.Is4():
			b := a.As4()
			data = b[:]
		case q.qtype == dnsTypeAAAA && a.Is6():
			b := a.As16()
			data = b[:]
		default:
			continue
		}
		rr := make([]byte, 12, 12+len(data))
		binary.BigEndian.PutUint16(rr[0:2], 0xc00c) // the name: a pointer to the question's
		binary.BigEndian.PutUint16(rr[2:4], q.qtype)
		binary.BigEndian.PutUint16(rr[4:6], dnsClassIN)
		binary.BigEndian.PutUint32(rr[6:10], dnsTTL)
		binary.BigEndian.PutUint16(rr[10:12], uint16(len(data)))
		rr = append(rr, data...)
		if size+len(rr) > limit {
			break
		}
		size += len(rr)
		rrs = append(rrs, rr)
	}
	out := make([]byte, 12, size)
	binary.BigEndian.PutUint16(out[0:2], q.id)
	flags := dnsQR | dnsRA | rcode
	if q.rd {
		flags |= dnsRD
	}
	binary.BigEndian.PutUint16(out[2:4], flags)
	binary.BigEndian.PutUint16(out[4:6], 1)
	binary.BigEndian.PutUint16(out[6:8], uint16(len(rrs)))
	out = append(out, q.section...)
	for _, rr := range rrs {
		out = append(out, rr...)
	}
	return out
}
