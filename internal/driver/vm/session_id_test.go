package vm

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// pushed is the events of a session that reach the guest or open a way into it once the identity is checked.
var pushed = []string{"start ssh tunnel", "ssh self-check dev", "ssh seeded?", "ssh receive seed", "ssh seed",
	"ssh extract repo.tar", "ssh extract home.tar", "ssh receive env", "ssh list home", "ssh list clone", "start ssh tool"}

// checkNothingPushed fails when a session refused at its identity sent the guest anything after reading it.
func checkNothingPushed(t *testing.T, events []string) {
	t.Helper()
	for _, e := range pushed {
		if slices.Contains(events, e) {
			t.Errorf("events %q: %q ran after a failed identity check", events, e)
		}
	}
	last := ""
	for _, e := range events {
		if strings.HasPrefix(e, "ssh ") {
			last = e
		}
	}
	if last != "ssh session id" {
		t.Errorf("events %q: the last guest command is %q, want the identity read", events, last)
	}
}

// checkShareGone checks the session's identity went to emu-vm as a read-only emu-id share under $EMU_TMP and that
// its host directory is gone.
func checkShareGone(t *testing.T, r *rig) {
	t.Helper()
	dir := r.idShare()
	if dir == "" {
		t.Fatalf("emu-vm run got no emu-id share: %q", r.starts[0].args)
	}
	if !slices.Contains(r.starts[0].args, sessionIDTag+"="+dir+":ro") {
		t.Errorf("emu-vm run %q: want the share read-only", r.starts[0].args)
	}
	if filepath.Dir(dir) != r.c.TmpDir {
		t.Errorf("share %s is not under $EMU_TMP %s", dir, r.c.TmpDir)
	}
	if exists(dir) {
		t.Errorf("the identity's host directory %s is still there", dir)
	}
}

func TestSessionIDMatchProceeds(t *testing.T) {
	r := newRig(t)
	r.seed()
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	checkShareGone(t, r)
	if u := r.users["session id"]; u != "admin" {
		t.Errorf("the identity was read as %q; want the admin's login (#202)", u)
	}
	got := r.log()
	if i, j := slices.Index(got, "ssh session id"), slices.Index(got, "start ssh tunnel"); i < 0 || j < i {
		t.Errorf("events %q; want the identity read before the tunnel", got)
	}
}

func TestSessionIDMismatchRefuses(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.idReply = strings.Repeat("ab", 32)
	_, err := r.runSession(r.opts())
	if err == nil || !strings.Contains(err.Error(), "another VM answers") {
		t.Fatalf("err %v; want the mismatch refused", err)
	}
	got := r.log()
	if n := strings.Count(strings.Join(got, "\n"), "ssh session id"); n != 1 {
		t.Errorf("identity read %d times; a mismatch refuses at once", n)
	}
	checkNothingPushed(t, got)
	checkShareGone(t, r)
	if exists(r.clonePath(4242)) {
		t.Error("the clone of a refused session was kept")
	}
}

func TestSessionIDAbsentRefusesAfterTheWait(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.idReply = "absent"
	r.d.idLimit = 10 * time.Second
	_, err := r.runSession(r.opts())
	if err == nil || !strings.Contains(err.Error(), "reported no session identity") || !strings.Contains(err.Error(), "10s") {
		t.Fatalf("err %v; want the absent identity refused after the wait", err)
	}
	got := r.log()
	if n := strings.Count(strings.Join(got, "\n"), "ssh session id"); n < 2 {
		t.Errorf("identity read %d times; want retries within the wait", n)
	}
	checkNothingPushed(t, got)
	checkShareGone(t, r)
}

// Sessions boot the newest golden whatever its digest; one published before the identity daemon is refused before
// anything boots, naming the command that makes a new one.
func TestGoldenWithoutSessionIDRefused(t *testing.T) {
	r := newRig(t)
	r.seed()
	if err := os.Remove(filepath.Join(r.vmDir, testGolden+sessionIDMarker)); err != nil {
		t.Fatal(err)
	}
	_, err := r.runSession(r.opts())
	var ref sys.Refusal
	if !errors.As(err, &ref) || ref.Try != "emu vm golden provision" || !strings.Contains(ref.What, "cannot prove which VM answers") {
		t.Fatalf("err %v; want a refusal naming emu vm golden provision", err)
	}
	if got := r.log(); len(got) != 0 {
		t.Errorf("events %q; want nothing booted", got)
	}
	writeFile(t, r.d.keys().agent(), "KEY")
	writeFile(t, r.d.keys().known(), "PIN")
	r.pfRC["check"] = 3
	if fi, _ := statfsInfo(r.vmDir); fi.typ != "apfs" {
		t.Skipf("temp dir on %s; vm_dir must be APFS", fi.typ)
	}
	if err := r.d.Doctor(context.Background(), repo.Path{Root: r.root}, 10*sys.GiB); err == nil || !strings.Contains(err.Error(), "cannot prove which VM answers") {
		t.Errorf("doctor: %v; want the old golden named", err)
	}
}

// emu import's recovery of a leftover clone gets no identity: it pushes nothing, and its clone may predate the daemon.
func TestRecoveryBootHasNoSessionID(t *testing.T) {
	r := newRig(t)
	r.seed()
	old := r.leftoverClone(999)
	r.guestSeeded = true
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if r.starts[0].args[1] != old || slices.Contains(r.starts[0].args, "--share") {
		t.Errorf("recovery emu-vm run %q; want the leftover booted without a share", r.starts[0].args)
	}
	got := r.log()
	if i := slices.Index(got, "ssh session id"); i < 0 || i < slices.Index(got, "emu-vm clone --mac 02:65:6d:75:00:01") {
		t.Errorf("events %q; want the identity read only in the fresh clone", got)
	}
}

// emu vm doctor's throwaway clone gets an identity and refuses a guest that reports another.
func TestDoctorChecksSessionID(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	golden := filepath.Join(r.vmDir, testGolden)
	r.idReply = strings.Repeat("cd", 32)
	if err := e.bootCheck(context.Background(), golden, "admin"); err == nil || !strings.Contains(err.Error(), "another VM answers") {
		t.Fatalf("doctor: %v; want the mismatch refused", err)
	}
	checkShareGone(t, r)
	if u := r.users["session id"]; u != "admin" {
		t.Errorf("doctor read the identity as %q; want the admin (reading the share needs the guest's root)", u)
	}
}

// checkPinnedAfterID checks that the connections before the identity check named the golden's known_hosts and every
// other one, the labelled commands, the started ssh and the requests to shared connections, named want (#344).
func checkPinnedAfterID(t *testing.T, r *rig, want string, labels ...string) {
	t.Helper()
	r.mu.Lock()
	knowns, muxKnowns := maps.Clone(r.knowns), slices.Clone(r.muxKnowns)
	r.mu.Unlock()
	golden := r.d.keys().known()
	for l, k := range knowns {
		before := l == "ssh ready" || l == "session id"
		if before && k != golden || !before && k != want {
			t.Errorf("%s named known_hosts %s; want %s", l, k, map[bool]string{true: golden, false: want}[before])
		}
	}
	for _, l := range labels {
		if _, ok := knowns[l]; !ok {
			t.Errorf("no %s connection; the labels seen: %q", l, slices.Sorted(maps.Keys(knowns)))
		}
	}
	for _, k := range muxKnowns {
		if k != want {
			t.Errorf("a shared connection's exit named known_hosts %s; want %s", k, want)
		}
	}
}

// After the identity check, every ssh of the session (the tunnel, the self-check, the push over shared connections
// and their exits, the tool, the status probe and the export) pins the host key the guest made at the check, in a
// known_hosts of this boot's clone; the fake guest presents only that key from then on, so a connection that still
// trusted the golden's key would fail and with it the session.
func TestSessionPinsItsHostKeyOnEveryConnection(t *testing.T) {
	r := newRig(t)
	r.c.TmpDir = shortTmp(t) // so the push shares connections (sshMux)
	r.seed()
	r.pinGolden()
	want := cloneKnown(r.clonePath(r.d.pid))
	var pinned string
	r.onTool = func(*fakeProc) {
		b, _ := os.ReadFile(want)
		pinned = string(b)
	}
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v; events %q", rc, err, r.log())
	}
	if r.rotated == "" || r.rotated == goldenHostKey || pinned != hostKeyAlias+" "+r.rotated+"\n" {
		t.Errorf("the clone's known_hosts held %q while the tool ran; want the key the guest made, %q", pinned, r.rotated)
	}
	checkPinnedAfterID(t, r, want, "ssh ready", "session id", "tunnel", "self-check dev", "seeded?", "receive seed",
		"seed", "receive env", "list home", "list clone", "tool", "status", "export", "cat bundle", "tar repo", "tar home")
	if r.sockets["status"] == "" || r.sockets["tar home"] != r.sockets["status"] || len(r.muxExits) != 3 {
		t.Errorf("the export's calls rode no one shared connection (sockets %q, exits %q); want the push's one per login and the export's one", r.sockets, r.muxExits)
	}
	if len(r.muxExits) == 0 || r.sockets["receive seed"] == "" || r.sockets["receive env"] == "" {
		t.Errorf("the push's calls rode no shared connection (sockets %q, exits %q)", r.sockets, r.muxExits)
	}
}

// A guest that takes over the address once the identity check has passed, presenting the golden's host key every
// clone shares, fails host-key verification on the next connection, and the session ends without sending it
// anything.
func TestImpostorAfterIdentityCheckRejected(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.pinGolden()
	r.impostor = true
	if rc, err := r.runSession(r.opts()); err == nil && rc == 0 {
		t.Fatal("the session ran with another guest at its address")
	}
	got := r.log()
	if !slices.ContainsFunc(got, func(e string) bool { return strings.HasSuffix(e, "host key rejected") }) {
		t.Errorf("events %q; want a connection rejected on its host key", got)
	}
	for _, e := range pushed {
		if slices.Contains(got, e) {
			t.Errorf("events %q: %q reached the impostor", got, e)
		}
	}
}

// A guest that proves its identity but prints no new host key runs a provision.sh older than #344: refused, nothing sent.
func TestSessionIDWithoutHostKeyRefuses(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.idReply = "nokey"
	_, err := r.runSession(r.opts())
	if err == nil || !strings.Contains(err.Error(), "reported no new host key") || !strings.Contains(err.Error(), "emu vm golden provision") {
		t.Fatalf("err %v; want the missing host key refused, naming emu vm golden provision", err)
	}
	checkNothingPushed(t, r.log())
}

// A recovery boot of a leftover clone whose session pinned its own host key pins that key again: its guest still
// presents it. The fresh session after it starts from the golden's.
func TestRecoveryBootPinsItsSessionKey(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.pinGolden()
	old := r.leftoverClone(999)
	const leftKey = "ssh-ed25519 TEVGVE9WRVJMRUZUT1ZFUg"
	writeFile(t, cloneKnown(old), hostKeyAlias+" "+leftKey+"\n")
	r.hostKey = leftKey
	var recovery, recoveryMux []string
	r.onClone = func() {
		r.mu.Lock()
		r.hostKey = goldenHostKey
		for _, k := range r.knowns {
			recovery = append(recovery, k)
		}
		r.knowns = nil
		// Where the temp dir is short enough, the recovery boot's calls share connections too.
		recoveryMux, r.muxKnowns = r.muxKnowns, nil
		r.mu.Unlock()
	}
	r.guestSeeded = true
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v; events %q", rc, err, r.log())
	}
	if len(recovery) == 0 {
		t.Fatal("the recovery boot made no connection")
	}
	for _, k := range recovery {
		if k != cloneKnown(old) {
			t.Errorf("a recovery connection named known_hosts %s; want the leftover's %s", k, cloneKnown(old))
		}
	}
	for _, k := range recoveryMux {
		if k != cloneKnown(old) {
			t.Errorf("a recovery shared connection's exit named known_hosts %s; want the leftover's %s", k, cloneKnown(old))
		}
	}
	checkPinnedAfterID(t, r, cloneKnown(r.clonePath(r.d.pid)), "session id", "tool")
}

// emu vm doctor's throwaway clone pins the host key its guest made at the identity check for the checks after it.
func TestDoctorPinsItsHostKey(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	r.pinGolden()
	err := e.bootCheck(context.Background(), filepath.Join(r.vmDir, testGolden), "admin")
	got := r.log()
	if slices.ContainsFunc(got, func(e string) bool { return strings.HasSuffix(e, "host key rejected") }) {
		t.Fatalf("doctor: %v; events %q; want every connection after the identity check pinned to the new key", err, got)
	}
	checkPinnedAfterID(t, r, cloneKnown(e.img.scratch("doctor")), "session id")
	if len(r.knowns) < 3 {
		t.Errorf("doctor's connections %q; want its checks after the identity read", r.knowns)
	}
}
