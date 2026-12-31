package docker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// Keys names the session's key forwarder container (cmd/emu-keyproxy), which holds the provider key outside the session.
func (id SessionID) Keys() string { return id.s + "-keys" }

// keyPlan is a session's key forwarder: its container, the URL the session reaches it at, the keys and host
// credentials it holds, its `docker run` arguments, which never contain a key, and the session's network, which it
// joins once it runs.
type keyPlan struct {
	name    string
	url     string
	keys    tool.HeldKeys
	creds   []driver.Credential
	args    []string
	network string
}

// planKeys decides the forwarder of session id for the held keys and credentials. The keys and credential values
// themselves travel only on the forwarder's stdin.
func planKeys(id SessionID, d Deadline, image string, ks tool.HeldKeys, creds []driver.Credential) (*keyPlan, error) {
	for _, k := range ks {
		if err := keyproxy.CheckKey(k.Value); err != nil {
			return nil, sys.Errorf("%s: %v", k.Name, err) // CheckKey's errors never contain the key
		}
	}
	name := id.Keys()
	return &keyPlan{name: name, url: "http://" + name + ":" + strconv.Itoa(keyproxy.Port), keys: ks, creds: creds,
		args: keyArgs(id, d, image, ks, creds), network: id.Network()}, nil
}

// keyArgs is the forwarder's `docker run`: attached to emu run with stdin open (-i) so it reads the key and exits when
// emu run closes stdin or dies (--exit-on-stdin-eof), removed when it exits, with the session's hardening and small
// caps. It starts on the session's key forwarder network and leaves through the keys listener, the one listener that
// serves the provider's API host to a held-key session's traffic and the credentials' hosts; startKeys then
// joins it to the session's network, where the session reaches it. Its labels let emu watch and emu reap find it as
// the session's sidecar and stop it at the session's deadline. The memory cap leaves room for a request body of the
// forwarder's 32 MiB limit, which it reads whole and parses before it forwards it.
func keyArgs(id SessionID, d Deadline, image string, ks tool.HeldKeys, creds []driver.Credential) []string {
	a := []string{"run", "-i", "--rm", "--sig-proxy=false", "--name", id.Keys(), "--network", id.KeysNetwork(),
		"--memory", "256m", "--memory-swap", "256m", "--cpus", "1", "--pids-limit", "64", "--ulimit", "core=0"}
	a = append(a, strings.Fields(SidecarLogOpts)...)
	a = append(a, HardenArgs()...)
	a = append(a, "--label", "emu=1")
	a = append(a, d.labelArgs()...)
	a = append(a, "--label", id.label())
	a = append(a, instanceLabelArgs()...)
	a = append(a, "-e", "HTTPS_PROXY="+keysProxyURL, image)
	a = append(a, ks.ForwarderArgs()...)
	a = append(a, driver.CredentialArgs(creds)...)
	if len(ks) > 0 {
		if tools := ks[0].Tools; len(tools) > 0 {
			a = append(a, "--provider-tools", keyproxy.FormatProviderToolList(tools))
		}
		if betas := ks[0].Betas; len(betas) > 0 {
			a = append(a, "--allow-betas", keyproxy.FormatBetaList(betas))
		}
	}
	return append(a, "--port", strconv.Itoa(keyproxy.Port), "--exit-on-stdin-eof")
}

// keyStartTimeout bounds how long emu run waits for a sidecar's container to run.
const keyStartTimeout = 30 * time.Second

// keySidecar is a running sidecar (the key forwarder or the MCP gateway): its attached docker client, whose stdin
// emu run holds open for the session.
type keySidecar struct {
	name   string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *headBuffer
	exited chan struct{} // closed when the docker client has exited and its stdout has been closed
}

// startKeys starts the forwarder, writes the keys and credential values to its stdin, waits for its container to run
// and joins it to the session's network. ctx is the trace parent of its steps.
func startKeys(ctx context.Context, k *keyPlan) (*keySidecar, error) {
	feed := func(in io.Writer) error {
		_, err := io.WriteString(in, k.keys.Stdin()+driver.CredentialStdin(k.creds))
		return err
	}
	return startSidecar(ctx, k.name, k.args, k.network, feed, nil)
}

// Span names of a sidecar's start (startSidecar).
const (
	spanSidecarSpawn   sys.SpanName = "spawn"
	spanSidecarFeed    sys.SpanName = "stdin-feed"
	spanAwaitRunning   sys.SpanName = "await-running"
	spanNetworkConnect sys.SpanName = "network-connect"
)

// startSidecar starts the sidecar container of args, hands its stdin to feed, waits for it to run and joins it to
// network. With stdout set, the docker client's stdout goes there, and stdout is closed once the client has exited.
// ctx is the trace parent of its steps; the docker client outlives them and is not one.
func startSidecar(ctx context.Context, name string, args []string, network string, feed func(io.Writer) error, stdout io.WriteCloser) (*keySidecar, error) {
	cmd := reapable(dockercli.Docker(args...))
	// Its own process group: a ^C at the terminal is the session's, and must not end the sidecar first.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	s := &keySidecar{name: name, cmd: cmd, stderr: &headBuffer{max: 4096}, exited: make(chan struct{})}
	cmd.Stderr = s.stderr
	if stdout != nil {
		cmd.Stdout = stdout
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	s.stdin = in
	_, span := sys.StartSpan(ctx, spanSidecarSpawn)
	err = cmd.Start()
	span.End(err)
	if err != nil {
		return nil, sys.Errorf("starting %s: %v", name, err)
	}
	go func() {
		_ = cmd.Wait()
		if stdout != nil {
			_ = stdout.Close()
		}
		close(s.exited)
	}()
	_, span = sys.StartSpan(ctx, spanSidecarFeed)
	err = feed(in)
	span.End(err)
	if err != nil {
		s.stop(ctx)
		return nil, sys.Errorf("%s did not start: %s", name, s.failure())
	}
	if err := s.awaitRunning(ctx, time.Now().Add(keyStartTimeout)); err != nil {
		s.stop(ctx)
		return nil, err
	}
	sctx, span := sys.StartSpan(ctx, spanNetworkConnect)
	out, err := sys.CombinedOutputCmd(sctx, dockercli.Docker("network", "connect", network, name))
	span.End(err)
	if err != nil {
		s.stop(ctx)
		return nil, sys.Errorf("joining %s to %s: %s", name, network, sys.Sanitize(strings.TrimSpace(string(out))))
	}
	return s, nil
}

// awaitRunning polls the container until it runs, its docker client exits, or deadline passes. ctx is the trace
// parent of the poll.
func (s *keySidecar) awaitRunning(ctx context.Context, deadline time.Time) (err error) {
	ctx, poll := sys.StartPoll(ctx, spanAwaitRunning)
	defer func() { poll.End(err) }()
	for {
		select {
		case <-s.exited:
			return sys.Errorf("%s did not start: %s", s.name, s.failure())
		default:
		}
		poll.Probe()
		out, err := sys.OutputCmd(ctx, dockercli.Docker("inspect", "--format", "{{.State.Running}}", s.name))
		running := err == nil && strings.TrimSpace(string(out)) == "true"
		poll.Probed(running)
		if running {
			return nil
		}
		if time.Now().After(deadline) {
			return sys.Errorf("%s did not start within %s", s.name, keyStartTimeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// failure is the docker client's stderr once it has exited: docker's own errors and the forwarder's, none of which
// holds the key.
func (s *keySidecar) failure() string {
	select {
	case <-s.exited:
	case <-time.After(5 * time.Second):
		return "its docker client did not exit"
	}
	if msg := strings.TrimSpace(s.stderr.String()); msg != "" {
		return sys.Sanitize(msg)
	}
	return "its docker client exited"
}

// stop ends the forwarder: closing stdin makes it exit and --rm remove it; `docker rm -f` covers a forwarder that
// did not, and a docker client that outlives both is killed. ctx is the trace parent of the `docker rm`.
func (s *keySidecar) stop(ctx context.Context) {
	_ = s.stdin.Close()
	select {
	case <-s.exited:
	case <-time.After(5 * time.Second):
	}
	_ = dockercli.DockerQuiet(ctx, "rm", "-f", s.name)
	select {
	case <-s.exited:
	case <-time.After(10 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.exited
	}
}

// headBuffer keeps the first max bytes written to it and drops the rest: the forwarder logs one line per request for
// the whole session, and only its start-up errors are worth keeping.
type headBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *headBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *headBuffer) String() string { return b.buf.String() }

// sessionMember is one container labelled emu.session: the session's own container (Name == Session) or a sidecar.
type sessionMember struct {
	Name, State, Session, Instance string
	Created                        time.Time
	Deadline                       Deadline // emu.deadline and emu.awakedeadline; zero when the container has none
}

// psMemberFormat makes `docker ps -a` print "<name>\t<state>\t<session>\t<created>\t<instance>\t<deadline>\t<awake
// deadline>" per container.
const psMemberFormat = `{{.Names}}	{{.State}}	{{.Label "` + sessionLabel + `"}}	{{.CreatedAt}}	{{.Label "` + instanceLabel + `"}}	{{.Label "` + deadlineLabel + `"}}	{{.Label "` + awakeDeadlineLabel + `"}}`

// dockerCreatedLayout is how `docker ps` prints CreatedAt.
const dockerCreatedLayout = "2006-01-02 15:04:05 -0700"

// parseCreated reads docker ps's CreatedAt, a Go time in the local zone. The zone's name after the offset is left out:
// Go cannot parse the names that are offsets with minutes ("+0545").
func parseCreated(s string) (time.Time, error) {
	f := strings.Fields(s)
	return time.Parse(dockerCreatedLayout, strings.Join(f[:min(len(f), 3)], " "))
}

// parseSessionMembers parses the output of `docker ps -a --format psMemberFormat`. A line that does not parse is an
// error; the rest are returned.
func parseSessionMembers(out string) ([]sessionMember, []error) {
	var ms []sessionMember
	var errs []error
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimRight(l, "\r")
		if l == "" {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) != 7 || f[0] == "" || f[1] == "" || f[2] == "" {
			errs = append(errs, sys.Errorf("unexpected docker ps line: %q", sys.Sanitize(l)))
			continue
		}
		created, err := parseCreated(f[3])
		if err != nil {
			errs = append(errs, sys.Errorf("container %s: bad creation time %q", sys.Sanitize(f[0]), sys.Sanitize(f[3])))
			continue
		}
		var deadline Deadline
		if f[5] != "" {
			deadline, err = parseDeadline(f[5])
			if err == nil {
				deadline, err = deadline.withAwake(f[6])
			}
			if err != nil {
				errs = append(errs, sys.Errorf("container %s: %v", sys.Sanitize(f[0]), err))
				continue
			}
		}
		ms = append(ms, sessionMember{Name: f[0], State: f[1], Session: f[2], Created: created, Instance: f[4], Deadline: deadline})
	}
	return ms, errs
}

// orphanSidecars are the sidecars to remove at now: those whose session container is gone or has ended. emu run starts
// a sidecar before its session container, so a sidecar younger than startGrace is left alone. A sidecar past its
// deadline is stopped by reapStops, through its emu.deadline label.
func orphanSidecars(ms []sessionMember, now time.Time) []string {
	sessions := map[string]sessionView{}
	for _, m := range ms {
		if m.Name == m.Session {
			sessions[m.Session] = sessionView{state: m.State}
		}
	}
	var out []string
	for _, m := range ms {
		if m.Name != m.Session && !sessions[m.Session].present() && now.Sub(m.Created) >= startGrace {
			out = append(out, m.Name)
		}
	}
	return out
}

// endedSessions are the session containers to remove at now: those that have ended (exited or dead), or never started
// (created: docker run made it and emu was killed, or the daemon failed, before the start), and whose deadline
// passed netGrace ago. emu run, or its watcher when emu run is gone, removes the container it killed or saw end within
// seconds, and emu run's own timer stops a live session at its deadline, so an ended container this old has no owner
// left to read its exit state or remove it, and holds the session's volumes and network. Only the reaper can tell:
// whether an owner lives is not recorded anywhere, the deadline is. A container without a deadline is left alone. A
// created container holds the session's network and volumes like an exited one; before its deadline an emu run may
// still be about to start it, so it is left alone and counts as live (liveMembers).
func endedSessions(ms []sessionMember, now time.Time) []string {
	var out []string
	for _, m := range ms {
		if m.Name == m.Session && (m.State == "created" || m.State != "" && !(sessionView{state: m.State}).present()) && m.Deadline.Unix > 0 &&
			m.Deadline.add(netGrace).passed(now) {
			out = append(out, m.Name)
		}
	}
	return out
}

// memberListArgs lists every container of this emu instance, running or not, that carries emu's session label.
func memberListArgs() []string {
	return listArgs(psMemberFormat, "ps", "-a", "--filter", "label="+sessionLabel)
}

// liveMembers counts the sidecars among ms and the session containers that have not ended or that endedSessions will
// remove once their deadline has passed: what a later reap run may still have to act on. An ended session container
// without a deadline stays in `docker ps -a` until someone removes it, and is no work.
func liveMembers(ms []sessionMember) int {
	n := 0
	for _, m := range ms {
		if m.Name != m.Session || (sessionView{state: m.State}).present() || m.Deadline.Unix > 0 {
			n++
		}
	}
	return n
}

// reapSidecars removes the sidecars of instance (or of none) whose session container is gone or has ended, and the
// session containers that ended past their deadline with nothing to remove them (endedSessions). It returns
// how many members of instance's sessions it listed that were not done with (liveMembers), and what failed.
func reapSidecars(instance string, now time.Time) (int, []error) {
	out, err := dockercli.Docker(memberListArgs()...).Output()
	if err != nil {
		return 0, []error{sys.Errorf("docker ps: %v", err)}
	}
	ms, errs := parseSessionMembers(string(out))
	ms = keepOwned(ms, instance, func(m sessionMember) string { return m.Instance })
	for _, name := range orphanSidecars(ms, now) {
		fmt.Fprintf(os.Stderr, "emu reap: %s outlived its session; removing it\n", name)
		if dockercli.DockerQuiet(context.Background(), "rm", "-f", name) != nil {
			errs = append(errs, sys.Errorf("cannot remove container %s", name))
		}
	}
	for _, name := range endedSessions(ms, now) {
		fmt.Fprintf(os.Stderr, "emu reap: %s ended and nothing removed it; removing it\n", name)
		if dockercli.DockerQuiet(context.Background(), "rm", "-f", name) != nil {
			errs = append(errs, sys.Errorf("cannot remove container %s", name))
		}
	}
	return liveMembers(ms), errs
}
