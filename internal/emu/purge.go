package emu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// purgeHost is what Purge reads and does outside this process. Tests replace it.
type purgeHost struct {
	objects  func(context.Context) ([]dockerdriver.InstanceObject, error)
	networks func(context.Context) ([]string, error) // the live sessions' networks
	vms      func(context.Context) (int, error)      // how many VMs of the instance run
	// work measures what deleting each container workspace would lose.
	work   func(context.Context, []workspace.Info) []workspace.WorkState
	remove func(context.Context, dockerdriver.InstanceObject) error
	stopVM func() (bool, error) // stops the instance's proxy VM; whether one ran
	vmNote string               // why vms and stopVM do nothing, "" when they work
}

func newPurgeHost(c *config.Config) purgeHost {
	h := purgeHost{
		objects:  dockerdriver.InstanceObjects,
		networks: dockerdriver.LiveNetworks,
		vms:      func(context.Context) (int, error) { return 0, nil },
		work: func(ctx context.Context, ws []workspace.Info) []workspace.WorkState {
			return containerWork(ctx, c, ws)
		},
		remove: func(ctx context.Context, o dockerdriver.InstanceObject) error {
			return dockerdriver.RemoveInstanceObject(ctx, c, o)
		},
		stopVM: func() (bool, error) { return false, nil },
	}
	if runtime.GOOS == "darwin" {
		// The policy names the VM directory. An instance left by an older emu may hold keys this one refuses, and is
		// what a purge is for; no VM uses the Docker objects it deletes (#280).
		if _, err := policy.LoadGlobalPolicy(c.ConfigDir); err != nil {
			h.vmNote = fmt.Sprintf("The instance's VMs were not checked or stopped: cannot read its policy: %v", err)
		} else {
			h.vms = vmdriver.New(c).LiveSessions
			h.stopVM = func() (bool, error) { return vmdriver.StopProxyVM(c, true) }
		}
	}
	return h
}

// containerWork is workStates of container workspaces on the docker driver, which a macOS host has no route for
// (D-512). Without the image that reads them it asks nothing of docker, which would look for the image in a registry.
func containerWork(ctx context.Context, c *config.Config, ws []workspace.Info) []workspace.WorkState {
	if _, err := docker.InspectImage(ctx, c.Image); err != nil {
		states := make([]workspace.WorkState, len(ws))
		for i := range states {
			states[i].Unknown = "the image that reads it, " + c.Image + ", is not in Docker"
		}
		return states
	}
	return workStatesOn(ctx, c, []driver.Driver{dockerdriver.Driver{Config: c}}, ws, nil)
}

// Purge is emu down --purge: it stops a named instance's proxy and deletes the instance's Docker objects, after
// asking a person at a terminal; no flag skips the question. It refuses the default instance, and an instance with a
// live session or another emu command at work. A workspace whose work the host lacks, or whose work cannot be measured,
// stays with its HOME, as does one that is quarantined. The instance's directories are named, never deleted.
func Purge(c *config.Config) error {
	name := instance.Name()
	if err := refuseDefaultPurge(name); err != nil {
		return err
	}
	ctx := context.Background()
	if err := docker.NeedDocker(ctx); err != nil {
		return err
	}
	return purge(ctx, c, name, newPurgeHost(c), os.Stdout)
}

func refuseDefaultPurge(name string) error {
	if name != "" {
		return nil
	}
	return sys.Refuse("emu down --purge needs a named instance: "+instance.Env+" is not set\n  it never deletes the default instance's Docker objects",
		instance.Env+"=<name> emu down --purge")
}

func purge(ctx context.Context, c *config.Config, name string, h purgeHost, out io.Writer) error {
	// A container session's start brings the proxy up first, so none gets past this lock until the purge is over.
	lock, err := proxy.LockUp(c)
	if err != nil {
		return err
	}
	defer lock.Release()
	objects, err := h.objects(ctx)
	if err != nil {
		return err
	}
	release, err := lockInstance(c, objects)
	defer release()
	if err != nil {
		return err
	}
	if err := refuseLive(ctx, name, h, objects); err != nil {
		return err
	}
	plan := planPurge(c, objects, func(ws []workspace.Info) []workspace.WorkState { return h.work(ctx, ws) })
	plan.print(out, c, name)
	if h.vmNote != "" {
		_, _ = fmt.Fprintln(out, h.vmNote)
	}
	if len(plan.remove) > 0 {
		if err := confirmPurge(name, len(plan.remove)); err != nil {
			return err
		}
		// The question may have waited for long: look again for a session that takes none of the locks held here, as one
		// with another EMU_TMP does.
		now, err := h.objects(ctx)
		if err != nil {
			return err
		}
		if err := refuseLive(ctx, name, h, now); err != nil {
			return err
		}
	}
	if ran, err := h.stopVM(); err != nil {
		return err
	} else if ran {
		_, _ = fmt.Fprintln(out, "proxy VM stopped")
	}
	var errs []error
	for _, o := range plan.remove {
		if err := h.remove(ctx, o); err != nil {
			errs = append(errs, err)
			continue
		}
		_, _ = fmt.Fprintf(out, "removed %s %s\n", o.Kind, o.Name)
	}
	return errors.Join(errs...)
}

// lockInstance takes the lock of every workspace of the instance, those that ever had one and those of objects, so no
// emu command of the instance is at work and none starts on one until release, which is never nil.
func lockInstance(c *config.Config, objects []dockerdriver.InstanceObject) (release func(), err error) {
	var locks []*workspace.Lock
	release = func() {
		for _, l := range locks {
			l.Release()
		}
	}
	slugs, err := workspace.LockedSlugs(c)
	if err != nil {
		return release, err
	}
	for _, o := range objects {
		if o.Slug != (repopkg.Slug{}) {
			slugs = append(slugs, o.Slug)
		}
	}
	taken := map[repopkg.Slug]bool{}
	for _, s := range slugs {
		if taken[s] {
			continue
		}
		l, err := workspace.LockWorkspace(c, s)
		if err != nil {
			return release, err
		}
		taken[s], locks = true, append(locks, l)
	}
	return release, nil
}

// refuseLive refuses while a session of the instance is live: a container of its own that has not ended, a session's
// network or a VM.
func refuseLive(ctx context.Context, name string, h purgeHost, objects []dockerdriver.InstanceObject) error {
	var live []string
	for _, o := range objects {
		if o.Live {
			live = append(live, "container "+sys.SanitizeLine(o.Name))
		}
	}
	nets, err := h.networks(ctx)
	if err != nil {
		return err
	}
	for _, n := range nets {
		live = append(live, "network "+sys.SanitizeLine(n))
	}
	vms, err := h.vms(ctx)
	if err != nil {
		return err
	}
	if vms > 0 {
		live = append(live, fmt.Sprintf("%d VM(s)", vms))
	}
	if len(live) == 0 {
		return nil
	}
	return sys.Refuse(fmt.Sprintf("the emu instance %q has a live session (%s); exit it first", name, strings.Join(live, ", ")), instance.Env+"="+name+" emu ls")
}

// purgePlan is what a purge removes, in order, and what it leaves with the reason.
type purgePlan struct {
	remove []dockerdriver.InstanceObject
	keep   []keptObject
}

type keptObject struct {
	dockerdriver.InstanceObject
	why string
}

// planPurge decides on each of objects. work measures the workspaces it is given. The image that reads workspaces
// stays while one does, so that the next purge or `emu doctor --legacy` can read it.
func planPurge(c *config.Config, objects []dockerdriver.InstanceObject, work func([]workspace.Info) []workspace.WorkState) purgePlan {
	kept := keptWorkspaces(c, objects, work)
	var p purgePlan
	keep := func(o dockerdriver.InstanceObject, why string) { p.keep = append(p.keep, keptObject{o, why}) }
	for _, o := range objects {
		why, held := kept[o.Slug]
		switch {
		case o.Foreign != "":
			keep(o, o.Foreign)
		case (o.Workspace || o.Home) && o.Slug == (repopkg.Slug{}):
			keep(o, "not a workspace name, so the work it holds is unknown")
		case o.Workspace && held:
			keep(o, why)
		case o.Home && held:
			keep(o, "the HOME of a workspace that stays")
		case o.Kind == dockerdriver.ObjectImage && o.Name == c.Image && len(kept) > 0:
			keep(o, "it reads the workspaces that stay")
		default:
			p.remove = append(p.remove, o)
		}
	}
	return p
}

// keptWorkspaces are the workspaces among objects that a purge must not delete, each with the reason.
func keptWorkspaces(c *config.Config, objects []dockerdriver.InstanceObject, work func([]workspace.Info) []workspace.WorkState) map[repopkg.Slug]string {
	var ws []workspace.Info
	for _, o := range objects {
		if o.Workspace && o.Slug != (repopkg.Slug{}) {
			ws = append(ws, workspace.Info{Kind: workspace.KindContainer, Slug: o.Slug, Repo: o.Repo})
		}
	}
	kept := map[repopkg.Slug]string{}
	if len(ws) == 0 {
		return kept
	}
	ws = workspace.WithOwners(workspace.WithRecords(ws, workspace.LoadRecords(c)), workspace.LoadTasks(c))
	for i, st := range work(ws) {
		from := ""
		if ws[i].Repo != "" {
			from = " of " + sys.SanitizeLine(ws[i].Repo)
		}
		switch {
		case ws[i].Quarantined:
			kept[ws[i].Slug] = "quarantined" + from
		case !st.Clean():
			kept[ws[i].Slug] = "unimported work" + from + ": " + st.String()
		}
	}
	return kept
}

// print lists what the purge deletes, what it keeps and why, and the instance's directories.
func (p purgePlan) print(out io.Writer, c *config.Config, name string) {
	var b strings.Builder
	if len(p.remove) == 0 {
		fmt.Fprintf(&b, "emu instance %s has nothing in Docker to delete\n", name)
	} else {
		fmt.Fprintf(&b, "Docker objects of emu instance %s to delete:\n", name)
		for _, o := range p.remove {
			fmt.Fprintf(&b, "  %s %s\n", o.Kind, sys.SanitizeLine(o.Name))
		}
	}
	var volumes []string
	if len(p.keep) > 0 {
		b.WriteString("Kept:\n")
		for _, k := range p.keep {
			fmt.Fprintf(&b, "  %s %s (%s)\n", k.Kind, sys.SanitizeLine(k.Name), k.why)
			if k.Workspace || k.Home {
				volumes = append(volumes, sys.ShellQuote(k.Name))
			}
		}
	}
	if len(volumes) > 0 {
		next, command := "To keep that work, import it from its repo, then purge again", "emu import"
		if runtime.GOOS == "darwin" { // no container route, so no import from a volume (D-512)
			next, command = "To see what these volumes hold", "emu doctor --legacy"
		}
		fmt.Fprintf(&b, "%s:\n%s\nTo delete them with their work:\n%s\n", next, sys.TryLine(instance.Env+"="+name+" "+command),
			sys.TryLine("docker volume rm "+strings.Join(volumes, " ")))
	}
	b.WriteString("Instance directories, left in place:\n")
	dirs := []string{c.StateDir, c.ConfigDir, c.TmpDir}
	if p, err := policy.LoadGlobalPolicy(c.ConfigDir); err == nil { // without a readable policy, vm_dir is not known
		dirs = append(dirs, p.VMDir)
	}
	for _, d := range dirs {
		if _, err := os.Stat(d); err == nil {
			fmt.Fprintf(&b, "  %s\n", filepath.Clean(d))
		}
	}
	_, _ = io.WriteString(out, b.String())
}

// confirmPurge asks before n objects of instance name go. There is no flag that answers it.
func confirmPurge(name string, n int) error {
	ok, err := console().Confirm(false, fmt.Sprintf("Delete these %d Docker objects of emu instance %s?", n, name),
		"emu down --purge", instance.Env+"="+name+" emu down --purge")
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("cancelled; nothing deleted")
	}
	return nil
}
