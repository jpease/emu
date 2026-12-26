//go:build integration || vm

package vm

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// emu is the checkout's bin/emu with args, as the tests' instance with x's config directory. A test drives it where
// the command does what the driver does not, such as writing the session record. It tests the bin/emu last built, so run
// `just build` first.
func (x *vmIT) emu(args ...string) *exec.Cmd {
	cmd := exec.Command(filepath.Join(x.c.ExeDir, "emu"), args...)
	cmd.Env = append(os.Environ(), "EMU_CONFIG="+x.c.ConfigDir)
	return cmd
}

// denied is the request for host that emu denied --all lists, nil when it lists none.
func (x *vmIT) denied(host string) *proxy.LogEntry {
	x.t.Helper()
	out, err := x.emu("denied", "--all", "--json", "1000").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("%w: %s", err, exit.Stderr)
		}
		x.t.Fatalf("emu denied: %v", err)
	}
	var es []proxy.LogEntry
	if err := json.Unmarshal(out, &es); err != nil {
		x.t.Fatalf("emu denied --json: %v\n%s", err, out)
	}
	for i := range es {
		if strings.Contains(es[i].URL, host) {
			return &es[i]
		}
	}
	return nil
}

// emu denied credits no later traffic to a session whose emu run was killed (#403). The session asks for a host on no
// list and is killed, so its record has no end line. emu import then recovers its clone and runs the repo's verify,
// which has no record of its own, on the same VM slot, and the verify command asks for another such host.
func TestLinuxVMKilledSessionRecord(t *testing.T) {
	x := newLinuxIT(t)
	root, slug := x.linuxRepo("killed-record")
	id := strconv.FormatInt(time.Now().UnixNano(), 36) // the instance's proxy log outlives a test run
	during, after := "during-"+id+".example.com", "after-"+id+".example.com"
	fetch := func(host string) string { return "curl -sS --max-time 30 https://" + host + "/" }
	x.c.ConfigDir = verifyingConfig(t, x.c.ConfigDir, root, fetch(after)+"; true")

	const timeout = 20 * time.Minute
	run := x.emu("run", "--net", "llm", "--timeout", sys.Timeout(timeout).String(), "shell", root.String(), "--",
		"/bin/sh", "-c", "echo work > left.txt; sync; "+fetch(during)+"; sleep 600")
	run.Stdout, run.Stderr = os.Stderr, os.Stderr
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = run.Process.Kill() })
	exited := make(chan error, 1)
	go func() { exited <- run.Wait() }()
	var asked *proxy.LogEntry
	for deadline := time.Now().Add(5 * time.Minute); asked == nil; asked = x.denied(during) {
		select {
		case err := <-exited:
			t.Fatalf("the session ended before its request was denied: %v", err)
		case <-time.After(2 * time.Second):
		}
		if time.Now().After(deadline) {
			t.Fatal("the session's request was never denied")
		}
	}
	killed := asked.Session
	clone := x.linuxClone(slug)
	if killed == "" || clone == "" {
		t.Fatalf("while the session runs, its request is credited to %q and its clone is %q", killed, clone)
	}
	_ = run.Process.Kill()
	if err := <-exited; err == nil {
		t.Fatal("the session ended by itself before it was killed")
	}
	x.waitStopped(clone)

	if out, err := x.emu("import", root.String()).CombinedOutput(); err != nil {
		t.Fatalf("emu import: %v\n%s", err, out)
	}
	x.checkKilledRecord(killed, timeout)
	if e := x.denied(during); e == nil || e.Session != killed {
		t.Errorf("the killed session's own request after the import: %+v, want it credited to %s", e, killed)
	}
	switch e := x.denied(after); {
	case e == nil:
		t.Error("the verify run's request is not in the proxy's log")
	case e.Session != "" || !e.VMBackground:
		t.Errorf("the verify run's request is credited to %q, want no session (killed: %s)", e.Session, killed)
	}
	x.noVMLeft(slug)
}

// checkKilledRecord checks what the session record says of the session killed, run with timeout: a start line with
// emu-vm's deadline, no end line, and its VM slot taken by a verify run later. It fails when the verify run had
// another slot, as its traffic then says nothing about the killed session's.
func (x *vmIT) checkKilledRecord(killed string, timeout time.Duration) {
	x.t.Helper()
	evs, err := workspace.ReadSessions(x.c, repo.Slug{})
	if err != nil {
		x.t.Fatal(err)
	}
	at := slices.IndexFunc(evs, func(e workspace.SessionEvent) bool {
		return e.Event == workspace.EventStart && e.Session == killed
	})
	if at < 0 || evs[at].VMSlot == nil {
		x.t.Fatalf("no start line with a VM slot for %s", killed)
	}
	start := evs[at]
	if d := start.Deadline.Sub(start.Time); d <= 0 || d > timeout+exportGrace {
		x.t.Errorf("start line at %s with deadline %s, want one within %s", start.Time, start.Deadline, timeout+exportGrace)
	}
	var took []string
	for _, e := range evs[at+1:] {
		switch {
		case e.Event == workspace.EventEnd && e.Session == killed:
			x.t.Errorf("the killed session has an end line: %+v", e)
		case e.Event == workspace.EventSlot && e.VMSlot != nil && *e.VMSlot == *start.VMSlot:
			took = append(took, e.Purpose)
		}
	}
	if !slices.Contains(took, verifyPurpose) {
		x.t.Fatalf("after the killed session its slot %d was taken for %q, not by the verify run; does another VM session run on this host?",
			*start.VMSlot, took)
	}
}

// verifyingConfig is a config directory like dir whose policy has emu import verify root's branches with command. The
// one verify_allow host gives the run the proxy; it is never asked for.
func verifyingConfig(t *testing.T, dir string, root repo.Path, command string) string {
	t.Helper()
	out := t.TempDir()
	if err := configWith(dir, out, nil); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(out, policy.PolicyFile), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprintf(f, "\n[repo.%q]\nverify = %q\nverify_allow = [\"allowed.example.com\"]\n", root.String(), command)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	return out
}
