package proxy

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/tool"
)

// sessionRules reads a rendered sessions.conf and its lists back into what Squid allows: each subnet's hosts, and the
// hosts on each set of listeners (their names, space-separated).
func sessionRules(t *testing.T, files map[string]string) map[string][]string {
	t.Helper()
	acls := map[string]string{}
	rules := map[string][]string{}
	for _, line := range strings.Split(files[sessionsConf], "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) == 4 && f[0] == "acl" && f[2] == "src":
			acls[f[1]] = f[3]
		case len(f) > 3 && f[0] == "acl" && f[2] == "myportname":
			acls[f[1]] = strings.Join(f[3:], " ")
		case len(f) == 5 && f[0] == "acl" && f[2] == "dstdomain" && f[3] == "-n":
			acls[f[1]] = strings.TrimPrefix(strings.Trim(f[4], `"`), sessionsMount+"/")
		case len(f) > 0 && f[0] == "http_access":
			if len(f) != 6 || f[1] != "allow" || f[4] != "!private_dst" || f[5] != "!private_dst6" {
				t.Fatalf("unexpected rule %q", line)
			}
			list, ok := files[acls[f[3]]]
			if !ok {
				t.Fatalf("rule %q names a list that is not rendered", line)
			}
			hosts, err := ParseHosts(acls[f[3]], list)
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range hosts {
				rules[acls[f[2]]] = append(rules[acls[f[2]]], string(h))
			}
		}
	}
	return rules
}

// Two live sessions of different repos: each repo's host is allowed from its own session's subnet only, and every
// per-session rule ends in the private-address ACLs, like every allow rule (#338).
func TestRenderSessionsTwoRepos(t *testing.T) {
	a, b := netip.MustParsePrefix("172.30.64.16/28"), netip.MustParsePrefix("172.30.128.32/28")
	files := renderSessions(sessionState{
		"emu-a-1-net": {Subnet: a, Hosts: []Host{"hub.example", "hub.example", "api.osv.dev"}},
		"emu-b-2-net": {Subnet: b, Hosts: []Host{"repo.maven.example"}},
	})
	got := sessionRules(t, files)
	want := map[string][]string{a.String(): {"hub.example", "api.osv.dev"}, b.String(): {"repo.maven.example"}}
	if len(got) != len(want) {
		t.Fatalf("rules %v, want %v", got, want)
	}
	for subnet, hosts := range want {
		if !slices.Equal(got[subnet], hosts) {
			t.Errorf("%s reaches %v, want %v", subnet, got[subnet], hosts)
		}
	}
	if len(files) != 3 {
		t.Errorf("files %v; want sessions.conf and one list per session", slices.Sorted(maps.Keys(files)))
	}
	if empty := renderSessions(nil); len(empty) != 1 || strings.Contains(empty[sessionsConf], "http_access") {
		t.Errorf("no session renders rules: %q", empty)
	}
}

// A starting session drops every entry on an overlapping subnet, its own earlier one included: that session's emu run
// died before its end, and the new session must not inherit its hosts. Other sessions keep theirs; a session without
// hosts adds nothing.
func TestStartSessionDropsStaleSubnet(t *testing.T) {
	s1, s2 := netip.MustParsePrefix("172.30.64.16/28"), netip.MustParsePrefix("172.30.64.32/28")
	st := sessionState{"dead-net": {Subnet: s1, Hosts: []Host{"old.example"}}, "live-net": {Subnet: s2, Hosts: []Host{"l.example"}}}
	next := startSession(st, "new-net", s1, nil)
	if _, ok := next["dead-net"]; ok || len(next) != 1 {
		t.Errorf("after a host-less start on %s: %v", s1, next)
	}
	next = startSession(st, "new-net", s1, []Host{"n.example"})
	if len(next) != 2 || next["new-net"].Subnet != s1 || next["live-net"].Subnet != s2 {
		t.Errorf("after a start with hosts: %v", next)
	}
	if len(st) != 2 {
		t.Error("startSession changed its input")
	}
	if next := endSession(st, "live-net"); len(next) != 1 || len(st) != 2 {
		t.Errorf("endSession: %v (input %v)", next, st)
	}
}

// Per-session hosts are applied with squid -k reconfigure, never by recreating the proxy: they are not among the files
// the digest covers, so a running proxy stays up to date for planUp while sessions start and end. A start or end that
// changes nothing (no session has hosts) does not reconfigure. Each reconfigure is given exactly the files on disk,
// which the proxy must see before it parses them (D-422).
func TestSessionHostsReconfigureNotRecreate(t *testing.T) {
	ps, err := ParsePools("10.1.0.0/16", "10.2.0.0/16", "10.3.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	in := ProxyInputs{SquidTemplate: testTemplate, Pools: ps, Vendors: map[tool.Tool]string{}}
	digest := func() string {
		files, err := RenderProxy(in)
		if err != nil {
			t.Fatal(err)
		}
		return FilesDigest(files)
	}
	running := digest()
	proxyDir := t.TempDir()
	if err := EnsureSessionsConf(proxyDir); err != nil {
		t.Fatal(err)
	}
	dir := sessionsDirOf(proxyDir)
	reconfigures := 0
	var reconfigureErr error // stays nil: every step here reconfigures successfully
	reconfigure := func(_ context.Context, files map[string]string) error {
		reconfigures++
		if onDisk, err := filesOnDisk(dir, files); !onDisk || err != nil || files[sessionsConf] == "" {
			t.Errorf("reconfigure %d was given files that are not the sessions directory's: %v %v", reconfigures, onDisk, err)
		}
		return reconfigureErr
	}
	apply := func(change func(sessionState) sessionState) {
		t.Helper()
		if err := applySessions(context.Background(), dir, containerPending, change, reconfigure); err != nil {
			t.Fatal(err)
		}
	}
	a, b := netip.MustParsePrefix("10.1.0.16/28"), netip.MustParsePrefix("10.2.0.16/28")
	steps := []struct {
		what   string
		change func(sessionState) sessionState
		want   int // reconfigures so far
	}{
		{"a host-less session starts", func(st sessionState) sessionState { return startSession(st, "emu-b-net", b, nil) }, 0},
		{"a session with hosts starts", func(st sessionState) sessionState {
			return startSession(st, "emu-a-net", a, []Host{"hub.example"})
		}, 1},
		{"another host-less session starts", func(st sessionState) sessionState { return startSession(st, "emu-c-net", b, nil) }, 1},
		{"the session with hosts ends", func(st sessionState) sessionState { return endSession(st, "emu-a-net") }, 2},
		{"it ends again", func(st sessionState) sessionState { return endSession(st, "emu-a-net") }, 2},
	}
	for _, s := range steps {
		apply(s.change)
		if reconfigures != s.want {
			t.Errorf("%s: %d reconfigures, want %d", s.what, reconfigures, s.want)
		}
		if p, err := planUp(true, running, digest(), 1); p != upKeep || err != nil {
			t.Errorf("%s: planUp = %v, %v; want the running proxy kept", s.what, p, err)
		}
		if s.what == "a session with hosts starts" {
			list, err := os.ReadFile(filepath.Join(dir, "emu-a-net.txt"))
			if err != nil || !strings.Contains(string(list), "hub.example\n") {
				t.Errorf("list: %q, %v", list, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "emu-a-net.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the ended session's list is still there: %v", err)
	}
	conf, _ := os.ReadFile(filepath.Join(dir, sessionsConf))
	if string(conf) != renderSessions(nil)[sessionsConf] {
		t.Errorf("sessions.conf after every session ended: %q", conf)
	}
}

// A reconfigure Squid refuses leaves sessions.conf and the state as they were, so the proxy's next restart loads what
// it runs now and the next change tries again; the session's start fails.
func TestApplySessionsRestoresOnFailedReconfigure(t *testing.T) {
	proxyDir := t.TempDir()
	if err := EnsureSessionsConf(proxyDir); err != nil {
		t.Fatal(err)
	}
	dir := sessionsDirOf(proxyDir)
	before, _ := os.ReadFile(filepath.Join(dir, sessionsConf))
	start := func(st sessionState) sessionState {
		return startSession(st, "emu-a-net", netip.MustParsePrefix("10.1.0.16/28"), []Host{"hub.example"})
	}
	fail := func(context.Context, map[string]string) error { return errors.New("squid: FATAL") }
	if err := applySessions(context.Background(), dir, containerPending, start, fail); err == nil {
		t.Fatal("a failed reconfigure was not an error")
	}
	if after, _ := os.ReadFile(filepath.Join(dir, sessionsConf)); string(after) != string(before) {
		t.Errorf("sessions.conf = %q, want it restored", after)
	}
	if st, err := readSessionState(dir); err != nil || len(st) != 0 {
		t.Errorf("state = %v, %v; want unchanged", st, err)
	}
	drop := 0
	end := func(st sessionState) sessionState { return endSession(st, "emu-a-net") }
	for range 2 { // the proxy may have read the files before it failed, so the end applies the state once
		if err := applySessions(context.Background(), dir, containerPending, end, func(context.Context, map[string]string) error { drop++; return nil }); err != nil || drop != 1 {
			t.Errorf("the failed start's end: %v, %d reconfigures; want 1", err, drop)
		}
	}
	ok := 0
	if err := applySessions(context.Background(), dir, containerPending, start, func(context.Context, map[string]string) error { ok++; return nil }); err != nil || ok != 1 {
		t.Errorf("retry: %v, %d reconfigures", err, ok)
	}
	bad := func(st sessionState) sessionState {
		return startSession(st, "../x", netip.MustParsePrefix("10.1.0.32/28"), []Host{"a.example"})
	}
	if err := applySessions(context.Background(), dir, containerPending, bad, func(context.Context, map[string]string) error { return nil }); err == nil {
		t.Error("a network name that is no file name was accepted")
	}
}

// The reconfigure waits until the proxy container's view of the sessions directory, a bind mount that can lag behind
// the host's renames (#123), reads as emu wrote it, and only then parses and reconfigures: a sessions.conf missing at
// first, or a list still holding an earlier holder's hosts, is waited for; one that never shows fails after the bound
// and names the files, with Squid never run. The script runs here in place of the container, with a squid that logs.
func TestReconfigureWaitsForTheFilesWritten(t *testing.T) {
	if out, err := exec.Command("sha256sum", "--version").Output(); err != nil || !strings.Contains(string(out), "GNU coreutils") {
		t.Skip("needs GNU sha256sum, as in the proxy image")
	}
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "squid.log")
	if err := os.WriteFile(filepath.Join(bin, "squid"), []byte("#!/bin/sh\necho \"$*\" >> '"+log+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := renderSessions(setSlot(sessionState{}, 0, []Host{"old.example"}, false))
	files := renderSessions(setSlot(sessionState{}, 0, []Host{"new.example"}, false))
	args := reconfigureArgs("emu-proxy", files)
	if len(args) != 9 || !slices.Equal(args[:4], []string{"exec", "emu-proxy", "sh", "-c"}) || args[6] != sessionsMount ||
		args[7] != sessionsChecklist(files) || args[8] != strconv.Itoa(sessionsSeenChecks) {
		t.Fatalf("reconfigureArgs = %q", args)
	}
	// run runs the container's command on dir with a bound of checks, and returns its output and the squid calls.
	run := func(dir string, checks int) (out, calls string, err error) {
		t.Helper()
		_ = os.Remove(log)
		b, err := exec.Command(args[2], args[3], args[4], args[5], dir, args[7], strconv.Itoa(checks)).CombinedOutput()
		c, _ := os.ReadFile(log)
		return string(b), string(c), err
	}
	const parsed = "-k parse\n-k reconfigure\n"

	dir := t.TempDir()
	if err := writeSessionFiles(dir, files); err != nil {
		t.Fatal(err)
	}
	if out, calls, err := run(dir, 1); err != nil || calls != parsed {
		t.Errorf("files already seen: %v, squid ran %q; output %s", err, calls, out)
	}

	// The container sees no sessions.conf, then the earlier holder's list, then what was written.
	lagging := t.TempDir()
	if err := writeSessionFiles(lagging, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(lagging, sessionsConf)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		time.Sleep(500 * time.Millisecond)
		done <- writeSessionFiles(lagging, files)
	}()
	if out, calls, err := run(lagging, 50); err != nil || calls != parsed {
		t.Errorf("files seen late: %v, squid ran %q; output %s", err, calls, out)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// The slot's list keeps the earlier holder's hosts: sessions.conf reads as written, as the slot's rules are the same,
	// and the list alone is named.
	stale := t.TempDir()
	if err := writeSessionFiles(stale, old); err != nil {
		t.Fatal(err)
	}
	out, calls, err := run(stale, 2)
	if err == nil || calls != "" {
		t.Fatalf("files never seen: %v, squid ran %q; want a failure before squid", err, calls)
	}
	if list := slotKey(0) + ".txt"; !strings.Contains(out, list+": FAILED") || strings.Contains(out, sessionsConf+": FAILED") {
		t.Errorf("the failure names other files than %s: %s", list, out)
	}
}

// The shipped squid.conf includes the sessions fragment after every held-key refusal and before the final deny, and
// compose.yaml mounts the sessions directory where the include reads it.
func TestSquidConfIncludesSessions(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	ps, err := ParsePools("10.1.0.0/16", "10.2.0.0/16", "10.3.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	conf, err := RenderSquidConf(read("proxy/squid.conf.in"), ps, firstSquidListeners(), true, true)
	if err != nil {
		t.Fatal(err)
	}
	include := "\ninclude " + sessionsMount + "/" + sessionsConf + "\n"
	at := strings.Index(conf, include)
	if at < 0 || strings.Count(conf, include) != 1 {
		t.Fatalf("squid.conf does not include the sessions fragment once")
	}
	if lastHeld := strings.LastIndex(conf, "_api\n"); at < lastHeld {
		t.Error("the sessions fragment precedes a held-key refusal")
	}
	if deny := strings.Index(conf, "http_access deny all"); deny < at {
		t.Error("the sessions fragment follows the final deny")
	}
	if mount := "${EMU_PROXY_DIR:-./proxy}/" + sessionsDir + ":" + sessionsMount + ":ro"; !strings.Contains(read("compose.yaml"), mount) {
		t.Errorf("compose.yaml does not mount %s", mount)
	}
}

// While another holder has the sessions lock, a container session's start and end give up with their context: the start
// names the lock, and the end leaves its entry. Neither gets as far as the proxy.
func TestSessionHostsLockWaitEndsWithTheContext(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	if err := EnsureSessionsConf(ProxyDir(c)); err != nil {
		t.Fatal(err)
	}
	dir, subnet := sessionsDirOf(ProxyDir(c)), netip.MustParsePrefix("172.30.64.16/28")
	seed := func(st sessionState) sessionState {
		return startSession(st, "emu-a-1-net", subnet, []Host{"a.example"})
	}
	if err := applySessions(context.Background(), dir, containerPending, seed, func(context.Context, map[string]string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	// Not released on a failure: a call that still waited would then reach docker.
	release, err := c.LockFile(sessionsLock)
	if err != nil {
		t.Fatal(err)
	}
	for what, call := range map[string]func(context.Context) error{
		"end": func(ctx context.Context) error { return EndSessionHosts(ctx, c, "emu-a-1-net") },
		"start": func(ctx context.Context) error {
			return StartSessionHosts(ctx, c, "emu-b-2-net", subnet, []Host{"b.example"})
		},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- call(ctx) }()
		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), sessionsLock) {
				t.Errorf("%s: %v; want the deadline's error naming the lock %s", what, err, sessionsLock)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s still waits for the lock after its context ended", what)
		}
	}
	release()
	if st, err := readSessionState(dir); err != nil || len(st) != 1 || st["emu-a-1-net"].Subnet != subnet {
		t.Errorf("state %+v, %v; want the first session's entry alone", st, err)
	}
}
