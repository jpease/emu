package vm

import (
	"os/exec"
	"strings"
	"testing"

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
		l.selfCheckCommand(proxy.NetDev, proxy.ClassOf(tool.ToolShell, false)), l.verifyScript()}
	for _, c := range cmds {
		for _, bad := range []string{"/Users", "/private/var", "wheel", "/usr/sbin/chown", "stat -f", "nc -z -G", "^$d"} {
			if strings.Contains(c, bad) {
				t.Errorf("a Linux guest command names %q:\n%s", bad, c)
			}
		}
	}
	for _, s := range []string{l.installScript(), l.mcpFileScript(), l.siblingsScript(), l.selfCheck(), filterScriptNFT, homeTarScriptGNU, toolScript(l.env)} {
		if out, err := exec.Command("/bin/bash", "-n", "-c", s).CombinedOutput(); err != nil {
			t.Errorf("bash -n: %v\n%s\n%s", err, out, s)
		}
	}
	if !strings.Contains(l.homeTarCommand(nil), "--anchored") || l.context != "/var/lib/emu-context" || l.repo != "/home/agent/work/repo" {
		t.Errorf("layout: context %s, repo %s", l.context, l.repo)
	}
}
