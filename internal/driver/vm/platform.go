package vm

import (
	"errors"
	"fmt"
	"io/fs"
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
// installs. The Linux guest's admin is admin (D-391); the macOS guest's is the account its Setup Assistant made, here
// the newest base's. A clone of a golden takes goldenAdmin, and a running or leftover clone cloneAdmin over this.
func (d *Driver) admin() (login, error) {
	if d.plat.linux {
		return login{user: linuxAdmin, key: d.linuxKeys().admin()}, nil
	}
	name, err := d.keys().readAdminUser()
	return login{user: name, key: d.keys().admin()}, err
}

// linuxAdmin is the Linux guest's admin account (D-391).
const linuxAdmin = "admin"

// goldenAdmin is admin for a clone of golden: a macOS golden's account is its own base's (D-810).
func (d *Driver) goldenAdmin(golden string) (login, error) {
	if d.plat.linux {
		return d.admin()
	}
	name, err := d.keys().goldenAdminUser(golden)
	return login{user: name, key: d.keys().admin()}, err
}

// goldenKnown is the known_hosts file that pins the host key every clone of golden boots with.
func (d *Driver) goldenKnown(golden string) string {
	if d.plat.linux {
		return goldenKnownHosts(golden)
	}
	return d.keys().goldenKnown(golden)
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
		fi, err := os.Stat(goldenKnownHosts(m.golden(n)))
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
	return err != nil && !os.IsNotExist(err) || newest(gs) != ""
}

// notSetUp says why this platform's VM route does not exist yet: the vm_dir the policy names is missing, or vm_dir holds
// no golden image. It is checked before the proxy starts, so a repo that only needs another route does not wait for
// compose first. Empty when the route is set up.
func (d *Driver) notSetUp(vmDir string) string {
	if _, err := os.Stat(vmDir); errors.Is(err, fs.ErrNotExist) && !isDefaultVMDir(vmDir) {
		return missingVMDir(vmDir)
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
// otherwise, less memory where the cap is small (linuxDefaults), and no less than linuxMinMemGB.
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
	def := d.Defaults()
	p.Apply(&o, repoRoot, def)
	mem := def.Mem
	if o.Mem != nil {
		mem = *o.Mem
	}
	if o.CPUs == "" {
		o.CPUs = linuxDefaultCPUs
	}
	return sizeOf(&mem, o.CPUs, linuxMinMemGB, "a Linux VM")
}

// linuxDefaults are a Linux VM session's defaults, with the container route's shm. Its mem is linuxDefaultMem, or what
// the memory cap leaves beside the proxy VM where that is less, so that one default session always fits (D-706). A cap
// that cannot be read changes nothing here: the session's start reports it (memCap).
func (d *Driver) linuxDefaults(shm sys.Mem) driver.Defaults {
	def := driver.Defaults{Mem: linuxDefaultMem, Shm: shm}
	limit, _, err := vmMemCapGB(d.c.ConfigDir, d.fx.hostMem)
	if err != nil {
		return def
	}
	mem := sys.Mem(max(limit, proxyVMMemGB+linuxMinMemGB)-proxyVMMemGB) * sys.Mem(sys.GiB)
	if mem < def.Mem {
		def.Mem = mem
		def.MemNote = fmt.Sprintf("mem defaults to %s on this host, not %s\n  emu's VMs may use %d GiB in all (vm_mem), and the proxy VM takes %d\n  a build that needs more may run out of memory",
			mem, linuxDefaultMem, limit, proxyVMMemGB)
	}
	return def
}

// VMMemCapGB is the memory in GiB all VMs may hold at once (D-402): the policy's vm_mem, else half the host's memory
// (fromPolicy false).
func VMMemCapGB(configDir string) (limit uint64, fromPolicy bool, err error) {
	return vmMemCapGB(configDir, hostMemory)
}

// vmMemCapGB is VMMemCapGB on a host of hostMem bytes of memory.
func vmMemCapGB(configDir string, hostMem func() (uint64, error)) (limit uint64, fromPolicy bool, err error) {
	p, err := policy.LoadGlobalPolicy(configDir)
	if err != nil {
		return 0, false, err
	}
	if limit = uint64(p.VMMem / sys.Mem(sys.GiB)); limit != 0 {
		return limit, true, nil
	}
	host, err := hostMem()
	if err != nil {
		return 0, false, sys.Errorf("cannot read the host's memory (%v); set vm_mem in policy.toml", err)
	}
	return host / uint64(sys.GiB) / 2, false, nil
}

// SessionRoom is emu doctor's look at the VMs' memory cap: the cap and how many Linux VM sessions of the global mem, or
// its default, fit at once beside the proxy VM, or the problem when none does.
func SessionRoom(c *config.Config) (detail, problem string) { return NewLinux(c).sessionRoom() }

func (d *Driver) sessionRoom() (detail, problem string) {
	limit, fromPolicy, err := vmMemCapGB(d.c.ConfigDir, d.fx.hostMem)
	if err != nil {
		return "", err.Error()
	}
	size, err := d.sizeFor(driver.RunOptions{}, "")
	if err != nil {
		return "", err.Error()
	}
	source := "half the host's memory"
	if fromPolicy {
		source = "vm_mem"
	}
	room := fmt.Sprintf("%d GiB (%s)", limit, source)
	if size.memGB+proxyVMMemGB > limit {
		return "", fmt.Sprintf("no session with a mem of %d GiB fits beside the %d GiB proxy VM: the VMs may use %s", size.memGB, proxyVMMemGB, room)
	}
	n := min((limit-proxyVMMemGB)/size.memGB, uint64(d.plat.slots.count))
	return fmt.Sprintf("%s: room for %d Linux VM session(s) with a mem of %d GiB", room, n, size.memGB), ""
}

// memOverHost warns of a policy vm_mem above the host's memory (hostMem, in bytes), which then caps nothing;
// "" when it fits, is unset or either cannot be read (the start that needs them says so).
func memOverHost(configDir string, hostMem func() (uint64, error)) string {
	p, err := policy.LoadGlobalPolicy(configDir)
	if err != nil || p.VMMem == 0 {
		return ""
	}
	host, err := hostMem()
	if err != nil || uint64(p.VMMem) <= host {
		return ""
	}
	return fmt.Sprintf("vm_mem is %s, but this host has %s of memory\n  fix: lower vm_mem in policy.toml",
		p.VMMem, sys.Mem(host))
}

// memCap is the memory cap (VMMemCapGB) for a VM of size. One that uses the instance's proxy VM (proxied) also counts
// that VM (D-464): in what can ever fit, and reserved while it holds no slot.
func (d *Driver) memCap(size vmSize, proxied bool) (*memCap, error) {
	limit, _, err := vmMemCapGB(d.c.ConfigDir, d.fx.hostMem)
	if err != nil {
		return nil, err
	}
	c := &memCap{limit: limit, mine: size.memGB}
	if proxied {
		c.proxy = proxyVMMemGB
		if st, up, err := d.proxyVM().status(); err != nil || !up || !st.Ready {
			c.reserve = proxyVMMemGB
		}
	}
	return c, c.tooBig()
}
