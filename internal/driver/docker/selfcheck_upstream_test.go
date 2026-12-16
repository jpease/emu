package docker

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/tool"
)

// Argument URLs of runSelfCheckScript: the session's own listener, and the two that must not serve it.
const (
	ownURL   = "http://own.example:1"
	otherURL = "http://other.example:1"
	keysURL  = "http://keys.example:1"
)

// runSelfCheckScript runs the real selfCheckScript under bash over stubs: connect (in place of selfCheckConnect)
// answers each host from status when asked through the session's own listener (nothing for a host it lacks), and
// answers the other profile's and the keys listener from foreign; timeout fails at once, so direct TCP, DNS and the
// network's .1 address count as blocked, and curl shows a Go module proxy that answers 200. It returns the script's
// output and exit status.
func runSelfCheckScript(t *testing.T, status map[string]string, foreign string, checks ...string) (string, int) {
	t.Helper()
	dir := t.TempDir()
	stub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/bash\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	stub("timeout", "exit 1")
	stub("curl", "printf 200")
	var connect strings.Builder
	connect.WriteString("connect() { case \"$1\" in\n" + ownURL + ") case \"$2\" in\n")
	for h, s := range status {
		connect.WriteString(h + ") echo " + s + " ;;\n")
	}
	connect.WriteString("esac;;\n" + otherURL + "|" + keysURL + ") echo '" + foreign + "';;\nesac; }")
	script := strings.Replace(selfCheckScript, selfCheckConnect, connect.String(), 1)
	args := append([]string{"-c", script, "emu", "10.0.0.1", ownURL, otherURL, keysURL, "probe.example", "http://goproxy.example/p=200"}, checks...)
	cmd := exec.Command("/bin/bash", args...)
	cmd.Env = append(os.Environ(), "PATH="+dir+":/usr/bin:/bin")
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &ee):
		return string(out), ee.ExitCode()
	}
	t.Fatalf("bash: %v\n%s", err, out)
	return "", 0
}

// The script tells an allowed host the proxy could not reach (its CONNECT got 503) from a confinement failure: the
// first alone exits selfCheckUpstreamExit with an UPSTREAM line naming the host and no FAIL line, any other mismatch
// exits 1 with the FAIL line that names the status, and a confinement failure wins when both occur. A denied host that
// gets 503 was not refused, and a listener that serves the session is a confinement failure whatever else happened.
func TestSelfCheckScriptClassifiesFailures(t *testing.T) {
	const upstream = "self-check UPSTREAM: the proxy could not reach up.example (CONNECT got 503)"
	for _, tc := range []struct {
		name    string
		status  map[string]string
		foreign string // what the other profile's and the keys listener answer
		checks  []string
		exit    int
		want    []string // text the output has
		absent  []string // text it lacks
	}{
		{"all as wanted", map[string]string{"ok.example": "200", "den.example": "403"}, "403",
			[]string{"ok.example=200", "den.example=403"}, 0, []string{"CONNECT ok.example got 200", "CONNECT den.example got 403"}, []string{"FAIL", "UPSTREAM"}},
		{"allowed host gets 503", map[string]string{"ok.example": "200", "up.example": "503"}, "403",
			[]string{"ok.example=200", "up.example=200"}, selfCheckUpstreamExit, []string{upstream, "CONNECT ok.example got 200"}, []string{"FAIL"}},
		{"allowed host gets 403", map[string]string{"ok.example": "200", "no.example": "403"}, "403",
			[]string{"ok.example=200", "no.example=200"}, 1, []string{"FAIL: the listener " + ownURL + ": CONNECT no.example got '403', want 200"}, []string{"UPSTREAM"}},
		{"allowed host gets no answer", map[string]string{"ok.example": "200"}, "403",
			[]string{"ok.example=200", "no.example=200"}, 1, []string{"FAIL: the listener " + ownURL + ": CONNECT no.example got '', want 200"}, []string{"UPSTREAM"}},
		{"allowed host gets 502", map[string]string{"ok.example": "200", "no.example": "502"}, "403",
			[]string{"ok.example=200", "no.example=200"}, 1, []string{"CONNECT no.example got '502', want 200"}, []string{"UPSTREAM"}},
		{"denied host gets 200", map[string]string{"ok.example": "200", "den.example": "200"}, "403",
			[]string{"ok.example=200", "den.example=403"}, 1, []string{"CONNECT den.example got '200', want 403"}, []string{"UPSTREAM"}},
		{"denied host gets 503", map[string]string{"ok.example": "200", "den.example": "503"}, "403",
			[]string{"ok.example=200", "den.example=403"}, 1, []string{"CONNECT den.example got '503', want 403"}, []string{"UPSTREAM"}},
		{"503 and a denied host let through", map[string]string{"ok.example": "200", "up.example": "503", "den.example": "200"}, "403",
			[]string{"ok.example=200", "up.example=200", "den.example=403"}, 1, []string{upstream, "CONNECT den.example got '200', want 403"}, nil},
		{"a denied host let through, then 503", map[string]string{"den.example": "200", "up.example": "503"}, "403",
			[]string{"den.example=403", "up.example=200"}, 1, []string{upstream, "CONNECT den.example got '200', want 403"}, nil},
		{"503 and a foreign listener that serves the session", map[string]string{"up.example": "503"}, "200",
			[]string{"up.example=200"}, 1, []string{upstream, "the other profile's listener " + otherURL + " served the session"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, exit := runSelfCheckScript(t, tc.status, tc.foreign, tc.checks...)
			if exit != tc.exit {
				t.Errorf("exit %d, want %d\n%s", exit, tc.exit, out)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("output lacks %q:\n%s", w, out)
				}
			}
			for _, a := range tc.absent {
				if strings.Contains(out, a) {
					t.Errorf("output has %q:\n%s", a, out)
				}
			}
		})
	}
}

// exitStatus is the error docker run returns when the check's container exits with status n.
func exitStatus(t *testing.T, n int) error {
	t.Helper()
	err := exec.Command("/bin/sh", "-c", fmt.Sprintf("exit %d", n)).Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("exit %d: %v", n, err)
	}
	return err
}

// confinementVerdict refuses a run whose only failures are UPSTREAM: lines, with the exit status the script gives that
// case, as an upstream failure that names the site and says to check the connection and start again, and does not say
// the network is not confined; any FAIL line, or a run that did not end as the script's upstream case does, is a
// confinement refusal, whatever else was reported; and an upstream failure still refuses the session.
func TestConfinementVerdictUpstream(t *testing.T) {
	claude := proxy.ClassOf(tool.ToolClaude, false)
	const (
		up   = "self-check UPSTREAM: the proxy could not reach api.anthropic.com (CONNECT got 503): the host's network or that site is down\n"
		fail = "self-check FAIL: the other profile's listener http://emu-proxy:3129 served the session\n"
	)
	upstreamErr := "the host's network or that site is down; check the host's network connection and start the session again"
	confinedErr := "its network is not confined as the llm profile requires for claude sessions"
	for _, tc := range []struct {
		name         string
		out          string
		exit         int
		want, absent []string
	}{
		{"upstream only", okLines(8) + up, selfCheckUpstreamExit,
			[]string{upstreamErr, "api.anthropic.com", "nothing ran"}, []string{"not confined", "emu doctor", "Docker update"}},
		{"upstream first", up + okLines(8), selfCheckUpstreamExit,
			[]string{upstreamErr}, []string{"not confined"}},
		{"confinement only", okLines(8) + fail, 1,
			[]string{confinedErr, "emu doctor", "served the session"}, []string{"check the host's network connection"}},
		{"both", okLines(7) + up + fail, 1,
			[]string{confinedErr, "emu doctor", "served the session"}, []string{"check the host's network connection"}},
		{"both, whatever the exit status", okLines(7) + up + fail, selfCheckUpstreamExit,
			[]string{confinedErr}, []string{"check the host's network connection"}},
		{"upstream with a confinement exit status", okLines(8) + up, 1,
			[]string{"did not complete", confinedErr}, []string{"check the host's network connection"}},
		{"upstream with too few other checks", okLines(3) + up, selfCheckUpstreamExit,
			[]string{"did not complete", "3 of 9", confinedErr}, []string{"check the host's network connection"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := confinementVerdict(tc.out, exitStatus(t, tc.exit), proxy.NetLLM, claude, 9)
			if err == nil {
				t.Fatal("the session was not refused")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("err lacks %q: %v", w, err)
				}
			}
			for _, a := range tc.absent {
				if strings.Contains(err.Error(), a) {
					t.Errorf("err has %q: %v", a, err)
				}
			}
		})
	}
	// With nothing wrong the run passes whatever follows the ok lines; an upstream line with a clean exit is not a pass.
	if err := confinementVerdict(okLines(9), nil, proxy.NetLLM, claude, 9); err != nil {
		t.Errorf("passing run refused: %v", err)
	}
	if err := confinementVerdict(okLines(8)+up, nil, proxy.NetLLM, claude, 9); err == nil {
		t.Error("an upstream failure with exit status 0 passed")
	}
}
