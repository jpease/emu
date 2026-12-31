package vm

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/wsscript"
)

// newBase is what emu vm golden create does once it made a base with another host key and admin name.
func newBase(t *testing.T, e *env) {
	t.Helper()
	pin := hostKeyAlias + " ssh-ed25519 TkVXIEJBU0U\n"
	if err := e.recordBase(pin, "owner", guestOS{"27.3", "26C1"}, UIAutomationOff); err != nil {
		t.Fatal(err)
	}
}

// checkPinnedToGolden fails unless every guest connection before the identity check went to golden's own pin and the
// check logged in as the admin of golden's base.
func checkPinnedToGolden(t *testing.T, r *rig, golden string) {
	t.Helper()
	if i := slices.IndexFunc(r.log(), func(e string) bool { return strings.HasSuffix(e, "host key rejected") }); i >= 0 {
		t.Fatalf("%s; events %q", r.log()[i], r.log())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	want := filepath.Join(r.vmDir, golden) + ".known_hosts"
	if r.users["session id"] != "admin" || r.knowns["session id"] != want {
		t.Errorf("identity check: login %q, known_hosts %s; want admin and %s", r.users["session id"], r.knowns["session id"], want)
	}
}

// A golden and a trial golden provisioned before emu recorded their base keep working after `golden create` made a base
// with another host key and admin name, and after another one: the first create records what they were made from.
func TestSessionOnAGoldenOfTheEarlierBase(t *testing.T) {
	for _, tc := range []struct{ name, trial, golden string }{
		{"golden", "", testGolden},
		{"trial golden", "t1", trialBundle("t1")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.seed()
			r.pinGolden()
			writeFile(t, filepath.Join(r.vmDir, trialBundle("t1"), "Disk.img"), "")
			writeFile(t, filepath.Join(r.vmDir, trialBundle("t1")+sessionIDMarker), "session-id-read\n")
			e := goldenEnv(r)
			newBase(t, e)
			newBase(t, e) // the records of the first stay
			o := r.opts()
			o.Golden = tc.trial
			if rc, err := r.runSession(o); err != nil || rc != 0 {
				t.Fatalf("session: %d, %v; events %q", rc, err, r.log())
			}
			checkPinnedToGolden(t, r, tc.golden)
		})
	}
}

// Verify runs and emu vm doctor's clone boot an older golden with its own base's pin and admin too.
func TestThrowawayClonesOfAGoldenOfTheEarlierBase(t *testing.T) {
	t.Run("verify", func(t *testing.T) {
		r := newRig(t)
		r.pinGolden()
		newBase(t, goldenEnv(r))
		if v := r.d.Verify(context.Background(), r.verifyJob()); !v.Executed() {
			t.Fatalf("not run: %s; events %q", v.Reason, r.log())
		}
		checkPinnedToGolden(t, r, testGolden)
	})
	t.Run("doctor", func(t *testing.T) {
		r := newRig(t)
		r.pinGolden()
		e := goldenEnv(r)
		newBase(t, e)
		// The check's later steps need more of a guest than the fake has: what counts is that it got in.
		_ = e.bootCheck(context.Background(), filepath.Join(r.vmDir, testGolden), "admin")
		if got := r.log(); !slices.Contains(got, "ssh session id") {
			t.Fatalf("no identity check; events %q", got)
		}
		checkPinnedToGolden(t, r, testGolden)
	})
}

// golden create must not replace the pin and admin name while a golden it cannot record them for still needs them.
func TestNewBaseKeepsTheKeysWhenAGoldenCannotBeRecorded(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	r := newRig(t)
	r.pinGolden()
	e := goldenEnv(r)
	if err := os.Chmod(r.vmDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(r.vmDir, 0o700) })
	err := e.recordBase("NEW PIN\n", "owner", guestOS{"27.3", "26C1"}, UIAutomationOff)
	if err == nil {
		t.Fatal("the new base was recorded")
	}
	keysHold(t, e, hostKeyAlias+" "+goldenHostKey+"\n", "admin\n")
}

// A published golden and a trial golden record the pin and the admin of the base they were provisioned from.
func TestProvisionRecordsTheGoldensBase(t *testing.T) {
	for _, trial := range []string{"", "t1"} {
		r := newRig(t)
		e := goldenEnv(r)
		clone := filepath.Join(r.vmDir, "provision.bundle")
		writeFile(t, filepath.Join(clone, "Disk.img"), "")
		in := inputs{admin: "owner", hostKey: hostKeyAlias + " ssh-ed25519 QkFTRQ"}
		name := goldenName(e.fx.clk.now(), in.digest())
		if trial != "" {
			name = trialBundle(trial)
		}
		if err := e.storeGolden(clone, trial, in, nil, nil); err != nil {
			t.Fatal(err)
		}
		pin, admin := readFile(t, e.img.golden(name)+".known_hosts"), readFile(t, e.img.golden(name)+".admin-user")
		if pin != in.hostKey+"\n" || admin != "owner\n" {
			t.Errorf("%s records pin %q, admin %q", name, pin, admin)
		}
	}
}

// emu diff logs in as the account the running clone's session used, not as the newest base's admin.
func TestDiffLogsInAsTheClonesAccount(t *testing.T) {
	r := newRig(t)
	r.seed()
	job := driver.DiffJob{Slug: r.slug}
	r.labels[macLayout.refreshScript(macLayout.inGuest(wsscript.DiffScript), job.Args()...)] = "diff"
	other := &Driver{plat: r.d.plat, c: r.c, fx: r.d.fx, pid: 5151}
	var during error
	r.onTool = func(*fakeProc) {
		holdLock(t, r.clonePath(r.d.pid))
		writeFile(t, r.d.keys().adminUser(), "owner\n") // golden create made a new base meanwhile
		_, during = other.Diff(context.Background(), job)
	}
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("session: %d, %v", rc, err)
	}
	if during != nil || r.users["diff"] != "admin" {
		t.Errorf("diff: login %q, %v; want admin", r.users["diff"], during)
	}
}
