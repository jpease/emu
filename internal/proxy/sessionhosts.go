package proxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// Per-session hosts (D-182): the allow_llm, allow_dev and allow_presets of a repo's [repo] table reach that repo's sessions alone.
// Squid tells container sessions apart by source address, so each live container session that has such hosts gets an
// allow rule for its own subnet and a host list of its own; a macOS VM session gets them on its VM slot's listeners
// (slothosts.go, D-188). They live in the sessions directory beside the rendered files, which compose.yaml mounts whole
// at sessionsMount: sessions.conf, which squid.conf includes, a <name>.txt list per entry, and sessions.json, the
// state they are rendered from. A change is applied with `squid -k reconfigure`, not by recreating the proxy, and
// FilesDigest does not cover these files, so a session start or end never makes the proxy look outdated.
const (
	sessionsDir   = "sessions"
	sessionsConf  = "sessions.conf"
	sessionsState = "sessions.json"
	sessionsMount = "/etc/squid/sessions"
	sessionsLock  = "proxy-sessions" // the config lock that serialises the changes of concurrent emu runs

	// The marks of a reconfigure that has not succeeded, one for each proxy that reads the directory: the container
	// route's and the proxy VM.
	containerPending = "container.pending"
	vmPending        = "vm.pending"
)

// sessionsDirOf is the sessions directory under the proxy's rendered files in proxyDir.
func sessionsDirOf(proxyDir string) string { return filepath.Join(proxyDir, sessionsDir) }

// sessionEntry is one live session's hosts and where Squid allows them from: a container session's subnet, or the
// listeners of the VM slot a macOS VM session holds (Slot set, Subnet zero). A macOS VM verify run's entry (Verify, with
// its slot) is allowed on the slot's verify listener alone (D-191); a container verify run's is a subnet's like a
// session's.
type sessionEntry struct {
	Subnet netip.Prefix `json:"subnet,omitzero"`
	Slot   *int         `json:"slot,omitempty"`
	Verify bool         `json:"verify,omitempty"`
	Hosts  []Host       `json:"hosts"`
}

// sameFrom reports whether e and o are allowed from the same subnet or slot listeners.
func (e sessionEntry) sameFrom(o sessionEntry) bool {
	if (e.Slot == nil) != (o.Slot == nil) || e.Slot != nil && *e.Slot != *o.Slot {
		return false
	}
	return e.Subnet == o.Subnet && e.Verify == o.Verify
}

// sessionState is every session that has repo hosts: a container session by its network's name, a VM slot's by
// slotKey.
type sessionState map[string]sessionEntry

// sessionNetName is the shape of a Docker network name, which also names the session's host list file.
var sessionNetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// renderSessions is the sessions directory's rendered files by name: sessions.conf, with three lines per entry (where
// it is allowed from: a container session's subnet, or every listener of a VM slot; its host list; and the allow rule
// joining them, which ends in the private-address ACLs like every allow rule), and each entry's host list. With no
// entry the conf holds only its header, which Squid includes as nothing.
func renderSessions(st sessionState) map[string]string {
	files := map[string]string{}
	var b strings.Builder
	b.WriteString("# Per-session hosts (D-182): each session's repo allow_llm / allow_dev, allowed from a container session's\n" +
		"# subnet or on a macOS VM slot's listeners only (D-188). emu writes this file at session start and end and\n" +
		"# applies it with squid -k reconfigure.\n")
	for i, name := range slices.Sorted(maps.Keys(st)) {
		e := st[name]
		list := name + ".txt"
		acl := fmt.Sprintf("session_%d", i)
		from := acl + "_src"
		switch {
		case e.Slot != nil && e.Verify:
			files[list], _ = hostList(fmt.Sprintf("# The verify_allow hosts of the macOS VM verify run in slot %d; emu writes this file.\n", *e.Slot), e.Hosts)
			from = acl + "_on"
			fmt.Fprintf(&b, "acl %s myportname %s\n", from, VMVerifyListener(*e.Slot).Name)
		case e.Slot != nil:
			files[list], _ = hostList(fmt.Sprintf("# The repo hosts of the macOS VM session in slot %d; emu writes this file.\n", *e.Slot), e.Hosts)
			from = acl + "_on"
			fmt.Fprintf(&b, "acl %s myportname %s\n", from, strings.Join(vmSlotNames(*e.Slot), " "))
		default:
			files[list], _ = hostList("# The repo hosts of the session on network "+name+"; emu writes this file.\n", e.Hosts)
			fmt.Fprintf(&b, "acl %s src %s\n", from, e.Subnet)
		}
		fmt.Fprintf(&b, "acl %s_hosts dstdomain -n \"%s/%s\"\n", acl, sessionsMount, list)
		b.WriteString(allowLine(from, acl+"_hosts") + "\n")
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

// sameSessions reports whether a and b hold the same sessions, subnets or slots, and hosts.
func sameSessions(a, b sessionState) bool {
	return maps.EqualFunc(a, b, func(x, y sessionEntry) bool { return x.sameFrom(y) && slices.Equal(x.Hosts, y.Hosts) })
}

// applySessions changes the state in dir with change and applies the result: it writes the host lists and
// sessions.conf, has the running proxy reread its configuration (reconfigure, given the files just written, which it
// must find in the proxy's view of dir before Squid parses them), then records the state and removes the lists of
// sessions that are gone. Nothing is written and reconfigure is not called when the state would not change, every
// rendered file is already on disk and the last reconfigure succeeded, which is every session start and end where no
// session has repo hosts. A slot's list keeps its name from holder to holder, so a list a killed apply left behind
// differs from the state; comparing the files catches it. When reconfigure fails, the old state's files are put back
// and the state is left as it was. The proxy may have read the new files all the same, as when the call is
// interrupted. So the file pending, which names the proxy that reconfigure reaches, is in dir from before each
// reconfigure until one has succeeded and its state is recorded, and while it is there the next change reconfigures
// whatever the state holds.
func applySessions(ctx context.Context, dir, pending string, change func(sessionState) sessionState, reconfigure func(context.Context, map[string]string) error) error {
	old, err := readSessionState(dir)
	if err != nil {
		return err
	}
	next := change(old)
	if err := checkSessionEntries(next); err != nil {
		return err
	}
	files := renderSessions(next)
	mark := filepath.Join(dir, pending)
	if _, err := os.Lstat(mark); errors.Is(err, fs.ErrNotExist) && sameSessions(old, next) {
		onDisk, err := filesOnDisk(dir, files)
		if err != nil || onDisk {
			return err
		}
	}
	if err := writeSessionFiles(dir, files); err != nil {
		return err
	}
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		return err
	}
	if err := reconfigure(ctx, files); err != nil {
		_ = writeSessionFiles(dir, renderSessions(old))
		return err
	}
	if err := recordSessions(dir, old, next); err != nil {
		return err
	}
	return os.Remove(mark)
}

// filesOnDisk reports whether every one of files is in dir with exactly its content.
func filesOnDisk(dir string, files map[string]string) (bool, error) {
	for name, want := range files {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if string(b) != want {
			return false, nil
		}
	}
	return true, nil
}

// checkSessionEntries refuses an entry of st that cannot be rendered: a name that is not a Docker network name (it
// also names a file), a slot entry whose slot is not the one its name gives, or a container entry without a subnet.
func checkSessionEntries(st sessionState) error {
	for name, e := range st {
		switch {
		case !sessionNetName.MatchString(name):
			return sys.Errorf("session network %q is not a Docker network name", name)
		case e.Slot != nil && (*e.Slot < 0 || *e.Slot >= VMSlots || name != slotKey(*e.Slot)):
			return sys.Errorf("session entry %q names VM slot %d", name, *e.Slot)
		case e.Slot == nil && !e.Subnet.IsValid():
			return sys.Errorf("session entry %q has no subnet", name)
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

// The proxy container reads the sessions directory through a bind mount, and the files emu writes there replace the
// old ones by rename (config.WriteAtomic). Where the mount crosses a file-sharing layer that caches names and contents
// (Docker Desktop's, on macOS), the container can go on seeing a replaced file's old name for a while: sessions.conf
// is then missing (ENOENT) or still holds the old rules, and so can a slot's list, whose name stays from holder to
// holder (#123, D-422). So the reconfigure first waits until every file emu wrote reads in the container as written.
const (
	// sessionsSeenScript is the wait, a sh script: it checks every file of the list $2 (sha256sum --check's format) in
	// directory $1, up to $3 times 0.2 s apart, and fails naming each file that does not read as listed.
	sessionsSeenScript = `cd "$1" || exit 1
n=1
until printf '%s' "$2" | sha256sum -c >/dev/null 2>&1; do
	if [ "$n" -ge "$3" ]; then
		echo "the proxy container does not see the per-session files as emu wrote them after $n checks:"
		printf '%s' "$2" | sha256sum -c 2>/dev/null | grep -v ': OK$'
		exit 1
	fi
	n=$((n+1))
	sleep 0.2
done
`
	// sessionsSeenChecks bounds the wait at 15 s; it ends at the first check the files pass, which with no lag is the
	// first. A reconfigure past the bound fails, and the change is put back as for any refused reconfigure.
	sessionsSeenChecks = 75
)

// sessionsChecklist is files in sha256sum --check's format, one "<digest>  <name>" line per file in name order.
func sessionsChecklist(files map[string]string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(files)) {
		sum := sha256.Sum256([]byte(files[name]))
		b.WriteString(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	}
	return b.String()
}

// reconfigureArgs has the proxy in container reread its configuration once it sees files in its sessions directory
// (sessionsSeenScript), after `squid -k parse` has accepted it: Squid stops when a reconfigure meets a configuration it
// refuses, which would cut every session off, so a refused one never reaches it.
func reconfigureArgs(container string, files map[string]string) []string {
	return []string{"exec", container, "sh", "-c", sessionsSeenScript + "squid -k parse 2>&1 && squid -k reconfigure 2>&1",
		"sh", sessionsMount, sessionsChecklist(files), strconv.Itoa(sessionsSeenChecks)}
}

// Reconfigure has the running proxy reread its configuration (reconfigureArgs) once it sees files, the sessions
// directory's files just written, which applies a change to the per-session hosts. ctx is the trace parent of its
// docker run.
func Reconfigure(ctx context.Context, files map[string]string) error {
	return reconfigureIn(ctx, ProxyContainer(), files)
}

// reconfigureIn is Reconfigure on the proxy in container.
func reconfigureIn(ctx context.Context, container string, files map[string]string) error {
	out, err := sys.CombinedOutputCmd(ctx, docker.Docker(reconfigureArgs(container, files)...))
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return sys.Errorf("the proxy did not take the per-session hosts (squid -k reconfigure): %v: %s", err,
			strings.Join(lines[max(len(lines)-5, 0):], "\n"))
	}
	return nil
}

// lockedSessions runs applySessions on c's sessions directory under the sessions lock, with the real reconfigure. The
// wait for the lock ends with ctx.
func lockedSessions(ctx context.Context, c *config.Config, change func(sessionState) sessionState) error {
	release, err := lockSessions(ctx, c)
	if err != nil {
		return err
	}
	defer release()
	return applySessions(ctx, sessionsDirOf(ProxyDir(c)), containerPending, change, Reconfigure)
}

// StartSessionHosts gives the container session on network, whose subnet is subnet, its repo's hosts, and drops the
// hosts of any older session on an overlapping subnet (startSession). It runs once the network exists and before the
// session's container starts; a failure must refuse the session, since the proxy may still hold another session's rule
// for its subnet. A session without hosts, when no stale rule covers its subnet and the last reconfigure succeeded,
// costs no docker call. The wait for the sessions lock ends with ctx, which is also the trace parent of its docker
// run.
func StartSessionHosts(ctx context.Context, c *config.Config, network string, subnet netip.Prefix, hosts []Host) error {
	return lockedSessions(ctx, c, func(st sessionState) sessionState { return startSession(st, network, subnet, hosts) })
}

// EndSessionHosts drops the hosts of the session on network, at its end. A session whose emu run dies before this
// leaves its rule in place until a session takes an overlapping subnet (StartSessionHosts); until then no session's
// address matches it, and so does one whose end gives up waiting for the sessions lock when ctx ends. ctx is also the
// trace parent of its docker run.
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
