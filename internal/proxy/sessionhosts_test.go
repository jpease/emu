package proxy

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
// changes nothing (no session has hosts) does not reconfigure.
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
	reconfigure := func(context.Context) error { reconfigures++; return reconfigureErr }
	apply := func(change func(sessionState) sessionState) {
		t.Helper()
		if err := applySessions(context.Background(), dir, change, reconfigure); err != nil {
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
	fail := func(context.Context) error { return errors.New("squid: FATAL") }
	if err := applySessions(context.Background(), dir, start, fail); err == nil {
		t.Fatal("a failed reconfigure was not an error")
	}
	if after, _ := os.ReadFile(filepath.Join(dir, sessionsConf)); string(after) != string(before) {
		t.Errorf("sessions.conf = %q, want it restored", after)
	}
	if st, err := readSessionState(dir); err != nil || len(st) != 0 {
		t.Errorf("state = %v, %v; want unchanged", st, err)
	}
	ok := 0
	if err := applySessions(context.Background(), dir, start, func(context.Context) error { ok++; return nil }); err != nil || ok != 1 {
		t.Errorf("retry: %v, %d reconfigures", err, ok)
	}
	bad := func(st sessionState) sessionState {
		return startSession(st, "../x", netip.MustParsePrefix("10.1.0.32/28"), []Host{"a.example"})
	}
	if err := applySessions(context.Background(), dir, bad, func(context.Context) error { return nil }); err == nil {
		t.Error("a network name that is no file name was accepted")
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
	conf, err := RenderSquidConf(read("proxy/squid.conf.in"), ps, true, true)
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
