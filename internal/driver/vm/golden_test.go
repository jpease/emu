package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func TestSSHArgsAreHardened(t *testing.T) {
	for _, tc := range []struct {
		name string
		l    login
	}{
		{"admin", login{user: "admin", key: "/c/vm/admin_ed25519"}},
		{"agent", login{user: "agent", key: "/c/vm/agent_ed25519"}},
	} {
		args := sshArgs(tc.l, "/c/vm/known hosts", "192.168.64.7", sshMode{}, "true")
		joined := strings.Join(args, " ")
		for _, want := range []string{
			"-F /dev/null", "-i " + tc.l.key, "IdentitiesOnly=yes", "IdentityAgent=none",
			`UserKnownHostsFile="/c/vm/known hosts"`, "GlobalKnownHostsFile=/dev/null", "StrictHostKeyChecking=yes",
			"HostKeyAlias=" + hostKeyAlias, "UpdateHostKeys=no", "BatchMode=yes", "ConnectTimeout=", "ForwardAgent=no",
			"ForwardX11=no", "ClearAllForwardings=yes", "ControlPath=none", "PasswordAuthentication=no", " -T ",
		} {
			if !strings.Contains(joined, want) {
				t.Errorf("%s: %q lacks %q", tc.name, joined, want)
			}
		}
		for _, flag := range []string{"-A", "-X", "-Y", "-t", "-R", "-L", "-D"} {
			if slices.Contains(args, flag) {
				t.Errorf("%s: %q passes %s", tc.name, joined, flag)
			}
		}
		for _, bad := range []string{"StrictHostKeyChecking=no", "accept-new", "ForwardAgent=yes"} {
			if strings.Contains(joined, bad) {
				t.Errorf("%s: %q contains %q", tc.name, joined, bad)
			}
		}
		if got := args[len(args)-5:]; !reflect.DeepEqual(got, []string{"-l", tc.l.user, "--", "192.168.64.7", "true"}) {
			t.Errorf("%s: tail %q", tc.name, got)
		}
	}
}

// The tool's connection gets a terminal and still forwards nothing; the tunnel forwards exactly its one port and
// runs no command. Both keep the hardening of the plain connection.
func TestSSHModes(t *testing.T) {
	l := login{user: "agent", key: "/k/agent"}
	plain := sshArgs(l, "/k/known", "g", sshMode{}, "true")
	tty := sshArgs(l, "/k/known", "g", sshMode{tty: true}, "true")
	tunnel := sshArgs(l, "/k/known", "g", sshMode{forward: tunnelForward(3130)}, "ignored")
	common := plain[:slices.Index(plain, "PermitLocalCommand=no")+1]
	for name, args := range map[string][]string{"tty": tty, "tunnel": tunnel} {
		if !reflect.DeepEqual(args[:len(common)], common) {
			t.Errorf("%s: %q does not start with the hardened options %q", name, args, common)
		}
	}
	if want := []string{"-o", "ClearAllForwardings=yes", "-o", "LogLevel=ERROR", "-tt", "-l", "agent", "--", "g", "true"}; !reflect.DeepEqual(tty[len(common):], want) {
		t.Errorf("tty tail %q, want %q", tty[len(common):], want)
	}
	if want := []string{"-N", "-T", "-R", "127.0.0.1:3128:127.0.0.1:3130", "-l", "agent", "--", "g"}; !reflect.DeepEqual(tunnel[len(common):], want) {
		t.Errorf("tunnel tail %q, want %q", tunnel[len(common):], want)
	}
	if !slices.Contains(tunnel, "ExitOnForwardFailure=yes") || slices.Contains(tunnel, "ClearAllForwardings=yes") {
		t.Errorf("tunnel %q", tunnel)
	}
}

func TestRemoteCommandQuotesEachWord(t *testing.T) {
	got := remoteCommand("sudo", "-n", "/bin/bash", guestProvision, "agent-user", "admin", "ssh-ed25519 AAAA emu's key")
	want := `sudo -n /bin/bash /usr/local/libexec/emu-guest/provision.sh agent-user admin 'ssh-ed25519 AAAA emu'\''s key'`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestHostKeyLine(t *testing.T) {
	got, err := hostKeyLine("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKey+/0= root@guest.local\n")
	if err != nil || got != hostKeyAlias+" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKey+/0=\n" {
		t.Errorf("= %q, %v", got, err)
	}
	for _, bad := range []string{"", "ssh-rsa AAAA x", "ssh-ed25519", "ssh-ed25519 not;base64", "@cert-authority * ssh-ed25519 AAAA"} {
		if _, err := hostKeyLine(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestLeases(t *testing.T) {
	text := `{
	name=old
	ip_address=192.168.64.3
	hw_address=1,2:65:6d:75:0:1
	identifier=1,2:65:6d:75:0:1
	lease=0x6a000000
}
{
	name=new
	ip_address=192.168.64.9
	hw_address=1,2:65:6d:75:0:1
	lease=0x6a000100
}
{
	name=other
	ip_address=192.168.64.4
	hw_address=1,a:b:c:d:e:f
	lease=0x6b000000
}
`
	if got := leasesFor(parseLeases(text), macSlots.mac(0)); !slices.Equal(got, []string{"192.168.64.9", "192.168.64.3"}) {
		t.Errorf("slot 0: %q, want both leases, newest first", got)
	}
	if got := leasesFor(parseLeases(text), "0A:0B:0C:0D:0E:0F"); !slices.Equal(got, []string{"192.168.64.4"}) {
		t.Errorf("upper case MAC: %q", got)
	}
	if got := leasesFor(parseLeases(text), macSlots.mac(1)); len(got) != 0 {
		t.Errorf("slot 1: %q, want none", got)
	}
	for in, want := range map[string]string{"2:0:0:0:0:1\n": "02:00:00:00:00:01", "1:2:3": "", "zz:0:0:0:0:0": ""} {
		if got := normMAC(in); got != want {
			t.Errorf("normMAC(%q) = %q, want %q", in, got, want)
		}
	}
}

// slot0Leases has a newer lease that names slot 0's MAC for .9 and an older one for .3.
const slot0Leases = "{\n\tip_address=192.168.64.3\n\thw_address=1,2:65:6d:75:0:1\n\tlease=0x6a000000\n}\n" +
	"{\n\tip_address=192.168.64.9\n\thw_address=1,2:65:6d:75:0:1\n\tlease=0x6a000100\n}\n"

// waitSSHFor runs waitSSH for slot 0's MAC over leases and the neighbour table arp, with every address answering
// ssh, and returns the guest and the addresses ssh was tried on.
func waitSSHFor(leases string, arp map[string]string) (guest, []string, error) {
	var tried []string
	fx := effects{
		r: runnerFunc(func(_ context.Context, _ string, args []string, _ cmdIO) error {
			tried = append(tried, args[len(args)-2])
			return nil
		}),
		clk:       newAutoClock(),
		leases:    func() ([]byte, error) { return []byte(leases), nil },
		neighbour: func(_ context.Context, ip string) (string, error) { return arp[ip], nil },
	}
	p := &vmProc{p: &fakeProc{ch: make(chan struct{})}, clk: fx.clk}
	g, err := waitSSH(context.Background(), fx, p, macSlots.mac(0), "known", login{user: agentUser, key: "k"}, 10*time.Second)
	return g, tried, err
}

// A lease that names the slot's MAC for an address the host's neighbour table maps to another NIC (or to none) is
// another VM's: waitSSH never returns it, however often it answers ssh.
func TestWaitSSHSkipsALeaseWhoseNeighbourIsAnotherMAC(t *testing.T) {
	for name, tc := range map[string]struct {
		arp  map[string]string
		want string
	}{
		"other NIC": {map[string]string{"192.168.64.9": macSlots.mac(1), "192.168.64.3": "2:65:6d:75:0:3"}, "not this VM's 02:65:6d:75:00:01; skipped"},
		"no entry":  {map[string]string{}, "no neighbour entry"},
	} {
		g, tried, err := waitSSHFor(slot0Leases, tc.arp)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: guest %q, err %v; want an error naming %q", name, g.host, err, tc.want)
		}
		if !slices.Contains(tried, "192.168.64.9") || !slices.Contains(tried, "192.168.64.3") || len(tried) < 4 {
			t.Errorf("%s: ssh tried %q, want both leases on every poll", name, tried)
		}
	}
}

// What a guest's sshd writes to stderr is kept only up to a bound: a flood neither grows emu's memory nor fills the
// timeout error.
func TestWaitSSHBoundsTheGuestsStderr(t *testing.T) {
	flood := runnerFunc(func(_ context.Context, _ string, _ []string, c cmdIO) error {
		chunk := bytes.Repeat([]byte("x"), 64<<10)
		for i := 0; i < 16; i++ {
			_, _ = c.stderr.Write(chunk)
		}
		return exitCode(255)
	})
	fx := effects{
		r:         flood,
		clk:       newAutoClock(),
		leases:    func() ([]byte, error) { return []byte(slot0Leases), nil },
		neighbour: func(context.Context, string) (string, error) { return macSlots.mac(0), nil },
	}
	p := &vmProc{p: &fakeProc{ch: make(chan struct{})}, clk: fx.clk}
	_, err := waitSSH(context.Background(), fx, p, macSlots.mac(0), "known", login{user: agentUser, key: "k"}, 10*time.Second)
	if err == nil || len(err.Error()) > 1024 || !strings.Contains(err.Error(), "stopped") {
		t.Errorf("err %.200v (%d bytes); want a short error saying the probe was stopped", err, len(fmt.Sprint(err)))
	}
}

// The slot's own NIC is found behind an older lease when a newer one for the same MAC is a decoy.
func TestWaitSSHAcceptsTheSlotsOwnNIC(t *testing.T) {
	g, tried, err := waitSSHFor(slot0Leases, map[string]string{"192.168.64.9": macSlots.mac(1), "192.168.64.3": macSlots.mac(0)})
	if err != nil || g.host != "192.168.64.3" {
		t.Fatalf("guest %q, %v; want 192.168.64.3", g.host, err)
	}
	if !slices.Equal(tried, []string{"192.168.64.9", "192.168.64.3"}) {
		t.Errorf("ssh tried %q, want the newest lease first, then the slot's own", tried)
	}
	g, _, err = waitSSHFor(slot0Leases[:strings.Index(slot0Leases, "}")+2], map[string]string{"192.168.64.3": macSlots.mac(0)})
	if err != nil || g.host != "192.168.64.3" {
		t.Errorf("one lease: guest %q, %v", g.host, err)
	}
}

func TestARPEntryMAC(t *testing.T) {
	for out, want := range map[string]string{
		"? (192.168.64.7) at 2:65:6d:75:0:1 on bridge100 ifscope [bridge]\n":  "02:65:6d:75:00:01",
		"? (192.168.64.7) at (incomplete) on bridge100 ifscope [bridge]\n":    "",
		"192.168.64.7 (192.168.64.7) -- no entry\n":                           "",
		"? (192.168.64.70) at 2:65:6d:75:0:1 on bridge100 ifscope [bridge]\n": "",
		"": "",
	} {
		if got := arpEntryMAC(out, "192.168.64.7"); got != want {
			t.Errorf("arpEntryMAC(%q) = %q, want %q", out, got, want)
		}
	}
}

const runtimesJSON = `{
  "A": {"build": "24A434", "platformIdentifier": "com.apple.platform.iphonesimulator", "runtimeIdentifier": "com.apple.CoreSimulator.SimRuntime.iOS-27-0", "state": "Ready", "version": "27.0", "path": "/x/27.dmg"},
  "B": {"build": "23E5", "platformIdentifier": "com.apple.platform.iphonesimulator", "runtimeIdentifier": "com.apple.CoreSimulator.SimRuntime.iOS-26-4", "state": "Ready", "version": "26.4", "path": "/x/26.dmg"},
  "C": {"build": "21T575", "platformIdentifier": "com.apple.platform.watchsimulator", "runtimeIdentifier": "w", "state": "Ready", "version": "30.0", "path": "/Library/Developer/CoreSimulator/Images/C.dmg"},
  "E": {"build": "24S118", "platformIdentifier": "com.apple.platform.watchsimulator", "runtimeIdentifier": "com.apple.CoreSimulator.SimRuntime.watchOS-27-2", "state": "Ready", "version": "27.2", "path": "/x/w27/AssetData"},
  "F": {"build": "1", "platformIdentifier": "com.apple.platform.macosx", "runtimeIdentifier": "m", "state": "Ready", "version": "27.0"},
  "D": {"build": "25A1", "platformIdentifier": "com.apple.platform.iphonesimulator", "runtimeIdentifier": "i", "state": "Deleting", "version": "28.0"}
}`

func TestParseRuntimes(t *testing.T) {
	rts, err := parseRuntimes(runtimesJSON)
	if err != nil {
		t.Fatal(err)
	}
	var builds []string
	for _, r := range rts {
		builds = append(builds, r.Platform+" "+r.Build)
	}
	if !reflect.DeepEqual(builds, []string{"iOS 23E5", "iOS 24A434", "watchOS 24S118", "watchOS 21T575"}) {
		t.Errorf("ready simulator runtimes by platform, oldest first: %q", builds)
	}
	if _, err := parseRuntimes("not json"); err == nil {
		t.Error("bad JSON accepted")
	}
	if compareVersions("27.0", "26.10") <= 0 || compareVersions("26.10", "26.9") <= 0 || compareVersions("1.0", "1") != 0 {
		t.Error("compareVersions is not numeric")
	}
}

func TestGoldenNamesAndDigest(t *testing.T) {
	in := inputs{provision: []byte("p"), agent: []byte("a"), agentPub: "ssh-ed25519 K", xcodeBuild: "17A1",
		hostKey: "emu-vm-golden ssh-ed25519 H", macOS: guestOS{"27.2.1", "26B131"},
		runtimes: []runtimeImage{{ID: "ios", Build: "24A434"}},
		tools:    []policy.VMTool{{Name: "just", Version: "1.40.0", Kind: policy.VMToolArchive, URL: "https://x/just.tgz", SHA256: "aa", Bin: []string{"just"}}}}
	d := in.digest()
	if len(d) != 12 || d != in.digest() {
		t.Fatalf("digest %q is not 12 stable hex digits", d)
	}
	for _, change := range []func(*inputs){
		func(i *inputs) { i.provision = []byte("p2") },
		func(i *inputs) { i.agent = []byte("a2") },
		func(i *inputs) { i.agentPub = "ssh-ed25519 L" },
		func(i *inputs) { i.hostKey = "emu-vm-golden ssh-ed25519 OTHER" },
		func(i *inputs) { i.macOS.build = "26B132" },
		func(i *inputs) { i.macOS.version = "27.2.2" },
		func(i *inputs) { i.xcodeBuild = "17A2" },
		func(i *inputs) { i.runtimes = []runtimeImage{{ID: "ios", Build: "24A435"}} },
		func(i *inputs) {
			i.runtimes = append(slices.Clone(i.runtimes), runtimeImage{ID: "ios-18-6", Build: "22G86"})
		},
		func(i *inputs) { t := i.tools[0]; t.Version = "1.41.0"; i.tools = []policy.VMTool{t} },
		func(i *inputs) { t := i.tools[0]; t.SHA256 = "bb"; i.tools = []policy.VMTool{t} },
		func(i *inputs) { t := i.tools[0]; t.Check = []string{"version"}; i.tools = []policy.VMTool{t} },
		func(i *inputs) { t := i.tools[0]; t.Scripts = true; i.tools = []policy.VMTool{t} },
		func(i *inputs) { i.clisLock = []byte("lock2") },
		func(i *inputs) { i.clisPackage = []byte("package2") },
		func(i *inputs) { i.ompSettings = []byte("settings2") },
		func(i *inputs) { i.tools = nil },
	} {
		c := in
		change(&c)
		if c.digest() == d {
			t.Errorf("digest ignores a change: %+v", c)
		}
	}
	// The bash source build's patches are pins of the golden too.
	withBash := in
	withBash.tools = []policy.VMTool{bashTool()}
	before := withBash.digest()
	saved := gnuBash.patches
	gnuBash.patches = slices.Clone(saved)
	gnuBash.patches[0].sha256 = strings.Repeat("0", 64)
	after := withBash.digest()
	gnuBash.patches = saved
	if before == after {
		t.Error("digest ignores a change of a bash patch's sha256")
	}
	dir := t.TempDir()
	older := goldenName(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC), "aaaaaaaaaaaa")
	newer := goldenName(time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC), d)
	if newer != "golden-20261126-100000-"+d+".bundle" {
		t.Errorf("name %q", newer)
	}
	for _, n := range []string{newer, older, baseBundle, "golden-x.bundle", "provision-1.bundle"} {
		if err := os.Mkdir(filepath.Join(dir, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gs, err := images{dir: dir}.goldens()
	if err != nil || !reflect.DeepEqual(gs, []string{older, newer}) {
		t.Fatalf("goldens = %q, %v", gs, err)
	}
	if newest(gs) != newer || withDigest(gs, d) != newer || withDigest(gs, "bbbbbbbbbbbb") != "" || newest(nil) != "" {
		t.Errorf("newest %q, withDigest %q", newest(gs), withDigest(gs, d))
	}
}

// emu vm golden ls lists the goldens oldest first, marks the newest as the one sessions clone and a running one, and
// skips everything else in vm_dir.
func TestListGoldens(t *testing.T) {
	dir := t.TempDir()
	var out strings.Builder
	idle := func(string) (bool, error) { return false, nil }
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	if err := listGoldens(&out, images{dir: dir}, now, idle, gone); err != nil || !strings.HasPrefix(out.String(), "no golden image in "+dir) {
		t.Fatalf("empty vm_dir: %q, %v", out.String(), err)
	}
	older := goldenName(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC), "aaaaaaaaaaaa")
	newer := goldenName(time.Date(2026, 11, 28, 22, 33, 35, 0, time.UTC), "f84d9fa92855")
	for _, n := range []string{newer, older, baseBundle, "golden-x.bundle", "doctor-x.bundle"} {
		if err := os.Mkdir(filepath.Join(dir, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	running := func(b string) (bool, error) { return filepath.Base(b) == newer, nil }
	if err := os.WriteFile(images{dir: dir}.macosFile(newer), []byte("27.2.1 26B131\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := listGoldens(&out, images{dir: dir}, now, running, gone); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "GOLDEN ") {
		t.Fatalf("listing:\n%s", out.String())
	}
	for i, want := range [][]string{
		{older, "2026-11-26 09:00:00", "4d", "unknown", "aaaaaaaaaaaa", "older (the next provision deletes it)"},
		{newer, "2026-11-28 22:33:35", "1d", "27.2.1 26B131", "f84d9fa92855", "newest: sessions clone it, running"},
	} {
		for _, w := range want {
			if !strings.Contains(lines[i+1], w) {
				t.Errorf("line %d %q lacks %q", i+1, lines[i+1], w)
			}
		}
	}
	out.Reset()
	broken := func(string) (bool, error) { return false, errors.New("permission denied") }
	if err := listGoldens(&out, images{dir: dir}, now, broken, gone); err != nil || !strings.Contains(out.String(), "lock unreadable: permission denied") {
		t.Errorf("unreadable lock: %q, %v", out.String(), err)
	}
}

func TestParseSwVers(t *testing.T) {
	o, err := parseSwVers("ProductName:\t\tmacOS\nProductVersion:\t\t27.2.1\nBuildVersion:\t\t26B131\n")
	if err != nil || o != (guestOS{"27.2.1", "26B131"}) {
		t.Fatalf("parseSwVers = %v, %v", o, err)
	}
	if _, err := parseSwVers("ProductVersion: ; rm\n"); err == nil {
		t.Error("accepted output without a build")
	}
	if got := parseGuestOS([]byte("27.2.1 26B131\n")); got != o || parseGuestOS([]byte("x")).known() {
		t.Errorf("parseGuestOS = %v", got)
	}
}

// doctor warns about a golden older than 60 days and about a host newer than the guest, by the clock it is given.
func TestGoldenWarnings(t *testing.T) {
	g := goldenName(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), "aaaaaaaaaaaa")
	guest := guestOS{"27.2.1", "26B131"}
	day := func(n int) time.Time { return time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n) }
	if w := goldenWarnings(g, day(60), guest, "27.2.1"); len(w) != 0 {
		t.Errorf("60 days old, same macOS: %q", w)
	}
	if w := goldenWarnings(g, day(61), guest, "27.2.1"); len(w) != 1 || !strings.Contains(w[0], "61 days old") {
		t.Errorf("61 days old: %q", w)
	}
	if w := goldenWarnings(g, day(1), guest, "27.10"); len(w) != 1 || !strings.Contains(w[0], "host runs macOS 27.10") {
		t.Errorf("newer host: %q", w)
	}
	if w := goldenWarnings(g, day(1), guestOS{}, "27.10"); len(w) != 0 {
		t.Errorf("unknown guest: %q", w)
	}
	if got := goldenAge(g, day(61)); got != 61 {
		t.Errorf("age %d", got)
	}
}

func TestVMDirProblems(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	apfs := func(string) (fsInfo, error) { return fsInfo{typ: "apfs"}, nil }
	open := filepath.Join(dir, "open")
	if err := os.Mkdir(open, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, dir string
		fs        func(string) (fsInfo, error)
		want      string
	}{
		{"unset", "", apfs, "vm_dir is not set"},
		{"missing", filepath.Join(dir, "nope"), apfs, "no such file"},
		{"file", file, apfs, "not a directory"},
		{"hfs", dir, func(string) (fsInfo, error) { return fsInfo{typ: "hfs"}, nil }, "on hfs, not APFS"},
		{"statfs fails", dir, func(string) (fsInfo, error) { return fsInfo{}, errors.New("boom") }, "boom"},
		{"other owner", "/", apfs, "not you"},
		{"group-readable", open, apfs, "chmod 700"},
		{"ignores ownership", dir, func(string) (fsInfo, error) { return fsInfo{typ: "apfs", ignoresOwnership: true}, nil }, "ignores ownership"},
		{"ok", dir, apfs, ""},
	} {
		if tc.name == "other owner" && os.Getuid() == 0 {
			continue // / is the caller's
		}
		got := strings.Join(vmDirProblems(tc.dir, tc.fs), "; ")
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	if fi, err := statfsInfo(dir); err != nil || fi.typ == "" {
		t.Errorf("statfsInfo(%s) = %+v, %v", dir, fi, err)
	}
}

func TestRestrictBundle(t *testing.T) {
	b := filepath.Join(t.TempDir(), "x.bundle")
	if err := os.MkdirAll(filepath.Join(b, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := []string{filepath.Join(b, "Disk.img"), filepath.Join(b, "sub", "f")}
	for _, f := range files {
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := restrictBundle(b); err != nil {
		t.Fatal(err)
	}
	for _, p := range append(files, b, filepath.Join(b, "sub")) {
		want := fs.FileMode(0o600)
		if fi, _ := os.Stat(p); fi.IsDir() {
			want = 0o700
		}
		if fi, _ := os.Stat(p); fi.Mode().Perm() != want {
			t.Errorf("%s is %04o, want %04o", p, fi.Mode().Perm(), want)
		}
	}
}

func TestForeignEntries(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "mine"), "x")
	got, err := foreignEntries(dir)
	if err != nil || len(got) != 0 {
		t.Errorf("foreignEntries = %v, %v; want none", got, err)
	}
}

func TestLockHeld(t *testing.T) {
	b := t.TempDir()
	if held, err := lockHeld(b); held || err != nil {
		t.Fatalf("no lock file: %v, %v", held, err)
	}
	if _, err := os.Stat(filepath.Join(b, "lock")); err == nil {
		t.Fatal("lockHeld created the lock file")
	}
	f, err := os.Create(filepath.Join(b, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if held, err := lockHeld(b); held || err != nil {
		t.Fatalf("free lock: %v, %v", held, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if held, err := lockHeld(b); !held || err != nil {
		t.Errorf("held lock: %v, %v", held, err)
	}
}

func TestSizeFrom(t *testing.T) {
	m := func(s string) *sys.Mem {
		v, err := sys.ParseMem(s)
		if err != nil {
			t.Fatal(err)
		}
		return &v
	}
	if got, err := sizeFrom(m("16g"), "4"); err != nil || got != (vmSize{cpus: 4, memGB: 16}) {
		t.Errorf("16g/4 = %+v, %v", got, err)
	}
	if got, err := sizeFrom(m("12500m"), "2.5"); err != nil || got != (vmSize{cpus: 3, memGB: 13}) {
		t.Errorf("rounding up: %+v, %v", got, err)
	}
	for _, tc := range []struct {
		mem  *sys.Mem
		cpus string
	}{{nil, "4"}, {m("8g"), ""}, {m("8g"), "x"}, {m("256m"), "4"}, {m("3g"), "4"}} {
		if _, err := sizeFrom(tc.mem, tc.cpus); err == nil {
			t.Errorf("%v %q accepted", tc.mem, tc.cpus)
		}
	}
}

func TestTakeSlot(t *testing.T) {
	state := t.TempDir()
	a, err := macSlots.take(state, "golden provision")
	if err != nil {
		t.Fatal(err)
	}
	b, err := macSlots.take(state, "doctor")
	if err != nil {
		t.Fatal(err)
	}
	if a.n == b.n {
		t.Fatalf("both took slot %d", a.n)
	}
	_, err = macSlots.take(state, "third")
	if err == nil || !strings.Contains(err.Error(), "golden provision, pid") || !strings.Contains(err.Error(), "doctor, pid") {
		t.Errorf("third: %v; want a refusal naming both holders", err)
	}
	a.release()
	c, err := macSlots.take(state, "again")
	if err != nil || c.n != a.n {
		t.Errorf("after release: slot %d, %v", c.n, err)
	}
	b.release()
	c.release()
	if macSlots.mac(0) == macSlots.mac(1) || normMAC(macSlots.mac(1)) != macSlots.mac(1) {
		t.Errorf("slot MACs %s %s", macSlots.mac(0), macSlots.mac(1))
	}
}

// call is one program a fakeRunner was asked to run, with what it read on stdin.
type call struct {
	name  string
	args  []string
	stdin string
}

// remote is an ssh call's guest command line, user the account it logs in as.
func (c call) remote() string { return c.args[len(c.args)-1] }
func (c call) user() string   { return c.args[slices.Index(c.args, "-l")+1] }

type fakeRunner struct {
	mu    sync.Mutex
	calls []call
	reply func(call) (string, error)
}

func (f *fakeRunner) run(_ context.Context, name string, args []string, c cmdIO) error {
	cl := call{name: name, args: args}
	if c.stdin != nil {
		b, err := io.ReadAll(c.stdin)
		if err != nil {
			return err
		}
		cl.stdin = string(b)
	}
	f.mu.Lock()
	f.calls = append(f.calls, cl)
	f.mu.Unlock()
	out, err := f.reply(cl)
	if c.stdout != nil {
		_, _ = io.WriteString(c.stdout, out)
	}
	return err
}

func (f *fakeRunner) ssh() []call {
	var out []call
	for _, c := range f.calls {
		if c.name == sshPath {
			out = append(out, c)
		}
	}
	return out
}

const udid = "0123ABCD-0123-4567-89AB-0123456789AB"

func TestProvisionSteps(t *testing.T) {
	dir := t.TempDir()
	dmg26, dmg27, tgz := filepath.Join(dir, "rt26.dmg"), filepath.Join(dir, "rt27.dmg"), filepath.Join(dir, "just.tgz")
	// simctl lists a watchOS runtime the system mounted from a MobileAsset by its AssetData directory.
	watchAsset := filepath.Join(dir, "watch.asset", "AssetData")
	if err := os.MkdirAll(filepath.Join(watchAsset, "Restore"), 0o700); err != nil {
		t.Fatal(err)
	}
	dmgW := filepath.Join(watchAsset, "Restore", "141-1.dmg")
	for f, s := range map[string]string{dmg26: "DMG26", dmg27: "DMG27", dmgW: "DMGW", tgz: "JUST"} {
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	just := policy.VMTool{Name: "just", Version: "1.40.0", Kind: policy.VMToolArchive, URL: "https://github.com/casey/just/just.tar.gz",
		SHA256: strings.Repeat("a", 64), Bin: []string{"just-1.40.0/just"}, Check: []string{"--version"}}
	graph := policy.VMTool{Name: "@colbymchenry/codegraph", Version: "0.7.1", Kind: policy.VMToolNPM, Bin: []string{"codegraph"}}
	semgrep := policy.VMTool{Name: "semgrep", Version: "1.100.0", Kind: policy.VMToolPip, Bin: []string{"semgrep"}, Scripts: true}
	bashFiles := []string{filepath.Join(dir, "tools", "tarball"), filepath.Join(dir, "tools", "patch1")}
	in := inputs{admin: "admin", agentPub: "ssh-ed25519 AGENTKEY", xcode: "/Applications/Xcode.app", xcodeBuild: "17A1",
		runtimes: []runtimeImage{
			{ID: "com.apple.CoreSimulator.SimRuntime.iOS-26-4", Build: "23E5", Version: "26.4", Path: dmg26, Platform: "iOS"},
			{ID: "com.apple.CoreSimulator.SimRuntime.iOS-27-0", Build: "24A434", Version: "27.0", Path: dmg27, Platform: "iOS"},
			{ID: "com.apple.CoreSimulator.SimRuntime.watchOS-27-2", Build: "24S118", Version: "27.2", Path: watchAsset, Platform: "watchOS"},
		},
		tools: slices.Concat([]policy.VMTool{bashTool(), just, graph, semgrep}, agentCLIs), files: map[string][]string{"just": {tgz}, "bash": bashFiles},
		provision: []byte("PROVISION"), agent: []byte("AGENT"), clisPackage: []byte("PACKAGE"), clisLock: []byte("LOCK"),
		ompSettings: []byte("OMP"), cargoConfig: []byte("CARGO"), registryAttributes: []byte("ATTRS")}
	reg := envArgs(provisionRegistry())
	type want struct {
		user, remote, stdin string
	}
	setup := []want{
		{"admin", installProvision, "PROVISION"},
		{"admin", asRoot("admin-home", "admin"), ""},
		{"admin", asRoot("network"), ""},
		{"admin", asRoot("signing"), ""},
		{"admin", asRoot("zshenv"), ""},
		{"admin", asRoot("gemini-settings"), ""},
		{"admin", asRoot("omp-settings"), "OMP"},
		{"admin", asRoot("cargo-config"), "CARGO"},
		{"admin", asRoot("registry-attributes"), "ATTRS"},
		{"admin", asRoot("agent-user", "admin", "ssh-ed25519 AGENTKEY"), ""},
		{"admin", asRoot("sshd-config", "admin"), ""},
		{"admin", asRoot("agent-login"), ""},
		{"admin", asRoot("agent-caches"), ""},
		{"admin", asRoot("guest-pf"), ""},
		{"admin", asAdmin("xcode-build"), ""},
	}
	tail := []want{
		{"agent", agentVerb("simulator", "com.apple.CoreSimulator.SimRuntime.iOS-27-0"), "AGENT"},
		{"admin", asRoot("record-simulator", udid), ""},
		{"agent", agentVerb("watch", "com.apple.CoreSimulator.SimRuntime.watchOS-27-2"), "AGENT"},
		{"admin", toolInstall(bashTool(), nil), "SRC"},
		{"admin", asRoot("tool-archive", "just", "1.40.0", strings.Repeat("a", 64), "tar", "just-1.40.0/just"), "JUST"},
		{"admin", asRoot("tool-npm", slices.Concat(reg, []string{"@colbymchenry/codegraph", "0.7.1", "codegraph"})...), ""},
		{"admin", asRoot("tool-pip", slices.Concat(reg, []string{"semgrep", "1.100.0", "--scripts", "semgrep"})...), ""},
		{"admin", asRoot("agent-clis", slices.Concat(reg, []string{"--scripts", "@anthropic-ai/claude-code", "claude", "codex", "gemini",
			"node_modules/@oven/bun-darwin-aarch64/bin/bun", "omp"})...), "package.json=PACKAGE package-lock.json=LOCK"},
		{"admin", asRoot("record-manifest"), in.manifest()},
		{"admin", asRoot("admin-lock", "admin"), ""},
		{"agent", agentVerb("check", "/Users/admin"), "AGENT"},
	}
	listRuntimes := want{"admin", remoteCommand("/usr/bin/xcrun", "simctl", "runtime", "list", "-j"), ""}
	for _, tc := range []struct {
		name, guestXcode, guestRuntimes string
		want                            []want
	}{
		{"fresh guest", "", "{}", slices.Concat(setup, []want{
			{"admin", asRoot("xcode-install"), "TAR"},
			{"admin", asRoot("xcode-setup"), ""},
			listRuntimes,
			{"admin", asAdmin("runtime-add"), "DMG26"},
			listRuntimes,
			{"admin", asAdmin("runtime-add"), "DMG27"},
			listRuntimes,
			{"admin", asAdmin("runtime-add"), "DMGW"},
		}, tail)},
		{"rerun on a provisioned clone", "17A1\n", runtimesJSON, slices.Concat(setup, []want{
			{"admin", asRoot("xcode-setup"), ""},
			listRuntimes,
			listRuntimes,
			listRuntimes,
		}, tail)},
	} {
		f := &fakeRunner{reply: func(c call) (string, error) {
			switch {
			case c.name == "/usr/bin/tar" && slices.Contains(c.args, "--no-mac-metadata"):
				if !reflect.DeepEqual(c.args, sourceStream(bashFiles)) {
					t.Errorf("source tar %q", c.args)
				}
				return "SRC", nil
			case c.name == "/usr/bin/tar":
				if !reflect.DeepEqual(c.args, []string{"-C", "/Applications/Xcode.app", "-cf", "-", "."}) {
					t.Errorf("tar %q", c.args)
				}
				return "TAR", nil
			case strings.Contains(c.remote(), " tool-npm "), strings.Contains(c.remote(), " tool-pip "):
				return "b@2\na@1\n", nil
			case strings.HasSuffix(c.remote(), "xcode-build"):
				return tc.guestXcode, nil
			case strings.Contains(c.remote(), "runtime list"):
				return tc.guestRuntimes, nil
			case strings.Contains(c.remote(), " simulator "), strings.Contains(c.remote(), " watch "):
				return "creating\n" + udid + "\n", nil
			}
			return "", nil
		}}
		g := guest{r: f, host: "192.168.64.9", known: "/k"}
		p := provisioner{g: g, admin: login{"admin", "/k/admin"}, agent: login{"agent", "/k/agent"}, in: in, trees: map[string]string{},
			registry: provisionRegistry()}
		if err := p.run(context.Background()); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var got []want
		for _, c := range f.ssh() {
			if c.args[slices.Index(c.args, "-i")+1] != "/k/"+c.user() {
				t.Errorf("%s: %s logs in with %q", tc.name, c.user(), c.args)
			}
			if strings.Contains(c.remote(), " agent-clis ") {
				c.stdin = tarMembers(t, c.stdin)
			}
			got = append(got, want{c.user(), c.remote(), c.stdin})
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
		if want := map[string]string{"@colbymchenry/codegraph": "b@2\na@1\n", "semgrep": "b@2\na@1\n"}; !reflect.DeepEqual(p.trees, want) {
			t.Errorf("%s: trees %q, want %q", tc.name, p.trees, want)
		}
	}
}

// tarMembers is a tar stream's members as "NAME=CONTENT", space-separated.
func tarMembers(t *testing.T, stream string) string {
	t.Helper()
	tr := tar.NewReader(strings.NewReader(stream))
	var out []string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return strings.Join(out, " ")
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, h.Name+"="+string(b))
	}
}

// goldenEnv is a golden command's env over the rig's fakes, with a base image in vm_dir.
func goldenEnv(r *rig) *env {
	writeFile(r.t, filepath.Join(r.vmDir, baseBundle, "Disk.img"), "")
	writeFile(r.t, filepath.Join(r.c.Root, guestDir, agentScript), "AGENT")
	return &env{c: r.c, fx: r.d.fx, img: images{dir: r.vmDir}, keys: keys{dir: filepath.Join(r.c.ConfigDir, "vm")},
		size: vmSize{cpus: 4, memGB: 8}, exe: r.d.exe(), pfHelper: r.helper}
}

// confined checks that the vm-pf rules were loaded after emu-vm started and before the first ssh to the guest, and
// unloaded only once emu-vm had stopped: for the whole time the guest could reach anything.
func confined(t *testing.T, what string, events []string) {
	t.Helper()
	start, up, down := slices.Index(events, "start emu-vm run"), slices.Index(events, "vm-pf up"), slices.Index(events, "vm-pf down")
	firstSSH := slices.IndexFunc(events, func(e string) bool { return strings.HasPrefix(e, "ssh ") })
	lastStop := -1
	for i, e := range events {
		if strings.HasPrefix(e, "signal emu-vm") {
			lastStop = i
		}
	}
	if start < 0 || up < start || firstSSH < up || lastStop < firstSSH || down < lastStop || down != len(events)-1 {
		t.Errorf("%s: events %q; want emu-vm started, vm-pf up, the ssh steps, emu-vm stopped, vm-pf down", what, events)
	}
}

// The provisioning guest runs under the vm-pf rules a session loads, so the proxy tunnel is its only way out (#201),
// and they are unloaded with a session's slot accounting even when provisioning fails.
func TestProvisionRunsUnderVMPF(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	s, err := macSlots.take(r.c.HostStateDir, "golden provision")
	if err != nil {
		t.Fatal(err)
	}
	defer s.release()
	in := inputs{admin: "admin", xcode: "/Applications/Xcode.app", xcodeBuild: "17A1", macOS: guestOS{"27.2.1", "26B131"}}
	_, err = e.bootAndProvision(context.Background(), s, e.img.scratch("provision"), &in, provisionForwards{})
	if err == nil || !strings.Contains(err.Error(), "printed no UDID") {
		t.Fatalf("err %v; want the fake guest's missing simulator", err)
	}
	confined(t, "provision", r.log())

	r = newRig(t)
	r.pfRC["up"] = 1
	e = goldenEnv(r)
	s2, err := macSlots.take(r.c.HostStateDir, "golden provision")
	if err != nil {
		t.Fatal(err)
	}
	defer s2.release()
	if _, err := e.bootAndProvision(context.Background(), s2, e.img.scratch("provision"), &in, provisionForwards{}); err == nil || !strings.Contains(err.Error(), "up exited 1") {
		t.Fatalf("err %v; want vm-pf up's failure", err)
	}
	if got := r.log(); slices.ContainsFunc(got, func(e string) bool { return strings.HasPrefix(e, "ssh ") }) || got[len(got)-1] != "vm-pf down" {
		t.Errorf("events %q; want no ssh after a failed vm-pf up, and the rules unloaded", got)
	}
}

// The guest's pf filter passes inbound packets only on a connection it saw open, so a tunnel opened before the filter
// is loaded is dropped and the package installs find nothing listening. The tunnel opens after that step, once, and
// forwards the guest's proxy port to the dev listener and its registry proxy port to the registry proxy.
func TestProvisionOpensTheTunnelAfterTheGuestFilter(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	s, err := macSlots.take(r.c.HostStateDir, "golden provision")
	if err != nil {
		t.Fatal(err)
	}
	defer s.release()
	in := inputs{admin: "admin", xcode: "/Applications/Xcode.app", xcodeBuild: "17A1", macOS: guestOS{"27.2.1", "26B131"}}
	_, _ = e.bootAndProvision(context.Background(), s, e.img.scratch("provision"), &in, testForwards)
	events := r.log()
	filter := slices.IndexFunc(events, func(e string) bool { return strings.HasPrefix(e, "ssh ") && strings.Contains(e, "guest-pf") })
	tunnel := slices.Index(events, "start ssh tunnel")
	if filter < 0 || tunnel < filter || strings.Count(strings.Join(events, "\n"), "start ssh tunnel") != 1 {
		t.Errorf("events %q; want one tunnel, started after the guest-pf step", events)
	}
	args := tunnelArgs(r)
	forwards := func(f string) bool { i := slices.Index(args, f); return i > 0 && args[i-1] == "-R" }
	if !forwards(testForwards.proxy) || !forwards(testForwards.registry) || strings.Count(strings.Join(args, " "), "-R ") != 2 {
		t.Errorf("tunnel %q; want the guest's 3128 to the dev listener's relay socket and its 3131 to the registry proxy's, nothing else", args)
	}
}

// testForwards are a provisioning tunnel's forwards to the relay's sockets of slot 0's dev listener and the registry
// proxy, as packageForwards makes them.
var testForwards = provisionForwards{proxy: guestPort + ":/s/proxyvm/l-3149.sock", registry: guestGoProxy + ":/s/proxyvm/l-3150.sock"}

// The tunnel step fails on its own, with the cause, when the forwards are not up: before the first install can fail
// obscurely. A tunnel whose ssh exited, or whose guest port never listens, is ended and fails the provisioning.
func TestProvisionTunnelMustComeUp(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(*rig)
		want string
	}{
		"ssh exits":     {func(r *rig) { r.tunnelDies = true }, "ssh exited (status 255)"},
		"port not open": {func(r *rig) { r.tunnelPortsDown = true }, "forwards did not come up in 10 tries: the guest's 127.0.0.1:3131 accepts no connection"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			tc.set(r)
			e := goldenEnv(r)
			s, err := macSlots.take(r.c.HostStateDir, "golden provision")
			if err != nil {
				t.Fatal(err)
			}
			defer s.release()
			in := inputs{admin: "admin", xcode: "/Applications/Xcode.app", xcodeBuild: "17A1", macOS: guestOS{"27.2.1", "26B131"}}
			_, err = e.bootAndProvision(context.Background(), s, e.img.scratch("provision"), &in, testForwards)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v; want %q", err, tc.want)
			}
			if got := r.log(); slices.ContainsFunc(got, func(e string) bool { return strings.Contains(e, "ssh ? ") && strings.Contains(e, "npm") }) {
				t.Errorf("events %q; want no install after a failed tunnel", got)
			}
			confined(t, "provision", r.log())
		})
	}
}

// With the forwards up, the step probes both guest ports once over the admin's login and goes on.
func TestProvisionTunnelProbesBothPorts(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	s, err := macSlots.take(r.c.HostStateDir, "golden provision")
	if err != nil {
		t.Fatal(err)
	}
	defer s.release()
	in := inputs{admin: "admin", xcode: "/Applications/Xcode.app", xcodeBuild: "17A1", macOS: guestOS{"27.2.1", "26B131"}}
	_, _ = e.bootAndProvision(context.Background(), s, e.img.scratch("provision"), &in, testForwards)
	events := r.log()
	if n := strings.Count(strings.Join(events, "\n"), "ssh tunnel check"); n != 1 {
		t.Fatalf("events %q; want one tunnel check", events)
	}
	if i, j := slices.Index(events, "start ssh tunnel"), slices.Index(events, "ssh tunnel check"); j < i || r.users["tunnel check"] != "admin" {
		t.Errorf("events %q, user %q; want the check after the tunnel starts, as admin", events, r.users["tunnel check"])
	}
	if !strings.Contains(strings.Join(r.remotes, "\n"), "emu 3128 3131") {
		t.Errorf("remotes %q; want both guest ports probed", r.remotes)
	}
}

// tunnelArgs is the argument list of the last tunnel the rig started.
func tunnelArgs(r *rig) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.starts) - 1; i >= 0; i-- {
		if s := r.starts[i]; s.name == sshPath && slices.Contains(s.args, "-N") {
			return s.args
		}
	}
	return nil
}

// provisionWith runs bootAndProvision on a fresh rig whose guest answers every step, with tools (their downloads in
// files) and ports, and returns the rig.
func provisionWith(t *testing.T, tools []policy.VMTool, files map[string][]string, ports provisionForwards) *rig {
	t.Helper()
	r := newRig(t)
	e := goldenEnv(r)
	s, err := macSlots.take(r.c.HostStateDir, "golden provision")
	if err != nil {
		t.Fatal(err)
	}
	defer s.release()
	r.labels[agentVerb("simulator", "")] = "simulator"
	r.labels[asRoot("record-manifest")] = "manifest"
	r.replies = map[string]string{"simulator": udid + "\n"}
	in := inputs{admin: "admin", xcode: "/Applications/Xcode.app", xcodeBuild: "17A1", macOS: guestOS{"27.2.1", "26B131"},
		tools: tools, files: files}
	_, _ = e.bootAndProvision(context.Background(), s, e.img.scratch("provision"), &in, ports)
	return r
}

// The npm and pip installs and the agent CLIs' get a dev session's registry settings at the guest's end of the
// tunnel's forward to the registry proxy. What reaches the guest, the manifest among it, is the same whichever host
// socket the registry proxy has, and names none.
func TestProvisionInstallsThroughTheRegistryProxy(t *testing.T) {
	graph := policy.VMTool{Name: "@colbymchenry/codegraph", Version: "1.6.5", Kind: policy.VMToolNPM, Bin: []string{"codegraph"}}
	semgrep := policy.VMTool{Name: "semgrep", Version: "1.136.0", Kind: policy.VMToolPip, Bin: []string{"semgrep"}}
	tools := slices.Concat([]policy.VMTool{graph, semgrep}, agentCLIs)
	installs := func(r *rig) []string {
		var out []string
		for _, c := range r.remotes {
			if strings.Contains(c, " tool-npm ") || strings.Contains(c, " tool-pip ") || strings.Contains(c, " agent-clis ") {
				out = append(out, c)
			}
		}
		return out
	}
	a := provisionWith(t, tools, nil, testForwards)
	b := provisionWith(t, tools, nil, provisionForwards{proxy: guestPort + ":/o/proxyvm/l-3149.sock", registry: guestGoProxy + ":/o/proxyvm/l-3150.sock"})
	got := installs(a)
	if len(got) != 3 {
		t.Fatalf("installs %q; want tool-npm, tool-pip and agent-clis", got)
	}
	for _, c := range got {
		for _, s := range []string{"--env npm_config_registry=http://127.0.0.1:3131/npm/", "--env PIP_INDEX_URL=http://127.0.0.1:3131/pypi/simple/",
			"--env PIP_TRUSTED_HOST=127.0.0.1:3131"} {
			if !strings.Contains(c, s) {
				t.Errorf("%s\nlacks %s", c, s)
			}
		}
		if strings.Contains(c, "l-3150.sock") {
			t.Errorf("%s names the registry proxy's host socket", c)
		}
	}
	if !slices.Equal(got, installs(b)) {
		t.Errorf("the installs depend on the host socket:\n%q\n%q", got, installs(b))
	}
	if m := a.stdins["manifest"]; m == "" || m != b.stdins["manifest"] || strings.Contains(m, "127.0.0.1") {
		t.Errorf("manifest %q and %q; want one, the same for both, naming no proxy", m, b.stdins["manifest"])
	}
}

// provision.sh agent-caches puts Xcode's DerivedData and SwiftPM's shared cache at names home.tar carries, which
// ~/Library is not: they are the ones emu keeps and cleans for a Swift repo (#465).
func TestAgentCachesLeaveTheLibrary(t *testing.T) {
	home := t.TempDir()
	// An earlier run's, or SwiftPM's own, directory gives way to the link.
	writeFile(t, filepath.Join(home, "Library", "Caches", "org.swift.swiftpm", "old"), "x")
	log := filepath.Join(t.TempDir(), "defaults")
	script := "set -euo pipefail\nAGENT=agent\nroot() { :; }\nhome_of() { echo " + home + "; }\n" +
		"sudo() { shift 3; if [ \"$1\" = defaults ]; then shift; printf '%s\\n' \"$@\" >" + log + "; else \"$@\"; fi; }\n" +
		guestFuncs(t, provisionScript, "agent_caches") + "\nagent_caches\nagent_caches\n"
	if out, err := exec.Command("/bin/bash", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("agent-caches: %v\n%s", err, out)
	}
	kept := repo.LangSwift.Policy().Home
	derived, spm := filepath.Join(home, "DerivedData"), filepath.Join(home, ".cache", "swiftpm")
	for _, d := range []string{derived, spm} {
		rel, _ := filepath.Rel(home, d)
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() || !slices.Contains(kept, filepath.ToSlash(rel)) {
			t.Errorf("%s: %v; want a directory among Swift's HOME caches %q", rel, err, kept)
		}
	}
	got, err := os.Readlink(filepath.Join(home, "Library", "Caches", "org.swift.swiftpm"))
	if err != nil || got != spm {
		t.Errorf("SwiftPM's cache is %q, %v; want a link to %s", got, err, spm)
	}
	want := "write\ncom.apple.dt.Xcode\nIDECustomDerivedDataLocation\n-string\n" + derived + "\n"
	if b, err := os.ReadFile(log); err != nil || string(b) != want {
		t.Errorf("defaults %q, %v; want %q", b, err, want)
	}
}

// emu vm doctor's throwaway clone runs under the vm-pf rules too.
func TestDoctorCloneRunsUnderVMPF(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	_ = e.bootCheck(context.Background(), filepath.Join(r.vmDir, testGolden), "admin")
	confined(t, "doctor", r.log())
}

// The Setup Assistant boot and the doctor's throwaway clone run under the same free-space floor as a session's VM: a
// full disk stops them instead of filling the volume.
func TestFirstBootAndDoctorCloneHaveAFloor(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // each boot ends at its first wait; only the emu-vm flags matter
	s, err := macSlots.take(r.c.HostStateDir, "golden create")
	if err != nil {
		t.Fatal(err)
	}
	defer s.release()
	writeFile(t, filepath.Join(r.c.Root, guestDir, adminSetup), "SETUP")
	writeFile(t, e.keys.admin()+".pub", "PUB")
	_ = e.firstBoot(ctx, s, "")
	_ = e.bootCheck(ctx, filepath.Join(r.vmDir, testGolden), "admin")
	if len(r.starts) != 2 {
		t.Fatalf("%d emu-vm runs, want the first boot and the doctor clone", len(r.starts))
	}
	for i, vm := range r.starts {
		if j := slices.Index(vm.args, "--min-free"); j < 0 || vm.args[j+1] != strconv.FormatInt(int64(sys.DefaultMinFree), 10) {
			t.Errorf("emu-vm run %d %q; want --min-free %d", i, vm.args, sys.DefaultMinFree)
		}
	}
}

// Provisioning refuses to start without vm-pf installed: its guest would have the NAT's open egress.
func TestProvisionNeedsVMPF(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	for _, f := range []string{e.keys.known(), e.keys.admin()} {
		writeFile(t, f, "")
	}
	e.pfHelper = filepath.Join(t.TempDir(), "vm-pf")
	if _, err := e.provisionPreflight(context.Background()); err == nil || !strings.Contains(err.Error(), "emu vm install") {
		t.Errorf("err %v; want vm-pf missing", err)
	}
}

// A changed resolved tree is shown line by line against the previous golden's; trees round-trip through the sidecar.
func TestTreeDiff(t *testing.T) {
	prev := parseTrees(formatTrees(map[string]string{"cg": "lib/a:a@1\nlib/b:b@1\n", "old": "x==1\n", "same": "s==1\n"}))
	if !slices.Equal(prev["cg"], []string{"lib/a:a@1", "lib/b:b@1"}) || !slices.Equal(prev["old"], []string{"x==1"}) {
		t.Fatalf("parsed %q", prev)
	}
	got := treeDiff(prev, map[string]string{"cg": "lib/b:b@2\nlib/a:a@1\n", "new": "n==1\n", "same": "s==1\n"})
	want := []string{"cg: - lib/b:b@1", "cg: + lib/b:b@2", "new: new in the tool set", "new: + n==1", "old: no longer in the tool set"}
	if !slices.Equal(got, want) {
		t.Errorf("diff %q\nwant %q", got, want)
	}
	if d := treeDiff(prev, map[string]string{"cg": "lib/b:b@1\nlib/a:a@1", "old": "x==1", "same": "s==1"}); len(d) != 0 {
		t.Errorf("an unchanged set: %q", d)
	}
}

// golden provision prints the differences before it publishes, against the newest golden's sidecar.
func TestShowTreesPrintsTheDifferences(t *testing.T) {
	dir := t.TempDir()
	e := &env{img: images{dir: dir}}
	old := "golden-20261101-000000-aaaaaaaaaaaa.bundle"
	if err := os.WriteFile(e.img.treesFile(old), []byte(formatTrees(map[string]string{"cg": "lib/b:b@1\n"})), 0o600); err != nil {
		t.Fatal(err)
	}
	out := captureStderr(t, func() { e.showTrees(old, map[string]string{"cg": "lib/b:b@2\n"}) })
	for _, w := range []string{"differ from " + old, "cg: - lib/b:b@1", "cg: + lib/b:b@2"} {
		if !strings.Contains(out, w) {
			t.Errorf("output %q lacks %q", out, w)
		}
	}
}

// captureStderr returns what fn writes to os.Stderr.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { os.Stderr = old }()
	fn()
	_ = w.Close()
	return <-done
}

func TestProvisionStopsAtTheFirstFailure(t *testing.T) {
	f := &fakeRunner{reply: func(c call) (string, error) {
		if strings.Contains(c.remote(), " network") {
			return "", errors.New("exit status 1")
		}
		return "", nil
	}}
	p := provisioner{g: guest{r: f, host: "h", known: "/k"}, admin: login{"admin", "/k/a"}, agent: login{"agent", "/k/g"},
		in: inputs{admin: "admin"}}
	err := p.run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "search domain, DNS servers and web proxies") {
		t.Fatalf("err %v; want the failed step named", err)
	}
	if n := len(f.ssh()); n != 3 {
		t.Errorf("%d ssh calls; want 3 (install, admin-home, network)", n)
	}
}

func TestSimulatorRefusesAMissingUDID(t *testing.T) {
	f := &fakeRunner{reply: func(call) (string, error) { return "no device\n", nil }}
	p := provisioner{g: guest{r: f, host: "h", known: "/k"}, admin: login{"admin", "/k/a"}, agent: login{"agent", "/k/g"},
		in: inputs{runtimes: []runtimeImage{{ID: "ios"}}}}
	if err := p.simulator(context.Background()); err == nil || !strings.Contains(err.Error(), "no UDID") {
		t.Errorf("err %v", err)
	}
	if n := len(f.calls); n != 1 {
		t.Errorf("%d calls; nothing may be recorded without a UDID", n)
	}
}

func TestWatchRefusesAMissingUDID(t *testing.T) {
	f := &fakeRunner{reply: func(call) (string, error) { return "no device\n", nil }}
	p := provisioner{g: guest{r: f, host: "h", known: "/k"}, admin: login{"admin", "/k/a"}, agent: login{"agent", "/k/g"},
		in: inputs{runtimes: []runtimeImage{{ID: "w", Platform: "watchOS"}}}}
	if err := p.watch(context.Background()); err == nil || !strings.Contains(err.Error(), "no UDID") {
		t.Errorf("err %v", err)
	}
}

// Without a watchOS runtime the golden has no watch device step, so an iOS-only policy provisions as before.
func TestProvisionHasNoWatchStepWithoutAWatchRuntime(t *testing.T) {
	f := &fakeRunner{reply: func(c call) (string, error) {
		if strings.Contains(c.remote(), " simulator ") {
			return udid + "\n", nil
		}
		return "", nil
	}}
	p := provisioner{g: guest{r: f, host: "h", known: "/k"}, admin: login{"admin", "/k/a"}, agent: login{"agent", "/k/g"},
		in: inputs{xcodeBuild: "17A1", runtimes: []runtimeImage{{ID: "ios", Build: "1", Platform: "iOS"}}, agent: []byte("AGENT")}}
	_ = p.run(context.Background())
	for _, c := range f.ssh() {
		if strings.Contains(c.remote(), " watch ") {
			t.Errorf("watch step ran: %q", c.remote())
		}
	}
}

// The guest scripts are Bash 3.2 for the guest's /bin/bash; this only checks they parse.
func TestGuestScriptsParse(t *testing.T) {
	for _, s := range []string{adminSetup, provisionScript, agentScript} {
		p := filepath.Join("..", "..", "..", guestDir, s)
		if out, err := exec.Command("/bin/bash", "-n", p).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", p, err, out)
		}
	}
}

// The first boot's share holds every file admin-setup.sh reads beside itself, under the name it reads it by.
func TestSetupShareHoldsWhatAdminSetupReads(t *testing.T) {
	root, share := filepath.Join("..", "..", ".."), t.TempDir()
	k := keys{dir: t.TempDir()}
	if err := os.WriteFile(k.admin()+".pub", []byte("ssh-ed25519 AAAA emu-vm-admin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := &env{c: &config.Config{Root: root}, keys: k}
	if err := e.fillSetupShare(share, ""); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(root, guestDir, adminSetup))
	if err != nil {
		t.Fatal(err)
	}
	reads := regexp.MustCompile(`head -n 1 "\$dir/([^"]+)"`).FindAllStringSubmatch(string(script), -1)
	if len(reads) == 0 {
		t.Fatal("admin-setup.sh reads no file beside itself; this test no longer checks anything")
	}
	for _, m := range reads {
		if _, err := os.Stat(filepath.Join(share, m[1])); err != nil {
			t.Errorf("admin-setup.sh reads %s, which the share lacks: %v", m[1], err)
		}
	}
}

// simctl lists a runtime the system mounted from a MobileAsset by its AssetData directory; provisioning streams the
// one disk image under Restore/, not the directory (the guest refuses the directory).
func TestRuntimeDiskImage(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "043-1.dmg")
	asset := filepath.Join(dir, "x.asset", "AssetData")
	for _, p := range []string{file, filepath.Join(asset, "Restore", "141-2.dmg"), filepath.Join(asset, "Restore", "Firmware", "141-2.dmg.root_hash")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for in, want := range map[string]string{file: file, asset: filepath.Join(asset, "Restore", "141-2.dmg")} {
		if got, err := runtimeDiskImage(in); err != nil || got != want {
			t.Errorf("runtimeDiskImage(%s) = %q, %v; want %q", in, got, err, want)
		}
	}
	if err := os.WriteFile(filepath.Join(asset, "Restore", "141-3.dmg"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runtimeDiskImage(asset); err == nil || !strings.Contains(err.Error(), "found 2") {
		t.Errorf("two images: err %v", err)
	}
}

// agent.sh simulator creates agent-iphone as the newest numbered iPhone the runtime accepts, whatever order simctl
// lists the types in: Xcode 27 lists iPhone 7 last, which iOS 27.2 refuses ("Incompatible device").
func TestAgentSimulatorPicksTheNewestAcceptedIPhone(t *testing.T) {
	bin := t.TempDir()
	created := filepath.Join(bin, "created")
	fake := `#!/bin/sh
case "$2 $3" in
  "list devices") echo "== Devices ==" ;;
  "list devicetypes") printf '%s\n' "iPhone 17 Pro (com.apple.CoreSimulator.SimDeviceType.iPhone-17-Pro)" \
    "iPhone 17 (com.apple.CoreSimulator.SimDeviceType.iPhone-17)" "iPhone 18 (com.apple.CoreSimulator.SimDeviceType.iPhone-18)" \
    "iPhone 8 (com.apple.CoreSimulator.SimDeviceType.iPhone-8)" "iPhone 7 (com.apple.CoreSimulator.SimDeviceType.iPhone-7)" ;;
  "create agent-iphone")
    case "$4" in *iPhone-17) echo "$4 $5" >"` + created + `"; echo 11111111-2222-3333-4444-555555555555 ;;
      *) echo "Incompatible device" >&2; exit 147 ;; esac ;;
  *) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "xcrun"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/bash", filepath.Join("..", "..", "..", guestDir, agentScript), "simulator", "rt-27-2")
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("simulator: %q, %v", out, err)
	}
	if got, _ := os.ReadFile(created); strings.TrimSpace(string(got)) != "com.apple.CoreSimulator.SimDeviceType.iPhone-17 rt-27-2" {
		t.Errorf("created %q; want iPhone 17 on rt-27-2 (iPhone 18 refused, iPhone 7 never tried first)", got)
	}
}

// provision.sh's publish puts a wrapper, not a symlink, in /usr/local/bin: the tool starts from its real path, so one
// that finds its resources beside its own path (XcodeGen's SettingPresets) finds them, and arguments pass through.
func TestPublishWrapsCommandsByRealPath(t *testing.T) {
	funcs := guestFuncs(t, provisionScript, "fail", "write", "publish")
	dir := t.TempDir()
	bin, dest := filepath.Join(dir, "bin"), filepath.Join(dir, "tools", "xg-2.46.0")
	for _, d := range []string{bin, filepath.Join(dest, "xg", "bin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tool := filepath.Join(dest, "xg", "bin", "xg")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho \"$0\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// An earlier golden's symlink is replaced, not followed.
	if err := os.Symlink(tool, filepath.Join(bin, "xg")); err != nil {
		t.Fatal(err)
	}
	script := "chown() { :; }\nBIN=" + bin + "\n" + funcs + "\npublish " + dest + " xg/bin/xg\n"
	if out, err := exec.Command("/bin/bash", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("publish: %v\n%s", err, out)
	}
	fi, err := os.Lstat(filepath.Join(bin, "xg"))
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o755 {
		t.Fatalf("%s/xg: %v, %v; want a regular file, mode 755", bin, fi, err)
	}
	out, err := exec.Command(filepath.Join(bin, "xg"), "generate", "a b").Output()
	if err != nil || string(out) != tool+" generate a b\n" {
		t.Errorf("the wrapper ran %q, %v; want the tool by its real path with the arguments", out, err)
	}
	if got, _ := os.ReadFile(tool); !strings.Contains(string(got), `echo "$0"`) {
		t.Errorf("the tool itself was overwritten through the old symlink: %q", got)
	}
}

// guestFuncs is the source of the named shell functions of the guest script, to run them on the host.
func guestFuncs(t *testing.T, script string, names ...string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("..", "..", "..", guestDir, script))
	if err != nil {
		t.Fatal(err)
	}
	var funcs []string
	for _, name := range names {
		// A one-line function first: the multi-line form would run on to the next function's closing brace.
		f := regexp.MustCompile(`(?m)^` + name + `\(\) \{[^\n]*\}$|(?ms)^` + name + `\(\) \{.*?^\}$`).Find(text)
		if f == nil {
			t.Fatalf("no %s() in %s", name, script)
		}
		funcs = append(funcs, string(f))
	}
	return strings.Join(funcs, "\n")
}

// agent.sh watch creates agent-watch as the newest Apple Watch Series (larger case first) the runtime accepts, whatever
// order simctl lists the types in, and pairs it with agent-iphone. A pairing the runtimes refuse is not fatal.
func TestAgentWatchPicksTheNewestAcceptedSeriesAndPairs(t *testing.T) {
	for _, tc := range []struct {
		name, pair, stderr string
	}{
		{"pairs", "exit 0", ""},
		{"pairing refused", "echo incompatible >&2; exit 1", "could not pair"},
	} {
		bin := t.TempDir()
		log := filepath.Join(bin, "log")
		fake := `#!/bin/sh
case "$2 $3" in
  "list devices") printf '%s\n' "== Devices ==" "    agent-iphone (AAAAAAAA-2222-3333-4444-555555555555) (Shutdown)" ;;
  "list pairs") echo "== Device Pairs ==" ;;
  "list devicetypes") printf '%s\n' "Apple Watch Series 10 (42mm) (com.apple.CoreSimulator.SimDeviceType.Apple-Watch-Series-10-42mm)" \
    "Apple Watch Series 11 (46mm) (com.apple.CoreSimulator.SimDeviceType.Apple-Watch-Series-11-46mm)" \
    "Apple Watch Series 12 (42mm) (com.apple.CoreSimulator.SimDeviceType.Apple-Watch-Series-12-42mm)" \
    "Apple Watch Series 11 (42mm) (com.apple.CoreSimulator.SimDeviceType.Apple-Watch-Series-11-42mm)" \
    "Apple Watch Ultra 4 (49mm) (com.apple.CoreSimulator.SimDeviceType.Apple-Watch-Ultra-4-49mm)" ;;
  "create agent-watch")
    case "$4" in *Series-11-46mm) echo "$4 $5" >"` + log + `"; echo 11111111-2222-3333-4444-555555555555 ;;
      *) echo "Incompatible device" >&2; exit 147 ;; esac ;;
  "pair 11111111-2222-3333-4444-555555555555") echo "pair $2 $3 $4" >>"` + log + `"; ` + tc.pair + ` ;;
  *) exit 2 ;;
esac
`
		if err := os.WriteFile(filepath.Join(bin, "xcrun"), []byte(fake), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/bin/bash", filepath.Join("..", "..", "..", guestDir, agentScript), "watch", "watchOS-27-2")
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != "11111111-2222-3333-4444-555555555555" {
			t.Fatalf("%s: watch: %q, %v, stderr %q", tc.name, out, err, stderr.String())
		}
		got, _ := os.ReadFile(log)
		want := "com.apple.CoreSimulator.SimDeviceType.Apple-Watch-Series-11-46mm watchOS-27-2\npair pair 11111111-2222-3333-4444-555555555555 AAAAAAAA-2222-3333-4444-555555555555\n"
		if string(got) != want {
			t.Errorf("%s: simctl calls %q; want %q (Series 12 refused, 46mm before 42mm)", tc.name, got, want)
		}
		if !strings.Contains(stderr.String(), tc.stderr) {
			t.Errorf("%s: stderr %q; want %q", tc.name, stderr.String(), tc.stderr)
		}
	}
}

// kcpasswordKey is loginwindow's fixed key for /etc/kcpassword.
var kcpasswordKey = []byte{0x7d, 0x89, 0x52, 0x23, 0xd2, 0xbc, 0xdd, 0xea, 0xa3, 0xb9, 0x1f}

// decodeKCPassword undoes the XOR of /etc/kcpassword's content.
func decodeKCPassword(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = c ^ kcpasswordKey[i%len(kcpasswordKey)]
	}
	return out
}

// provision.sh's kcpassword encodes as loginwindow reads: "admin" starts 1c ed 3f 4a bc bc, as in the kcpassword files
// that macOS image builders write for that password, and every password ends in a NUL within a multiple of 12 bytes.
func TestKCPassword(t *testing.T) {
	script := guestFuncs(t, provisionScript, "kcpassword") + "\nkcpassword \"$1\"\n"
	for pw, want := range map[string]int{"admin": 12, "0123456789ab": 24, strings.Repeat("f", 32): 36} {
		out, err := exec.Command("/bin/bash", "-c", script, "kc", pw).Output()
		if err != nil {
			t.Fatalf("kcpassword %s: %v", pw, err)
		}
		if len(out) != want {
			t.Errorf("kcpassword %s: %d bytes; want %d", pw, len(out), want)
		}
		if plain := decodeKCPassword(out); string(plain) != pw+strings.Repeat("\x00", len(out)-len(pw)) {
			t.Errorf("kcpassword %s decodes to %q", pw, plain)
		}
	}
	out, _ := exec.Command("/bin/bash", "-c", script, "kc", "admin").Output()
	if got := hex.EncodeToString(out); !strings.HasPrefix(got, "1ced3f4abcbc") {
		t.Errorf("kcpassword admin = %s; want 1ced3f4abcbc...", got)
	}
}

// agent-login sets on the account the password /etc/kcpassword holds, a new random one each run, names the agent as
// loginwindow's autoLoginUser and marks the agent's first-login Setup Assistant screens as seen.
func TestAgentLogin(t *testing.T) {
	dir := t.TempDir()
	stubs := `set -euo pipefail
AGENT=agent
root() { :; }
dscl() { printf '%s\n' "$@" >"$D/dscl"; }
defaults() { printf '%s\n' "$@" >"$D/defaults"; }
write() { cat >"$D/kcpassword"; echo "$1 $2" >"$D/write"; }
home_of() { echo "/Users/$1"; }
skip_setup_assistant() { echo "$*" >"$D/skip"; }
`
	script := stubs + guestFuncs(t, provisionScript, "fail", "random_password", "kcpassword", "agent_login") + "\nagent_login\n"
	var passwords []string
	for range 2 {
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "D="+dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("agent_login: %v\n%s", err, out)
		}
		read := func(name string) string {
			b, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		args := strings.Split(strings.TrimSuffix(read("dscl"), "\n"), "\n")
		if len(args) != 4 || strings.Join(args[:3], " ") != ". -passwd /Users/agent" || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(args[3]) {
			t.Fatalf("dscl %q; want . -passwd /Users/agent and 32 hex digits", args)
		}
		if kc := strings.TrimRight(string(decodeKCPassword([]byte(read("kcpassword")))), "\x00"); kc != args[3] {
			t.Errorf("/etc/kcpassword holds %q; the account got %q", kc, args[3])
		}
		if got := read("write"); got != "/etc/kcpassword 600\n" {
			t.Errorf("write %q", got)
		}
		if got := read("defaults"); got != "write\n/Library/Preferences/com.apple.loginwindow\nautoLoginUser\nagent\n" {
			t.Errorf("defaults %q", got)
		}
		if got := read("skip"); got != "/Users/agent\n" {
			t.Errorf("skip_setup_assistant got %q; want the agent's home", got)
		}
		passwords = append(passwords, args[3])
	}
	if passwords[0] == passwords[1] {
		t.Errorf("two runs set the same password %s", passwords[0])
	}
}

// skip_setup_assistant writes the agent's com.apple.SetupAssistant preferences, every first-login screen seen as of the
// guest's macOS version and build, and ~/.skipbuddy, both owned by the agent, under a Library the agent owns.
func TestSkipSetupAssistant(t *testing.T) {
	needGuestTool(t, "/usr/bin/plutil")
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	log := filepath.Join(dir, "log")
	stubs := `set -euo pipefail
AGENT=agent
chown() { echo "chown $*" >>"$L"; }
install() { echo "install $*" >>"$L"; shift 7; mkdir -p "$@"; }
sw_vers() { case "$1" in -productVersion) echo 27.2.1 ;; -buildVersion) echo 26B131 ;; esac; }
`
	text, err := os.ReadFile(filepath.Join("..", "..", "..", guestDir, provisionScript))
	if err != nil {
		t.Fatal(err)
	}
	keys := regexp.MustCompile(`(?ms)^SETUP_SEEN=.*?^LastSeenSyncProductVersion"$`).Find(text)
	if keys == nil {
		t.Fatal("no SETUP_SEEN ... SETUP_VERSION_KEYS block in provision.sh")
	}
	script := stubs + string(keys) + "\n" + guestFuncs(t, provisionScript, "write", "setup_assistant_plist", "skip_setup_assistant") +
		"\nskip_setup_assistant \"$H\"\n"
	cmd := exec.Command("/bin/bash", "-c", script)
	cmd.Env = append(os.Environ(), "H="+home, "L="+log)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("skip_setup_assistant: %v\n%s", err, out)
	}
	plist := filepath.Join(home, "Library", "Preferences", "com.apple.SetupAssistant.plist")
	js, err := exec.Command("/usr/bin/plutil", "-convert", "json", "-o", "-", plist).Output()
	if err != nil {
		t.Fatalf("plutil: %v", err)
	}
	var prefs map[string]any
	if err := json.Unmarshal(js, &prefs); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"DidSeeCloudSetup", "DidSeePrivacy", "DidSeeSiriSetup", "DidSeeScreenTime", "DidSeeTermsOfAddress", "GPOnboardingHasShown"} {
		if prefs[k] != true {
			t.Errorf("%s = %v; want true", k, prefs[k])
		}
	}
	for _, k := range []string{"LastSeenCloudProductVersion", "LastSeenIntelligenceProductVersion", "DidSeeNewFeaturesProductVersion"} {
		if prefs[k] != "27.2.1" {
			t.Errorf("%s = %v; want 27.2.1", k, prefs[k])
		}
	}
	if prefs["LastSeenBuddyBuildVersion"] != "26B131" || len(prefs) != 24 {
		t.Errorf("LastSeenBuddyBuildVersion %v, %d keys; want 26B131, 24 keys", prefs["LastSeenBuddyBuildVersion"], len(prefs))
	}
	for p, mode := range map[string]os.FileMode{plist: 0o600, filepath.Join(home, ".skipbuddy"): 0o644} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != mode {
			t.Errorf("%s: %v, %v; want mode %o", p, fi, err, mode)
		}
	}
	b, _ := os.ReadFile(log)
	if !strings.Contains(string(b), "install -d -o agent -g agent -m 700 "+home+"/Library "+home+"/Library/Preferences\n") ||
		!strings.Contains(string(b), "chown agent:agent "+plist+" "+home+"/.skipbuddy\n") {
		t.Errorf("calls:\n%s\nwant the agent's Library made and both files chowned to it", b)
	}
}

// agent.sh check reports the desktop auto-login as set only when loginwindow names the agent and kcpassword exists.
func TestAgentCheckLogin(t *testing.T) {
	dir := t.TempDir()
	me, err := exec.Command("id", "-un").Output()
	if err != nil {
		t.Fatal(err)
	}
	script := `KCPASSWORD="$D/kcpassword"
LOGIN_PREFS=/nonexistent
ok() { echo "ok: $*"; }
no() { echo "FAIL: $*"; }
defaults() { cat "$D/user" 2>/dev/null; }
` + guestFuncs(t, agentScript, "check_login") + "\ncheck_login\n"
	for _, tc := range []struct {
		user string
		kc   bool
		want string
	}{
		{strings.TrimSpace(string(me)), true, "ok: the desktop logs " + strings.TrimSpace(string(me)) + " in at boot\n"},
		{"admin", true, "FAIL: desktop auto-login: autoLoginUser is 'admin', " + dir + "/kcpassword is present\n"},
		{strings.TrimSpace(string(me)), false, "FAIL: desktop auto-login: autoLoginUser is '" + strings.TrimSpace(string(me)) + "', " + dir + "/kcpassword is missing\n"},
		{"", false, "FAIL: desktop auto-login: autoLoginUser is '', " + dir + "/kcpassword is missing\n"},
	} {
		for name, on := range map[string]bool{"user": tc.user != "", "kcpassword": tc.kc} {
			p := filepath.Join(dir, name)
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if on {
				if err := os.WriteFile(p, []byte(tc.user+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "D="+dir)
		out, err := cmd.Output()
		if err != nil || string(out) != tc.want {
			t.Errorf("user %q, kcpassword %v: %q, %v; want %q", tc.user, tc.kc, out, err, tc.want)
		}
	}
}

// agent.sh desktop waits for testmanagerd in the agent's gui domain, which loginwindow fills a few seconds into a boot,
// and fails once SECONDS have passed without it.
func TestAgentDesktop(t *testing.T) {
	uid := strconv.Itoa(os.Getuid())
	for _, tc := range []struct {
		name, limit string
		upAfter     int // launchctl print succeeds from this call on; 0 never
		calls       int
		wantErr     bool
		want        string
	}{
		{"up at once", "60", 1, 1, false, "ok: testmanagerd is in the agent's desktop session (gui/" + uid + ")"},
		{"up after two waits", "60", 3, 3, false, "ok: testmanagerd is in the agent's desktop session (gui/" + uid + ")"},
		{"never up", "2", 0, 3, true, "FAIL: no testmanagerd in the agent's desktop session (gui/" + uid + ") after 2s"},
		{"bad limit", "x", 0, 0, true, ""},
	} {
		bin := t.TempDir()
		count := filepath.Join(bin, "count")
		fake := `#!/bin/sh
[ "$1 $2" = "print gui/` + uid + `/com.apple.testmanagerd" ] || exit 64
echo x >>"` + count + `"
n=$(wc -l <"` + count + `" | tr -d ' ')
[ ` + strconv.Itoa(tc.upAfter) + ` -gt 0 ] && [ "$n" -ge ` + strconv.Itoa(tc.upAfter) + ` ] && exit 0
echo "Could not find service" >&2
exit 113
`
		for name, body := range map[string]string{"launchctl": fake, "sleep": "#!/bin/sh\n"} {
			if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("/bin/bash", filepath.Join("..", "..", "..", guestDir, agentScript), "desktop", tc.limit)
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
		out, err := cmd.Output()
		if (err != nil) != tc.wantErr || !strings.HasPrefix(string(out), tc.want) {
			t.Errorf("%s: %q, %v; want %q, error %v", tc.name, out, err, tc.want, tc.wantErr)
		}
		b, _ := os.ReadFile(count)
		if n := strings.Count(string(b), "x"); n != tc.calls {
			t.Errorf("%s: launchctl print ran %d times; want %d", tc.name, n, tc.calls)
		}
	}
}

// emu vm doctor waits desktopWait seconds for the desktop session, streaming agent.sh to the agent's login.
func TestDesktopCheck(t *testing.T) {
	f := &fakeRunner{reply: func(call) (string, error) { return "", nil }}
	g := guest{r: f, host: "h", known: "/k"}
	if err := desktopCheck(context.Background(), g, login{"agent", "/k/agent"}, []byte("AGENT")); err != nil {
		t.Fatal(err)
	}
	c := f.ssh()
	if len(c) != 1 || c[0].user() != "agent" || c[0].remote() != agentVerb("desktop", "60") || c[0].stdin != "AGENT" {
		t.Errorf("calls %q", f.calls)
	}
}

// The sshd drop-in takes public keys only, from root-owned files, and refuses root logins and ~/.ssh/rc.
func TestSSHDDropIn(t *testing.T) {
	script := "KEYS_DIR=/etc/ssh/emu-keys\n" + guestFuncs(t, provisionScript, "sshd_dropin") + "\nsshd_dropin\n"
	out, err := exec.Command("/bin/bash", "-c", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := "# written by emu vm golden provision; do not edit\n" +
		"PasswordAuthentication no\nKbdInteractiveAuthentication no\nPermitRootLogin no\nPermitUserRC no\n" +
		"AuthorizedKeysFile /etc/ssh/emu-keys/%u\n"
	if string(out) != want {
		t.Errorf("drop-in:\n%s\nwant:\n%s", out, want)
	}
	text, err := os.ReadFile(filepath.Join("..", "..", "..", guestDir, provisionScript))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), "SSHD_DROPIN=$SSHD_DIR/sshd_config.d/000-emu.conf") {
		t.Error("the drop-in is not named 000-emu.conf")
	}
}

// agent.sh check's ssh step passes only when sshd lists publickey alone, the key directory is root's and unwritable by
// the agent, and sudo -n fails.
func TestAgentCheckSSHAuth(t *testing.T) {
	funcs := guestFuncs(t, agentScript, "check_ssh_auth")
	for _, tc := range []struct {
		name, ssh, owner, sudo, want string
	}{
		{"hardened", "agent@127.0.0.1: Permission denied (publickey).", "0", "1",
			"ok: sshd offers only publickey\nok: /k is root-owned and not agent-writable\nok: agent cannot sudo\n"},
		{"passwords on", "agent@127.0.0.1: Permission denied (publickey,password,keyboard-interactive).", "0", "1",
			"FAIL: sshd offers 'publickey,password,keyboard-interactive', not only publickey\nok: /k is root-owned and not agent-writable\nok: agent cannot sudo\n"},
		{"keys owned by agent, sudo works", "agent@127.0.0.1: Permission denied (publickey).", "601", "0",
			"ok: sshd offers only publickey\nFAIL: /k is missing, not root-owned or agent-writable\nFAIL: agent can sudo\n"},
	} {
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		script := `KEYS_DIR=/k
ok() { echo "ok: $*"; }
no() { echo "FAIL: $*"; }
ssh() { echo "$SSHOUT" >&2; return 255; }
stat() { echo "$OWNER"; }
sudo() { return "$SUDO"; }
` + funcs + "\ncheck_ssh_auth\n"
		// A real directory, unwritable by the test's user, stands for /etc/ssh/emu-keys; stat is stubbed.
		script = strings.ReplaceAll(script, "KEYS_DIR=/k", "KEYS_DIR="+dir)
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "D="+dir, "SSHOUT="+tc.ssh, "OWNER="+tc.owner, "SUDO="+tc.sudo)
		out, err := cmd.Output()
		got := strings.ReplaceAll(string(out), dir, "/k")
		if err != nil || got != tc.want {
			t.Errorf("%s: %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
}

// A step's child output goes to the run's log, not to emu's stderr; nothing of it shows when every step succeeds.
func TestProvisionLogsChildOutputQuietly(t *testing.T) {
	f := &fakeRunner{reply: func(c call) (string, error) {
		switch {
		case strings.Contains(c.remote(), " network"):
			return "resolver noise\n", nil
		case strings.Contains(c.remote(), " simulator "):
			return udid + "\n", nil
		}
		return "", nil
	}}
	log, err := openProvisionLog(t.TempDir(), time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	var out strings.Builder
	p := provisioner{g: guest{r: f, host: "h", known: "/k"}, admin: login{"admin", "/k/a"}, agent: login{"agent", "/k/g"},
		in: inputs{admin: "admin"}, log: log, out: &out}
	if err := p.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("a run without a failure printed %q", out.String())
	}
	b, err := os.ReadFile(log.path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "resolver noise\n") || !strings.Contains(string(b), "==> search domain, DNS servers and web proxies\n") {
		t.Errorf("log %q lacks the step's heading or output", b)
	}
	if st, err := os.Stat(log.path); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("log mode %v, %v; want 600", st.Mode().Perm(), err)
	}
	if st, err := os.Stat(filepath.Dir(log.path)); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("log directory mode %v, %v; want 700", st.Mode().Perm(), err)
	}
	if filepath.Base(log.path) != "provision-20261130-100000.log" {
		t.Errorf("log name %s", log.path)
	}
}

// Opening a log keeps the newest five provision logs by their names' time, the new one among them, and touches
// nothing else in the directory.
func TestOpenProvisionLogPrunesToTheNewestFive(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, "vm")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	others := []string{"provision-notes.log", "golden-x.bundle", "provision-20261130-0900.log"}
	for _, n := range append([]string{
		"provision-20261101-000000.log", "provision-20261102-000000.log", "provision-20261103-000000.log",
		"provision-20261104-000000.log", "provision-20261105-000000.log", "provision-20261106-000000.log",
	}, others...) {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	log, err := openProvisionLog(state, time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	got, err := filepath.Glob(filepath.Join(dir, "provision-2026????-??????.log"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		got[i] = filepath.Base(got[i])
	}
	// the new log and the four newest older ones stay: five in all
	want := []string{"provision-20261103-000000.log", "provision-20261104-000000.log", "provision-20261105-000000.log",
		"provision-20261106-000000.log", "provision-20261130-100000.log"}
	if !slices.Equal(got, want) {
		t.Errorf("provision logs left = %v, want %v", got, want)
	}
	for _, n := range []string{"provision-notes.log", "golden-x.bundle", "provision-20261130-0900.log"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s is no provision log and must stay: %v", n, err)
		}
	}
}

// A new log older than the five kept (a clock set back) is still the one the run writes to: it is never pruned.
func TestOpenProvisionLogKeepsTheNewLogEvenWhenOldest(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, "vm")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("provision-2026110%d-000000.log", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	log, err := openProvisionLog(state, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	if _, err := os.Stat(log.path); err != nil {
		t.Errorf("the new log was pruned: %v", err)
	}
	if got, _ := filepath.Glob(filepath.Join(dir, "provision-*.log")); len(got) != 5 {
		t.Errorf("%d provision logs left, want 5: %v", len(got), got)
	}
}

// A failed step prints the last 40 lines it wrote, with control characters made visible, then the log's path.
func TestProvisionFailurePrintsTheStepsTailAndTheLogPath(t *testing.T) {
	f := &fakeRunner{reply: func(c call) (string, error) {
		switch {
		case strings.Contains(c.remote(), " admin-home "):
			return "earlier step output\n", nil
		case strings.Contains(c.remote(), " network"):
			var b strings.Builder
			for i := range 60 {
				fmt.Fprintf(&b, "line %d\x1b[31m\n", i)
			}
			return b.String(), errors.New("exit status 1")
		}
		return "", nil
	}}
	log, err := openProvisionLog(t.TempDir(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	var out strings.Builder
	p := provisioner{g: guest{r: f, host: "h", known: "/k"}, admin: login{"admin", "/k/a"}, agent: login{"agent", "/k/g"},
		in: inputs{admin: "admin"}, log: log, out: &out}
	err = p.run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "search domain, DNS servers and web proxies") {
		t.Fatalf("err %v; want the failed step named", err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != provisionTailLines+1 {
		t.Fatalf("%d lines printed, want %d and the log path:\n%s", len(lines), provisionTailLines, out.String())
	}
	if !strings.HasPrefix(lines[0], "line 20") {
		t.Errorf("first line %q; want line 20", lines[0])
	}
	if strings.Contains(out.String(), "\x1b") || strings.Contains(out.String(), "earlier step output") {
		t.Errorf("output holds an escape or an earlier step's line:\n%q", out.String())
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, log.path) {
		t.Errorf("last line %q does not name %s", last, log.path)
	}
}

// admin-lock trusts admin-setup.sh's record that it replaced the password of an admin holding the SecureToken; without
// a record naming that admin it leaves the password alone and records that it was kept. Any other admin gets a random
// one, and a reset that fails fails the step.
func TestAdminLock(t *testing.T) {
	funcs := guestFuncs(t, provisionScript, "admin_lock")
	for _, tc := range []struct {
		name, token, replaced, dscl string
		reset, kept, fail           bool
	}{
		{"SecureToken admin replaced at setup", "Secure token is ENABLED for user admin", "admin", "exit 1", false, false, false},
		{"SecureToken admin, no record", "Secure token is ENABLED for user admin", "", "exit 1", false, true, false},
		{"SecureToken admin, record names another", "Secure token is ENABLED for user admin", "other", "exit 1", false, true, false},
		{"no SecureToken", "Secure token is DISABLED for user admin", "", "exit 0", true, false, false},
		{"reset fails", "Secure token is DISABLED for user admin", "", "exit 1", true, false, true},
	} {
		dir := t.TempDir()
		if tc.replaced != "" {
			if err := os.WriteFile(filepath.Join(dir, "replaced"), []byte(tc.replaced+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		script := `set -euo pipefail
ADMIN_KEPT="$D/kept"
ADMIN_REPLACED="$D/replaced"
root() { :; }
random_password() { echo pw; }
write() { cat >"$1"; }
sysadminctl() { echo "$TOKEN" >&2; }
dscl() { echo "$*" >>"$D/dscl"; ` + tc.dscl + `; }
` + funcs + "\nadmin_lock admin\n"
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "D="+dir, "TOKEN="+tc.token)
		out, err := cmd.CombinedOutput()
		if (err != nil) != tc.fail {
			t.Errorf("%s: err %v\n%s", tc.name, err, out)
		}
		_, derr := os.Stat(filepath.Join(dir, "dscl"))
		if (derr == nil) != tc.reset {
			t.Errorf("%s: password reset ran: %v, want %v", tc.name, derr == nil, tc.reset)
		}
		_, kerr := os.Stat(filepath.Join(dir, "kept"))
		if (kerr == nil) != tc.kept {
			t.Errorf("%s: marker present: %v, want %v", tc.name, kerr == nil, tc.kept)
		}
		if tc.kept && !strings.Contains(string(out), "keeps the password set in Setup Assistant") {
			t.Errorf("%s: output %q says nothing about the kept password", tc.name, out)
		}
	}
}

// admin-setup.sh replaces the admin's password given the old one, asks again after a failed change, gives up after
// the tries it was given, and records the replacement so a rerun asks nothing (#348).
func TestAdminSetupReplacePassword(t *testing.T) {
	funcs := guestFuncs(t, adminSetup, "fail", "replace_password")
	change := regexp.MustCompile(`^\. -passwd /Users/admin (\S+) [0-9a-f]{32}$`)
	for _, tc := range []struct {
		name, record, input string
		max                 int
		tries               []string // the old passwords dscl was given, in order
		fail                bool
	}{
		{"right first", "", "right\n", 3, []string{"right"}, false},
		{"right second", "", "wrong\nright\n", 3, []string{"wrong", "right"}, false},
		{"three wrong", "", "a\nb\nc\nright\n", 3, []string{"a", "b", "c"}, true},
		{"one try, wrong", "", "wrong\nright\n", 1, []string{"wrong"}, true},
		{"no input", "", "", 3, nil, true},
		{"rerun", "admin", "", 3, nil, false},
		{"record names another", "other", "right\n", 1, []string{"right"}, false},
		{"old one still works", "", "kept\n", 3, []string{"kept"}, true},
	} {
		dir := t.TempDir()
		record := filepath.Join(dir, "etc", "replaced")
		if tc.record != "" {
			if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(record, []byte(tc.record+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		script := `set -euo pipefail
REPLACED="$D/etc/replaced"
install() { mkdir -p "$D/etc"; }
dscl() {
  if [ "$2" = -authonly ]; then [ "$3 $4" = "admin kept" ]; return; fi
  echo "$*" >>"$D/dscl"; [ "$4" = right ] || [ "$4" = kept ]
}
sync() { cp "$REPLACED" "$D/synced"; }
` + funcs + "\nreplace_password admin " + strconv.Itoa(tc.max) + "\n"
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "D="+dir)
		cmd.Stdin = strings.NewReader(tc.input)
		out, err := cmd.CombinedOutput()
		if (err != nil) != tc.fail {
			t.Errorf("%s: err %v\n%s", tc.name, err, out)
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "dscl"))
		var tries []string
		for _, line := range strings.Split(strings.TrimSpace(string(calls)), "\n") {
			if line == "" {
				continue
			}
			m := change.FindStringSubmatch(line)
			if m == nil {
				t.Errorf("%s: dscl %q is not a change from the old password to 32 hex digits", tc.name, line)
				continue
			}
			tries = append(tries, m[1])
		}
		if strings.Join(tries, " ") != strings.Join(tc.tries, " ") {
			t.Errorf("%s: dscl tried %q, want %q", tc.name, tries, tc.tries)
		}
		got, _ := os.ReadFile(record)
		want := tc.record
		if !tc.fail && len(tc.tries) > 0 {
			want = "admin"
		}
		if strings.TrimSpace(string(got)) != want {
			t.Errorf("%s: record %q, want %q", tc.name, got, want)
		}
		if synced, _ := os.ReadFile(filepath.Join(dir, "synced")); !tc.fail && len(tc.tries) > 0 && string(synced) != "admin\n" {
			t.Errorf("%s: sync ran with the record %q; want it to flush the finished one", tc.name, synced)
		}
	}
}

// admin-setup.sh creates the SSH host keys when sshd has not yet, and fails clearly, before the password is touched,
// when it cannot.
func TestAdminSetupEnsureHostKey(t *testing.T) {
	funcs := guestFuncs(t, adminSetup, "fail", "ensure_host_key")
	for _, tc := range []struct {
		name, keygen string
		present      bool
		runs         int
		fail         bool
		msg          string
	}{
		{"present", "return 1", true, 0, false, ""},
		{"absent, created", `echo key >"$D/pub"`, false, 1, false, ""},
		{"absent, keygen fails", "return 1", false, 1, true, "could not create the SSH host keys"},
		{"absent, keygen makes nothing", "true", false, 1, true, "did not create it"},
	} {
		dir := t.TempDir()
		if tc.present {
			if err := os.WriteFile(filepath.Join(dir, "pub"), []byte("ssh-ed25519 AAAA\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		script := `set -euo pipefail
ssh-keygen() { echo "$*" >>"$D/keygen"; ` + tc.keygen + `; }
` + strings.ReplaceAll(funcs, "/etc/ssh/ssh_host_ed25519_key.pub", "$D/pub") + "\nensure_host_key\n"
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "D="+dir)
		out, err := cmd.CombinedOutput()
		if (err != nil) != tc.fail || !strings.Contains(string(out), tc.msg) {
			t.Errorf("%s: err %v\n%s", tc.name, err, out)
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "keygen"))
		if n := strings.Count(string(calls), "-A"); n != tc.runs {
			t.Errorf("%s: ssh-keygen -A ran %d times, want %d", tc.name, n, tc.runs)
		}
	}
}

// agent.sh check fails when the admin kept its Setup Assistant password (#348).
func TestAgentCheckAdminPassword(t *testing.T) {
	funcs := guestFuncs(t, agentScript, "check_admin_password")
	dir := t.TempDir()
	marker := filepath.Join(dir, "kept")
	for _, tc := range []struct {
		kept  bool
		want  string
		lines int
		try   string
	}{
		{true, "FAIL: ", 2, "\n  try: emu vm golden create\n"},
		{false, "ok: ", 1, "\n"},
	} {
		if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if tc.kept {
			if err := os.WriteFile(marker, []byte("admin\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		script := "ADMIN_KEPT=" + marker + "\nok() { echo \"ok: $*\"; }\nno() { echo \"FAIL: $*\"; }\n" + funcs + "\ncheck_admin_password\n"
		out, err := exec.Command("/bin/bash", "-c", script).Output()
		if err != nil || !strings.HasPrefix(string(out), tc.want) || strings.Count(string(out), "\n") != tc.lines || !strings.HasSuffix(string(out), tc.try) {
			t.Errorf("kept %v: %q, %v; want %d lines starting %q and ending %q", tc.kept, out, err, tc.lines, tc.want, tc.try)
		}
	}
}

// provision.sh guest-pf's rules pass inbound IPv4 from the host alone, then drop everything else: no other inbound pass
// may appear, and the block must come last, since the rules are quick.
func TestGuestPFRulesAcceptInboundOnlyFromTheHost(t *testing.T) {
	script := "HOST_ADDR=192.168.64.1\n" + guestFuncs(t, provisionScript, "guest_pf_rules") + "\nguest_pf_rules\n"
	out, err := exec.Command("/bin/bash", "-c", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := "# written by emu vm golden provision; do not edit\n" +
		"pass quick on lo0 all\n" +
		"pass in quick inet from 192.168.64.1\n" +
		"pass out quick all keep state\n" +
		"block drop in quick all\n"
	if string(out) != want {
		t.Errorf("rules:\n%s\nwant:\n%s", out, want)
	}
}

// agent.sh check's guest filter step passes only with the root-owned record of this boot and a root-owned, unwritable
// rules file; an old golden has neither.
func TestAgentCheckGuestPF(t *testing.T) {
	funcs := guestFuncs(t, agentScript, "check_guest_pf")
	for _, tc := range []struct {
		name, record, owner string
		want                string
	}{
		{"loaded", "loaded\n", "0", "ok: "},
		{"no record", "", "0", "FAIL: "},
		{"record not loaded", "failed\n", "0", "FAIL: "},
		{"record written by the agent", "loaded\n", "601", "FAIL: "},
	} {
		dir := t.TempDir()
		record, conf := filepath.Join(dir, "loaded"), filepath.Join(dir, "guest-pf.conf")
		if tc.record != "" {
			if err := os.WriteFile(record, []byte(tc.record), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(conf, []byte("block drop in quick all\n"), 0o444); err != nil {
			t.Fatal(err)
		}
		script := `GUEST_PF_LOADED="$R"
GUEST_PF_CONF="$C"
ok() { echo "ok: $*"; }
no() { echo "FAIL: $*"; }
stat() { echo "$OWNER"; }
` + funcs + "\ncheck_guest_pf\n"
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "R="+record, "C="+conf, "OWNER="+tc.owner)
		out, err := cmd.Output()
		if err != nil || !strings.HasPrefix(string(out), tc.want) {
			t.Errorf("%s: %q, %v; want prefix %q", tc.name, out, err, tc.want)
		}
	}
}

// A failed sidecar write or rename leaves no bundle under a golden's name and no stray sidecar, the old golden stays
// the newest, and a later publish succeeds (#372).
func TestStoreGoldenFailureLeavesNoGolden(t *testing.T) {
	for _, tc := range []struct{ name, block string }{
		{"macos sidecar", ".macos"},
		{"trees sidecar", ".trees"},
		{"session marker", sessionIDMarker},
		{"rename", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			e := goldenEnv(r)
			gs, err := e.img.goldens() // the rig's own golden is the one to stay newest
			if err != nil || len(gs) != 1 {
				t.Fatalf("goldens %q, err %v", gs, err)
			}
			old := gs[0]
			clone := filepath.Join(r.vmDir, "provision.bundle")
			writeFile(t, filepath.Join(clone, "Disk.img"), "")
			var in inputs
			name := goldenName(e.fx.clk.now(), in.digest())
			if tc.block != "" { // a non-empty directory in the way makes that WriteFile fail
				writeFile(t, e.img.golden(name)+tc.block+"/x", "")
			} else {
				clone = filepath.Join(r.vmDir, "missing.bundle")
			}
			if err := e.storeGolden(clone, "", in, nil, []string{old}); err == nil {
				t.Fatal("storeGolden succeeded")
			}
			if exists(e.img.golden(name)) {
				t.Errorf("%s exists after the failure", name)
			}
			for _, ext := range []string{".macos", ".trees", sessionIDMarker} {
				if ext != tc.block && exists(e.img.golden(name)+ext) {
					t.Errorf("stray sidecar %s", name+ext)
				}
			}
			gs, err = e.img.goldens()
			if err != nil || newest(gs) != old {
				t.Errorf("goldens %q, err %v; want %s newest", gs, err, old)
			}
			// the retry builds: clear the obstruction and publish again
			if tc.block != "" {
				if err := os.RemoveAll(e.img.golden(name) + tc.block); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(clone, "Disk.img"), "")
			} else {
				clone = filepath.Join(r.vmDir, "provision.bundle")
				writeFile(t, filepath.Join(clone, "Disk.img"), "")
			}
			if err := e.storeGolden(clone, "", in, nil, []string{old}); err != nil {
				t.Fatal(err)
			}
			if gs, _ := e.img.goldens(); newest(gs) != name {
				t.Errorf("newest %q, want %s", newest(gs), name)
			}
		})
	}
}

// golden provision and create refuse before cloning or downloading when vm_dir's volume could not hold the new bundle
// and still keep the floor free (#373); the estimate is the newest golden's size, or 60 GiB with none.
func TestGoldenFreeSpaceFloor(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	if got := e.provisionEstimate(nil); got != goldenEstimate {
		t.Errorf("estimate with no golden %s; want %s", got, goldenEstimate)
	}
	writeFile(t, filepath.Join(r.vmDir, testGolden, "Disk.img"), strings.Repeat("x", 1<<20))
	if got := e.provisionEstimate([]string{testGolden}); got < sys.MiB || got >= goldenEstimate {
		t.Errorf("estimate with a 1 MiB golden %s; want its allocated size", got)
	}

	r.vmFree = goldenEstimate + sys.DefaultMinFree - 1
	err := e.needFree(goldenEstimate, "a new golden")
	if err == nil || !strings.Contains(err.Error(), "free some space") {
		t.Errorf("one byte short: err %v; want a refusal", err)
	}
	r.vmFree = goldenEstimate + sys.DefaultMinFree
	if err := e.needFree(goldenEstimate, "a new golden"); err != nil {
		t.Errorf("exactly enough: %v", err)
	}
	r.vmFreeErr = errors.New("statfs failed")
	if err := e.needFree(goldenEstimate, "a new golden"); err == nil || !strings.Contains(err.Error(), "cannot measure") {
		t.Errorf("unmeasurable: err %v; want a refusal", err)
	}
}

// A create on a full volume stops before it downloads or installs anything.
func TestCreateRefusesOnALowDisk(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	r.vmFree = sys.DefaultMinFree
	err := e.install(context.Background(), filepath.Join(t.TempDir(), "x.ipsw"))
	if err == nil || !strings.Contains(err.Error(), "free some space") {
		t.Errorf("err %v; want the free-space refusal", err)
	}
	if got := r.log(); len(got) != 0 {
		t.Errorf("events %q; want nothing run", got)
	}
}

// The provisioning guest runs under the session floor, so a breach stops the VM and the clone goes with it.
func TestProvisionGuestHasAFloor(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	s, err := macSlots.take(r.c.HostStateDir, "golden provision")
	if err != nil {
		t.Fatal(err)
	}
	defer s.release()
	in := inputs{admin: "admin", xcode: "/Applications/Xcode.app", xcodeBuild: "17A1", macOS: guestOS{"27.2.1", "26B131"}}
	clone := e.img.scratch("provision")
	_, _ = e.bootAndProvision(context.Background(), s, clone, &in, provisionForwards{})
	vm := r.starts[0]
	if i := slices.Index(vm.args, "--min-free"); i < 0 || vm.args[i+1] != strconv.FormatInt(int64(sys.DefaultMinFree), 10) {
		t.Errorf("emu-vm run %q; want --min-free %d", vm.args, sys.DefaultMinFree)
	}
	if exists(clone) {
		t.Errorf("%s is left after the failed provision", clone)
	}
}

// vm_dir's golden locks: one holder per name, named in the refusal, until it is released.
func TestLockGolden(t *testing.T) {
	m := images{dir: t.TempDir()}
	release, err := m.lockGolden("linux", "emu vm golden linux")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.lockGolden("linux", "emu vm golden linux"); err == nil || !strings.Contains(err.Error(), "pid "+strconv.Itoa(os.Getpid())) {
		t.Errorf("a second holder: %v; want a refusal naming the first", err)
	}
	other, err := m.lockGolden("trial-x", "emu vm golden provision --trial x")
	if err != nil {
		t.Fatalf("another name: %v", err)
	}
	other()
	release()
	again, err := m.lockGolden("linux", "emu vm golden linux")
	if err != nil {
		t.Fatalf("after the release: %v", err)
	}
	again()
}

// A second run that builds the same trial golden is refused before it runs anything.
func TestProvisionTrialRefusesASecondRun(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	release, err := e.img.lockGolden("trial-x", "emu vm golden provision --trial x")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := e.provision(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "running already") {
		t.Errorf("provision: %v; want a refusal", err)
	}
	if got := r.log(); len(got) != 0 {
		t.Errorf("events %q; want none", got)
	}
}
