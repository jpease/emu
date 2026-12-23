package docker

import (
	"context"
	"io"
	"net"
	"os/exec"
	"strconv"
	"sync"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
)

// maxRelays caps the connections one published port relays at once; a connection past it is closed unserved.
const maxRelays = 64

// relayLinger is how many seconds socat waits for more of the reply once the client has stopped sending. A client that
// has gone looks the same to socat, so this also bounds how long an idle abandoned connection keeps its slot.
const relayLinger = "30"

// relayCmd builds the command that carries one connection to the session's port: its stdin is the connection's
// bytes to the port and its stdout the port's reply.
type relayCmd func(ctx context.Context, port int) *exec.Cmd

// execRelay is the docker route's relayCmd. socat dials the session's own 127.0.0.1, so a relay reaches only the
// session's own port and opens no egress.
func execRelay(session string) relayCmd {
	return func(ctx context.Context, port int) *exec.Cmd {
		return dockercli.DockerContext(ctx, "exec", "-i", session, "/usr/bin/socat", "-t", relayLinger, "-", "TCP:127.0.0.1:"+strconv.Itoa(port))
	}
}

// publisher holds a session's listeners, one per published port, each on the session's own loopback address. While
// it has any, serving is the span of their life, which Close's step waits on; trace is that step's trace parent.
type publisher struct {
	cancel    context.CancelFunc
	listeners []net.Listener
	wg        sync.WaitGroup
	trace     context.Context
	serving   *sys.Span
}

// Span names of the published ports: their life, and the end of it at teardown.
const (
	spanPublishServe sys.SpanName = "publish.serve"
	spanPublishClose sys.SpanName = "publish.close"
)

// startPublish listens on every port of p and relays each accepted connection with cmd, until Close. A port that
// cannot be bound fails it with every listener already opened closed again. ctx is the trace parent of Close's step;
// the listeners' life is a span under the run's root.
func startPublish(ctx context.Context, p driver.Published, cmd relayCmd) (*publisher, error) {
	relayCtx, cancel := context.WithCancel(context.Background())
	pub := &publisher{cancel: cancel, trace: ctx}
	for _, port := range p.Ports {
		l, err := net.Listen("tcp4", net.JoinHostPort(p.Addr, strconv.Itoa(port)))
		if err != nil {
			pub.Close()
			return nil, sys.Errorf("cannot publish %s: %v", net.JoinHostPort(p.Addr, strconv.Itoa(port)), err)
		}
		pub.listeners = append(pub.listeners, l)
		pub.wg.Add(1)
		go func() {
			defer pub.wg.Done()
			serve(relayCtx, l, port, cmd)
		}()
	}
	if len(pub.listeners) > 0 {
		_, pub.serving = sys.StartSpan(context.Background(), spanPublishServe)
	}
	return pub, nil
}

// Close stops accepting, ends every open relay and waits for them. Safe on a nil publisher.
func (p *publisher) Close() {
	if p == nil {
		return
	}
	var span *sys.Span
	if p.serving != nil {
		_, span = sys.StartSpan(driver.ToolExited(p.trace), spanPublishClose, sys.WaitsOn(p.serving.ID()))
	}
	p.cancel()
	for _, l := range p.listeners {
		_ = l.Close()
	}
	p.wg.Wait()
	p.serving.End(nil)
	span.End(nil)
}

// serve accepts on l until it is closed, relaying at most maxRelays connections at once.
func serve(ctx context.Context, l net.Listener, port int, cmd relayCmd) {
	slots := make(chan struct{}, maxRelays)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			relay(conn, cmd(ctx, port))
		}()
	}
}

// relay joins conn to c's stdin and stdout until the port's side ends or c is killed (its context cancelled), then closes both
// directions and reaps c. A client that stops sending closes only c's stdin: socat then lets the reply finish, ending
// once it has been silent for relayLinger seconds, and the relay ends when it exits.
func relay(conn net.Conn, c *exec.Cmd) {
	defer func() { _ = conn.Close() }()
	in, err := c.StdinPipe()
	if err != nil {
		return
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return
	}
	if c.Start() != nil {
		return
	}
	go func() {
		_, _ = io.Copy(in, conn)
		_ = in.Close()
	}()
	_, _ = io.Copy(conn, out)
	_ = out.Close() // a client that left early: docker's next write fails instead of blocking on a pipe nobody reads
	_ = conn.Close()
	_ = in.Close()
	_ = c.Wait()
}
