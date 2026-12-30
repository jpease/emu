// Package mcprun is emu run's side of a session's MCP gateway (docs/design/mcp-gateway.md, sections 4.3, 5 and 9):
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
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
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

// refreshRetry is how long after a failed scheduled refresh the next one runs.
const refreshRetry = time.Minute

// errNotTaken is a token line the gateway did not take.
var errNotTaken = errors.New("the MCP gateway did not take the token for")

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
	retry    time.Duration // refreshRetry; a test shortens it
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
// login. Each server left out, and each pin no approved tool declares, is reported through note, which never receives
// a token.
func Prepare(ctx context.Context, stateDir string, slug repo.Slug, servers []Server, dev, devAllowed bool,
	rf *mcpauth.Refresher, note func(string)) (*Plan, error) {
	if len(servers) == 0 {
		return nil, nil
	}
	if dev && !devAllowed {
		note("MCP servers are not started: --net dev needs mcp_dev = true in the policy")
		return nil, nil
	}
	plan := &Plan{stateDir: stateDir, slug: slug, auth: map[string]mcpauth.Server{}, records: map[string]mcpauth.Record{},
		rf: rf, retry: refreshRetry}
	for _, s := range servers {
		name := s.Gateway.Name
		rec, err := rf.Fresh(ctx, s.Auth, "")
		if errors.Is(err, mcpauth.ErrNeedsLogin) {
			note(fmt.Sprintf("%s: no valid login\n%s", name, sys.TryLine("emu mcp login "+name)))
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
		for _, w := range g.PinWarnings() {
			note(w)
		}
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
	plan      *Plan
	mu        sync.Mutex // guards stdin, sent, stopped, failed and plan.records
	stdin     io.Writer
	sent      map[string]int // token lines written per server, the gateway's token generation
	stopped   bool           // Stop has begun: no refresh starts
	failed    map[string]string
	cancel    context.CancelFunc
	recorded  chan error
	timers    sync.WaitGroup
	refreshes sync.WaitGroup // Add only under mu while stopped is false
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
	l := &Live{plan: p, stdin: stdin, sent: map[string]int{}, failed: map[string]string{}, cancel: cancel,
		recorded: make(chan error, 1)}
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
	_ = mcpstate.PruneLogs(p.stateDir, p.slug, time.Now())
	rec := &mcpstate.Recorder{
		Audit:    mcpstate.OpenAudit(mcpstate.AuditDir(p.stateDir, p.slug), mcpgw.MaxEventBytes, time.Now),
		QueueDir: mcpstate.QueueDir(p.stateDir, p.slug),
		Session:  p.Config.Session,
		Route:    p.Config.Route,
		Servers:  servers,
		Token:    l.requested,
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

// sendToken writes one token line and counts it; the token goes nowhere else. The caller holds mu, or no other
// goroutine runs yet.
func (l *Live) sendToken(name, token string) error {
	if _, err := io.WriteString(l.stdin, name+" "+token+"\n"); err != nil {
		return fmt.Errorf("%w %s", errNotTaken, name)
	}
	l.sent[name]++
	return nil
}

// requested starts a refresh for a 401 the gateway reports for name's token of generation gen. A token already
// replaced needs none. The gateway is not trusted, so only the current generation counts.
func (l *Live) requested(name string, gen int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped || gen != l.sent[name] {
		return
	}
	stale := l.plan.records[name].AccessToken
	l.refreshes.Add(1)
	go func() {
		defer l.refreshes.Done()
		_ = l.refresh(name, stale) // a failure is kept for Stop
	}()
}

// schedule refreshes name's token each time 80% of its lifetime has passed, until the session ends, the login is
// missing or refused, or the gateway takes no more tokens. Any other failure is tried again after plan.retry.
func (l *Live) schedule(ctx context.Context, name string) {
	defer l.timers.Done()
	var retry time.Duration
	for {
		// The token belongs to the due time: when a 401 replaces it during the wait, Fresh sends no request.
		l.mu.Lock()
		due, stale := mcpauth.DueAt(l.plan.records[name]), l.plan.records[name].AccessToken
		l.mu.Unlock()
		if due.IsZero() {
			return
		}
		wait := retry
		if wait == 0 {
			wait = max(time.Until(due), time.Second)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		if !l.begin() {
			return
		}
		err := l.refresh(name, stale)
		l.refreshes.Done()
		switch {
		case err == nil:
			retry = 0
		case errors.Is(err, mcpauth.ErrNeedsLogin), errors.Is(err, errNotTaken):
			return
		default:
			retry = l.plan.retry
		}
	}
}

// begin counts a refresh that Stop waits for, unless Stop has begun.
func (l *Live) begin() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return false
	}
	l.refreshes.Add(1)
	return true
}

// refresh gets name a token newer than stale under the store's lock and sends it to the gateway, unless the gateway
// already has it. A failure is kept for the end of the session until a later refresh works.
func (l *Live) refresh(name, stale string) error {
	// Not the timers' context: once sent, the request has spent the refresh token, so its answer must be saved. The
	// HTTP client's timeout bounds it.
	r, err := l.plan.rf.Fresh(context.Background(), l.plan.auth[name], stale)
	l.mu.Lock()
	defer l.mu.Unlock()
	if errors.Is(err, mcpauth.ErrNeedsLogin) {
		l.failed[name] = fmt.Sprintf("%s: %v\n%s", name, err, sys.TryLine("emu mcp login "+name))
		return err
	}
	if err != nil {
		l.failed[name] = fmt.Sprintf("%s: the last token refresh failed: %v", name, err)
		return err
	}
	delete(l.failed, name)
	// The record and the generation change together, so a second 401 report cannot slip between them.
	old := l.plan.records[name].AccessToken
	l.plan.records[name] = r
	if r.AccessToken == old {
		return nil
	}
	return l.sendToken(name, r.AccessToken)
}

// Stop ends the refreshes, waits for a started one to be saved and for the gateway's stdout to end (its caller has
// closed stdin and the gateway has exited), and returns the failures the owner should hear about, sorted. Stop never
// prints a token.
func (l *Live) Stop() []string {
	l.mu.Lock()
	l.stopped = true
	l.mu.Unlock()
	l.cancel()
	l.timers.Wait()
	l.refreshes.Wait()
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
	return append(out, slices.Sorted(maps.Values(l.failed))...)
}

// jsonLine is v as one JSON line.
func jsonLine(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	return append(b, '\n'), err
}
