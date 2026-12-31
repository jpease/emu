package vm

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// images is the layout of vm_dir (docs/design/vm-driver.md 4.2). The base image is the installed macOS once its
// admin account is set up; goldens are provisioned clones of it, named by when they were made and by the
// digest of what provisioning put in them. The base and the goldens are never booted again once made: provisioning
// and doctor boot clones.
type images struct{ dir string }

const (
	baseBundle      = "base.bundle"
	partialBundle   = "base.partial.bundle" // the installed macOS until the base is made of it
	installedMarker = "emu-installed"       // in partialBundle once `emu-vm install` has succeeded
	ipswDir         = "ipsw"
)

func (m images) base() string              { return filepath.Join(m.dir, baseBundle) }
func (m images) partial() string           { return filepath.Join(m.dir, partialBundle) }
func (m images) golden(name string) string { return filepath.Join(m.dir, name) }

// scratch is a clone this process boots and deletes (provisioning, doctor), named so no two runs collide.
func (m images) scratch(what string) string { return m.scratchOf(what, os.Getpid()) }

// scratchOf is the scratch bundle what-PID.bundle of the process pid (a verify run's, verify.go).
func (m images) scratchOf(what string, pid int) string {
	return filepath.Join(m.dir, fmt.Sprintf("%s-%d.bundle", what, pid))
}

// goldenName names a golden by its publication time (UTC) and the digest of its inputs.
func goldenName(t time.Time, digest string) string {
	return "golden-" + t.UTC().Format("20060102-150405") + "-" + digest + ".bundle"
}

// goldenPattern matches goldenName's output; the timestamp makes name order the age order.
var goldenPattern = regexp.MustCompile(`^golden-[0-9]{8}-[0-9]{6}-([0-9a-f]{12})\.bundle$`)

// trialBundle names the trial golden NAME (emu vm golden provision --trial): a bundle that goldenPattern does not
// match, so it is never the newest golden and no provision prunes it. Only a session started with --golden NAME
// clones it.
func trialBundle(name string) string { return "trial-" + name + ".bundle" }

// trialPattern matches trialBundle's output.
var trialPattern = regexp.MustCompile(`^trial-([a-z0-9][a-z0-9-]*)\.bundle$`)

// goldens lists the golden bundles in vm_dir, oldest first.
func (m images) goldens() ([]string, error) { return m.bundles(goldenPattern) }

// trials lists the trial golden bundles in vm_dir by name.
func (m images) trials() ([]string, error) { return m.bundles(trialPattern) }

// bundles lists the directories in vm_dir whose names match pattern, sorted by name.
func (m images) bundles(pattern *regexp.Regexp) ([]string, error) {
	ents, err := os.ReadDir(m.dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && pattern.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// removeBundle deletes a golden or trial bundle and the files beside it, unless its lock is held (it is running, or
// the lock is unreadable). It says what it did; a failure to delete is reported, not returned.
// verb is "deleted the older" for prune, "deleted" otherwise.
func (m images) removeBundle(g, verb string) bool {
	b := m.golden(g)
	if held, err := lockHeld(b); err != nil || held {
		sys.Info("kept %s: it is running or its lock is unreadable", b)
		return false
	}
	if err := os.RemoveAll(b); err != nil {
		sys.Warn("could not delete %s: %v", b, err)
		return false
	}
	_ = os.Remove(m.macosFile(g))
	_ = os.Remove(m.treesFile(g))
	_ = os.Remove(m.clisFile(g))
	_ = os.Remove(goldenKnownHosts(b))
	_ = os.Remove(goldenAdminFile(b))
	_ = os.Remove(linuxGoldenAssets(b))
	_ = os.Remove(linuxGoldenImages(b))
	_ = os.Remove(b + sessionIDMarker)
	_ = os.Remove(b + ".session-id-read") // the marker of goldens made before the per-boot host key
	_ = os.Remove(b + ".session-id")      // the marker of older LaunchDaemon goldens
	sys.Info("%s %s", verb, b)
	return true
}

// newest is the golden sessions clone: the last of goldens, "" when there is none.
func newest(goldens []string) string {
	if len(goldens) == 0 {
		return ""
	}
	return goldens[len(goldens)-1]
}

// withDigest is the golden provisioned from the inputs with digest, "" when there is none.
func withDigest(goldens []string, digest string) string {
	for _, g := range goldens {
		if m := goldenPattern.FindStringSubmatch(g); m != nil && m[1] == digest {
			return g
		}
	}
	return ""
}

// listGoldens writes `emu vm golden ls`: each golden in m, oldest first, then the trial goldens, then the Linux goldens
// (emu vm golden linux), then the scratch bundles a provision, doctor, verify or open run made, with its publication
// (scratch: start) time and age, the guest's macOS ("linux" for a Linux golden), the digest of its inputs (a Linux
// golden's: of its disk archive and session images, linuxGoldenName) and its state. The newest golden of each OS is
// the one its sessions clone; held reports a bundle's emu-vm lock (lockHeld) and alive whether a pid runs (pidAlive).
func listGoldens(w io.Writer, m images, now time.Time, held func(bundle string) (bool, error), alive func(pid int) (bool, error)) error {
	gs, err := m.goldens()
	if err != nil {
		return err
	}
	ts, err := m.trials()
	if err != nil {
		return err
	}
	ls, err := linuxGoldens(m)
	if err != nil {
		return err
	}
	ss, err := m.scratches()
	if err != nil {
		return err
	}
	if len(gs) == 0 && len(ts) == 0 && len(ls) == 0 && len(ss) == 0 {
		_, err := fmt.Fprintf(w, "no golden image in %s\n  macOS: emu vm golden create, then provision\n  Linux: emu vm golden linux\n", m.dir)
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "GOLDEN\tPUBLISHED (UTC)\tAGE\tMACOS\tDIGEST\tSTATE")
	goldenRows(tw, m, gs, now, held)
	trialRows(tw, m, ts, now, held)
	linuxRows(tw, m, ls, now, held)
	scratchRows(tw, m, ss, now, held, alive)
	return tw.Flush()
}

// linuxRows writes a row to tw for each Linux golden in ls, the newest last: published when its host key pin was
// written (publishLinuxGolden).
func linuxRows(tw io.Writer, m images, ls []string, now time.Time, held func(bundle string) (bool, error)) {
	for _, g := range ls {
		var states []string
		if g == newest(ls) {
			states = append(states, "newest: Linux VM sessions clone it")
		}
		switch on, err := held(m.golden(g)); {
		case err != nil:
			states = append(states, "lock unreadable: "+err.Error())
		case on:
			states = append(states, "running")
		}
		if len(states) == 0 {
			states = append(states, "older (emu vm golden rm deletes it)")
		}
		var made time.Time
		if fi, err := os.Stat(goldenKnownHosts(m.golden(g))); err == nil {
			made = fi.ModTime().UTC()
		}
		digest := strings.TrimSuffix(strings.TrimPrefix(g, linuxGoldenPrefix), ".bundle")
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%dd\tlinux\t%s\t%s\n", g, made.Format(time.DateTime), int(now.Sub(made)/(24*time.Hour)), digest, strings.Join(states, ", "))
	}
}

// goldenRows writes a row to tw for each golden in gs, the newest last.
func goldenRows(tw io.Writer, m images, gs []string, now time.Time, held func(bundle string) (bool, error)) {
	for _, g := range gs {
		var states []string
		if g == newest(gs) {
			states = append(states, "newest: sessions clone it")
		}
		switch on, err := held(m.golden(g)); {
		case err != nil:
			states = append(states, "lock unreadable: "+err.Error())
		case on:
			states = append(states, "running")
		}
		if len(states) == 0 {
			states = append(states, "older (the next provision deletes it)")
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%dd\t%s\t%s\t%s\n", g, goldenTime(g).Format(time.DateTime), goldenAge(g, now), m.readMacOS(g), goldenPattern.FindStringSubmatch(g)[1], strings.Join(states, ", "))
	}
}

// trialRows writes a row to tw for each trial golden in ts.
func trialRows(tw io.Writer, m images, ts []string, now time.Time, held func(bundle string) (bool, error)) {
	for _, t := range ts {
		states := []string{"trial: emu run --golden " + trialPattern.FindStringSubmatch(t)[1]}
		if on, err := held(m.golden(t)); err != nil {
			states = append(states, "lock unreadable: "+err.Error())
		} else if on {
			states = append(states, "running")
		}
		var made time.Time
		if fi, err := os.Stat(m.golden(t)); err == nil {
			made = fi.ModTime().UTC()
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%dd\t%s\t-\t%s\n", t, made.Format(time.DateTime), int(now.Sub(made)/(24*time.Hour)), m.readMacOS(t), strings.Join(states, ", "))
	}
}

// scratchRows writes a row to tw for each scratch bundle in ss.
func scratchRows(tw io.Writer, m images, ss []string, now time.Time, held func(bundle string) (bool, error), alive func(pid int) (bool, error)) {
	for _, s := range ss {
		_, why := scratchStatus(m, s, alive, held)
		var made time.Time
		if fi, err := os.Stat(m.golden(s)); err == nil {
			made = fi.ModTime().UTC()
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%dd\t-\t-\t%s\n", s, made.Format(time.DateTime), int(now.Sub(made)/(24*time.Hour)), why)
	}
}

// keys are the host-side files under ~/.config/emu/vm (design 4.2): the admin key, used only to provision; the agent
// key, used by sessions and doctor; and the newest base's pinned host key and admin's short name.
type keys struct{ dir string }

func (k keys) admin() string     { return filepath.Join(k.dir, "admin_ed25519") }
func (k keys) agent() string     { return filepath.Join(k.dir, "agent_ed25519") }
func (k keys) known() string     { return filepath.Join(k.dir, "known_hosts") }
func (k keys) adminUser() string { return filepath.Join(k.dir, "admin-user") }

// goldenKnownHosts is the known_hosts file beside a golden or trial golden bundle that pins its host key.
func goldenKnownHosts(golden string) string { return golden + ".known_hosts" }

// goldenAdminFile is the file beside a macOS golden or trial golden bundle that names its admin account.
func goldenAdminFile(golden string) string { return golden + ".admin-user" }

// goldenKnown is the known_hosts file that pins the host key of the macOS golden bundle golden: its own record, since
// `golden create` rewrites known for a new base (D-810). A golden without one was made from the base known names.
func (k keys) goldenKnown(golden string) string {
	if f := goldenKnownHosts(golden); exists(f) {
		return f
	}
	return k.known()
}

// goldenAdminUser is the admin's short name in the macOS golden bundle golden, recorded as goldenKnown's pin is.
func (k keys) goldenAdminUser(golden string) (string, error) {
	if f := goldenAdminFile(golden); exists(f) {
		return readAdminName(f)
	}
	return k.readAdminUser()
}

// keepGoldenRecords writes the pin and the admin's name beside every golden and trial golden in m that has none, before
// a new base replaces them in k: a golden provisioned before emu recorded them was made from the base k names (D-810).
func (k keys) keepGoldenRecords(m images) error {
	gs, err := m.goldens()
	if err != nil {
		return err
	}
	trials, err := m.trials()
	if err != nil {
		return err
	}
	for _, f := range []struct {
		src    string
		record func(golden string) string
	}{{k.known(), goldenKnownHosts}, {k.adminUser(), goldenAdminFile}} {
		b, err := os.ReadFile(f.src)
		if errors.Is(err, fs.ErrNotExist) {
			continue // no earlier base
		}
		if err != nil {
			return err
		}
		for _, g := range slices.Concat(gs, trials) {
			if p := f.record(m.golden(g)); !exists(p) {
				if err := config.WriteAtomic(p, b, 0o600); err != nil {
					return fmt.Errorf("keep what %s was made from: %w", m.golden(g), err)
				}
			}
		}
	}
	return nil
}

// guestOSFile is the file `golden create` writes with the base's macOS version and build.
func (k keys) guestOSFile() string { return filepath.Join(k.dir, "guest-macos") }

// guestOS is the macOS a base or golden runs, as sw_vers reports it.
type guestOS struct{ version, build string }

func (o guestOS) known() bool { return o.version != "" && o.build != "" }

func (o guestOS) String() string {
	if !o.known() {
		return "unknown"
	}
	return o.version + " " + o.build
}

// parseSwVers reads the output of /usr/bin/sw_vers.
func parseSwVers(out string) (guestOS, error) {
	var o guestOS
	for _, line := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(line, ":")
		switch strings.TrimSpace(k) {
		case "ProductVersion":
			o.version = strings.TrimSpace(v)
		case "BuildVersion":
			o.build = strings.TrimSpace(v)
		}
	}
	if !osVersion.MatchString(o.version) || !osBuild.MatchString(o.build) {
		return guestOS{}, fmt.Errorf("sw_vers: no usable version and build in %.80q", out)
	}
	return o, nil
}

var (
	osVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
	osBuild   = regexp.MustCompile(`^[0-9A-Za-z]+$`)
)

// parseGuestOS reads a "VERSION BUILD" line as recordOS writes it; anything else is an unknown guest.
func parseGuestOS(b []byte) guestOS {
	f := strings.Fields(string(b))
	if len(f) != 2 || !osVersion.MatchString(f[0]) || !osBuild.MatchString(f[1]) {
		return guestOS{}
	}
	return guestOS{f[0], f[1]}
}

// readGuestOS is the macOS of the base `golden create` made, unknown for a base made before emu recorded it.
func (k keys) readGuestOS() guestOS {
	b, _ := os.ReadFile(k.guestOSFile())
	return parseGuestOS(b)
}

// macosFile is the sidecar beside a golden that records its macOS; vm_dir's goldens are directories, so it is not
// one, and the bundle itself stays as emu-vm made it.
func (m images) macosFile(golden string) string { return m.golden(golden) + ".macos" }

func (m images) readMacOS(golden string) guestOS {
	b, _ := os.ReadFile(m.macosFile(golden))
	return parseGuestOS(b)
}

// clisFile is the sidecar beside a golden that records its agent CLIs' versions (formatCLIs), like macosFile: emu run
// compares the host's CLI with what the golden runs, not with what the next provision would install (D-556).
func (m images) clisFile(golden string) string { return m.golden(golden) + ".clis" }

// formatCLIs is a clisFile: "TOOL VERSION" for each agent CLI among tools, sorted.
func formatCLIs(tools []policy.VMTool) string {
	var lines []string
	for _, t := range clipin.Tools() {
		pkg, _ := clipin.Package(t)
		if i := slices.IndexFunc(tools, func(v policy.VMTool) bool { return v.Name == pkg && isAgentCLI(v) }); i >= 0 {
			lines = append(lines, string(t)+" "+tools[i].Version+"\n")
		}
	}
	return strings.Join(lines, "")
}

// GoldenCLIs is the agent CLI versions of the newest macOS golden in vmDir (or of the trial golden trial), by tool, from
// its clisFile; ok is false when there is no golden or it records none (provisioned before emu recorded them).
func GoldenCLIs(vmDir, trial string) (versions map[tool.Tool]string, ok bool) {
	m := images{dir: vmDir}
	g := trialBundle(trial)
	if trial == "" {
		gs, err := m.goldens()
		if err != nil || newest(gs) == "" {
			return nil, false
		}
		g = newest(gs)
	}
	b, err := os.ReadFile(m.clisFile(g))
	if err != nil {
		return nil, false
	}
	versions = map[tool.Tool]string{}
	for line := range strings.Lines(string(b)) {
		name, v, found := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		t, err := clipin.ParseTool(name)
		if !found || err != nil || !clipin.ValidVersion(v) {
			return nil, false
		}
		versions[t] = v
	}
	return versions, true
}

// goldenMaxAge is how old a golden may get before `emu vm doctor` warns: the guest's macOS never updates.
const goldenMaxAge = 60 * 24 * time.Hour

// goldenTime is the publication time in a golden's name.
func goldenTime(golden string) time.Time {
	t, _ := time.Parse("20060102-150405", strings.TrimPrefix(golden, "golden-")[:15])
	return t
}

// goldenAge is how long ago a golden was published, rounded down to whole days.
func goldenAge(golden string, now time.Time) int {
	return int(now.Sub(goldenTime(golden)) / (24 * time.Hour))
}

// goldenWarnings are doctor's warnings about the golden: older than goldenMaxAge, or the host's macOS newer than
// the guest's. A guest that never updates is the precondition of local privilege escalation in it.
func goldenWarnings(golden string, now time.Time, guest guestOS, host string) []string {
	var w []string
	if age := now.Sub(goldenTime(golden)); age > goldenMaxAge {
		w = append(w, fmt.Sprintf("%s is %d days old (over %d); the guest's macOS never updates, so make a new base\n%s\n%s",
			golden, int(age/(24*time.Hour)), int(goldenMaxAge/(24*time.Hour)), sys.TryLine("emu vm golden create"), sys.TryLine("emu vm golden provision")))
	}
	if guest.known() && host != "" && compareVersions(host, guest.version) > 0 {
		w = append(w, fmt.Sprintf("the host runs macOS %s, newer than the guest's %s", host, guest.version))
	}
	return w
}

// agentUser is the guest account sessions run as; provision.sh creates it.
const agentUser = "agent"

// readAdminUser is the newest base's admin's short name, as admin-setup.sh reported it during `emu vm golden create`.
func (k keys) readAdminUser() (string, error) { return readAdminName(k.adminUser()) }

// readAdminName is the short user name in file.
func readAdminName(file string) (string, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", sys.Refuse(file+" is missing", "emu vm golden create")
	}
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(string(b))
	if !ownerName.MatchString(name) {
		return "", sys.Errorf("%s: not a short user name: %q", file, name)
	}
	return name, nil
}

// fsInfo is what vm_dir's volume reports: its type name ("apfs", "hfs", ...) and whether it is mounted ignoring
// ownership, which makes every owner and mode on it meaningless.
type fsInfo struct {
	typ              string
	ignoresOwnership bool
}

// makeVMDir is vmDirProblems of p's vm_dir as a refusal, for the commands that put images there. It makes the default
// directory first (D-705). A directory the policy names is never made: it may lie on a volume that is not mounted.
func makeVMDir(p *policy.Policy, statfs func(string) (fsInfo, error)) error {
	if p.VMDirSetting().Source == policy.FromDefault {
		if err := os.MkdirAll(p.VMDir, 0o700); err != nil {
			return sys.Errorf("cannot make vm_dir: %v\n  %s", err, setVMDirFix)
		}
	}
	if problems := vmDirProblems(p.VMDir, statfs); len(problems) > 0 {
		return sys.Errorf("%s", strings.Join(problems, "\n  "))
	}
	return nil
}

// setVMDirFix is the fix of a vm_dir that cannot serve where it is.
const setVMDirFix = "fix: set vm_dir in policy.toml to a directory of yours on an APFS volume"

// isDefaultVMDir reports whether dir is vm_dir's default, which the first golden command makes.
func isDefaultVMDir(dir string) bool {
	def, err := policy.DefaultVMDir()
	return err == nil && dir == def
}

// vmDirProblems checks vm_dir as the images need it: a directory, owned by the caller with nothing granted to
// group or other, on a volume that honours ownership, and on APFS, where the clones are clonefile copies that cost
// nothing until written. The golden holds the guest's host key, the agent's login password and the admin's password
// hash, so anyone who can read or replace it owns every session cloned from it. statfs reports the volume.
func vmDirProblems(dir string, statfs func(string) (fsInfo, error)) []string {
	st, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if isDefaultVMDir(dir) {
			return []string{fmt.Sprintf("no VM image yet: vm_dir %s does not exist\n%s", dir, sys.TryLine("emu vm golden linux"))}
		}
		return []string{fmt.Sprintf("vm_dir %s does not exist\n  if its volume is not mounted, mount it; otherwise make the directory\n%s",
			dir, sys.TryLine("mkdir -p -m 700 "+sys.ShellQuote(dir)))}
	}
	if err != nil {
		return []string{fmt.Sprintf("vm_dir: %v", err)}
	}
	if !st.IsDir() {
		return []string{fmt.Sprintf("vm_dir %s is not a directory\n  %s", dir, setVMDirFix)}
	}
	var problems []string
	if own, ok := st.Sys().(*syscall.Stat_t); ok && int(own.Uid) != os.Getuid() {
		problems = append(problems, fmt.Sprintf("vm_dir %s is owned by uid %d, not you\n  %s", dir, own.Uid, setVMDirFix))
	}
	if st.Mode().Perm()&0o077 != 0 {
		problems = append(problems, fmt.Sprintf("vm_dir %s is %04o: other accounts could read or replace the VM images\n%s",
			dir, st.Mode().Perm(), sys.TryLine("chmod 700 "+sys.ShellQuote(dir))))
	}
	fi, err := statfs(dir)
	if err != nil {
		return append(problems, fmt.Sprintf("vm_dir: statfs %s: %v", dir, err))
	}
	if fi.ignoresOwnership {
		problems = append(problems, fmt.Sprintf("vm_dir %s is on a volume that ignores ownership\n  turn off Ignore ownership on this volume (Get Info), or use another volume\n  %s", dir, setVMDirFix))
	}
	if fi.typ != "apfs" {
		problems = append(problems, fmt.Sprintf("vm_dir %s is on %s, not APFS: clones would be full copies\n  %s", dir, fi.typ, setVMDirFix))
	}
	return problems
}

// restrictBundle makes bundle and everything in it owner-only (0700 directories, 0600 files). emu-vm creates and
// clones bundles with the umask's modes, and a bundle made before this check keeps its old ones until the next run.
func restrictBundle(bundle string) error {
	return filepath.WalkDir(bundle, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		mode := fs.FileMode(0o600)
		if d.IsDir() {
			mode = 0o700
		}
		return os.Chmod(p, mode)
	})
}

// foreignEntries lists the entries of dir not owned by the caller.
func foreignEntries(dir string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out, nil
}

// lockHeld reports whether a process holds the flock emu-vm run keeps on bundle/lock for its lifetime, which is how
// a running image shows. A bundle without the file has never run. The file is opened read-only and never created.
func lockHeld(bundle string) (bool, error) {
	f, err := os.Open(filepath.Join(bundle, "lock"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

// vmSize is the CPU count and memory every VM emu boots for the images gets. There is no built-in default
// (DECISIONS D-043): it comes from policy.toml's global mem and cpus.
type vmSize struct {
	cpus  int
	memGB uint64
}

// minMemGB is the least memory a macOS guest boots with. emu-vm install reports the image's minimum as 4 GB (macOS
// 27.2, 26B131), and a 2 GiB guest never brought vmnet's bridge up, so the session failed a minute later without a
// word about memory (#166).
const minMemGB = 4

// sizeFrom rounds policy's mem up to whole GiB and cpus up to a whole CPU, as emu-vm takes them, for a macOS VM.
func sizeFrom(mem *sys.Mem, cpus string) (vmSize, error) {
	if mem == nil || cpus == "" {
		return vmSize{}, sys.Errorf("set the global mem and cpus in policy.toml: the macOS VMs have no default size")
	}
	return sizeOf(mem, cpus, minMemGB, "a macOS VM")
}

// sizeOf rounds mem up to whole GiB and cpus up to a whole CPU, refusing less than minGB GiB, the least what boots
// with.
func sizeOf(mem *sys.Mem, cpus string, minGB uint64, what string) (vmSize, error) {
	n, err := strconv.ParseFloat(cpus, 64)
	if err != nil || n <= 0 {
		return vmSize{}, sys.Errorf("policy cpus %q is not a positive number", cpus)
	}
	gib := wholeGiB(*mem)
	if gib < minGB {
		return vmSize{}, sys.Errorf("mem %s is below %d GiB, the least %s boots with", *mem, minGB, what)
	}
	return vmSize{cpus: int(math.Ceil(n)), memGB: gib}, nil
}
