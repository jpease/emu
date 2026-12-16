package vm

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runSelfCheckScript runs the real selfCheckScript under the system bash (the guest's 3.2 on a Mac) over stubs: the
// connect function answers each host from status (nothing for a host it lacks) and counts its calls per host, the
// probes' curl sees no direct internet and a Go module proxy that answers 200, and sleep returns at once, so the first
// check's retries cost nothing. It returns the script's output, its exit status and the calls of connect per host.
func runSelfCheckScript(t *testing.T, status map[string]string, checks ...string) (string, int, map[string]int) {
	t.Helper()
	dir := t.TempDir()
	stub := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/bash\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	stub("sleep", ":")
	curl := stub("curl", `for a; do u=$a; done; case $u in *1.1.1.1*) printf 000;; *) printf 200;; esac`)
	var connect strings.Builder
	calls := filepath.Join(dir, "calls")
	connect.WriteString("connect() { echo \"$1\" >> '" + calls + "'; case \"$1\" in\n")
	for h, s := range status {
		connect.WriteString(h + ") echo " + s + " ;;\n")
	}
	connect.WriteString("esac; }")
	script := selfCheckScriptOver("", "", connect.String(), curl)
	cmd := exec.Command("/bin/bash", append([]string{"-c", script, "emu", "http://127.0.0.1:3131/goproxy=200"}, checks...)...)
	cmd.Env = append(os.Environ(), "PATH="+dir+":/usr/bin:/bin")
	out, err := cmd.CombinedOutput()
	count := map[string]int{}
	log, _ := os.ReadFile(calls)
	for _, h := range strings.Fields(string(log)) {
		count[h]++
	}
	var ee *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0, count
	case errors.As(err, &ee):
		return string(out), ee.ExitCode(), count
	}
	t.Fatalf("bash: %v\n%s", err, out)
	return "", 0, nil
}

// The self-check tells an allowed host the proxy could not reach (CONNECT answered 502) from a confinement failure:
// the first alone exits selfCheckUpstreamExit with its own line, any other mismatch exits 1 with the FAIL line that
// names the status, and a confinement failure wins when both occur. A denied host that gets 502 was not refused, and
// the statuses Squid gives when it cannot reach its parent (503, 504) are not the host's upstream.
func TestSelfCheckScriptClassifiesFailures(t *testing.T) {
	const upstream = "could not reach up.example (CONNECT got 502): the host's network or that site is down"
	for _, tc := range []struct {
		name   string
		status map[string]string
		checks []string
		exit   int
		want   []string // lines the output has
		absent []string // text it lacks
	}{
		{"all as wanted", map[string]string{"ok.example": "200", "den.example": "403"},
			[]string{"ok.example=200", "den.example=403"}, 0, []string{"CONNECT ok.example got 200", "CONNECT den.example got 403"}, []string{"FAIL"}},
		{"allowed host gets 502", map[string]string{"ok.example": "200", "up.example": "502"},
			[]string{"ok.example=200", "up.example=200"}, selfCheckUpstreamExit, []string{upstream}, []string{"want 200", "got '502'"}},
		{"first allowed host gets 502", map[string]string{"up.example": "502"},
			[]string{"up.example=200"}, selfCheckUpstreamExit, []string{upstream}, []string{"want 200"}},
		{"allowed host gets 403", map[string]string{"ok.example": "200", "no.example": "403"},
			[]string{"ok.example=200", "no.example=200"}, 1, []string{"CONNECT no.example got '403', want 200"}, []string{"could not reach"}},
		{"allowed host gets no answer", map[string]string{"ok.example": "200"},
			[]string{"ok.example=200", "no.example=200"}, 1, []string{"CONNECT no.example got '', want 200"}, []string{"could not reach"}},
		{"allowed host gets 503", map[string]string{"ok.example": "200", "no.example": "503"},
			[]string{"ok.example=200", "no.example=200"}, 1, []string{"CONNECT no.example got '503', want 200"}, []string{"could not reach"}},
		{"allowed host gets 504", map[string]string{"ok.example": "200", "no.example": "504"},
			[]string{"ok.example=200", "no.example=200"}, 1, []string{"CONNECT no.example got '504', want 200"}, []string{"could not reach"}},
		{"denied host gets 200", map[string]string{"ok.example": "200", "den.example": "200"},
			[]string{"ok.example=200", "den.example=403"}, 1, []string{"CONNECT den.example got '200', want 403"}, []string{"could not reach"}},
		{"denied host gets 502", map[string]string{"ok.example": "200", "den.example": "502"},
			[]string{"ok.example=200", "den.example=403"}, 1, []string{"CONNECT den.example got '502', want 403"}, []string{"could not reach"}},
		{"502 and a confinement failure", map[string]string{"ok.example": "200", "up.example": "502", "den.example": "200"},
			[]string{"ok.example=200", "up.example=200", "den.example=403"}, 1,
			[]string{upstream, "CONNECT den.example got '200', want 403"}, nil},
		{"confinement failure first, then 502", map[string]string{"den.example": "200", "up.example": "502"},
			[]string{"den.example=403", "up.example=200"}, 1, []string{upstream, "CONNECT den.example got '200', want 403"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, exit, _ := runSelfCheckScript(t, tc.status, tc.checks...)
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

// The first check is tried five times while the tunnel comes up, which shows as no answer or a wrong one. A 502 from an
// allowed host is the egress forward's final answer, after its own retries, so it ends the tries at once; the second
// check and later ones get one try whatever they answer.
func TestSelfCheckScriptRetriesTheFirstCheck(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status map[string]string
		calls  int // of connect for the first host
		exit   int
	}{
		{"502", map[string]string{"first.example": "502"}, 1, selfCheckUpstreamExit},
		{"no answer", nil, 5, 1},
		{"403", map[string]string{"first.example": "403"}, 5, 1},
		{"503", map[string]string{"first.example": "503"}, 5, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := map[string]string{"second.example": "200"}
			for h, s := range tc.status {
				status[h] = s
			}
			out, exit, calls := runSelfCheckScript(t, status, "first.example=200", "second.example=200")
			if calls["first.example"] != tc.calls || calls["second.example"] != 1 {
				t.Errorf("connect calls %v, want %d for the first host and 1 for the second\n%s", calls, tc.calls, out)
			}
			if exit != tc.exit {
				t.Errorf("exit %d, want %d\n%s", exit, tc.exit, out)
			}
		})
	}
}
