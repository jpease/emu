package vm

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/tool"
)

// The Linux VM slots are a pool of their own (D-402): MACs apart from the macOS slots', the proxy's slots after the
// macOS ones, and the vm-pf rules' idle check counts both pools.
func TestLinuxSlotsApartFromMacOS(t *testing.T) {
	host := t.TempDir()
	seen := map[string]bool{}
	for _, p := range pools {
		for n := range p.count {
			m := p.mac(n)
			if seen[m] || normMAC(m) != m {
				t.Errorf("%s slot %d: MAC %s repeated or not normal", p.what, n, m)
			}
			seen[m] = true
		}
	}
	if linuxSlots.mac(0) != "02:65:6d:75:02:01" {
		t.Errorf("Linux slot 0's MAC %s", linuxSlots.mac(0))
	}
	s, err := linuxSlots.take(host, "app session")
	if err != nil {
		t.Fatal(err)
	}
	if s.proxySlot() != proxy.MacVMSlots || proxySlotPath(host, s.proxySlot()) != s.path(host) {
		t.Errorf("Linux slot 0 is proxy slot %d at %s", s.proxySlot(), proxySlotPath(host, s.proxySlot()))
	}
	if idle, err := othersIdle(host, ""); err != nil || idle {
		t.Errorf("othersIdle with a Linux VM running: %v, %v; want busy, so vm-pf stays up", idle, err)
	}
	if idle, err := othersIdle(host, s.path(host)); err != nil || !idle {
		t.Errorf("othersIdle for the Linux VM itself: %v, %v", idle, err)
	}
	if held, err := HeldSlots(host); err != nil || len(held) != 1 || !strings.HasPrefix(held[0], "app session") {
		t.Errorf("HeldSlots %q, %v; want the Linux slot for the machine cap", held, err)
	}
	if held, _ := macSlots.held(host); len(held) != 0 {
		t.Errorf("a Linux VM took a macOS slot: %q", held)
	}
	s.release()
}

// The memory cap (D-402): a slot is held only while every Linux VM's memory and this one's fit; a holder that names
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
	if err != nil || !strings.Contains(why, "memory cap of 6 GiB") || !strings.Contains(why, "app-1 session") {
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
	if n, ok := memOf(strings.Join(func() []string { h, _ := linuxSlots.held(host); return h }(), "|")); !ok || n != 4 {
		t.Errorf("holder lines do not record the VM's memory: %d %v", n, ok)
	}
}

// The Linux layout's commands use the Linux guest's paths and tools, never the macOS guest's, and every script parses.
func TestLinuxLayoutCommands(t *testing.T) {
	l := &linuxLayout
	cmds := []string{l.installScript(), l.mcpFileScript(), l.siblingsScript(), l.selfCheck(), l.filterProbe(),
		l.homeTarCommand(nil), l.repoTarCommand(), l.toolCommand([]string{"bash"}), l.envAndCleanCommand(), l.homeSeedCommand(),
		l.selfCheckCommand(proxy.NetDev, proxy.ClassOf(tool.ToolShell, false)), l.verifyScript(),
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
	_, err := linuxSlots.sessionSlot(ctx, newAutoClock(), t.TempDir(), "app session", true, &memCap{limit: 4, mine: 6})
	if err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), "needs 6 GiB, more than linux_vm_mem's 4 GiB") {
		t.Fatalf("err %v (ctx %v); want the size refused at once, naming linux_vm_mem", err, ctx.Err())
	}
}

// The proxy VM, and so a Linux golden, is needed once either VM route is in use (D-511): with linux_route = "vm", or
// with a macOS golden in vm_dir, whose sessions leave through it too; with neither, the doctors leave it out.
func TestUsesProxyVM(t *testing.T) {
	vmDir := t.TempDir()
	for _, tc := range []struct {
		name string
		p    *policy.Policy
		want bool
	}{
		{"no VM route", &policy.Policy{}, false},
		{"vm_dir without a golden", &policy.Policy{VMDir: vmDir}, false},
		{"the Linux VM route", &policy.Policy{LinuxVMRoute: true}, true},
	} {
		if got := usesProxyVM(tc.p); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	if err := os.Mkdir(filepath.Join(vmDir, testGolden), 0o700); err != nil {
		t.Fatal(err)
	}
	if !usesProxyVM(&policy.Policy{VMDir: vmDir}) {
		t.Error("a macOS golden in vm_dir does not need the proxy VM")
	}
	want, wantImage := "0123456789abcdef", "fedcba9876543210"
	if applies, p := linuxRouteProblems(linuxKeys{dir: t.TempDir()}, vmDir, true, want, wantImage); !applies || !strings.Contains(strings.Join(p, "\n"), "no Linux golden") {
		t.Errorf("a macOS golden without a Linux one: applies %v, problems %q; want the missing Linux golden named", applies, p)
	}
}

// emu vm doctor's Linux part applies with the route on or a Linux golden in vm_dir, and names each thing a Linux VM
// session would lack: vm_dir, a golden, its host key pin, image sources matching this emu's, the keys.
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
	if applies, _ := linuxRouteProblems(linuxKeys{dir: t.TempDir()}, t.TempDir(), false, want, wantImage); applies {
		t.Error("applies with the route off and no Linux golden")
	}
	k, vmDir := setup(t, good, want, true, wantImage)
	if applies, p := linuxRouteProblems(k, vmDir, false, want, wantImage); !applies || len(p) != 0 {
		t.Errorf("a good golden with the route off: applies %v, problems %q", applies, p)
	}
	for _, tc := range []struct {
		name, pin, assets, image string
		keys, noVMDir            bool
		want                     string
	}{
		{name: "no vm_dir", keys: true, noVMDir: true, want: "vm_dir is unset"},
		{name: "no golden", keys: true, want: "vm_dir holds no Linux golden (run: emu vm golden linux)"},
		{name: "no pin", pin: "\n", assets: want, image: wantImage, keys: true, want: "pins no host key for " + hostKeyAlias},
		{name: "no image sources", pin: good, image: wantImage, keys: true, want: "records no image sources"},
		{name: "other image sources", pin: good, assets: "fedcba9876543210", image: wantImage, keys: true, want: "was made from Linux image sources fedcba9876543210, this emu's are " + want},
		{name: "no session image", pin: good, assets: want, keys: true, want: "holds no session image (made before emu loaded one into the Linux golden) (run: emu vm golden linux)"},
		{name: "stale session image", pin: good, assets: want, image: "fedcba9876543210", keys: true,
			want: "holds the session image emu:latest built from image sources fedcba9876543210, this emu's are " + wantImage + " (image.pin) (run: emu vm golden linux)"},
		{name: "no keys", pin: good, assets: want, image: wantImage, want: "admin_ed25519 is missing"},
	} {
		k, vmDir := setup(t, tc.pin, tc.assets, tc.keys, tc.image)
		if tc.noVMDir {
			vmDir = ""
		}
		applies, p := linuxRouteProblems(k, vmDir, true, want, wantImage)
		if !applies || len(p) == 0 || !strings.Contains(strings.Join(p, "\n"), tc.want) {
			t.Errorf("%s: applies %v, problems %q; want %q", tc.name, applies, p, tc.want)
		}
	}
}
