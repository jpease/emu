package vm

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// muxSocket is the ControlPath an ssh argument list names, "" for none.
func muxSocket(args []string) string {
	for _, a := range args {
		if p, ok := strings.CutPrefix(a, "ControlPath="); ok && p != "none" {
			return strings.Trim(p, `"`)
		}
	}
	return ""
}

// shortTmp is a temp directory with a path short enough for a control socket, which t.TempDir's is not.
func shortTmp(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "emu-mux-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// ranBeforeTool reports whether event a is in the log and comes before the tool starts.
func ranBeforeTool(log []string, a string) bool {
	i, j := slices.Index(log, a), slices.Index(log, "start ssh tool")
	return i >= 0 && j > i
}

// A shared connection keeps every hardening option of a plain one and only swaps the control options; asking it to
// exit runs no command.
func TestSSHArgsMux(t *testing.T) {
	l := login{user: "agent", key: "/k/agent"}
	plain := sshArgs(l, "/k/known", "g", sshMode{}, "true")
	shared := sshArgs(l, "/k/known", "g", sshMode{mux: "/t/vm-ssh-1.x/0"}, "true")
	joined := strings.Join(shared, " ")
	for _, want := range []string{"ControlMaster=auto", "ControlPersist=" + muxPersist, `ControlPath="/t/vm-ssh-1.x/0"`, "ClearAllForwardings=yes", " -T "} {
		if !strings.Contains(joined, want) {
			t.Errorf("%q lacks %q", joined, want)
		}
	}
	if strings.Contains(joined, "ControlPath=none") || strings.Contains(joined, "ControlMaster=no") {
		t.Errorf("%q still turns the control socket off", joined)
	}
	// Dropping each "-o Control..." pair leaves the same list: nothing else about the connection changed.
	rest := func(a []string) []string {
		var out []string
		for i := 0; i < len(a); i++ {
			if a[i] == "-o" && strings.HasPrefix(a[i+1], "Control") {
				i++
				continue
			}
			out = append(out, a[i])
		}
		return out
	}
	if !slices.Equal(rest(shared), rest(plain)) {
		t.Errorf("shared %q and plain %q differ beyond the control options", shared, plain)
	}
	if shared[len(shared)-1] != "true" || shared[len(shared)-4] != "agent" {
		t.Errorf("tail %q: the command and the login stay as in a plain call", shared[len(shared)-5:])
	}
	exit := sshArgs(l, "/k/known", "g", sshMode{mux: "/t/vm-ssh-1.x/0", muxExit: true}, "")
	if i := slices.Index(exit, "-O"); i < 0 || exit[i+1] != "exit" || exit[len(exit)-1] != "g" {
		t.Errorf("exit request %q: want -O exit and no command after the host", exit)
	}
}

// ssh binds the socket only when its path fits, and expands "%" and "$" in it, so such a path gets no mux.
func TestMuxPathOK(t *testing.T) {
	for sock, want := range map[string]bool{
		"/Users/jo/.cache/emu/vm-ssh-123.456/00":              true,
		"/Users/jo smith/.cache/emu/vm-ssh-123.456/00":        true,
		"/Users/jo/100%/vm-ssh-1.2/00":                        false,
		"/Users/$USER/.cache/emu/vm-ssh-1.2/00":               false,
		"/Users/a\"b/vm-ssh-1.2/00":                           false,
		"/" + strings.Repeat("d", muxSocketMax) + "/vm-ssh/0": false,
	} {
		if got := muxPathOK(sock); got != want {
			t.Errorf("muxPathOK(%q) = %v, want %v", sock, got, want)
		}
	}
}

// The calls of one login share one connection and the two logins never share one: a socket is named only by the login
// it was made for, so an admin command never rides the agent's connection or the reverse. The self-check, the
// tunnel and the tool keep their own connections, and every shared connection is asked to exit, and its directory
// gone, before the tool starts.
func TestPushSharesOneConnectionPerLogin(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.c.TmpDir = shortTmp(t)
	staged := map[string]string{"issue-84.md": "# UNTRUSTED INPUT: issue 84\n"}
	toolStarted := false
	r.onTool = func(*fakeProc) {
		if left, _ := filepath.Glob(filepath.Join(r.c.TmpDir, "vm-ssh-*")); len(left) != 0 {
			t.Errorf("shared connections' directory %q still exists when the tool starts", left)
		}
		toolStarted = true
	}
	if rc, err := r.runWithContext(r.stageContext(staged)); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v", rc, err)
	}
	if !toolStarted {
		t.Fatal("the tool never started")
	}
	agent := r.sockets["seeded?"]
	if agent == "" {
		t.Fatal("the agent's calls did not use a shared connection")
	}
	for _, l := range []string{"receive seed", "seed", "receive env"} {
		if r.sockets[l] != agent {
			t.Errorf("%s rode %q, want the agent's %q", l, r.sockets[l], agent)
		}
	}
	admin := r.sockets["install github context"]
	if admin == "" || admin == agent {
		t.Errorf("the admin's call rode %q; want a connection of its own, apart from the agent's %q", admin, agent)
	}
	for _, l := range []string{"ssh ready", "session id", "self-check dev"} {
		if s, ok := r.sockets[l]; ok && s != "" {
			t.Errorf("%s rode a shared connection %q", l, s)
		}
	}
	exp := r.sockets["status"]
	if exp == "" || exp == agent || exp == admin {
		t.Errorf("the export rode %q; want a connection of its own, apart from the push's %q and %q", exp, agent, admin)
	}
	slices.Sort(r.muxExits)
	if want := []string{"admin " + admin, "agent " + agent, "agent " + exp}; !slices.Equal(slices.Sorted(slices.Values(want)), r.muxExits) {
		t.Errorf("connections asked to exit %q, want %q", r.muxExits, want)
	}
}

// The export's commands all ride one shared connection, and it is asked to exit whether the export succeeds or a
// step fails, before the clone is stopped.
func TestExportRidesOneConnectionClosedOnFailure(t *testing.T) {
	for _, failAt := range []string{"", macLayout.catCommand()} {
		r := newRig(t)
		r.seed()
		r.c.TmpDir = shortTmp(t)
		r.guestSeeded = true
		if failAt != "" {
			ok := r.d.fx.r
			r.d.fx.r = runnerFunc(func(ctx context.Context, name string, args []string, c cmdIO) error {
				if name == sshPath && args[len(args)-1] == failAt {
					r.event("ssh cat bundle")
					return exitCode(1)
				}
				return ok.run(ctx, name, args, c)
			})
		}
		_, _ = r.runSession(r.opts())
		sock := r.sockets["status"]
		if sock == "" {
			t.Fatalf("fail at %q: the status probe rode no shared connection", failAt)
		}
		for _, l := range []string{"export", "cat bundle"} {
			if s, ok := r.sockets[l]; ok && s != sock {
				t.Errorf("fail at %q: %s rode %q, want the export's %q", failAt, l, s, sock)
			}
		}
		if failAt == "" {
			for _, l := range []string{"clean", "tar repo", "tar home"} {
				if r.sockets[l] != sock {
					t.Errorf("%s rode %q, want the export's %q", l, r.sockets[l], sock)
				}
			}
		}
		if n := strings.Count(strings.Join(r.muxExits, "\n"), "agent "+sock); n != 1 {
			t.Errorf("fail at %q: the export's connection was asked to exit %d times (%q), want once", failAt, n, r.muxExits)
		}
	}
}

// A root install that fails ends the push with its own message, and the agent's lane stops with it.
func TestPushFailureKeepsTheStepsMessage(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.c.TmpDir = shortTmp(t)
	inner := r.d.fx.r
	r.d.fx.r = failing{inner, func(c []string) bool { return slices.Contains(c, macLayout.ghContextCommand()) }}
	_, err := r.runWithContext(r.stageContext(map[string]string{"issue-84.md": "x\n"}))
	if err == nil || !strings.Contains(err.Error(), "copy the GitHub context into the guest") {
		t.Fatalf("error %v, want the context install's own message", err)
	}
}

// failing fails the ssh calls match selects, and runs every other call as the wrapped runner does.
type failing struct {
	runner
	match func(args []string) bool
}

func (f failing) run(ctx context.Context, name string, args []string, c cmdIO) error {
	if name == sshPath && f.match(args) {
		return exitCode(1)
	}
	return f.runner.run(ctx, name, args, c)
}
