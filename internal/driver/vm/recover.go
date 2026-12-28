package vm

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// clones are the session clones under vm_dir/sessions (vm_dir/linux-sessions for the Linux VM route), named
// <slug>-<pid>.bundle after the emu run that made them. A clone outlives its session only when that session did not
// finish its export (design 4.7).
type clones struct{ dir string }

func (c clones) path(slug repo.Slug, pid int) string {
	return filepath.Join(c.dir, slug.String()+"-"+strconv.Itoa(pid)+".bundle")
}

var cloneName = regexp.MustCompile(`^(.+)-[0-9]+\.bundle$`)

// list is every clone by slug, and the entries of the directory that are no clone of a workspace.
func (c clones) list() (map[repo.Slug][]string, []string, error) {
	ents, err := os.ReadDir(c.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	out := map[repo.Slug][]string{}
	var others []string
	for _, e := range ents {
		p := filepath.Join(c.dir, e.Name())
		m := cloneName.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() {
			others = append(others, p)
			continue
		}
		slug, err := repo.ParseSlug(m[1])
		if err != nil {
			others = append(others, p)
			continue
		}
		out[slug] = append(out[slug], p)
	}
	for _, ps := range out {
		slices.Sort(ps)
	}
	return out, others, nil
}

// slugClones sorts one workspace's clones by state.
type slugClones struct {
	live     []string // emu-vm still runs them
	exported []string // stopped, their export recorded; emu reap deletes them
	leftover []string // stopped after their workspace went in, without an export: they hold the session's work
	discard  []string // stopped before their workspace was in (#371): they hold nothing the store lacks
	// away says why the started, never exported clone cannot be looked at: vm_dir is missing. "" when it is listed
	// above, was exported, is gone or never was.
	away string
}

func (d *Driver) clonesFor(slug repo.Slug) (slugClones, error) {
	vmDir, err := d.vmDir()
	if err != nil {
		return slugClones{}, err
	}
	all, _, err := d.clones(vmDir).list()
	if err != nil {
		return slugClones{}, err
	}
	return d.slugClones(slug, all[slug])
}

func (d *Driver) slugClones(slug repo.Slug, bundles []string) (slugClones, error) {
	var sc slugClones
	m, err := d.ws(slug).readMeta()
	if err != nil {
		return sc, err
	}
	if sc.away, err = d.awayClone(m); err != nil {
		return sc, err
	}
	for _, b := range bundles {
		held, err := lockHeld(b)
		switch {
		case err != nil:
			return sc, err
		case held:
			sc.live = append(sc.live, b)
		case filepath.Base(b) == m.Exported:
			sc.exported = append(sc.exported, b)
		case filepath.Base(b) == m.Started:
			sc.leftover = append(sc.leftover, b)
		default:
			sc.discard = append(sc.discard, b)
		}
	}
	return sc, nil
}

// awayClone is slugClones.away for the workspace whose record is m.
func (d *Driver) awayClone(m meta) (string, error) {
	if m.Started == "" || m.Started == m.Exported {
		return "", nil
	}
	_, there, err := d.startedThere(m)
	if err != nil || there {
		return "", err
	}
	vmDir, err := d.vmDir()
	if err != nil {
		return "", err
	}
	return "a session left its clone " + m.Started + " unexported, and " + missingVMDir(vmDir), nil
}

// missingVMDir says that vmDir, the policy's vm_dir, is not there.
func missingVMDir(vmDir string) string { return "vm_dir is missing: " + vmDir }

// refuseAway refuses what needs the clone sc.away is about; nil when there is none.
func (sc slugClones) refuseAway(slug repo.Slug) error {
	if sc.away == "" {
		return nil
	}
	return sys.RefuseNoTry(slug.String() + ": " + sc.away + "\n  fix: mount the volume of vm_dir, or set vm_dir in policy.toml to where the clone is")
}

// unexported reports whether a session's clone holds work the store lacks, listed or not.
func (sc slugClones) unexported() bool { return len(sc.leftover) > 0 || sc.away != "" }

// refuseHome refuses the deletion of the stored HOME while an unexported clone holds a newer one, and unimported work:
// importing the workspace (the command imp) or its next session recovers both into the store.
func (sc slugClones) refuseHome(slug repo.Slug, imp string) error {
	if len(sc.leftover) > 0 {
		return sys.Refuse(slug.String()+" has a stopped clone not yet recovered into the store ("+strings.Join(sc.leftover, ", ")+")", imp)
	}
	return sc.refuseAway(slug)
}

// noteDiscarded names the unexported clones a Destroy gave up. Only a started, never exported clone held work the store
// lacks; its name, which carries the pid of the session that made it, is all the record keeps of that session.
func (sc slugClones) noteDiscarded(slug repo.Slug) {
	for _, c := range sc.leftover {
		sys.Info("discarded %s: a clone never exported; its work is gone", c)
	}
	if sc.away != "" {
		sys.Info("discarded the workspace of %s: %s\n  emu reap deletes the clone once vm_dir is back", slug, sc.away)
	}
}

// recoveryPlan is the boot emu import makes of a leftover clone: no tool and the VM sized by policy. It has no timeout,
// so its deadline is the moment it takes its slot and emu-vm's is the export grace after that. Its disk floor is the
// default; emu run's recovery takes the session's --min-free instead (recoverLeftovers). A Linux clone's also has the
// admin, whose login fixes the workspace's ownership before the export (D-475): its session may have had a Docker
// engine.
func (d *Driver) recoveryPlan(slug repo.Slug, repoRoot string, patterns []string) (sessionPlan, error) {
	p, err := d.basePlan(slug, repoRoot, "")
	if err != nil {
		return sessionPlan{}, err
	}
	var o driver.RunOptions
	if p.size, err = d.sizeFor(o, repoRoot); err != nil {
		return sessionPlan{}, err
	}
	pol, err := policy.Load(d.c) // the export leaves out what the repo's policy says, as a session's does
	if err != nil {
		return sessionPlan{}, err
	}
	pol.Apply(&o, repoRoot, driver.Defaults{})
	p.homeExclude = o.HomeExclude
	p.patterns = patterns
	p.floor = sys.DefaultMinFree
	if d.plat.linux {
		if p.admin, err = d.admin(); err != nil {
			return sessionPlan{}, err
		}
	}
	return p, nil
}

// recoverClone boots a clone a session left unexported, exports it into the store, stops it and deletes it. Any
// failure keeps the clone. A signal ends it with exit status 130 (interrupted). A breach of the disk floor is a
// blocked boot's error that names --min-free; a session cancelled by lost egress keeps its error.
func (d *Driver) recoverClone(ctx context.Context, p sessionPlan, clone string) error {
	if d.plat.linux {
		if err := checkVsockClone(clone, d.importCommand(p.slug)); err != nil {
			return err
		}
	}
	s := d.newSession(ctx, p)
	defer s.close()
	sys.Info("booting %s, left unexported by an earlier session, to export it", clone)
	err := s.boot(s.ctx, clone, "recovery", p.wait)
	if err != nil && s.vm != nil && strings.Contains(s.vm.stderr.String(), vmLimitText) {
		err = blocked(err) // the host's VM limit (golden_boot.go reports it as a refusal of a VM emu does not manage)
	}
	if err == nil && s.d.plat.linux {
		s.ownership(s.ctx)
	}
	if err == nil {
		err = sys.InSpan(s.ctx, "export", s.export)
	}
	s.teardown(context.WithoutCancel(s.ctx), err != nil)
	low := s.belowFloor()
	if low && err != nil { // the clone is no worse for it, so no advice to discard it
		return blocked(sys.Errorf("the clone was not exported: vm_dir's volume went below --min-free %s\n  free space or lower --min-free", p.floor))
	}
	if low || s.egressLost.Load() {
		return err
	}
	return sys.InterruptOr(s.ctx, err)
}

// interrupted reports whether err is that of a recovery a signal ended, which is no failure of its clone.
func interrupted(err error) bool {
	var exit sys.ExitError
	return errors.As(err, &exit) && exit.Code == 130
}

// discardAdvice is what a failed recovery of a leftover clone tells the user besides retrying: how to get rid of a
// clone that keeps failing. emu run takes no task, so a task's workspace goes as a whole.
func (d *Driver) discardAdvice(slug repo.Slug) string {
	if _, ok := workspace.TaskOf(d.c, slug); ok {
		return "emu rm --force " + slug.String() + " deletes the task's workspace, its HOME and the clone's unexported work"
	}
	return "emu run --fresh --force" + workspace.NameOf(d.c, slug).Flag() + " discards the clone and its unexported work\n  home.tar and the logins stay"
}

// importCommand is the emu import of slug's workspace, which recovers its leftover clone.
func (d *Driver) importCommand(slug repo.Slug) string {
	if t, ok := workspace.TaskOf(d.c, slug); ok {
		return "emu import --task " + t.Name.String()
	}
	return "emu import" + workspace.NameOf(d.c, slug).Flag()
}

// dropCommand gets slug's workspace out of the way of a new clone. emu run takes no task, so a task's workspace is
// removed.
func (d *Driver) dropCommand(slug repo.Slug) string {
	if _, ok := workspace.TaskOf(d.c, slug); ok {
		return "emu rm " + slug.String()
	}
	return "emu run --fresh" + workspace.NameOf(d.c, slug).Flag()
}

// blockedError marks a boot that could not start for a reason outside the clone: a busy slot, the host's VM limit, a
// host setup the VM needs. The clone is no worse for it, so a recovery that fails this way does not suggest discarding it.
type blockedError struct{ err error }

func (e blockedError) Error() string { return e.err.Error() }
func (e blockedError) Unwrap() error { return e.err }

// blocked marks err (nil stays nil) as a boot that cannot happen right now.
func blocked(err error) error {
	if err == nil {
		return nil
	}
	return blockedError{err}
}

// leftoverFailure is the refusal for a leftover clone whose recovery failed with err. what says what failed ("its
// export failed"), slug the workspace it is of, note what that means now, try the command that follows up once the
// cause is out of the way ("" when note says it). The discard advice follows only when the clone itself is the likely
// cause, not when the boot was blocked (see blockedError).
func (d *Driver) leftoverFailure(clone string, slug repo.Slug, what string, err error, note, try string) error {
	if try != "" {
		try = "\n" + sys.TryLine(try)
	}
	if errors.As(err, &blockedError{}) {
		return sys.Errorf("%s was left unexported by an earlier session and cannot boot right now\n  %v\n  %s%s", clone, err, note, try)
	}
	return sys.Errorf("%s was left unexported by an earlier session: %s\n  %v\n  %s\n  %s%s", clone, what, err, note, d.discardAdvice(slug), try)
}

// recoverLeftovers exports, oldest first, the clones of p's workspace an earlier session left unexported, before emu
// run starts its session in a fresh clone (#202): that session's agent left its files and processes in them, so no
// tool starts there. A failed export refuses the session and keeps the clone for emu import. A clone killed before
// its workspace was in is deleted instead (#371): the store holds all it had, and booting it would only fail.
func (d *Driver) recoverLeftovers(ctx context.Context, p sessionPlan) error {
	sc, err := d.clonesFor(p.slug)
	if err != nil {
		return err
	}
	if err := sc.refuseAway(p.slug); err != nil {
		return err
	}
	if err := d.removeUnstarted(sc.discard); err != nil {
		return err
	}
	if err := d.removeExported(sc.exported); err != nil {
		return err
	}
	if len(sc.leftover) == 0 {
		return nil
	}
	rp, err := d.recoveryPlan(p.slug, p.repo, p.patterns)
	if err != nil {
		return err
	}
	rp.wait, rp.waitFlag, rp.floor, rp.held, rp.returnsSlot = p.wait, p.waitFlag, p.floor, p.held, true
	for _, clone := range sc.leftover {
		if err := d.recoverClone(ctx, rp, clone); err != nil {
			if ctx.Err() != nil || interrupted(err) {
				return err
			}
			return d.leftoverFailure(clone, p.slug, "its export failed", err, "nothing ran; bring its work back, then run again", d.importCommand(p.slug))
		}
	}
	return nil
}

// removeExported deletes clones whose export the store recorded (emu run killed between export and delete).
func (d *Driver) removeExported(clones []string) error {
	for _, b := range clones {
		if err := d.fx.removeAll(b); err != nil {
			return err
		}
		sys.Info("deleted %s: its workspace was exported", b)
	}
	return nil
}

// removeUnstarted deletes clones a session was killed in before its workspace went in, with a note. The store holds
// everything they had: the stored tars and export, and the queued seed, syncs and include tar, which settle puts back
// into the queue if the start had taken them out. What the guest's disk held, a half-extracted tree and a host key
// nobody pinned, is no work and not worth a recovery boot, which would export it over the store's last good copy.
func (d *Driver) removeUnstarted(clones []string) error {
	for _, b := range clones {
		if err := d.fx.removeAll(b); err != nil {
			return err
		}
		sys.Info("deleted %s: its session died before the guest had the workspace; nothing lost", b)
	}
	return nil
}

// Reap is emu reap's part for VMs (design 4.7). It never stops a VM: emu-vm stops its own when emu run dies. It
// deletes the driver's stopped clones whose export the store recorded (emu run killed between export and delete) and
// stopped clones that never got their workspace (see reapUnstarted). The macOS driver, which every host's registry
// has, also does vm_dir's and the host's part for both VM routes: it deletes stray scratch bundles (sweepScratch: a
// killed verify run's, provision's or doctor's clone, or a Linux golden's), unloads the vm-pf rules when no macOS VM
// holds a slot and no session is loading them, and drops the repo hosts a killed session left on a slot no emu VM holds
// (reapSlotHosts).
func (d *Driver) Reap(ctx context.Context) error {
	vmDir, err := d.vmDir()
	if err != nil {
		return err
	}
	all, _, err := d.clones(vmDir).list()
	if err != nil {
		return err
	}
	var unstarted []string
	for slug, bundles := range all {
		sc, err := d.slugClones(slug, bundles)
		if err != nil {
			return err
		}
		if err := d.removeExported(sc.exported); err != nil {
			return err
		}
		unstarted = append(unstarted, sc.discard...)
	}
	if err := d.reapUnstarted(unstarted); err != nil {
		return err
	}
	if d.plat.linux {
		return d.reapProxyVM()
	}
	if exists(vmDir) {
		images{dir: vmDir}.sweepScratch(pidAlive, lockHeld)
	}
	return errors.Join(d.reapPF(ctx), d.reapSlotHosts(ctx))
}

// reapSlotHosts drops the repo hosts (D-188) whose lease names a slot no emu VM holds: its session's emu run died
// before its end dropped them. It only probes the slots, as reapPF does, and costs nothing while no slot has a lease.
// The slots are the host's (D-189), so while another instance's VM holds the slot the lease waits for a later reap;
// no VM of this instance can use the slot's listeners meanwhile.
func (d *Driver) reapSlotHosts(ctx context.Context) error {
	held := func(n int) (bool, error) {
		p := proxySlotPath(d.c.HostStateDir, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return false, err
		}
		f, free, err := slotfile.TryLock(p)
		if err != nil {
			return false, err
		}
		if free {
			_ = f.Close()
		}
		return !free, nil
	}
	dropped, err := proxy.ReapSlotHosts(ctx, d.c, held, d.reconfigure)
	for _, l := range dropped {
		if l.Slug == "" && l.Session != "" { // emu vm open: its hosts are no repo's
			sys.Info("dropped the hosts left on VM slot %d by %s (pid %d)", l.Slot, l.Session, l.PID)
			continue
		}
		sys.Info("dropped the repo hosts left on VM slot %d by session %s of %s (pid %d)", l.Slot, l.Session, l.Slug, l.PID)
	}
	return err
}

// reapUnstarted deletes clones listed as unstarted when no session VM holds a slot (a proxy VM's slot does not count:
// it makes no session clone). A session that is starting holds its
// slot from before it makes its clone until emu-vm has the clone's lock, so while any slot is held a clone with no
// lock and no record may be one being started: it is left for a later reap, or for the next emu run of its repo.
// The slots are probed after the clones were listed, so a session that takes one meanwhile made its clone after
// the listing.
func (d *Driver) reapUnstarted(clones []string) error {
	if len(clones) == 0 {
		return nil
	}
	if idle, err := sessionsIdle(d.c.HostStateDir); err != nil || !idle {
		return err
	}
	return d.removeUnstarted(clones)
}

// pfSweepEvery is how long reap goes without asking vm-pf when no file says that rules may be loaded: it is the
// backstop for an anchor that something loaded without writing the marker or the token.
const pfSweepEvery = 24 * time.Hour

// pfMayBeLoaded reports whether the files this user can read say that the rules may be loaded: the marker (pfMarker)
// or vm-pf's enable reference (pfTokenPath) exists, or cannot be told not to.
func (d *Driver) pfMayBeLoaded() bool {
	for _, p := range []string{pfMarker(d.c.HostStateDir), d.pfToken} {
		if p == "" {
			continue
		}
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// reapPF runs vm-pf down when the rules are loaded while it holds the pf lock, taken without waiting, and no macOS slot
// is held by a VM of any instance (D-189). It only probes the slots (othersIdle): holding them through sudo would refuse
// a session that takes its slot meanwhile with "both macOS VM slots are in use". Such a session loads the rules under
// the pf lock, so after this.
// It starts no sudo unless the marker or the token says the rules may be loaded, or pfSweepEvery has passed since it
// last asked. It removes the marker once vm-pf has said that nothing is loaded or has unloaded it, under the lock
// that up holds from writing the marker until vm-pf returns.
func (d *Driver) reapPF(ctx context.Context) error {
	if !exists(d.pfHelper) {
		return nil
	}
	now := d.fx.clk.now()
	if !d.pfMayBeLoaded() && !driver.StampDue(pfStamp(d.c.HostStateDir), pfSweepEvery, now) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(pfLockPath(d.c.HostStateDir)), 0o700); err != nil {
		return err
	}
	lf, ok, err := slotfile.TryLock(pfLockPath(d.c.HostStateDir))
	if err != nil || !ok {
		return err
	}
	defer func() { _ = lf.Close() }()
	if idle, err := othersIdle(d.c.HostStateDir, ""); err != nil || !idle {
		return err
	}
	if rc, _ := d.pfc().run(ctx, "check"); rc != 3 {
		if rc, out := d.pfc().run(ctx, "down"); rc != 0 {
			return sys.Errorf("sudo -n %s down exited %d: %s", d.pfHelper, rc, out)
		}
		sys.Info("unloaded the vm-pf rules: no macOS VM of emu's is running")
	}
	return errors.Join(unmarkPF(d.c.HostStateDir), driver.Stamp(pfStamp(d.c.HostStateDir), now))
}
