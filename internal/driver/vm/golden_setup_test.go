package vm

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	baseHostKey  = "ssh-ed25519 QkFTRUtFWQ== root@guest"
	otherHostKey = "ssh-ed25519 T1RIRVJLRVk= root@guest"
)

// setupHost fakes the host tools, emu-vm and the guest of emu vm golden create, over the rig's fakes.
type setupHost struct {
	*rig
	can      string // emu-vm can-provision's answer
	diskKey  string // the host key on the guest's disk, "" while there is none
	netKey   string // the one its sshd presents
	vm       *fakeProc
	stdin    string   // emu-vm run's
	password string   // what the askpass program of the last password login printed
	remotes  []string // the guest commands, in order
	argv     []string // every argument and added variable of every process
	// automation is what the guest's automationmodetool prints, and asked what the share's ui-automation held.
	automation, asked string
	noVersion         bool // sw_vers fails
}

func newSetupHost(t *testing.T) (*setupHost, *env) {
	h := &setupHost{rig: newRig(t), can: "yes\n", diskKey: baseHostKey, netKey: baseHostKey, automation: automationOff}
	e := goldenEnv(h.rig)
	e.fx.r, e.fx.start = h, h
	if err := os.RemoveAll(e.img.base()); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.img.partial(), installedMarker), "")
	writeFile(t, filepath.Join(e.img.partial(), "MACAddress.txt"), macSlots.mac(0)+"\n")
	writeFile(t, filepath.Join(e.c.Root, guestDir, adminSetup), "SETUP")
	for _, k := range []string{e.keys.admin(), e.keys.agent()} {
		writeFile(t, k, "KEY")
		writeFile(t, k+".pub", "PUB")
	}
	writeFile(t, e.keys.known(), "OLD PIN\n")
	return h, e
}

func (h *setupHost) start(s procSpec) (proc, error) {
	h.argv = append(h.argv, append(slices.Clone(s.args), s.env...)...)
	if s.io.stdin != nil {
		b, _ := io.ReadAll(s.io.stdin)
		h.stdin = string(b)
	}
	// The owner's step: admin-setup.sh answers through the share.
	if i := slices.Index(s.args, "--share"); i >= 0 {
		share := strings.TrimPrefix(s.args[i+1], "emu=")
		h.asked = readFile(h.t, filepath.Join(share, "ui-automation"))
		writeFile(h.t, filepath.Join(share, "host_ed25519.pub"), baseHostKey+"\n")
		writeFile(h.t, filepath.Join(share, "admin-user"), "owner\n")
	}
	p, err := h.rig.start(s)
	if err == nil {
		h.vm = p.(*fakeProc)
	}
	return p, err
}

func (h *setupHost) run(ctx context.Context, name string, args []string, c cmdIO) error {
	h.argv = append(h.argv, append(slices.Clone(args), c.env...)...)
	out := func(s string) error {
		_, err := io.WriteString(c.stdout, s)
		return err
	}
	switch {
	case name == h.d.exe() && args[0] == "can-provision":
		return out(h.can)
	case name == "/usr/bin/ssh-keyscan":
		ip := args[len(args)-1]
		return out("# " + ip + ":22 SSH-2.0-OpenSSH_10.6\n" + ip + " " + h.netKey + "\n")
	case name == "/usr/bin/hdiutil" && args[0] == "attach":
		h.event("attach")
		return out(`{"system-entities":[{"dev-entry":"/dev/disk9","content-hint":"GUID_partition_scheme"},{"dev-entry":"/dev/disk10","content-hint":"EF57347C-0000-11AA-AA11-00306543ECAC"},{"dev-entry":"/dev/disk11","content-hint":"EF57347C-0000-11AA-AA11-00306543ECAC"}]}`)
	case name == "/usr/bin/hdiutil":
		h.event("detach %s", args[len(args)-1])
		return nil
	case name == "/usr/sbin/diskutil" && args[0] == "apfs":
		role := map[string]string{"/dev/disk10": "Recovery", "/dev/disk11": "Data"}[args[len(args)-1]]
		return out(`{"Containers":[{"Volumes":[{"DeviceIdentifier":"disk11s5","Roles":["` + role + `"]}]}]}`)
	case name == "/usr/sbin/diskutil" && args[0] == "mount":
		if h.diskKey != "" {
			writeFile(h.t, filepath.Join(args[slices.Index(args, "-mountPoint")+1], "private/etc/ssh/ssh_host_ed25519_key.pub"), h.diskKey+"\n")
		}
		return nil
	case name == "/usr/sbin/diskutil":
		h.event("unmount")
		return nil
	case name == "/usr/bin/plutil":
		b, _ := io.ReadAll(c.stdin)
		return out(string(b))
	case name == "/usr/bin/tar":
		return out("TAR")
	case name != sshPath:
		return h.rig.run(ctx, name, args, c)
	}
	h.event("ssh")
	remote := args[len(args)-1]
	h.remotes = append(h.remotes, remote)
	if c.stdin != nil {
		_, _ = io.Copy(io.Discard, c.stdin)
	}
	for _, v := range c.env {
		if program, ok := strings.CutPrefix(v, "SSH_ASKPASS="); ok {
			b, err := exec.Command(program).Output()
			if err != nil {
				h.t.Errorf("askpass: %v", err)
			}
			h.password = strings.TrimSpace(string(b))
		}
	}
	switch {
	case strings.Contains(remote, "automationmodetool"):
		return out(h.automation)
	case strings.Contains(remote, "sw_vers") && h.noVersion:
		return errors.New("exit status 1")
	case strings.Contains(remote, "sw_vers"):
		return out("ProductVersion:\t27.3.1\nBuildVersion:\t26C91\n")
	case strings.Contains(remote, "shutdown"):
		h.vm.exit(0)
	}
	return nil
}

// On a host that can, golden create opens no window and asks nothing: macOS makes the account, the pinned key comes from
// the guest's disk before anything is sent over ssh, and the password shows in no argument, variable or file.
func TestCreateWithoutTheManualStep(t *testing.T) {
	h, e := newSetupHost(t)
	var err error
	stderr := captureStderr(t, func() { err = e.create(context.Background(), "", false, "") })
	if err != nil {
		t.Fatal(err)
	}
	args := h.starts[0].args
	if len(h.starts) != 1 || slices.Contains(args, "--gui") || slices.Contains(args, "--share") || args[1] == e.img.partial() {
		t.Errorf("emu-vm %q; want one boot of a clone with no window and no share", args)
	}
	if i := slices.Index(args, "--provision"); i < 0 || args[i+1] != setupAdmin || !slices.Contains(args, "--min-free") {
		t.Errorf("emu-vm %q; want --provision %s and --min-free", args, setupAdmin)
	}
	password := strings.TrimSuffix(h.stdin, "\n")
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(password) || h.password != password {
		t.Fatalf("emu-vm got the password %q and ssh %q; want the same 128 random bits", password, h.password)
	}
	if strings.Contains(strings.Join(h.argv, "\n")+stderr, password) {
		t.Error("the password is in an argument, a variable or the output")
	}
	for _, dir := range []string{h.vmDir, h.c.ConfigDir, h.c.StateDir, h.c.HostStateDir, h.c.TmpDir} {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, _ error) error {
			if d.Type().IsRegular() {
				if b, _ := os.ReadFile(p); strings.Contains(string(b), password) {
					t.Errorf("the password is in %s", p)
				}
			}
			return nil
		})
	}
	events := h.log()
	if ssh, detach := slices.Index(events, "ssh"), slices.Index(events, "detach /dev/disk9"); detach < 0 || ssh < detach || !slices.Contains(events, "unmount") {
		t.Errorf("events %q; want the key read and the disk detached before the first ssh", events)
	}
	if !slices.ContainsFunc(h.remotes, func(r string) bool { return strings.HasSuffix(r, adminSetup+" --password-stdin") }) {
		t.Errorf("guest commands %q; want admin-setup.sh --password-stdin", h.remotes)
	}
	pin, _ := hostKeyLine(baseHostKey)
	for f, want := range map[string]string{e.keys.known(): pin, e.keys.adminUser(): setupAdmin + "\n", e.keys.guestOSFile(): "27.3.1 26C91\n",
		e.keys.uiAutomationFile(): "off\n"} {
		if b, _ := os.ReadFile(f); string(b) != want {
			t.Errorf("%s holds %q, want %q", f, b, want)
		}
	}
	if !exists(e.img.base()) || exists(e.img.partial()) || exists(filepath.Join(e.img.base(), "host-key.img")) {
		t.Error("want the base alone, without the partial base or the disk's copy")
	}
}

// Without the right key on the guest's own disk nothing is sent to it, and the installed macOS, the pin of the goldens in
// use and the way out stay.
func TestCreateTrustsOnlyTheKeyOnTheDisk(t *testing.T) {
	for name, set := range map[string]func(*setupHost){
		"another key on the network": func(h *setupHost) { h.netKey = otherHostKey },
		"no key on the disk":         func(h *setupHost) { h.diskKey = "" },
	} {
		t.Run(name, func(t *testing.T) {
			h, e := newSetupHost(t)
			set(h)
			err := e.create(context.Background(), "", false, "")
			if err == nil || !strings.Contains(err.Error(), "emu vm golden create --manual") {
				t.Errorf("err %v; want one that names --manual", err)
			}
			if len(h.remotes) > 0 {
				t.Errorf("guest commands %q; want none", h.remotes)
			}
			if b, _ := os.ReadFile(e.keys.known()); string(b) != "OLD PIN\n" {
				t.Errorf("the pin became %q", b)
			}
			if !exists(e.img.partial()) || exists(e.img.base()) || exists(e.img.scratch(setupPurpose)) {
				t.Error("want the installed partial base alone")
			}
		})
	}
}

// Where emu cannot set the image up, it says why and boots the installed macOS in a window for the owner's step, whose
// result becomes the base.
func TestCreateFallsBackToTheManualStep(t *testing.T) {
	const old = "the host runs macOS 26, and provisioning needs macOS 27"
	for _, tc := range []struct {
		name, can string
		manual    bool
		earlier   bool // an earlier run booted the partial base for the manual step
		says      string
	}{
		{"emu-vm cannot", "no: " + old + "\n", false, false, old},
		{"--manual", "yes\n", true, false, ""},
		{"resumed", "yes\n", false, true, "an earlier run booted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, e := newSetupHost(t)
			h.can = tc.can
			if tc.earlier {
				writeFile(t, filepath.Join(e.img.partial(), manualMarker), "")
			}
			var err error
			stderr := captureStderr(t, func() { err = e.create(context.Background(), "", tc.manual, "") })
			if err != nil {
				t.Fatal(err)
			}
			if args := h.starts[0].args; args[1] != e.img.partial() || !slices.Contains(args, "--gui") || slices.Contains(args, "--provision") {
				t.Errorf("emu-vm %q; want the partial base in a window", args)
			}
			if !strings.Contains(stderr, tc.says) || !strings.Contains(stderr, "Finish Setup Assistant") {
				t.Errorf("output %q; want %q and the owner's steps", stderr, tc.says)
			}
			if user, err := e.keys.readAdminUser(); err != nil || user != "owner" || !exists(e.img.base()) {
				t.Errorf("admin %q, %v, base %v; want the owner's account in the base", user, err, exists(e.img.base()))
			}
		})
	}
}

// An emu-vm that cannot answer is an error, not a reason to fall back.
func TestCreateNeedsAnAnswerFromEmuVM(t *testing.T) {
	h, e := newSetupHost(t)
	h.can = ""
	if err := e.create(context.Background(), "", false, ""); err == nil || errors.Is(err, fs.ErrNotExist) || len(h.starts) > 0 {
		t.Errorf("err %v after %d boots; want an error before any boot", err, len(h.starts))
	}
}

const testIPSWURL = "https://example.com/UniversalMac_27.3.1_26C91_Restore.ipsw"

// ipswPath is where fetchIPSW downloads testIPSWURL to.
func ipswPath(e *env) string {
	return filepath.Join(e.img.dir, ipswDir, "UniversalMac_27.3.1_26C91_Restore.ipsw")
}

// A marker whose restore image was deleted does not stand for it: the image is downloaded again.
func TestFetchIPSWNeedsTheFile(t *testing.T) {
	h, e := newSetupHost(t)
	writeFile(t, ipswPath(e)+".done", "")
	if _, err := e.fetchIPSW(context.Background(), testIPSWURL); err != nil {
		t.Fatal(err)
	}
	if len(h.argv) == 0 {
		t.Error("the marker of a deleted restore image kept it from being downloaded")
	}
	if !exists(ipswPath(e) + ".done") {
		t.Error("the finished download has no marker")
	}
}

// A finished download is used as it is.
func TestFetchIPSWReusesAFinishedDownload(t *testing.T) {
	h, e := newSetupHost(t)
	writeFile(t, ipswPath(e), "IPSW")
	writeFile(t, ipswPath(e)+".done", "")
	got, err := e.fetchIPSW(context.Background(), testIPSWURL)
	if err != nil || got != ipswPath(e) || len(h.argv) != 0 {
		t.Errorf("fetchIPSW: %q, %v, ran %q; want the finished download and nothing run", got, err, h.argv)
	}
}

// failRunner fails every command.
type failRunner struct{}

func (failRunner) run(context.Context, string, []string, cmdIO) error { return errors.New("failed") }

// A marker without its file is gone before the download starts: an interrupted download must not look finished.
func TestFetchIPSWDropsTheMarkerBeforeADownload(t *testing.T) {
	_, e := newSetupHost(t)
	e.fx.r = failRunner{}
	writeFile(t, ipswPath(e)+".done", "")
	if _, err := e.fetchIPSW(context.Background(), testIPSWURL); err == nil {
		t.Fatal("fetchIPSW succeeded with a failing curl")
	}
	if exists(ipswPath(e) + ".done") {
		t.Error("the marker survived the failed download")
	}
}

// A second golden create in one vm_dir is refused before it downloads, boots or pins anything.
func TestCreateRefusesASecondRun(t *testing.T) {
	h, e := newSetupHost(t)
	release, err := e.img.lockGolden("create", "emu vm golden create")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := e.create(context.Background(), "", false, ""); err == nil || !strings.Contains(err.Error(), "running already") {
		t.Errorf("create: %v; want a refusal", err)
	}
	if len(h.argv) != 0 || len(h.starts) != 0 {
		t.Errorf("ran %q, started %v; want nothing", h.argv, h.starts)
	}
	if b, _ := os.ReadFile(e.keys.known()); string(b) != "OLD PIN\n" {
		t.Errorf("known_hosts %q", b)
	}
}
