package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// A verify run on a VM route (#16, DECISIONS D-186) boots a throwaway clone of the newest golden, a scratch
// bundle (verify-PID.bundle in vm_dir, which emu reap deletes once its process is gone), in a VM slot of its own. It
// runs driver.VerifyScript there over ssh as the agent, with the container's paths moved into the guest's, and its
// only way out is the tunnel's forward of the guest's guestGoProxy to emu's registry proxy: no key forwarder, no MCP
// gateway, and a proxy listener only when the repo's policy sets verify_allow (D-191): then the guest's guestPort leads
// to its slot's verify listener, which allows those hosts alone. With verify_docker on the Linux VM route the command's
// container also gets the guest's Docker engine, whose only image source is the registry proxy's image route (D-473).
// Nothing of a workspace goes in: the store is neither read nor written.

// verifyPurpose names a verify run in its slot's holder line and its scratch bundle.
const verifyPurpose = "verify"

// verifyStartLimit bounds what comes before the command: the clone, the boot, the identity check, the tunnel, the
// self-check and the inputs. The command's limit (driver.VerifyLimit) counts from its client, so a slow boot does not
// eat into a cold build.
const verifyStartLimit = 15 * time.Minute

// verifyStopWait bounds the ssh that ends the agent's processes at the time limit.
const verifyStopWait = 10 * time.Second

// verifyScript is driver.VerifyScript in the guest: its container paths moved to the layout's, the container's /seed
// (the verify seed's history, which the checkout reads as an alternate object store) to verifySeed.
func (l layout) verifyScript() string {
	return strings.NewReplacer("/work/", l.work+"/", "/in/", l.in+"/", "/seed/", l.verifySeed+"/").Replace(driver.VerifyScript)
}

// verifyWorkCommand makes the workspace directory, the agent's, which a fresh clone lacks: before the siblings, one of
// which may land in it (~/work/NAME), so the siblings' install as root never creates it root-owned.
func (l layout) verifyWorkCommand() string { return bashScript(nil, `/bin/mkdir -p "$1"`, l.work) }

// verifySelfCheck is the self-check (selfCheckScript) of a verify guest whose run reaches hosts, the policy's
// verify_allow (D-191; none for most runs), over the admin's login: the guest's own filter is loaded, direct internet
// and the host's ssh and DNS are unreachable, and emu's registry proxy answers. Without hosts the guest's proxy port
// leads nowhere (a CONNECT gets no answer); with them it leads to the slot's verify listener, which refuses a host off
// the list: github.com, or example.invalid when the list names github.com.
func (l layout) verifySelfCheck(hosts []proxy.Host) string {
	probe := "github.com="
	if len(hosts) > 0 {
		probe = "github.com=403"
		if slices.Contains(hosts, "github.com") {
			probe = "example.invalid=403"
		}
	}
	return bashScript(nil, l.selfCheck(), proxy.GoProxyCheck(proxy.NetDev, goproxyURL), probe)
}

// verifyLimitOr is job's command's time limit: driver.VerifyLimit unless the tests set a shorter one.
func (d *Driver) verifyLimitOr(job importer.VerifyJob) time.Duration {
	if d.verifyLimit > 0 {
		return d.verifyLimit
	}
	return driver.VerifyLimit(job)
}

// Verify runs job on the driver's VM route. It refuses (job.NotRun, with a command to try) when the route is not set
// up, the base branch is missing, the registry proxy does not start, every VM slot of the route is taken or a Linux VM
// would go over the memory cap (it never waits for one), an input cannot be made, the proxy does not take the policy's
// verify_allow hosts, or the VM does not come up within
// verifyStartLimit. Otherwise the result is driver.RunVerifyClient's over ssh, classed as on the container route, with
// the command stopped at driver.VerifyLimit. A run the VM's floor, its egress confinement or an interrupt ended is not
// a result of the command and is reported as not run. The clone is stopped and deleted however the run ends; emu reap
// deletes one a killed emu left. A failed dependency fetch is not counted: the registry proxy sees every VM's tunnel as
// the host.
func (d *Driver) Verify(ctx context.Context, job importer.VerifyJob) importer.VerifyResult {
	p, err := d.verifyPlan(ctx, job)
	if err != nil {
		return verifyNotRun(job, "", err)
	}
	if job.Base != "" {
		if _, err := (repo.SeedSource{}).WithBase(context.Background(), job.Repo, &repo.BranchName{Name: job.Base}); err != nil {
			return job.NotRun(err.Error())
		}
	}
	if err := d.ensureProxy(ctx, d.c); err != nil {
		return job.NotRun("emu's registry proxy, the verify run's only network, did not start: " + err.Error())
	}
	if p.goproxy, err = goproxyPort(d.getenv); err != nil {
		return job.NotRun(err.Error())
	}
	sl, busy, err := d.verifySlot(job, p.size)
	if err != nil {
		return job.NotRun(err.Error())
	}
	if busy != "" {
		return job.NotRun(sys.Refuse("no VM slot: "+busy+"; a verify run does not wait for one", verifyTry(job)).Error())
	}
	in, err := d.makeVerifyInputs(ctx, job)
	if err != nil {
		sl.release()
		return job.NotRun(err.Error())
	}
	defer in.remove()
	s := d.newSession(ctx, p)
	defer s.close()
	s.slot, s.hasSlot = sl, true
	s.clone = images{dir: p.vmDir}.scratchOf(d.verifyScratch(), d.pid)
	r := s.verify(job, in)
	s.teardown(context.WithoutCancel(s.ctx), false)
	return r
}

// verifySlot takes a slot of the route's pool for job's run of size without waiting: busy says why none was taken.
func (d *Driver) verifySlot(job importer.VerifyJob, size vmSize) (slot, string, error) {
	purpose := job.Slug.String() + " " + verifyPurpose
	mem, err := d.memCap(size, true)
	if err != nil {
		return slot{}, "", err
	}
	if mem != nil {
		return d.plat.slots.tryMem(d.c.HostStateDir, purpose, *mem)
	}
	sl, holders, err := d.plat.slots.try(d.c.HostStateDir, purpose)
	if err != nil || holders == nil {
		return sl, "", err
	}
	return slot{}, d.plat.slots.busy(holders), nil
}

// verifyScratch names a verify run's scratch bundle: verify-PID.bundle, linux-verify-PID.bundle on the Linux VM route.
func (d *Driver) verifyScratch() string {
	if d.plat.linux {
		return linuxVerifyPurpose
	}
	return verifyPurpose
}

// linuxVerifyPurpose names a Linux VM verify run's scratch bundle (scratchPattern).
const linuxVerifyPurpose = "linux-verify"

// verifyPlan is the boot of job's run: the newest golden (with the identity daemon, as a session's fresh clone needs),
// the repo's VM size from policy, the free-space floor's default, emu-vm's deadline past both limits, and the policy's
// verify_allow hosts with the published ports their slot's verify listener is among; on the Linux VM route the
// golden's copy of the job's image, which the command runs in (D-413).
func (d *Driver) verifyPlan(ctx context.Context, job importer.VerifyJob) (sessionPlan, error) {
	vmDir, err := d.vmDir()
	if err != nil {
		return sessionPlan{}, err
	}
	if why := d.notSetUp(vmDir); why != "" {
		return sessionPlan{}, sys.Refuse("the "+d.plat.name+" VM route is not set up: "+why, "emu vm doctor")
	}
	p, err := d.runBase(job.Slug, job.Repo, "")
	if err != nil {
		return sessionPlan{}, err
	}
	if p.size, err = d.sizeFor(driver.RunOptions{}, job.Repo); err != nil {
		return sessionPlan{}, err
	}
	if d.plat.linux {
		if err := d.verifyLinuxPlan(ctx, &p, job); err != nil {
			return sessionPlan{}, err
		}
	}
	if err := d.checkFree(vmDir, sys.DefaultMinFree); err != nil {
		return sessionPlan{}, err
	}
	if p.admin, err = d.admin(); err != nil {
		return sessionPlan{}, err
	}
	if p.hosts = driver.VerifyHosts(job); len(p.hosts) > 0 && !p.mirror {
		if p.ports, err = proxy.HostPortsFromEnv(d.getenv); err != nil {
			return sessionPlan{}, err
		}
	}
	p.registryOnly, p.floor = true, sys.DefaultMinFree
	p.deadline = d.fx.clk.now().Add(verifyStartLimit + d.verifyLimitOr(job))
	return p, nil
}

// verifyLinuxPlan adds to p what a Linux VM verify run needs: the golden's copy of the job's image with the repo's
// shm (as the container route's verify gets it), and for a job with Docker the engine's memory and the image route's
// published ports, the only way its engine pulls (D-473).
func (d *Driver) verifyLinuxPlan(ctx context.Context, p *sessionPlan, job importer.VerifyJob) error {
	pol, err := policy.LoadPolicy(d.c.ConfigDir)
	if err != nil {
		return err
	}
	o := driver.RunOptions{Image: job.Image}
	pol.Apply(&o, job.Repo, d.Defaults())
	o.Image = job.Image
	if err := d.planImage(ctx, p, &o); err != nil {
		return err
	}
	if !job.Docker {
		return nil
	}
	var mem *sys.Mem
	if job.DockerMem > 0 {
		mem = &job.DockerMem
	}
	p.planDocker(mem, true)
	p.ports, err = proxy.HostPortsFromEnv(d.getenv)
	return err
}

// verifyTry is the command that runs job again by hand: emu verify on the same branch of the same repo.
func verifyTry(job importer.VerifyJob) string {
	if own, err := repo.SlugOf(repo.Path{Root: job.Repo}); err != nil || own != job.Slug {
		return "emu verify --help" // a task's workspace: its emu verify needs the task's name, which the job lacks
	}
	try := "emu verify"
	if branch, ok := strings.CutPrefix(job.Ref, "refs/agent/"+job.Slug.String()+"/"); ok {
		try += " --branch " + sys.ShellQuote(branch)
	}
	return try + " " + sys.ShellQuote(job.Repo)
}

// verifyInputs are the host files a verify run sends into its guest: the tars of the seed's history, of the include
// paths, of the commit's Git LFS objects and of the siblings' copies, each "" when there is none, in a temporary
// directory that remove deletes.
type verifyInputs struct {
	dir                          string
	seed, include, lfs, siblings string
	siblingPaths                 []string // where the siblings land in the guest
}

func (in verifyInputs) remove() {
	if in.dir != "" {
		_ = os.RemoveAll(in.dir)
	}
}

// makeVerifyInputs makes job's inputs from the host's policy and files, as the container route mounts them: the seed (an
// importer.VerifySeed directory), the include paths rechecked against what was approved, the host's Git LFS objects
// of the commit's tree (D-185), and the siblings at the guest paths a session has them.
func (d *Driver) makeVerifyInputs(ctx context.Context, job importer.VerifyJob) (in verifyInputs, err error) {
	if in.siblingPaths, err = d.plat.lay.siblingPaths(job.Siblings.Rels); err != nil {
		return in, err
	}
	lfs := verifyLFSPointers(ctx, job)
	if job.Seed.Dir == "" && len(job.Include) == 0 && len(lfs) == 0 && job.Siblings.Empty() {
		return in, nil
	}
	if in.dir, err = d.c.MkTemp(config.TempInclude, 0o700); err != nil {
		return in, err
	}
	if err = d.writeHistoryTars(ctx, job, &in); err == nil {
		err = writeCopyTars(ctx, job, lfs, &in)
	}
	if err != nil {
		in.remove()
		return in, err
	}
	return in, nil
}

// verifyLFSPointers are the Git LFS pointers of job's commit tree; none, with a note, when they cannot be read, so
// the run's LFS files stay pointer text as on the container route.
func verifyLFSPointers(ctx context.Context, job importer.VerifyJob) []repo.LFSPointer {
	lfs, err := repo.LFSTreePointers(ctx, job.Repo, job.Commit)
	if err != nil {
		sys.Info("note: cannot read the Git LFS pointers of %s: %v; its LFS files are pointer text in the verify run", job.Commit, err)
		return nil
	}
	return lfs
}

// writeHistoryTars writes into in.dir the tars the system's tar makes: the seed's history and the include paths,
// rechecked against what was approved.
func (d *Driver) writeHistoryTars(ctx context.Context, job importer.VerifyJob, in *verifyInputs) error {
	if job.Seed.Dir != "" {
		in.seed = filepath.Join(in.dir, "seed.tar")
		if err := d.tarFiles(ctx, job.Seed.Dir, []string{"."}, in.seed); err != nil {
			return sys.Errorf("the verify seed's tar failed: %v", err)
		}
	}
	if len(job.Include) == 0 {
		return nil
	}
	if err := repo.RecheckIncludes(repo.Path{Root: job.Repo}, job.Include); err != nil {
		return err
	}
	in.include = filepath.Join(in.dir, driver.VerifyIncludeTar)
	if err := d.tarFiles(ctx, job.Repo, repo.IncludeArgs(job.Include), in.include); err != nil {
		return sys.Errorf("include failed: %v", err)
	}
	return nil
}

// writeCopyTars writes into in.dir the tars emu makes itself: the Git LFS objects of lfs and the siblings' copies.
func writeCopyTars(ctx context.Context, job importer.VerifyJob, lfs []repo.LFSPointer, in *verifyInputs) error {
	if len(lfs) > 0 {
		in.lfs = filepath.Join(in.dir, driver.VerifyLFSTar)
		if err := repo.StageLFSObjects(ctx, job.Repo, lfs, in.lfs, "the verify run"); err != nil {
			return err
		}
	}
	if !job.Siblings.Empty() {
		in.siblings = filepath.Join(in.dir, siblingsTar)
		if err := writeSiblingTar(in.siblings, job.Siblings); err != nil {
			return sys.Errorf("siblings copy failed: %v", err)
		}
	}
	return nil
}

// verify brings the guest up within verifyStartLimit and runs job in it.
func (s *session) verify(job importer.VerifyJob, in verifyInputs) importer.VerifyResult {
	ctx, cancel := context.WithTimeout(s.ctx, verifyStartLimit)
	err := s.startVerify(ctx, in)
	late := errors.Is(ctx.Err(), context.DeadlineExceeded)
	cancel()
	if err != nil {
		if why := s.verifyLost(); why != "" {
			return job.NotRun(why)
		}
		if late {
			err = sys.Errorf("it did not come up within %s", verifyStartLimit)
		}
		return verifyNotRun(job, "the verify run's "+s.p.vmName+" VM did not start: ", err)
	}
	job.Starting("a throwaway clone of " + filepath.Base(s.p.golden) + " whose only network reaches " + driver.VerifyReach(job))
	l, remote := s.d.agent(), bashScript(verifyEnv(job), s.lay().verifyScript(), driver.VerifyScriptArgs(job)[1:]...) // bashScript gives $0
	if s.p.image != "" {
		cmd := slices.Concat([]string{"/usr/bin/env"}, verifyContainerEnv(job), []string{"/bin/bash", "-c", s.lay().verifyScript()},
			driver.VerifyScriptArgs(job))
		l, remote = s.p.admin, s.lay().containerCommand(s.p.container(), cmd)
	}
	r := driver.RunVerifyClient(job, filepath.Base(s.p.golden), "ssh", s.d.verifyLimitOr(job),
		func(stdin io.Reader, stdout, stderr io.Writer) error {
			return s.g.ssh(s.ctx, l, remote, cmdIO{stdin: stdin, stdout: stdout, stderr: stderr})
		},
		func() error {
			// As docker stop does in a container: end every process of the agent's, which ends the command's ssh.
			ctx, cancel := context.WithTimeout(s.ctx, verifyStopWait)
			defer cancel()
			_ = s.g.ssh(ctx, s.d.agent(), endAgentProcesses, cmdIO{stdout: io.Discard, stderr: io.Discard})
			return nil
		})
	if why := s.verifyLost(); why != "" {
		return job.NotRun(why)
	}
	if s.vm.exited() {
		return job.NotRun(fmt.Sprintf("the verify run's "+s.p.vmName+" VM stopped during the run (emu-vm exited with status %d), so the command's result is not known", s.vm.rc()))
	}
	if s.p.docker && r.Ran {
		r.Images = s.engineImages()
	}
	return r
}

// engineImagesWait bounds engineImages's ssh: the guest may be wedged, and the result must not wait on it.
const engineImagesWait = 30 * time.Second

// engineImages are the images the verify run's Docker engine pulled (pulledImages, D-473): none, with a note, when
// the engine cannot be asked.
func (s *session) engineImages() []string {
	var known []string
	if gi, err := readGoldenImages(s.p.golden); err == nil {
		for _, g := range gi.all() {
			known = append(known, g.Guest)
		}
	}
	ctx, cancel := context.WithTimeout(s.ctx, engineImagesWait)
	defer cancel()
	var out strings.Builder
	if err := s.g.ssh(ctx, s.p.admin, dockerImagesCommand, cmdIO{stdout: &out, stderr: io.Discard}); err != nil {
		sys.Info("note: cannot list the images the verify run's Docker engine pulled: %v", err)
		return nil
	}
	return pulledImages(out.String(), known)
}

// verifyLost is why emu stopped the guest under a verify run, so that what it reported is not the command's result:
// "" when it did not.
func (s *session) verifyLost() string {
	switch {
	case s.egressLost.Load():
		return "the verify run's " + s.p.vmName + " VM lost its egress confinement (see above), so emu stopped it"
	case s.breached.Load():
		return "vm_dir's volume went below its free-space floor during the verify run, so emu stopped the VM"
	case s.ctx.Err() != nil:
		return "emu was interrupted during the verify run"
	}
	return ""
}

// verifyNotRun is job's not-run result for err, after what; err's own try line is kept, else emu vm doctor is named.
func verifyNotRun(job importer.VerifyJob, what string, err error) importer.VerifyResult {
	r := sys.RefusalOf(err.Error())
	if r.Try == "" {
		r.Try = "emu vm doctor"
	}
	r.What = what + r.What
	return job.NotRun(r.Error())
}

// startVerify boots the fresh clone in the slot the caller took, gives the slot's verify listener the policy's
// verify_allow hosts (none drops what a killed holder of the slot left), opens the tunnel to the registry proxy and,
// with hosts, to that listener, watches the confinement as a session does, runs the self-check and sends the inputs in.
func (s *session) startVerify(ctx context.Context, in verifyInputs) error {
	if err := s.boot(ctx, "", verifyPurpose, false); err != nil {
		return err
	}
	if err := sys.InSpan(ctx, "proxy.slot-hosts", s.slotHosts); err != nil {
		return sys.Errorf("the proxy did not take the policy's verify_allow hosts: %v", err)
	}
	if s.p.docker {
		if err := sys.InSpan(ctx, "docker.golden", s.dockerGolden); err != nil {
			return err
		}
	}
	if err := s.openTunnel(ctx); err != nil {
		return err
	}
	s.watchEgress()
	if err := sys.InSpan(ctx, "self-check", s.verifyCheck, sys.WaitsOn(s.tunnelUp.ID())); err != nil {
		return err
	}
	if s.p.image != "" {
		s.push = s.g
		if err := sys.InSpan(ctx, "docker.start", s.dockerIn); err != nil {
			return err
		}
	}
	return sys.InSpan(ctx, "verify.inputs", func(ctx context.Context) error { return s.verifyInputsIn(ctx, in) })
}

// verifyCheck runs verifySelfCheck. Its return ends the tunnel's span, as selfCheck's does.
func (s *session) verifyCheck(ctx context.Context) error {
	if len(s.p.hosts) > 0 {
		sys.Info("checking the verify guest's egress: emu's registry proxy and the policy's verify_allow hosts only")
	} else {
		sys.Info("checking the verify guest's egress: emu's registry proxy only")
	}
	err := s.g.ssh(ctx, s.p.admin, s.lay().verifySelfCheck(s.p.hosts), cmdIO{})
	if exited(s.tunnel) {
		s.tunnelUp.End(errTunnelExited)
	}
	s.tunnelUp.End(nil)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return sys.Errorf("the guest's self-check failed (see above): its network is not confined to emu's registry proxy; nothing ran")
	}
	return nil
}

// verifyInputsIn sends in to the guest: as the agent the workspace directory, the seed's history extracted at
// the layout's verifySeed, and the include and Git LFS tars at its in (where the script's /in/inc.tar and /in/lfs.tar
// land); then the siblings, installed read-only through the admin's sudo as a session's refresh does.
func (s *session) verifyInputsIn(ctx context.Context, in verifyInputs) error {
	s.push = s.g
	if err := s.push.ssh(ctx, s.d.agent(), s.lay().verifyWorkCommand(), cmdIO{}); err != nil {
		return fmt.Errorf("make the workspace directory in the guest: %w", err)
	}
	if in.seed != "" {
		if err := s.sendFile(ctx, in.seed, extractCommand(s.lay().verifySeed)); err != nil {
			return fmt.Errorf("copy the verify seed into the guest: %w", err)
		}
	}
	if in.include != "" {
		if err := s.sendFile(ctx, in.include, receiveCommand(s.lay().in+"/"+driver.VerifyIncludeTar)); err != nil {
			return fmt.Errorf("copy the include paths into the guest: %w", err)
		}
	}
	if err := s.sendLFS(ctx, in.lfs); err != nil {
		return err
	}
	if in.siblings != "" {
		if err := s.sendFileAs(ctx, s.p.admin, in.siblings, s.lay().siblingsCommand(in.siblingPaths, nil)); err != nil {
			return sys.Errorf("the siblings copy failed in the guest: %v", err)
		}
	}
	return nil
}

// verifyEnv is the command's environment in the guest, as the container route gives it: the golden's tools first on
// PATH, a UTF-8 locale, EMU_VERIFY=1, the repo's policy env and the registry settings for the tunnel's end of emu's
// registry proxy (driver.VerifyRegistryEnv), which the policy env overrides.
func verifyEnv(job importer.VerifyJob) []string {
	return slices.Concat([]string{"PATH=" + refreshPath, "LANG=en_US.UTF-8"}, verifyContainerEnv(job))
}

// verifyContainerEnv is verifyEnv in the session image's container on a Linux guest (D-413), whose PATH and locale are
// the image's and the container's.
func verifyContainerEnv(job importer.VerifyJob) []string {
	return slices.Concat([]string{"EMU_VERIFY=1"}, job.Env, driver.VerifyRegistryEnv(job.Env, goproxyURL))
}
