package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/tool"
)

// The Linux VM slots are a pool of their own (D-402): the proxy's slots after the macOS ones, and the vm-pf rules' idle
// check counts the macOS pool alone, as a Linux VM has no network device (D-565).
func TestLinuxSlotsApartFromMacOS(t *testing.T) {
	host := t.TempDir()
	s, err := linuxSlots.take(host, "app session")
	if err != nil {
		t.Fatal(err)
	}
	if s.proxySlot() != proxy.MacVMSlots || proxySlotPath(host, s.proxySlot()) != s.path(host) {
		t.Errorf("Linux slot 0 is proxy slot %d at %s", s.proxySlot(), proxySlotPath(host, s.proxySlot()))
	}
	if idle, err := othersIdle(host, ""); err != nil || !idle {
		t.Errorf("othersIdle with a Linux VM running: %v, %v; want idle, so vm-pf goes down", idle, err)
	}
	if held, _ := macSlots.held(host); len(held) != 0 {
		t.Errorf("a Linux VM took a macOS slot: %q", held)
	}
	s.release()
}

// The memory cap (D-402): a slot is held only while every VM's memory and this one's fit; a holder that names
// no memory counts as the VM asking; the refusal names the holders and frees the slot it took.
func TestLinuxMemoryCap(t *testing.T) {
	if used, over := (memCap{limit: 8, mine: 4}).over([]string{"a session, 2 GiB, pid 1", "b verify, pid 2"}); used != 6 || !over {
		t.Errorf("over = %d, %v; want 2 GiB plus the unknown holder counted as 4, over 8", used, over)
	}
	host := t.TempDir()
	a, err := linuxSlots.take(host, "app-1 session, 4 GiB")
	if err != nil {
		t.Fatal(err)
	}
	defer a.release()
	_, why, err := linuxSlots.tryMem(host, "app-2 session", memCap{limit: 6, mine: 4})
	if err != nil || !strings.Contains(why, "vm_mem 6 GiB") || !strings.Contains(why, "app-1 session") {
		t.Errorf("over the cap: %q, %v", why, err)
	}
	if held, _ := linuxSlots.held(host); len(held) != 1 {
		t.Errorf("a refused start kept its slot: %q", held)
	}
	b, why, err := linuxSlots.tryMem(host, "app-2 session", memCap{limit: 8, mine: 4})
	if err != nil || why != "" {
		t.Fatalf("under the cap: %q, %v", why, err)
	}
	defer b.release()
	if n, ok := slotfile.MemOf(strings.Join(func() []string { h, _ := linuxSlots.held(host); return h }(), "|")); !ok || n != 4 {
		t.Errorf("holder lines do not record the VM's memory: %d %v", n, ok)
	}
}

// The one budget (D-650): macOS, Linux and proxy VMs count against each other, whichever pool the next VM is for, and a
// refused start keeps no slot.
func TestMemoryCapCountsEveryPool(t *testing.T) {
	host := t.TempDir()
	testinstance.HoldSlot(t, host, "vm/slots", "0", "ios-1a2b3c session, 8 GiB, pid 1")
	testinstance.HoldSlot(t, host, "vm/linux-slots", "0", "web-4d5e6f session, 6 GiB, pid 2")
	testinstance.HoldSlot(t, host, "vm/proxy-slots", "0", "proxy VM of the default instance, 2 GiB, pid 3")
	for _, p := range sessionPools {
		_, why, err := p.tryMem(host, "app session", memCap{limit: 19, mine: 4})
		if err != nil || !strings.Contains(why, "VM memory cap reached (vm_mem 19 GiB)") || !strings.Contains(why, "16 GiB in use") {
			t.Errorf("%s of 4 GiB beside 16 under 19: %q, %v; want it refused", p.what, why, err)
		}
		for _, holder := range []string{"ios-1a2b3c session", "web-4d5e6f session", "proxy VM of the default instance"} {
			if !strings.Contains(why, holder) {
				t.Errorf("%s: the refusal %q does not name %s", p.what, why, holder)
			}
		}
		if held, err := p.held(host); err != nil || len(held) != 1 {
			t.Errorf("%s: a refused start kept its slot: %q, %v", p.what, held, err)
		}
		s, why, err := p.tryMem(host, "app session", memCap{limit: 20, mine: 4})
		if err != nil || why != "" {
			t.Errorf("%s of 4 GiB beside 16 under 20: %q, %v; want it to fit", p.what, why, err)
			continue
		}
		s.release()
	}
}

// ReadSlotUse names every held VM slot of the three pools with its memory, takes none and creates nothing.
func TestReadSlotUse(t *testing.T) {
	host := t.TempDir()
	if u, err := ReadSlotUse(host); err != nil || len(u.MacOS.Holders)+len(u.Linux.Holders)+len(u.Proxy.Holders) != 0 ||
		u.MacOS.Slots != proxy.MacVMSlots || u.Linux.Slots != proxy.LinuxVMSlots {
		t.Fatalf("an empty host: %+v, %v", u, err)
	}
	if exists(filepath.Join(host, "vm")) {
		t.Error("reading made the slot directories")
	}
	testinstance.HoldSlot(t, host, "vm/slots", "1", slotfile.Sized("app session", 16)+", pid 1")
	testinstance.HoldSlot(t, host, "vm/linux-slots", "0", slotfile.Sized("web session", 6)+", pid 2, instance it")
	testinstance.HoldSlot(t, host, "vm/proxy-slots", "0", "")
	u, err := ReadSlotUse(host)
	if err != nil || !slices.Equal(u.MacOS.Holders, []SlotHolder{{"app session, 16 GiB, pid 1", 16}}) ||
		!slices.Equal(u.Linux.Holders, []SlotHolder{{"web session, 6 GiB, pid 2, instance it", 6}}) ||
		!slices.Equal(u.Proxy.Holders, []SlotHolder{{}}) {
		t.Errorf("use %+v, %v", u, err)
	}
	if s, err := linuxSlots.take(host, "next session"); err != nil || s.n != 1 {
		t.Errorf("a start after the reading: slot %d, %v; want the first free one", s.n, err)
	} else {
		s.release()
	}
}

// The Linux layout's commands use the Linux guest's paths and tools, never the macOS guest's, and every script parses.
func TestLinuxLayoutCommands(t *testing.T) {
	l := &linuxLayout
	cmds := []string{l.installScript(), l.mcpFileScript(), l.siblingsScript(), l.selfCheck(), l.filterProbe(),
		l.homeTarCommand(nil), l.repoTarCommand(), l.toolCommand([]string{"bash"}), l.envAndCleanCommand(), l.homeSeedCommand(),
		l.selfCheckCommand(proxy.NetDev, true, proxy.ClassOf(tool.ToolShell, false), nil), l.verifyScript(),
		l.containerToolCommand(containerRun{image: "sha256:x", shm: 1 << 30}, []string{"bash"})}
	for _, c := range cmds {
		for _, bad := range []string{"/Users", "/private/var", "wheel", "/usr/sbin/chown", "stat -f", "nc -z -G", "^$d"} {
			if strings.Contains(c, bad) {
				t.Errorf("a Linux guest command names %q:\n%s", bad, c)
			}
		}
	}
	for _, s := range []string{l.installScript(), l.mcpFileScript(), l.siblingsScript(), l.selfCheck(), filterScriptNFT, homeTarScriptGNU, toolScript(l.env),
		containerScript, containerToolScript(l.env)} {
		if out, err := exec.Command("/bin/bash", "-n", "-c", s).CombinedOutput(); err != nil {
			t.Errorf("bash -n: %v\n%s\n%s", err, out, s)
		}
	}
	if !strings.Contains(l.homeTarCommand(nil), "--anchored") || l.context != "/var/lib/emu-context" || l.repo != "/home/agent/work/repo" {
		t.Errorf("layout: context %s, repo %s", l.context, l.repo)
	}
}

// A VM bigger than the whole memory cap can never start: refused at once, even with --wait, never queued.
func TestLinuxVMBiggerThanTheCapNeverQueues(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := linuxSlots.sessionSlot(ctx, newAutoClock(), t.TempDir(), "app session", true, "", &memCap{limit: 4, mine: 6}, nil)
	if err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), "needs 6 GiB, vm_mem allows 4 GiB") {
		t.Fatalf("err %v (ctx %v); want the size refused at once, naming vm_mem", err, ctx.Err())
	}
}

// vm_mem above the host's memory is warned about with both numbers; at or below it, unset, or with a host whose
// memory cannot be read, nothing is said.
func TestMemOverHost(t *testing.T) {
	host := func() (uint64, error) { return 36 * uint64(sys.GiB), nil }
	unread := func() (uint64, error) { return 0, errors.New("no sysctl") }
	for _, tc := range []struct {
		policy string
		host   func() (uint64, error)
		want   []string
	}{
		{"vm_mem = \"64g\"\n", host, []string{"vm_mem is 64g", "36g of memory", "fix: "}},
		{"vm_mem = \"36g\"\n", host, nil},
		{"", host, nil},
		{"vm_mem = \"64g\"\n", unread, nil},
	} {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "policy.toml"), tc.policy)
		got := memOverHost(dir, tc.host)
		if (got == "") != (tc.want == nil) {
			t.Errorf("%q: %q; want %q", tc.policy, got, tc.want)
		}
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%q: %q does not say %q", tc.policy, got, w)
			}
		}
	}
}

// A VM session's start, on either route, warns when vm_mem exceeds the host's memory, and goes on.
func TestSessionStartWarnsOfMemOverHost(t *testing.T) {
	for _, plat := range []*platform{&macOS, &linux} {
		t.Run(plat.name, func(t *testing.T) { sessionStartWarnsOfMemOverHost(t, plat) })
	}
}

func sessionStartWarnsOfMemOverHost(t *testing.T, plat *platform) {
	t.Helper()
	r := newRig(t)
	r.d.plat = plat
	r.d.fx.hostMem = func() (uint64, error) { return 16 * uint64(sys.GiB), nil } // the rig's vm_mem is 32g
	s := &session{d: r.d, p: sessionPlan{slug: r.slug, size: vmSize{cpus: 2, memGB: 4}}}
	var err error
	out := captureStderr(t, func() { err = s.takeSlot(context.Background(), "session", false) })
	if err != nil {
		t.Fatal(err)
	}
	defer s.slot.release()
	if !strings.Contains(out, "warning: vm_mem is 32g") || !strings.Contains(out, "16g of memory") {
		t.Errorf("stderr %q; want a warning naming both sizes", out)
	}
}

// emu vm doctor's Linux part names each thing a Linux VM would lack: a golden, its host key pin, image sources
// matching this emu's, the keys. A macOS golden is no Linux one: every session of a macOS host leaves through the
// proxy VM, which clones the Linux golden (D-511, D-512).
func TestLinuxDoctor(t *testing.T) {
	const want, wantImage = "0123456789abcdef", "abcdef0123456789"
	images := func(assets string) goldenImages {
		return goldenImages{Base: goldenImage{Ref: "emu:latest", Host: testImageID("1"), Guest: testImageID("2"), Assets: assets}}
	}
	setup := func(t *testing.T, pin, assets string, keys bool, image string) (linuxKeys, string) {
		t.Helper()
		vmDir, k := t.TempDir(), linuxKeys{dir: t.TempDir()}
		if pin != "" {
			g := filepath.Join(vmDir, linuxGoldenPrefix+"abcdef012345.bundle")
			if err := os.Mkdir(g, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := markSSHOverVsock(g); err != nil {
				t.Fatal(err)
			}
			writeFile(t, linuxKnownHosts(g), pin)
			if assets != "" {
				writeFile(t, linuxGoldenAssets(g), assets+"\n")
			}
			if image != "" {
				if err := writeGoldenImages(g, images(image)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if keys {
			for _, f := range []string{k.admin(), k.admin() + ".pub", k.agent(), k.agent() + ".pub"} {
				writeFile(t, f, "k\n")
			}
		}
		return k, vmDir
	}
	good := hostKeyAlias + " " + goldenHostKey + "\n"
	k, vmDir := setup(t, good, want, true, wantImage)
	if p := linuxRouteProblems(k, vmDir, want, wantImage); len(p) != 0 {
		t.Errorf("a good golden: problems %q", p)
	}
	if err := os.Remove(filepath.Join(vmDir, linuxGoldenPrefix+"abcdef012345.bundle", vsockFile)); err != nil {
		t.Fatal(err)
	}
	if p := linuxRouteProblems(k, vmDir, want, wantImage); len(p) != 1 || !strings.Contains(p[0], "too old for this emu") || !strings.Contains(p[0], "(run: emu vm golden linux)") {
		t.Errorf("a golden without ssh over vsock: problems %q", p)
	}
	k, vmDir = setup(t, "", "", true, "")
	if err := os.Mkdir(filepath.Join(vmDir, testGolden), 0o700); err != nil {
		t.Fatal(err)
	}
	if p := linuxRouteProblems(k, vmDir, want, wantImage); !strings.Contains(strings.Join(p, "\n"), "no Linux golden") {
		t.Errorf("a macOS golden without a Linux one: problems %q; want the missing Linux golden named", p)
	}
	for _, tc := range []struct {
		name, pin, assets, image string
		keys                     bool
		want                     string
	}{
		{name: "no golden", keys: true, want: "vm_dir holds no Linux golden (run: emu vm golden linux)"},
		{name: "no pin", pin: "\n", assets: want, image: wantImage, keys: true, want: "pins no host key for " + hostKeyAlias},
		{name: "no image sources", pin: good, image: wantImage, keys: true, want: "records no image sources"},
		{name: "other image sources", pin: good, assets: "fedcba9876543210", image: wantImage, keys: true, want: "was made from Linux image sources fedcba9876543210, this emu's are " + want},
		{name: "no session image", pin: good, assets: want, keys: true, want: "holds no session image (run: emu vm golden linux)"},
		{name: "stale session image", pin: good, assets: want, image: "fedcba9876543210", keys: true,
			want: "holds an older session image, emu:latest\n  assets: image fedcba9876543210, this emu " + wantImage + " (image.pin) (run: emu vm golden linux)"},
		{name: "no keys", pin: good, assets: want, image: wantImage, want: "admin_ed25519 is missing"},
	} {
		k, vmDir := setup(t, tc.pin, tc.assets, tc.keys, tc.image)
		if p := linuxRouteProblems(k, vmDir, want, wantImage); !strings.Contains(strings.Join(p, "\n"), tc.want) {
			t.Errorf("%s: problems %q; want %q", tc.name, p, tc.want)
		}
	}
}

// A session's default mem follows the memory cap (D-706): it leaves room for the proxy VM and is never above 6 GiB. The
// default session is then admitted on an 8 GB host, and the note names the smaller size.
func TestLinuxDefaultMemFollowsTheCap(t *testing.T) {
	for _, tc := range []struct {
		name, policy   string
		hostGiB        uint64
		want, sessions uint64 // GiB, and how many such sessions fit
		noted          bool
	}{
		{"8 GB host", "", 8, 2, 1, true},
		{"12 GB host", "", 12, 4, 1, true},
		{"16 GB host", "", 16, 6, 1, false},
		{"32 GB host", "", 32, 6, 2, false},
		{"64 GB host", "", 64, 6, 5, false},
		{"vm_mem on a large host", "vm_mem = \"5g\"\n", 64, 3, 1, true},
		{"mem set", "mem = \"1g\"\n", 8, 1, 2, true},
	} {
		if tc.sessions > proxy.LinuxVMSlots {
			tc.sessions = proxy.LinuxVMSlots
		}
		c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), HostStateDir: t.TempDir()}
		writeFile(t, filepath.Join(c.ConfigDir, "policy.toml"), tc.policy)
		d := NewLinux(c)
		d.fx.hostMem = func() (uint64, error) { return tc.hostGiB * uint64(sys.GiB), nil }
		size, err := d.sizeFor(driver.RunOptions{}, "")
		if err != nil || size.memGB != tc.want {
			t.Errorf("%s: %d GiB, %v; want %d", tc.name, size.memGB, err, tc.want)
			continue
		}
		if def := d.Defaults(); (def.MemNote != "") != tc.noted {
			t.Errorf("%s: note %q", tc.name, def.MemNote)
		}
		mem, err := d.memCap(size, true)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		var held uint64
		for ; ; held++ {
			s, full, err := linuxSlots.tryMem(c.HostStateDir, "app session", *mem)
			if err != nil {
				t.Fatal(err)
			}
			if full != "" {
				break
			}
			defer s.release()
		}
		detail, problem := d.sessionRoom()
		if held != tc.sessions || problem != "" || !strings.Contains(detail, fmt.Sprintf("room for %d ", tc.sessions)) {
			t.Errorf("%s: %d sessions admitted, doctor says %q, problem %q; want %d", tc.name, held, detail, problem, tc.sessions)
		}
	}
}

// A mem no session can start with is a problem that names both keys.
func TestSessionRoomNamesAMemThatNeverFits(t *testing.T) {
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	writeFile(t, filepath.Join(c.ConfigDir, "policy.toml"), "mem = \"16g\"\nvm_mem = \"8g\"\n")
	if _, problem := NewLinux(c).sessionRoom(); !strings.Contains(problem, "mem of 16 GiB") || !strings.Contains(problem, "8 GiB (vm_mem)") {
		t.Errorf("problem %q", problem)
	}
}
