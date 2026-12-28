package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// platform is what the guest OS changes in the VM driver (D-400). New's driver runs the macOS VM route's sessions in
// clones of the macOS golden; NewLinux's runs the Linux VM route's in clones of emu's Linux golden (emu vm golden
// linux). Both boot with emu-vm, give the guest the session's ssh tunnel to the proxy as its only way out, and keep the
// workspace in a store of their own between sessions. A macOS guest has a NIC, which the vm-pf rules and its own filter
// confine; a Linux guest has none (linux_vsock.go).
type platform struct {
	kind      workspace.Kind
	name      string // "macOS", "Linux": in messages
	linux     bool
	lay       layout
	slots     *slotPool
	clonesDir string // vm_dir's directory of this platform's session clones
	storeDir  string // the store's directory under <StateDir>/vm
	setUp     string // the command that makes the golden sessions clone
}

var (
	macOS = platform{kind: workspace.KindMacOS, name: "macOS", lay: macLayout, slots: &macSlots, clonesDir: "sessions",
		storeDir: "ws", setUp: "emu vm golden create"}
	linux = platform{kind: workspace.KindLinuxVM, name: "Linux", linux: true, lay: linuxLayout, slots: &linuxSlots,
		clonesDir: "linux-sessions", storeDir: "linux-ws", setUp: "emu vm golden linux"}
)

// NewLinux is the Linux VM route's driver on this host: the macOS VM driver's design, with emu's Linux golden.
func NewLinux(c *config.Config) *Driver {
	d := New(c)
	d.plat = &linux
	return d
}

// lay is the session's guest layout.
func (s *session) lay() *layout { return &s.d.plat.lay }

// clones is the directory of the platform's session clones in vmDir.
func (p *platform) clones(vmDir string) clones {
	if vmDir == "" {
		return clones{}
	}
	return clones{dir: filepath.Join(vmDir, p.clonesDir)}
}

// clones is the directory of the driver's session clones in vmDir.
func (d *Driver) clones(vmDir string) clones { return d.plat.clones(vmDir) }

// linuxKeys is the Linux goldens' host-side keys.
func (d *Driver) linuxKeys() linuxKeys {
	return linuxKeys{dir: filepath.Join(d.c.ConfigDir, "vm", "linux")}
}

// agent is the guest's agent login: the account sessions run as.
func (d *Driver) agent() login {
	if d.plat.linux {
		return login{user: agentUser, key: d.linuxKeys().agent()}
	}
	return login{user: agentUser, key: d.keys().agent()}
}

// admin is the guest admin's login: a session's identity check and self-check, its refresh steps and its root
// installs. The Linux guest's admin is admin (D-391); the macOS guest's is the account its Setup Assistant made.
func (d *Driver) admin() (login, error) {
	if d.plat.linux {
		return login{user: linuxAdmin, key: d.linuxKeys().admin()}, nil
	}
	name, err := d.keys().readAdminUser()
	return login{user: name, key: d.keys().admin()}, err
}

// linuxAdmin is the Linux guest's admin account (D-391).
const linuxAdmin = "admin"

// goldenKnown is the known_hosts file that pins the host key every clone of golden boots with.
func (d *Driver) goldenKnown(golden string) string {
	if d.plat.linux {
		return linuxKnownHosts(golden)
	}
	return d.keys().known()
}

// golden is the golden sessions clone in vmDir: for macOS the newest, or the trial golden of that name when trial is
// set (golden); for Linux the newest Linux golden, which has no trial goldens.
func (d *Driver) golden(vmDir, trial string) (string, error) {
	if !d.plat.linux {
		return golden(vmDir, trial)
	}
	if trial != "" {
		return "", sys.Errorf("--golden %s: trial goldens are for macOS VMs only", trial)
	}
	g, err := newestLinuxGolden(images{dir: vmDir})
	if err != nil {
		return "", err
	}
	if g == "" {
		return "", sys.Refuse(fmt.Sprintf("no Linux golden image in %s", vmDir), "emu vm golden linux")
	}
	return images{dir: vmDir}.golden(g), nil
}

// linuxGoldenPattern matches linuxGoldenName's output.
var linuxGoldenPattern = regexp.MustCompile(`^` + linuxGoldenPrefix + `[0-9a-f]{12}\.bundle$`)

// linuxGoldens lists the Linux goldens in vm_dir whose host key pin exists (publishLinuxGolden writes it first), oldest
// first by when the pin was written: the golden's publication.
func linuxGoldens(m images) ([]string, error) {
	names, err := m.bundles(linuxGoldenPattern)
	if err != nil {
		return nil, err
	}
	at := map[string]time.Time{}
	var out []string
	for _, n := range names {
		fi, err := os.Stat(linuxKnownHosts(m.golden(n)))
		if err != nil {
			continue
		}
		at[n] = fi.ModTime()
		out = append(out, n)
	}
	slices.SortStableFunc(out, func(a, b string) int { return at[a].Compare(at[b]) })
	return out, nil
}

// newestLinuxGolden is the Linux golden sessions clone, "" when vm_dir has none.
func newestLinuxGolden(m images) (string, error) {
	gs, err := linuxGoldens(m)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return newest(gs), nil
}

// hasGolden reports whether vmDir holds a golden this platform's sessions can clone.
func (d *Driver) hasGolden(vmDir string) bool {
	m := images{dir: vmDir}
	if d.plat.linux {
		g, err := newestLinuxGolden(m)
		return err == nil && g != ""
	}
	gs, err := m.goldens()
	return err != nil || newest(gs) != ""
}

// notSetUp says why this platform's VM route does not exist yet: vm_dir is unset or holds no golden image. It is
// checked before the proxy starts, so a repo that only needs another route does not wait for compose first. Empty when
// the route is set up.
func (d *Driver) notSetUp(vmDir string) string {
	if vmDir == "" {
		return "vm_dir is not set in policy.toml (a directory on an APFS volume)"
	}
	if d.hasGolden(vmDir) {
		return ""
	}
	if d.plat.linux {
		return "no Linux golden image in " + vmDir + " (emu vm golden linux makes one)"
	}
	return "no golden image in " + vmDir + " (make one: emu vm golden create, then provision)"
}

// The Linux VM route's sizes (D-403): a session VM gets the container route's defaults unless the flags or policy say
// otherwise, and no less than linuxMinMemGB.
const (
	linuxDefaultMem  = sys.Mem(6 * sys.GiB)
	linuxDefaultCPUs = "3"
	linuxMinMemGB    = 1
)

// sizeFor is the VM size of a session of o on repoRoot. A macOS VM's comes from the flags or policy alone (vmSizeFor);
// a Linux VM's falls back to linuxDefaultMem and linuxDefaultCPUs.
func (d *Driver) sizeFor(o driver.RunOptions, repoRoot string) (vmSize, error) {
	if !d.plat.linux {
		return vmSizeFor(d.c, o, repoRoot)
	}
	p, err := policy.Load(d.c)
	if err != nil {
		return vmSize{}, err
	}
	p.Apply(&o, repoRoot, d.Defaults())
	mem := linuxDefaultMem
	if o.Mem != nil {
		mem = *o.Mem
	}
	if o.CPUs == "" {
		o.CPUs = linuxDefaultCPUs
	}
	return sizeOf(&mem, o.CPUs, linuxMinMemGB, "a Linux VM")
}

// LinuxVMMemCapGB is the memory in GiB the Linux VM route's VMs may hold at once (D-402): the policy's linux_vm_mem,
// else half the host's memory (fromPolicy false). It is what `emu doctor --task` weighs a repo's mem and machine_cap
// against.
func LinuxVMMemCapGB(configDir string) (limit uint64, fromPolicy bool, err error) {
	p, err := policy.LoadGlobalPolicy(configDir)
	if err != nil {
		return 0, false, err
	}
	if limit = uint64(p.LinuxVMMem / sys.Mem(sys.GiB)); limit != 0 {
		return limit, true, nil
	}
	host, err := hostMemory()
	if err != nil {
		return 0, false, sys.Errorf("cannot read the host's memory (%v); set linux_vm_mem in policy.toml", err)
	}
	return host / uint64(sys.GiB) / 2, false, nil
}

// linuxMemOverHost warns of a policy linux_vm_mem above the host's memory (hostMem, in bytes), which then caps nothing;
// "" when it fits, is unset or either cannot be read (the start that needs them says so).
func linuxMemOverHost(configDir string, hostMem func() (uint64, error)) string {
	p, err := policy.LoadGlobalPolicy(configDir)
	if err != nil || p.LinuxVMMem == 0 {
		return ""
	}
	host, err := hostMem()
	if err != nil || uint64(p.LinuxVMMem) <= host {
		return ""
	}
	return fmt.Sprintf("linux_vm_mem is %s, but this host has %s of memory\n  fix: lower linux_vm_mem in policy.toml",
		p.LinuxVMMem, sys.Mem(host))
}

// memCap is the Linux VM route's memory cap for a VM of size (D-402): the policy's linux_vm_mem, else half the host's
// memory; nil on the macOS VM route, whose two slots are its cap. A session's or verify run's VM (forSession) also
// counts its instance's proxy VM (D-464): in what can ever fit, and reserved while that proxy VM holds no slot.
func (d *Driver) memCap(size vmSize, forSession bool) (*memCap, error) {
	if !d.plat.linux {
		return nil, nil
	}
	limit, _, err := LinuxVMMemCapGB(d.c.ConfigDir)
	if err != nil {
		return nil, err
	}
	c := &memCap{limit: limit, mine: size.memGB}
	if forSession {
		c.proxy = proxyVMMemGB
		if st, up, err := d.proxyVM().status(); err != nil || !up || !st.Ready {
			c.reserve = proxyVMMemGB
		}
	}
	return c, c.tooBig()
}
