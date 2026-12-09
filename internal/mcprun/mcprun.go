// Package mcprun is emu run's side of a session's MCP gateway (docs/design-mcp-gateway.md, sections 4.3, 5 and 9):
// it decides which of the repo's MCP servers the session gets, feeds the gateway its configuration and access tokens
// on stdin, refreshes the tokens while the session runs, and records what the gateway reports on stdout. Both routes
// use it: the docker route's gateway is a container, the macOS VM route's a host process.
package mcprun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/repo"
)

// Server is one MCP server a repo's policy enables: what the gateway serves (its tool lists and the repo's pins) and
// what a refresh needs.
type Server struct {
	Gateway mcpgw.Server
	Auth    mcpauth.Server
}

// OpenStore opens the MCP token store beside the env file's encryption state.
func OpenStore(c *config.Config) (mcpauth.SecretStore, error) {
	return mcpauth.OpenStore(c.StateDir, filepath.Join(c.ConfigDir, "env"))
}

// NewRefresher refreshes tokens in st and records each refresh in the auth audit log.
func NewRefresher(c *config.Config, st mcpauth.SecretStore) *mcpauth.Refresher {
	return &mcpauth.Refresher{HTTP: mcpauth.NewHTTPClient(), Store: st, StateDir: c.StateDir, Now: time.Now,
		Audit: func(server, outcome string) { mcpstate.AuthEvent(c.StateDir, server, outcome, time.Now()) }}
}

// Plan is a session's gateway as emu run decided it before the session starts: the servers with a valid login, their
// policy and approvals, and the access tokens to start with.
type Plan struct {
	// Config is the gateway's configuration; the driver sets Session and Route before it starts the gateway.
	Config mcpgw.Config

	stateDir string
	slug     repo.Slug
	auth     map[string]mcpauth.Server
	records  map[string]mcpauth.Record
	rf       *mcpauth.Refresher
}

// Names are the session's server names, sorted.
func (p *Plan) Names() []string {
	names := make([]string, 0, len(p.Config.Servers))
	for _, s := range p.Config.Servers {
		names = append(names, s.Name)
	}
	return names
}

// Prepare decides a session's gateway from the servers the repo's policy enables: nil when there are none, when
// the session is a --net dev one (dev) and the policy lacks mcp_dev (devAllowed), or when no server has a valid
// login. Each server left out is reported through note, which never receives a token.
func Prepare(ctx context.Context, stateDir string, slug repo.Slug, servers []Server, dev, devAllowed bool,
	rf *mcpauth.Refresher, note func(string)) (*Plan, error) {
	if len(servers) == 0 {
		return nil, nil
	}
	if dev && !devAllowed {
		note("MCP servers are not started for a --net dev session: the repo's policy does not set mcp_dev = true")
		return nil, nil
	}
	plan := &Plan{stateDir: stateDir, slug: slug, auth: map[string]mcpauth.Server{}, records: map[string]mcpauth.Record{}, rf: rf}
	for _, s := range servers {
		name := s.Gateway.Name
		rec, err := rf.Fresh(ctx, s.Auth, "")
		if errors.Is(err, mcpauth.ErrNeedsLogin) {
			note(fmt.Sprintf("%s: no valid login; run: emu mcp login %s", name, name))
			continue
		}
		if err != nil {
			note(fmt.Sprintf("%s: left out: %v", name, err))
			continue
		}
		approved, err := mcpstate.Approvals(stateDir, name)
		if err != nil {
			return nil, err
		}
		g := s.Gateway
		g.Approved = approved
		plan.Config.Servers = append(plan.Config.Servers, g)
		plan.auth[name] = s.Auth
		plan.records[name] = rec
	}
	if len(plan.Config.Servers) == 0 {
		return nil, nil
	}
	return plan, nil
}

// Live is a running gateway's host side.
type Live struct {
	plan     *Plan
	mu       sync.Mutex // guards stdin and failed
	stdin    io.Writer
	failed   []string
	cancel   context.CancelFunc
	recorded chan error
	timers   sync.WaitGroup
}

// Serve feeds the gateway: the configuration line, then a token line per server; it then records stdout until its
// end and refreshes each token when 80% of its lifetime has passed or the gateway asks for a fresh one. warn reports
// lines the recorder refused. The configuration must have its Session and Route set.
func (p *Plan) Serve(stdin io.Writer, stdout io.Reader, warn func(string)) (*Live, error) {
	line, err := configLine(p.Config)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &Live{plan: p, stdin: stdin, cancel: cancel, recorded: make(chan error, 1)}
	if _, err := io.WriteString(stdin, line); err != nil {
		cancel()
		return nil, fmt.Errorf("the MCP gateway did not take its configuration: %w", err)
	}
	for _, name := range p.Names() {
		if err := l.sendToken(name, p.records[name].AccessToken); err != nil {
			cancel()
			return nil, err
		}
	}
	servers := map[string]bool{}
	for _, n := range p.Names() {
		servers[n] = true
	}
	_ = mcpstate.PruneAudit(mcpstate.AuditDir(p.stateDir, p.slug), time.Now())
	rec := &mcpstate.Recorder{
		Audit:    mcpstate.OpenAudit(mcpstate.AuditDir(p.stateDir, p.slug), mcpgw.MaxEventBytes, time.Now),
		QueueDir: mcpstate.QueueDir(p.stateDir, p.slug),
		Session:  p.Config.Session,
		Route:    p.Config.Route,
		Servers:  servers,
		Token:    func(name string) { go l.refresh(ctx, name) },
		Warn:     warn,
		Now:      time.Now,
	}
	go func() { l.recorded <- rec.Consume(stdout) }()
	for _, name := range p.Names() {
		l.timers.Add(1)
		go l.schedule(ctx, name)
	}
	return l, nil
}

// configLine is the gateway's first stdin line.
func configLine(c mcpgw.Config) (string, error) {
	if err := c.Check(); err != nil {
		return "", err
	}
	b, err := jsonLine(c)
	return string(b), err
}

// sendToken writes one token line; the token goes nowhere else.
func (l *Live) sendToken(name, token string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := io.WriteString(l.stdin, name+" "+token+"\n"); err != nil {
		return fmt.Errorf("the MCP gateway did not take the token for %s", name)
	}
	return nil
}

// schedule refreshes name's token each time 80% of its lifetime has passed, until the session ends.
func (l *Live) schedule(ctx context.Context, name string) {
	defer l.timers.Done()
	for {
		l.mu.Lock()
		due := mcpauth.DueAt(l.plan.records[name])
		l.mu.Unlock()
		if due.IsZero() {
			return
		}
		t := time.NewTimer(max(time.Until(due), time.Second))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		if !l.refresh(ctx, name) {
			return
		}
	}
}

// refresh gets name a fresh token under the store's lock and sends it to the gateway: at 80% of the token's lifetime,
// or when the server answered 401. The current token is passed as stale, so the store's record is refreshed unless
// another process already replaced it. It reports whether a token was sent; a failure is kept for the end of the
// session.
func (l *Live) refresh(ctx context.Context, name string) bool {
	l.mu.Lock()
	cur := l.plan.records[name]
	l.mu.Unlock()
	r, err := l.plan.rf.Fresh(ctx, l.plan.auth[name], cur.AccessToken)
	if err != nil {
		if ctx.Err() == nil {
			l.mu.Lock()
			l.failed = append(l.failed, fmt.Sprintf("%s: %v; run: emu mcp login %s", name, err, name))
			l.mu.Unlock()
		}
		return false
	}
	l.mu.Lock()
	l.plan.records[name] = r
	l.mu.Unlock()
	return l.sendToken(name, r.AccessToken) == nil
}

// Stop ends the refreshes, waits for the gateway's stdout to end (its caller has closed stdin and the gateway has
// exited) and returns the failures the owner should hear about, sorted. Stop never prints a token.
func (l *Live) Stop() []string {
	l.cancel()
	l.timers.Wait()
	var out []string
	select {
	case err := <-l.recorded:
		if err != nil {
			out = append(out, "reading the MCP gateway's events: "+err.Error())
		}
	case <-time.After(10 * time.Second):
		out = append(out, "the MCP gateway's events did not end")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return append(out, slices.Sorted(slices.Values(l.failed))...)
}

// jsonLine is v as one JSON line.
func jsonLine(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	return append(b, '\n'), err
}
