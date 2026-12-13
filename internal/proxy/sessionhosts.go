package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// Per-session hosts (D-182): the allow_llm and allow_dev of a repo's [repo] table reach that repo's container sessions
// alone. Squid tells sessions apart by source address, so each live session that has such hosts gets an allow rule
// for its own subnet and a host list of its own. They live in the sessions directory beside the rendered files,
// which compose.yaml mounts whole at sessionsMount: sessions.conf, which squid.conf includes, a <network>.txt list per
// session, and sessions.json, the state they are rendered from. A change is applied with `squid -k reconfigure`, not
// by recreating the proxy, and FilesDigest does not cover these files, so a session start or end never makes the
// proxy look outdated.
const (
	sessionsDir   = "sessions"
	sessionsConf  = "sessions.conf"
	sessionsState = "sessions.json"
	sessionsMount = "/etc/squid/sessions"
	sessionsLock  = "proxy-sessions" // the config lock that serialises the changes of concurrent emu runs
)

// sessionsDirOf is the sessions directory under the proxy's rendered files in proxyDir.
func sessionsDirOf(proxyDir string) string { return filepath.Join(proxyDir, sessionsDir) }

// sessionEntry is one live session's hosts and the subnet Squid allows them from.
type sessionEntry struct {
	Subnet netip.Prefix `json:"subnet"`
	Hosts  []Host       `json:"hosts"`
}

// sessionState is every session that has repo hosts, by its network's name.
type sessionState map[string]sessionEntry

// sessionNetName is the shape of a Docker network name, which also names the session's host list file.
var sessionNetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// renderSessions is the sessions directory's rendered files by name: sessions.conf, with three lines per session (its
// subnet, its host list, and the allow rule joining them, which ends in the private-address ACLs like every allow
// rule), and each session's host list. With no session the conf holds only its header, which Squid includes as
// nothing.
func renderSessions(st sessionState) map[string]string {
	files := map[string]string{}
	var b strings.Builder
	b.WriteString("# Per-session hosts (D-182): each container session's repo allow_llm / allow_dev, allowed from that session's\n" +
		"# subnet only. emu writes this file at session start and end and applies it with squid -k reconfigure.\n")
	for i, name := range slices.Sorted(maps.Keys(st)) {
		e := st[name]
		list := name + ".txt"
		files[list], _ = hostList("# The repo hosts of the session on network "+name+"; emu writes this file.\n", e.Hosts)
		acl := fmt.Sprintf("session_%d", i)
		fmt.Fprintf(&b, "acl %s_src src %s\n", acl, e.Subnet)
		fmt.Fprintf(&b, "acl %s_hosts dstdomain -n \"%s/%s\"\n", acl, sessionsMount, list)
		b.WriteString(allowLine(acl+"_src", acl+"_hosts") + "\n")
	}
	files[sessionsConf] = b.String()
	return files
}

// startSession is st once the session on network, whose subnet is subnet, has started with hosts. Every entry whose
// subnet overlaps it goes first: two live networks never overlap, so such an entry belongs to a session whose emu run
// died before its end removed it, and the new session must not inherit its hosts. The session's own entry is added
// only when it has hosts.
func startSession(st sessionState, network string, subnet netip.Prefix, hosts []Host) sessionState {
	next := sessionState{}
	for name, e := range st {
		if name != network && !e.Subnet.Overlaps(subnet) {
			next[name] = e
		}
	}
	if len(hosts) > 0 {
		next[network] = sessionEntry{Subnet: subnet, Hosts: hosts}
	}
	return next
}

// endSession is st without the session on network.
func endSession(st sessionState, network string) sessionState {
	next := maps.Clone(st)
	delete(next, network)
	return next
}

// readSessionState reads dir's sessions.json; a missing file is no session.
func readSessionState(dir string) (sessionState, error) {
	b, err := os.ReadFile(filepath.Join(dir, sessionsState))
	if errors.Is(err, fs.ErrNotExist) {
		return sessionState{}, nil
	}
	if err != nil {
		return nil, err
	}
	st := sessionState{}
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, sys.Errorf("%s: %v", filepath.Join(dir, sessionsState), err)
	}
	return st, nil
}

// sameSessions reports whether a and b hold the same sessions, subnets and hosts.
func sameSessions(a, b sessionState) bool {
	return maps.EqualFunc(a, b, func(x, y sessionEntry) bool { return x.Subnet == y.Subnet && slices.Equal(x.Hosts, y.Hosts) })
}

// applySessions changes the state in dir with change and applies the result: it writes the host lists and
// sessions.conf, has the running proxy reread its configuration (reconfigure), then records the state and removes
// the lists of sessions that are gone. Nothing is written and reconfigure is not called when neither the state nor
// sessions.conf would change, which is every session start and end where no session has repo hosts. When
// reconfigure fails, sessions.conf is put back and the state is left as it was, so the next change tries again.
func applySessions(ctx context.Context, dir string, change func(sessionState) sessionState, reconfigure func(context.Context) error) error {
	old, err := readSessionState(dir)
	if err != nil {
		return err
	}
	next := change(old)
	if err := checkSessionNames(next); err != nil {
		return err
	}
	files := renderSessions(next)
	confPath := filepath.Join(dir, sessionsConf)
	cur, err := os.ReadFile(confPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if sameSessions(old, next) && string(cur) == files[sessionsConf] {
		return nil
	}
	if err := writeSessionFiles(dir, files); err != nil {
		return err
	}
	if err := reconfigure(ctx); err != nil {
		if cur == nil {
			cur = []byte(renderSessions(nil)[sessionsConf])
		}
		_ = config.WriteAtomic(confPath, cur, 0o644)
		return err
	}
	return recordSessions(dir, old, next)
}

// checkSessionNames refuses a session network name in st that is not a Docker network name: it also names a file.
func checkSessionNames(st sessionState) error {
	for name := range st {
		if !sessionNetName.MatchString(name) {
			return sys.Errorf("session network %q is not a Docker network name", name)
		}
	}
	return nil
}

// writeSessionFiles writes the rendered files into dir: the host lists first, as sessions.conf names them and Squid
// reads both when it reconfigures (or restarts), then sessions.conf.
func writeSessionFiles(dir string, files map[string]string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if name == sessionsConf {
			continue
		}
		if err := config.WriteAtomic(filepath.Join(dir, name), []byte(files[name]), 0o644); err != nil {
			return err
		}
	}
	return config.WriteAtomic(filepath.Join(dir, sessionsConf), []byte(files[sessionsConf]), 0o644)
}

// recordSessions records next as dir's state once the proxy has taken it, and removes the host lists of the sessions
// of old that next no longer holds.
func recordSessions(dir string, old, next sessionState) error {
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := config.WriteAtomic(filepath.Join(dir, sessionsState), append(b, '\n'), 0o644); err != nil {
		return err
	}
	for name := range old {
		if _, kept := next[name]; !kept {
			_ = os.Remove(filepath.Join(dir, name+".txt"))
		}
	}
	return nil
}

// reconfigureArgs has the running proxy reread its configuration, after `squid -k parse` has accepted it: Squid stops
// when a reconfigure meets a configuration it refuses, which would cut every session off, so a refused one never
// reaches it.
func reconfigureArgs() []string {
	return []string{"exec", ProxyContainer(), "sh", "-c", "squid -k parse 2>&1 && squid -k reconfigure 2>&1"}
}

// reconfigureProxy runs reconfigureArgs. ctx is the trace parent of its docker run.
func reconfigureProxy(ctx context.Context) error {
	out, err := sys.CombinedOutputCmd(ctx, docker.Docker(reconfigureArgs()...))
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return sys.Errorf("the proxy did not take the per-session hosts (squid -k reconfigure): %v: %s", err,
			strings.Join(lines[max(len(lines)-5, 0):], "\n"))
	}
	return nil
}

// lockedSessions runs applySessions on c's sessions directory under the sessions lock, with the real reconfigure.
func lockedSessions(ctx context.Context, c *config.Config, change func(sessionState) sessionState) error {
	release, err := c.LockFile(sessionsLock)
	if err != nil {
		return err
	}
	defer release()
	return applySessions(ctx, sessionsDirOf(ProxyDir(c)), change, reconfigureProxy)
}

// StartSessionHosts gives the container session on network, whose subnet is subnet, its repo's hosts, and drops the
// hosts of any older session on an overlapping subnet (startSession). It runs once the network exists and before the
// session's container starts; a failure must refuse the session, since the proxy may still hold another session's
// rule for its subnet. A session without hosts, when no stale rule covers its subnet, costs no docker call. ctx is
// the trace parent of its docker run.
func StartSessionHosts(ctx context.Context, c *config.Config, network string, subnet netip.Prefix, hosts []Host) error {
	return lockedSessions(ctx, c, func(st sessionState) sessionState { return startSession(st, network, subnet, hosts) })
}

// EndSessionHosts drops the hosts of the session on network, at its end. A session whose emu run dies before this
// leaves its rule in place until a session takes an overlapping subnet (StartSessionHosts); until then no session's
// address matches it. ctx is the trace parent of its docker run.
func EndSessionHosts(ctx context.Context, c *config.Config, network string) error {
	return lockedSessions(ctx, c, func(st sessionState) sessionState { return endSession(st, network) })
}

// EnsureSessionsConf creates the sessions directory under proxyDir and, when missing, its empty sessions.conf:
// squid.conf includes it, and Squid does not start without it. An existing one is kept, as it holds the live
// sessions' rules.
func EnsureSessionsConf(proxyDir string) error {
	dir := sessionsDirOf(proxyDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, sessionsConf)
	if _, err := os.Stat(path); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return config.WriteAtomic(path, []byte(renderSessions(nil)[sessionsConf]), 0o644)
}
