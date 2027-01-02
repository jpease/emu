package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

const upgradeUsage = `usage: emu upgrade [--dry-run]

Bring this host up to date with the emu that runs it. Fetch the new emu first and run this from it: ./emu upgrade in an
unpacked release, or bin/emu upgrade in a checkout after just build (on Linux just go-bins).

It first loads the whole policy and looks for live sessions and for VM sessions whose work was never exported, and stops
there if one of them is in the way. Then it takes each step whose inputs changed:

  1. copy the binaries into ~/.local/bin and, on macOS, load the reaper (emu install)
  2. replace the macOS VM route's pf helper, after asking, since it uses sudo (emu vm install)
  3. rebuild the images and the Linux golden (emu build refresh, emu vm golden linux)
  4. restart a proxy with an older allowlist (emu reload)
  5. provision the macOS golden again, after asking, since it takes an hour or more (emu vm golden provision)
  6. check the host (emu doctor)

Steps 2 and 5 are for hosts that set up the macOS VM route. Without a terminal, or with --no-input, it stops at the one
that has to ask and prints its command. It looks for live sessions again before steps 4 and 5. With nothing out of date
it changes nothing. After a failure, run it again.

  --dry-run  list the steps that are out of date, whether sudo or provisioning is needed and what is in the way; change
             nothing. It judges the images and goldens as the emu it runs from, the new build, would make them.

Docs: {docs}/install.md#upgrading
`

type upgradeCommand struct{ dryRun bool }

func parseUpgrade(args []string) (Command, error) {
	rest, dry := sys.TakeFlag(args, "--dry-run")
	if _, err := operands(rest, 0); err != nil {
		return nil, err
	}
	return upgradeCommand{dryRun: dry}, nil
}

// RootRefusal is why emu upgrade does not run as root; Execute refuses before it writes anything.
func (upgradeCommand) RootRefusal() string {
	return "run it as yourself; it asks for sudo when it needs it\n" + sys.TryLine("emu upgrade")
}

func (o upgradeCommand) Exec(c *config.Config) error {
	steps, err := newHostSteps(c, "emu upgrade")
	if err != nil {
		return err
	}
	installed := *c
	installed.ExeDir = steps.inst.dstDir
	if o.dryRun {
		// Nothing gets installed, so the running build's own helpers judge what is out of date.
		installed = *c
		steps.env = hostDoctorEnv(c)
		steps.extensions = func() ([]string, error) { return extensionsBehind(c) }
	}
	u := hostUpgrade{hostSteps: steps, conf: c,
		live: func(ctx context.Context) (int, error) {
			if err := docker.NeedDocker(ctx); err != nil {
				return 0, err
			}
			return dockerdriver.CountLive(ctx)
		},
		staleProxy: func(ctx context.Context) (bool, error) {
			msg, err := policy.StaleProxyWarning(c, func() (string, bool) { return runningProxyDigest(ctx, c) })
			return msg != "", err
		}}
	if steps.env.GOOS == "darwin" {
		u.live = vmdriver.New(c).LiveSessions
		u.unexported = func(ctx context.Context) ([]vmdriver.UnexportedClone, error) {
			return vmdriver.UnexportedClones(ctx, c)
		}
		u.pfInstalled = vmdriver.PFHelperInstalled
		u.staleMacGolden = func(ctx context.Context) (bool, error) { return vmdriver.MacGoldenStale(ctx, &installed) }
	}
	if o.dryRun {
		return u.dryRun(context.Background())
	}
	return u.run(context.Background())
}

// hostUpgrade is emu upgrade. The fields of the VM routes are used on macOS alone.
type hostUpgrade struct {
	hostSteps
	conf           *config.Config
	live           func(context.Context) (int, error)
	unexported     func(context.Context) ([]vmdriver.UnexportedClone, error)
	pfInstalled    func() bool // emu vm install has run here
	staleMacGolden func(context.Context) (bool, error)
	staleProxy     func(context.Context) (bool, error)
}

func (u hostUpgrade) run(ctx context.Context) error {
	if err := u.checkWork(ctx); err != nil {
		return err
	}
	changed := false
	// note keeps that a step changed the host. On macOS that leaves the proxy VM to be reloaded, which is recorded at
	// once: the run may stop before it gets there.
	note := func(did bool, err error) error {
		if !did {
			return err
		}
		changed = true
		if u.env.GOOS == "darwin" {
			return errors.Join(err, u.oweReload())
		}
		return err
	}
	if err := note(u.install(ctx)); err != nil {
		return err
	}
	pf := true
	if u.env.GOOS == "darwin" {
		did, ok, err := u.pfHelper(ctx)
		if err := note(did, err); err != nil {
			return err
		}
		pf = ok
	}
	if err := note(u.images(ctx)); err != nil {
		return err
	}
	// Before the macOS golden, which takes an hour or more and may be left to the owner.
	did, err := u.proxy(ctx)
	if err != nil {
		return err
	}
	changed = changed || did
	all := pf
	if u.env.GOOS == "darwin" {
		did, ok, err := u.macGolden(ctx, pf)
		if err != nil {
			return err
		}
		changed, all = changed || did, all && ok
	}
	if err := u.step("doctor"); err != nil {
		return err
	}
	sys.Section(u.w, "%s", upgradeResult(all, changed))
	return nil
}

// upgradeResult is the last line of an upgrade that ran to its end: all says that no step was left to the owner.
func upgradeResult(all, changed bool) string {
	switch {
	case !all:
		return "this host is up to date with this emu, apart from what you left out above"
	case changed:
		return "this host is up to date with this emu"
	}
	return "nothing to do: this host was up to date with this emu"
}

// checkWork refuses the upgrade before it changes anything: the policy must load, no session be live and no work be
// left unexported.
func (u hostUpgrade) checkWork(ctx context.Context) error {
	if err := u.checkPolicy(); err != nil {
		return fmt.Errorf("%w\n  nothing was changed; fix the policy, then run emu upgrade again", err)
	}
	if err := u.checkLive(ctx); err != nil {
		return err
	}
	return u.checkUnexported(ctx)
}

// checkPolicy loads the whole policy, [repo] tables included, as the steps after the install do.
func (u hostUpgrade) checkPolicy() error {
	_, err := policy.Load(u.conf)
	return err
}

func (u hostUpgrade) checkLive(ctx context.Context) error {
	n, err := u.live(ctx)
	if err != nil || n == 0 {
		return err
	}
	return sys.Refuse(fmt.Sprintf("%d session(s) live, and an upgrade replaces what they run on; nothing was changed\n"+
		"  end them first; this lists them:", n), "emu ls")
}

// stillIdle refuses step when a session has started since checkWork: the steps before it can take an hour.
func (u hostUpgrade) stillIdle(ctx context.Context, step string) error {
	n, err := u.live(ctx)
	if err != nil || n == 0 {
		return err
	}
	return sys.Refuse(fmt.Sprintf("%d session(s) started during the upgrade, so %s was not run\n"+
		"  end them, then run emu upgrade again: it goes on from there\n  this lists them:", n, step), "emu ls")
}

// checkUnexported refuses while a stopped VM session's clone may hold work the store lacks: a newer emu may not reach
// the guest of an older one's clone, or takes it for one that never started.
func (u hostUpgrade) checkUnexported(ctx context.Context) error {
	if u.unexported == nil {
		return nil
	}
	clones, err := u.unexported(ctx)
	if err != nil {
		return err
	}
	installed, err := u.inst.current()
	if err != nil {
		return err
	}
	var lines []string
	reap := false
	for _, c := range clones {
		if c.Unrecorded && installed { // this emu's reaper deletes it: its session had not started
			continue
		}
		reap = reap || c.Unrecorded
		lines = append(lines, "  "+c.Clone)
		switch {
		case c.Away:
			lines = append(lines, "  fix: mount the volume of vm_dir")
		case c.Workspace.Repo != "":
			lines = append(lines, sys.TryLine(importLine(c)))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	if reap {
		lines = append(lines, "  a clone emu import leaves there held no work; this deletes it", sys.TryLine("emu reap"))
	}
	return sys.Errorf("VM sessions ended before their work was exported; nothing was changed\n"+
		"  bring it back with the emu that is installed now, then run this again\n%s", strings.Join(lines, "\n"))
}

// importLine is the emu import that exports c.
func importLine(c vmdriver.UnexportedClone) string {
	words := append([]string{"emu", "import"}, c.Workspace.Args()...)
	return strings.Join(append(words, sys.ShellQuote(c.Workspace.Repo)), " ")
}

// pfHelper replaces the macOS VM route's helper and its sudoers rule, after a yes, where an earlier emu installed them
// and they are not this one's. ok is false when the owner said no, so what needs the helper is left out.
func (u hostUpgrade) pfHelper(ctx context.Context) (did, ok bool, err error) {
	if !u.pfInstalled() {
		return false, true, nil
	}
	problems, _, err := u.env.PFHelper(ctx)
	if err != nil {
		return false, false, err
	}
	if len(problems) == 0 {
		return false, true, nil
	}
	sys.Say(u.w, sys.NoteLine, "the macOS VM route's pf helper is not this emu's\n  %s\n  emu vm install replaces it and asks for your password (sudo)",
		strings.Join(problems, "\n  "))
	yes, err := u.con.Confirm(false, "Run emu vm install now?", "emu vm install", "emu vm install")
	if err != nil {
		return false, false, err
	}
	if !yes {
		sys.Say(u.w, sys.NoteLine, "macOS VM sessions are refused until you run it\n%s", sys.TryLine("emu vm install"))
		return false, false, nil
	}
	return true, true, u.step("vm", "install")
}

// macGolden provisions the macOS golden again, after a yes, when one of its inputs changed. ok is false when it is left
// to the owner. A host that cannot answer, for example without the Xcode it had, keeps its golden.
func (u hostUpgrade) macGolden(ctx context.Context, pf bool) (did, ok bool, err error) {
	stale, err := u.staleMacGolden(ctx)
	if err != nil {
		sys.Say(u.w, sys.WarnLine, "cannot tell whether the macOS golden is out of date: %v", err)
		return false, true, nil
	}
	if !stale {
		return false, true, nil
	}
	if !pf {
		sys.Say(u.w, sys.NoteLine, "the macOS golden is out of date; after emu vm install, provision it again\n%s", sys.TryLine("emu vm golden provision"))
		return false, false, nil
	}
	sys.Say(u.w, sys.NoteLine, "the macOS golden is out of date; provisioning it again takes an hour or more")
	yes, err := u.con.Confirm(false, "Run emu vm golden provision now?", "emu vm golden provision", "emu vm golden provision")
	if err != nil {
		return false, false, err
	}
	if !yes {
		sys.Say(u.w, sys.NoteLine, "macOS VM sessions keep the older golden until you run it\n%s", sys.TryLine("emu vm golden provision"))
		return false, false, nil
	}
	if err := u.stillIdle(ctx, "emu vm golden provision"); err != nil {
		return false, false, err
	}
	return true, true, u.step("vm", "golden", "provision")
}

// proxy restarts a proxy that serves an older allowlist, or that an earlier step or run left to be reloaded. On macOS
// every step that changes the host does: a running proxy VM keeps the images it booted with, and the next session boots
// a new one.
func (u hostUpgrade) proxy(ctx context.Context) (bool, error) {
	due, err := u.reloadDue(ctx)
	if err != nil || !due {
		return false, err
	}
	// Recorded before the attempt: a reload that fails halfway can leave a proxy that no longer reads as old.
	if err := u.oweReload(); err != nil {
		return false, err
	}
	if err := u.stillIdle(ctx, "emu reload"); err != nil {
		return false, err
	}
	if err := u.step("reload"); err != nil {
		return true, err
	}
	return true, os.Remove(u.owedFile())
}

// reloadDue reports whether the proxy has to be reloaded as the host is now.
func (u hostUpgrade) reloadDue(ctx context.Context) (bool, error) {
	stale, err := u.staleProxy(ctx)
	if err != nil || stale {
		return stale, err
	}
	_, err = os.Stat(u.owedFile())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// owedFile exists while a reload is left to do, so the next run does it.
func (u hostUpgrade) owedFile() string { return filepath.Join(u.conf.StateDir, "upgrade-reload-owed") }

func (u hostUpgrade) oweReload() error {
	if err := os.MkdirAll(u.conf.StateDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(u.owedFile(), nil, 0o600)
}

// dryRun lists the steps run would take and what is in its way. It asks nothing and changes nothing.
func (u hostUpgrade) dryRun(ctx context.Context) error {
	var blockers []string
	block := func(err error) {
		if err != nil && !slices.Contains(blockers, err.Error()) {
			blockers = append(blockers, err.Error())
		}
	}
	block(u.checkPolicy())
	block(u.checkLive(ctx))
	block(u.checkUnexported(ctx))
	p := u.plan(ctx, block)

	sys.Section(u.w, "emu upgrade --dry-run: nothing is changed")
	_, _ = fmt.Fprintln(u.w, "images and goldens are judged as the emu this runs from, the new build, would make them")
	if len(p.steps) == 0 {
		_, _ = fmt.Fprintln(u.w, "steps: nothing to do")
	} else {
		_, _ = fmt.Fprintf(u.w, "steps, followed by emu doctor:\n  %s\n", strings.Join(p.steps, "\n  "))
	}
	if p.unknown != "" {
		sys.Say(u.w, sys.WarnLine, "%s", p.unknown)
	}
	_, _ = fmt.Fprintf(u.w, "sudo: %s\nmacOS golden provisioning: %s\n", needed(p.sudo), needed(p.provision))
	if len(blockers) == 0 {
		_, _ = fmt.Fprintln(u.w, "blockers: none")
		return nil
	}
	_, _ = fmt.Fprintf(u.w, "blockers:\n  %s\n", strings.Join(blockers, "\n  "))
	return nil
}

// upgradePlan is what dryRun found stale; unknown says why the macOS golden could not be judged.
type upgradePlan struct {
	steps           []string
	sudo, provision bool
	unknown         string
}

// plan judges each of run's steps, and hands what would stop one to block.
func (u hostUpgrade) plan(ctx context.Context, block func(error)) (p upgradePlan) {
	installStale, err := u.installStale(ctx)
	block(err)
	if installStale {
		p.steps = append(p.steps, "emu install: copy the binaries into ~/.local/bin, and load the reaper on macOS")
	}
	if u.env.GOOS == "darwin" && u.pfInstalled() {
		problems, _, err := u.env.PFHelper(ctx)
		block(err)
		if p.sudo = len(problems) > 0; p.sudo {
			p.steps = append(p.steps, "emu vm install: replace the pf helper; asks first, and uses sudo")
		}
	}
	behind, err := u.imagesBehind(ctx)
	block(err)
	if behind {
		line := "emu build refresh: rebuild the images"
		if u.env.GOOS == "darwin" {
			line = "emu build refresh, emu vm golden linux: rebuild the images and the Linux golden"
		}
		p.steps = append(p.steps, line)
	}
	due, err := u.reloadDue(ctx)
	block(err)
	if due || u.env.GOOS == "darwin" && len(p.steps) > 0 {
		p.steps = append(p.steps, "emu reload: restart the proxy")
	}
	if u.env.GOOS == "darwin" {
		stale, err := u.staleMacGolden(ctx)
		switch {
		case err != nil:
			p.unknown = fmt.Sprintf("cannot tell whether the macOS golden is out of date: %v", err)
		case stale:
			p.provision = true
			p.steps = append(p.steps, "emu vm golden provision: takes an hour or more; asks first")
		}
	}
	return p
}

func needed(b bool) string {
	if b {
		return "needed"
	}
	return "not needed"
}
