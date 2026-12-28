package cli

import (
	"context"
	"fmt"

	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

const upgradeUsage = `usage: emu upgrade

Bring this host up to date with the emu that runs it. Fetch the new emu first and run this from it: ./emu upgrade in an
unpacked release, or bin/emu upgrade in a checkout after just build (on Linux just go-bins).

It first looks for live sessions and for VM sessions whose work was never exported, and stops there if it finds any.
Then it takes each step whose inputs changed:

  1. copy the binaries into ~/.local/bin and, on macOS, load the reaper (emu install)
  2. replace the macOS VM route's pf helper, after asking, since it uses sudo (emu vm install)
  3. rebuild the images and the Linux golden (emu build refresh, emu vm golden linux)
  4. restart a proxy with an older allowlist (emu reload)
  5. provision the macOS golden again, after asking, since it takes an hour or more (emu vm golden provision)
  6. check the host (emu doctor)

Steps 2 and 5 are for hosts that set up the macOS VM route. Without a terminal, or with --no-input, it stops at the one
that has to ask and prints its command. With nothing out of date it changes nothing. After a failure, run it again.

Docs: {docs}/install.md#upgrading
`

type upgradeCommand struct{}

// RootRefusal is why emu upgrade does not run as root; Execute refuses before it writes anything.
func (upgradeCommand) RootRefusal() string {
	return "run it as yourself; it asks for sudo when it needs it\n" + sys.TryLine("emu upgrade")
}

func (upgradeCommand) Exec(c *config.Config) error {
	steps, err := newHostSteps(c, "emu upgrade")
	if err != nil {
		return err
	}
	installed := *c
	installed.ExeDir = steps.inst.dstDir
	u := hostUpgrade{hostSteps: steps,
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
	return u.run(context.Background())
}

// hostUpgrade is emu upgrade. The fields of the VM routes are used on macOS alone.
type hostUpgrade struct {
	hostSteps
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
	changed, err := u.install(ctx)
	if err != nil {
		return err
	}
	pf := true
	if u.env.GOOS == "darwin" {
		var did bool
		if did, pf, err = u.pfHelper(ctx); err != nil {
			return err
		}
		changed = changed || did
	}
	did, err := u.images(ctx)
	if err != nil {
		return err
	}
	changed = changed || did
	// Before the macOS golden, where an upgrade that cannot ask stops: run again, it would not know of the steps above.
	if did, err = u.proxy(ctx, changed); err != nil {
		return err
	}
	changed = changed || did
	all := pf
	if u.env.GOOS == "darwin" {
		var ok bool
		if did, ok, err = u.macGolden(ctx, pf); err != nil {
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

// checkWork refuses the upgrade while a session is live, or while a stopped VM session's clone may hold work the store
// lacks: a newer emu may not reach the guest of an older one's clone, or takes it for one that never started.
func (u hostUpgrade) checkWork(ctx context.Context) error {
	n, err := u.live(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return sys.Refuse(fmt.Sprintf("%d session(s) live, and an upgrade replaces what they run on; nothing was changed\n"+
			"  end them first; this lists them:", n), "emu ls")
	}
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
	return true, true, u.step("vm", "golden", "provision")
}

// proxy restarts a proxy that serves an older allowlist. On macOS it also stops the proxy VM after any other step: a
// running one keeps the images it booted with, and the next session boots a new one. No session is live (checkWork).
func (u hostUpgrade) proxy(ctx context.Context, changed bool) (bool, error) {
	stale, err := u.staleProxy(ctx)
	if err != nil {
		return false, err
	}
	if !stale && (!changed || u.env.GOOS != "darwin") {
		return false, nil
	}
	return true, u.step("reload")
}
