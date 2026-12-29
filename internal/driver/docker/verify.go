package docker

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
)

// verifyArgs is the `docker run` of one verify job in image, named name, on network (createVerifyNet), with deadline
// as its reap label and with the CPUs of cpus (cpusetFor). It is export's profile (HardenArgs) with a
// session's caps and the inputs a session gets from host policy: its policy env, a dev session's registry settings
// for the Go module proxy (driver.VerifyRegistryEnv), its /dev/shm, its free-space floor's label, and mounts (verifyMounts), the include copy and
// the siblings. Nothing else of the host: no session's HOME or workspace volume, no provider keys. A job with verify_allow hosts
// (D-191) also gets a dev session's web proxy settings, for the proxy on its network, which lets it reach those hosts
// alone; one without gets no web proxy. /work and HOME are anonymous volumes, removed with the container: the image
// gives each its owner, the agent user.
func verifyArgs(job importer.VerifyJob, name, image, network string, deadline Deadline, cpus cpuPlan, mounts []string) []string {
	mem := job.Mem.Docker()
	a := []string{"run", "--rm", "-i", "--init", "--name", name, "--network", network,
		"--cpus", cmp.Or(cpus.quota, job.CPUs), "--memory", mem, "--memory-swap", mem, "--pids-limit", "2048", "--ulimit", "nofile=8192:8192"}
	a = append(a, cpusetArgs(cpus.set)...)
	a = append(a, shmArgs(job.Shm)...)
	a = append(a, HardenArgs()...)
	a = append(a, "--mount", "type=volume,destination=/work", "--mount", "type=volume,destination=/home/agent",
		"--label", "emu=1", "--label", slugLabel(job.Slug), "--label", deadlineLabel+"="+deadline.String())
	if job.MinFree > 0 {
		a = append(a, "--label", minFreeLabel+"="+strconv.FormatInt(int64(job.MinFree), 10))
	}
	a = append(a, instanceLabelArgs()...)
	a = append(a, "-w", "/work", "-e", "LANG=C.UTF-8", "-e", "EMU_VERIFY=1")
	if len(job.Hosts) > 0 {
		for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
			a = append(a, "-e", k+"="+ProxyURL(proxy.NetDev))
		}
		no := noProxy(true, nil, nil)
		a = append(a, "-e", "NO_PROXY="+no, "-e", "no_proxy="+no, "-e", "NODE_USE_ENV_PROXY=1")
	}
	for _, kv := range slices.Concat(job.Env, driver.VerifyRegistryEnv(job.Env, proxy.GoProxyURL)) {
		a = append(a, "-e", kv)
	}
	a = append(a, mounts...)
	a = append(a, image, "bash", "-c", driver.VerifyScript)
	return append(a, driver.VerifyScriptArgs(job)...)
}

// verifyNetSuffix ends the name of a verify run's network, which is its container's name and this; a run with
// verify_allow hosts (D-191) has verifyHostsNetSuffix instead, which tells ReconnectProxy to join the proxy to it too.
const (
	verifyNetSuffix      = "-vnet"
	verifyHostsNetSuffix = "-vhnet"
)

// createVerifyNet creates the network of verify container name (D-181): internal, on a free /28 of the dev pool's
// verify slice (proxy.Pools.Verify), labelled with the run's deadline d so that emu reap removes it if emu import is
// gone, and with the Go module proxy, which also serves the package registries, joined to it. Without hosts the proxy
// (Squid) never joins it, so the run reaches emu's registry proxy and nothing else: no web proxy, no GitHub, no key
// forwarder. With hosts (verify_allow, D-191) the proxy joins it too; Squid serves the verify slice on the dev listener
// alone and allows it nothing but the run's own entry of per-session hosts (startVerifyHosts). It returns the
// network's name and subnet.
func createVerifyNet(ctx context.Context, name string, s repo.Slug, d Deadline, hosts bool) (string, netip.Prefix, error) {
	pools, err := proxy.PoolsFromEnv()
	if err != nil {
		return "", netip.Prefix{}, err
	}
	network := name + verifyNetSuffix
	if hosts {
		network = name + verifyHostsNetSuffix
	}
	subnet, err := allocNet(ctx, network, pools.Verify(), "verify runs", proxy.PoolDevEnv, s, d, 0)
	if err != nil {
		return "", netip.Prefix{}, err
	}
	err = joinGoProxy(ctx, network)
	if err == nil && hosts {
		err = joinNet(ctx, network, proxy.ProxyContainer(), "")
	}
	if err != nil {
		_ = removeSessionNet(context.WithoutCancel(ctx), network)
		return "", netip.Prefix{}, err
	}
	return network, subnet, nil
}

// fetchErrors is how many of the requests from subnet, a verify run's network, emu's registry proxy answered with a
// 5xx since since, read from its log. A log that cannot be read counts none, and says so.
func fetchErrors(ctx context.Context, subnet netip.Prefix, since time.Time) int {
	out, err := sys.CombinedOutputCmd(ctx, dockercli.Docker("logs", "--since", since.UTC().Format(time.RFC3339Nano), proxy.GoProxyContainer()))
	if err != nil {
		sys.Warn("a failed dependency fetch will not be marked in the verify result\n  cannot read the registry proxy's log: %s",
			sys.SanitizeLine(strings.TrimSpace(string(out))))
		return 0
	}
	return countFetchErrors(string(out), subnet)
}

// countFetchErrors counts the lines of the registry proxy's log (DATE TIME CLIENT METHOD PATH STATUS, goproxy.Server)
// whose client is in subnet and whose status is a 5xx: an upstream that failed or was refused (502), or a proxy too
// busy to fetch (503). A 404 is the registry's own answer (no such package), not a failed fetch.
func countFetchErrors(log string, subnet netip.Prefix) int {
	n := 0
	for line := range strings.Lines(log) {
		f := strings.Fields(line)
		if len(f) != 6 {
			continue
		}
		client, err := netip.ParseAddr(f[2])
		status, serr := strconv.Atoi(f[5])
		if err == nil && serr == nil && subnet.Contains(client) && status >= 500 && status <= 599 {
			n++
		}
	}
	return n
}

// verifyMounts are the read-only mounts of job's run, from the host's policy and files: the history the run starts from
// (job.Seed, at /seed, which the run's checkout uses as an alternate object store), the include paths as one tar
// in a temporary directory at /in (the tar a session's include copy reads, repo.RecheckIncludes first) beside the
// host's Git LFS objects of the commit's tree (a seed's staging, D-185), and each sibling at the position a session
// has it (siblingArgs), staged under stage. release removes both; it is safe after an error.
func (d Driver) verifyMounts(ctx context.Context, job importer.VerifyJob, stage string) (mounts []string, release func(), err error) {
	var cleanups []string
	release = func() {
		for _, p := range cleanups {
			_ = os.RemoveAll(p)
		}
	}
	defer func() {
		if err != nil {
			release()
		}
	}()
	if job.Seed.Dir != "" {
		if err := shareTree(job.Seed.Dir); err != nil {
			return nil, release, err
		}
		mounts = append(mounts, "-v", job.Seed.Dir+":/seed:ro")
	}
	lfs, err := repo.LFSTreePointers(ctx, job.Repo, job.Commit)
	if err != nil {
		sys.Note("LFS files are pointer text in the verify run of %s\n  cannot read the LFS pointers: %v", job.Commit, err)
		lfs = nil
	}
	if len(job.Include) > 0 || len(lfs) > 0 {
		dir, err := driver.TarPaths(d.Config, ctx, repo.Path{Root: job.Repo}, config.TempInclude, driver.VerifyIncludeTar, job.Include)
		if err != nil {
			return nil, release, err
		}
		cleanups = append(cleanups, dir)
		if len(lfs) > 0 {
			if err := repo.StageLFSObjects(ctx, job.Repo, lfs, filepath.Join(dir, driver.VerifyLFSTar), "the verify run"); err != nil {
				return nil, release, err
			}
		}
		mounts = append(mounts, "-v", dir+":/in:ro")
	}
	if !job.Siblings.Empty() {
		paths, err := siblingPaths(job.Siblings.Rels)
		if err != nil {
			return nil, release, err
		}
		cleanups = append(cleanups, stage)
		if err := stageSiblings(stage, job.Siblings); err != nil {
			return nil, release, err
		}
		mounts = append(mounts, siblingArgs(stage, paths)...)
	}
	return mounts, release, nil
}

// verifyImageReady says why ext's image (the base image when "") cannot run a verify now: Docker is not running, it
// lacks the policy's container runtime, or the image is not built. A stale extension runs, as a session would.
func verifyImageReady(ctx context.Context, c *config.Config, ext imageext.Name) error {
	if err := dockercli.NeedDocker(ctx); err != nil {
		return err
	}
	if err := checkRuntime(ctx, c); err != nil {
		return err
	}
	if ext == "" {
		return ensureImage(ctx, c)
	}
	return imageext.HostImages(c.HostStateDir).Check(ctx, c.ConfigDir, ext, c.Image).Err(ext)
}

// verifyReady says why job cannot run now: its image (verifyImageReady) or its base branch is missing.
func (d Driver) verifyReady(ctx context.Context, job importer.VerifyJob) error {
	if err := verifyImageReady(ctx, d.Config, job.Image); err != nil || job.Base == "" {
		return err
	}
	_, err := (repo.SeedSource{}).WithBase(context.Background(), job.Repo, &repo.BranchName{Name: job.Base})
	return err
}

// verifyMem holds job's memory under the containers' budget, or refuses: a verify run never waits.
func (d Driver) verifyMem(ctx context.Context, job importer.VerifyJob) (*slotfile.Held, error) {
	claim, err := d.claimMem(ctx, job.Mem, job.Slug.String()+" verify")
	if err != nil {
		return nil, err
	}
	held, why, err := claim.take()
	if err == nil && why != "" {
		err = sys.Refuse(why+"; a verify run does not wait for it", driver.VerifyTry(job))
	}
	return held, err
}

// verifyEngine is the CPUs and the container runtime job's run gets.
func (d Driver) verifyEngine(ctx context.Context, job importer.VerifyJob) (cpus cpuPlan, rt string, err error) {
	if cpus, err = cpusetFor(ctx, job.CPUs); err == nil {
		rt, err = containerRuntime(d.Config)
	}
	return cpus, rt, err
}

// Verify runs job in a verify container (verifyArgs) from the repo's session image, on a network of its own whose only
// other member is emu's registry proxy (createVerifyNet), with a thin bundle of job.Ref from the host repo on its
// stdin, and stops it at driver.VerifyLimit (the policy's verify_timeout, else driver.VerifyTimeout), or kills it when
// Docker's disk drops below job.MinFree, which leaves it not run. The container and
// the network carry that deadline (plus a grace minute) as their reap label, so emu reap stops and removes them if emu
// import is gone. With verify_allow hosts (D-191) the proxy joins the network too, and the network's subnet gets those
// hosts as a session's subnet gets its repo's (proxy.StartSessionHosts) until the run ends. The run holds its memory
// under the containers' budget, and is not run while that is reached. The proxy is started
// first, as `emu run` starts it. A run that failed or timed out gets the count of the registry proxy's 5xx answers to
// it (VerifyResult.FetchErrors), so the report can tell a failed dependency fetch from a failed test.
func (d Driver) Verify(ctx context.Context, job importer.VerifyJob) importer.VerifyResult {
	if err := d.verifyReady(ctx, job); err != nil {
		return job.NotRun(err.Error())
	}
	image := sessionImage(d.Config.Image, job.Image)
	if job.Mem == 0 {
		job.Mem = containerMem
	}
	if job.Shm == 0 {
		job.Shm = containerShm
	}
	mem, err := d.verifyMem(ctx, job)
	if err != nil {
		return job.NotRun(err.Error())
	}
	defer mem.Release()
	if err := EnsureProxy(ctx, d.Config, CountLive); err != nil {
		return job.NotRun("emu's registry proxy, the verify run's only network, did not start: " + err.Error())
	}
	// The sibling stage, the network and the container below are what emu reap cleans up if this process is killed.
	if err := markReapable(); err != nil {
		return job.NotRun(err.Error())
	}
	name := fmt.Sprintf(verifyNamePrefix+"%s-%d-%s", job.Slug, os.Getpid(), job.Commit[:min(12, len(job.Commit))])
	deadline := deadlineAfter(time.Now(), sys.Timeout(driver.VerifyLimit(job)+time.Minute))
	hosts := driver.VerifyHosts(job)
	network, subnet, err := createVerifyNet(ctx, name, job.Slug, deadline, len(hosts) > 0)
	if err != nil {
		return job.NotRun(err.Error())
	}
	defer func() { _ = removeSessionNet(context.Background(), network) }()
	// Before anything runs on the network, as a session's start does; ended before the network goes (defers run in
	// reverse).
	endHosts, err := d.startVerifyHosts(ctx, network, subnet, hosts)
	if err != nil {
		return job.NotRun("the proxy did not take the policy's verify_allow hosts: " + err.Error())
	}
	defer endHosts()
	mounts, release, err := d.verifyMounts(ctx, job, filepath.Join(d.Config.StateDir, "siblings", name))
	defer release()
	if err != nil {
		return job.NotRun(err.Error())
	}
	cpus, rt, err := d.verifyEngine(ctx, job)
	if err != nil {
		return job.NotRun(err.Error())
	}
	job.Starting("a container whose only network reaches " + driver.VerifyReach(job))
	start := time.Now()
	r := runVerifyContainer(ctx, job, dockerDisk(d.Config.Image), image, name,
		inRuntime(rt, verifyArgs(job, name, image, network, deadline, cpus, mounts)))
	if r.Executed() && (r.Exit != 0 || r.TimedOut) {
		r.FetchErrors = fetchErrors(ctx, subnet, start)
	}
	return r
}

// runVerifyContainer runs job's verify container name to its end, stopping it at job's time limit and killing it, as a
// session is, when disk drops below job.MinFree. When ctx ends, the docker client is told to stop, and the container,
// which can outlive it, is stopped as at the time limit: the run's network can be removed only once the container is
// gone. A run the floor or an interrupt ended is not a result of the command.
func runVerifyContainer(ctx context.Context, job importer.VerifyJob, disk sys.DiskProbe, image, name string, args []string) importer.VerifyResult {
	stop := func() error { return dockercli.DockerQuiet(context.Background(), "stop", "-t", "5", name) }
	guard := newFloorGuard(disk, job.MinFree, name, func() error { return killContainer(name) })
	done := make(chan struct{})
	var watcher sync.WaitGroup
	watcher.Go(func() { enforceFloor(guard, time.Second, done) })
	r := driver.RunVerify(job, image, "docker run", dockercli.DockerContext(ctx, args...), stop)
	close(done)
	watcher.Wait()
	if ctx.Err() != nil {
		_ = stop() // fails when the container never started or is already gone
		return job.NotRun("emu was interrupted during the verify run")
	}
	if guard.breached {
		return job.NotRun("Docker's disk went below the min_free floor during the verify run, so emu stopped it")
	}
	return r
}

// startVerifyHosts allows a verify run's verify_allow hosts (D-191) from its network's subnet, as a session's repo hosts
// are allowed from its own (startSessionHosts), and returns what drops them again. A run without hosts costs nothing:
// Squid is not on its network.
func (d Driver) startVerifyHosts(ctx context.Context, network string, subnet netip.Prefix, hosts []proxy.Host) (end func(), err error) {
	if len(hosts) == 0 {
		return func() {}, nil
	}
	return d.startSessionHosts(ctx, network, subnet, hosts)
}
