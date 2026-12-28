package vm

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// diffDuring runs a session and reads its diff through a second driver while the tool runs, as another emu process
// does. It returns what that read gave, and what one gave after the session.
func diffDuring(t *testing.T, r *rig, job driver.DiffJob) (d driver.Diff, during, after error) {
	t.Helper()
	other := &Driver{plat: r.d.plat, c: r.c, fx: r.d.fx, pid: 5151}
	r.onTool = func(*fakeProc) {
		clone := r.d.clones(r.vmDir).path(r.slug, r.d.pid)
		holdLock(t, clone)
		d, during = other.Diff(context.Background(), job)
	}
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("session: %d, %v", rc, err)
	}
	_, after = other.Diff(context.Background(), job)
	return d, during, after
}

// Another emu process reaches a running session's guest by the host key its boot made. The script runs as the agent
// over the admin's login, so none of the agent's startup files do.
func TestDiffReachesARunningSession(t *testing.T) {
	r := newRig(t)
	r.seed()
	job := driver.DiffJob{Slug: r.slug, Synced: "abc", Patterns: []string{"target/"}}
	r.labels[macLayout.refreshScript(macLayout.inGuest(wsscript.DiffScript), job.Args()...)] = "diff"
	r.replies = map[string]string{"diff": "the diff\n"}
	d, during, after := diffDuring(t, r, job)
	if during != nil || string(d.Text) != "the diff\n" {
		t.Fatalf("%q, %v", d.Text, during)
	}
	if r.users["diff"] != "admin" || r.knowns["diff"] != cloneKnown(r.clonePath(r.d.pid)) || r.sockets["diff"] != "" {
		t.Errorf("login %q, host key file %q, shared connection %q", r.users["diff"], r.knowns["diff"], r.sockets["diff"])
	}
	if !slices.Contains(r.log(), "ssh export") {
		t.Error("the session did not end with its export")
	}
	if !errors.Is(after, driver.ErrNoSession) {
		t.Errorf("after the session: %v; want ErrNoSession", after)
	}
}

// A guest that answers with another host key is not asked for the diff.
func TestDiffRefusesAnotherGuest(t *testing.T) {
	r := newRig(t)
	r.seed()
	job := driver.DiffJob{Slug: r.slug}
	r.labels[macLayout.refreshScript(macLayout.inGuest(wsscript.DiffScript), job.Args()...)] = "diff"
	r.fails = map[string]int{"diff": 255}
	if d, during, _ := diffDuring(t, r, job); during == nil || d.Text != nil {
		t.Errorf("%q, %v; want an error", d.Text, during)
	}
}

// A clone whose VM runs without its tool (a start, an end, a recovery) cannot be read, and a recovery drops what a
// killed session left for emu diff.
func TestDiffBetweenSessions(t *testing.T) {
	r := newRig(t)
	r.seed()
	clone := r.leftoverClone(999)
	r.guestSeeded = true
	job := driver.DiffJob{Slug: r.slug}
	if _, err := r.d.Diff(context.Background(), job); !errors.Is(err, driver.ErrNoSession) {
		t.Errorf("a stopped clone: %v; want ErrNoSession", err)
	}
	if err := writeReach(clone, reach{Host: "192.168.64.7"}); err != nil {
		t.Fatal(err)
	}
	p, err := r.d.recoveryPlan(r.slug, r.root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.d.recoverClone(context.Background(), p, clone); err != nil {
		t.Fatal(err)
	}
	if exists(reachPath(clone)) {
		t.Error("the recovery kept the killed session's address")
	}
	r.unstartedClone(1000)
	holdLock(t, r.clonePath(1000))
	var ref sys.Refusal
	if _, err := r.d.Diff(context.Background(), job); !errors.As(err, &ref) || !strings.Contains(ref.What, "starting or ending") {
		t.Errorf("a clone without a tool: %v", err)
	}
}

// A Linux guest is reached through the socket of its own VM.
func TestDiffReachesALinuxGuest(t *testing.T) {
	r := newRig(t)
	r.d.plat = &linux
	clone := linux.clones(r.vmDir).path(r.slug, 1)
	writeFile(t, reachPath(clone), `{"host":"app-1.bundle","socket":"/tmp/x/ssh.sock"}`)
	g, ok, err := r.d.guestOf(clone)
	if err != nil || !ok || g.host != "app-1.bundle" || g.via != sshVia(r.d.exe(), "/tmp/x/ssh.sock") || g.known != cloneKnown(clone) {
		t.Errorf("%+v, %v, %v", g, ok, err)
	}
}
