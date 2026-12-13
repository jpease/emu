package docker

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// verifyArgs is the `docker run` of one verify job in image, named name, on network (createVerifyNet), with deadline
// as its reap label and pinned to the cores in cpuset ("" for none). It is export's profile (hardenArgs) with a
// session's caps and the inputs a session gets from host policy: its policy env, a dev session's registry settings
// for the Go module proxy (driver.VerifyRegistryEnv; the network's only other member), its /dev/shm, and mounts
// (verifyMounts), the include copy and the siblings. Nothing else of the host: no HOME or workspace volume, no
// provider keys, no web proxy. /work is an anonymous volume, removed with the container; HOME is a tmpfs.
func verifyArgs(job importer.VerifyJob, name, image, network string, deadline Deadline, cpuset string, mounts []string) []string {
	mem := job.Mem.Docker()
	a := []string{"run", "--rm", "-i", "--init", "--name", name, "--network", network,
		"--cpus", job.CPUs, "--memory", mem, "--memory-swap", mem, "--pids-limit", "2048", "--ulimit", "nofile=8192:8192"}
	a = append(a, cpusetArgs(cpuset)...)
	a = append(a, shmArgs(job.Shm)...)
	a = append(a, hardenArgs()...)
	a = append(a, "--mount", "type=volume,destination=/work", "--tmpfs", "/home/agent:size=1g,mode=1777,exec",
		"--label", "emu=1", "--label", slugLabel(job.Slug), "--label", deadlineLabel+"="+deadline.String())
	a = append(a, instanceLabelArgs()...)
	a = append(a, "-w", "/work", "-e", "LANG=C.UTF-8", "-e", "EMU_VERIFY=1")
	for _, kv := range slices.Concat(job.Env, driver.VerifyRegistryEnv(job.Env, proxy.GoProxyURL)) {
		a = append(a, "-e", kv)
	}
	a = append(a, mounts...)
	a = append(a, image, "bash", "-c", driver.VerifyScript)
	return append(a, driver.VerifyScriptArgs(job)...)
}

// verifyNetSuffix ends the name of a verify run's network, which is its container's name and this.
const verifyNetSuffix = "-vnet"

// createVerifyNet creates the network of verify container name (D-181): internal, on a free /28 of the dev pool's
// verify slice (proxy.Pools.Verify), labelled with the run's deadline d so that emu reap removes it if emu import is
// gone, and with the Go module proxy, which also serves the package registries, joined as its only other member. The
// proxy (Squid) never joins it, so the run reaches emu's registry proxy and nothing else: no web proxy, no GitHub, no
// key forwarder. It returns the network's name and subnet.
func createVerifyNet(ctx context.Context, name string, s repo.Slug, d Deadline) (string, netip.Prefix, error) {
	pools, err := proxy.PoolsFromEnv()
	if err != nil {
		return "", netip.Prefix{}, err
	}
	network := name + verifyNetSuffix
	subnet, err := allocNet(ctx, network, pools.Verify(), "verify runs", proxy.PoolDevEnv, s, d, 0)
	if err != nil {
		return "", netip.Prefix{}, err
	}
	if err := joinGoProxy(ctx, network); err != nil {
		_ = removeSessionNet(ctx, network)
		return "", netip.Prefix{}, err
	}
	return network, subnet, nil
}

// fetchErrors is how many of the requests from subnet, a verify run's network, emu's registry proxy answered with a
// 5xx since since, read from its log. A log that cannot be read counts none, and says so.
func fetchErrors(ctx context.Context, subnet netip.Prefix, since time.Time) int {
	out, err := sys.CombinedOutputCmd(ctx, dockercli.Docker("logs", "--since", since.UTC().Format(time.RFC3339Nano), proxy.GoProxyContainer()))
	if err != nil {
		fmt.Fprintf(os.Stderr, "emu: cannot read the registry proxy's log, so the verify result does not tell a failed dependency fetch apart: %s\n",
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
		mounts = append(mounts, "-v", job.Seed.Dir+":/seed:ro")
	}
	lfs, err := repo.LFSTreePointers(ctx, job.Repo, job.Commit)
	if err != nil {
		sys.Info("note: cannot read the Git LFS pointers of %s: %v; its LFS files are pointer text in the verify run", job.Commit, err)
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

// verifyImageReady says why ext's image (the base image when "") cannot run a verify now: Docker is not running, or
// the image is not built. A stale extension runs, as a session would.
func verifyImageReady(ctx context.Context, c *config.Config, ext imageext.Name) error {
	if err := dockercli.NeedDocker(ctx); err != nil {
		return err
	}
	if ext == "" {
		return ensureImage(ctx, c)
	}
	return imageext.Check(ctx, c.ConfigDir, ext, c.Image).Err(ext)
}

// Verify runs job in a verify container (verifyArgs) from the repo's session image, on a network of its own whose only
// other member is emu's registry proxy (createVerifyNet), with a thin bundle of job.Ref from the host repo on its
// stdin, and stops it at driver.VerifyTimeout. The container and the network carry that deadline (plus a grace
// minute) as their reap label, so emu reap stops and removes them if emu import is gone. The proxy is started first,
// as `emu run` starts it. A run that failed or timed out gets the count of the registry proxy's 5xx answers to it
// (VerifyResult.FetchErrors), so the report can tell a failed dependency fetch from a failed test.
func (d Driver) Verify(ctx context.Context, job importer.VerifyJob) importer.VerifyResult {
	if err := verifyImageReady(ctx, d.Config, job.Image); err != nil {
		return job.NotRun(err.Error())
	}
	if job.Base != "" {
		if _, err := (repo.SeedSource{}).WithBase(context.Background(), job.Repo, &repo.BranchName{Name: job.Base}); err != nil {
			return job.NotRun(err.Error())
		}
	}
	image := sessionImage(d.Config.Image, job.Image)
	if job.Mem == 0 {
		job.Mem = containerMem
	}
	if job.Shm == 0 {
		job.Shm = containerShm
	}
	if err := EnsureProxy(ctx, d.Config, CountLive(d.vmLive())); err != nil {
		return job.NotRun("emu's registry proxy, the verify run's only network, did not start: " + err.Error())
	}
	// The sibling stage, the network and the container below are what emu reap cleans up if this process is killed.
	if err := markReapable(); err != nil {
		return job.NotRun(err.Error())
	}
	name := fmt.Sprintf(verifyNamePrefix+"%s-%d-%s", job.Slug, os.Getpid(), job.Commit[:min(12, len(job.Commit))])
	deadline := deadlineAfter(time.Now(), sys.Timeout(driver.VerifyTimeout+time.Minute))
	network, subnet, err := createVerifyNet(ctx, name, job.Slug, deadline)
	if err != nil {
		return job.NotRun(err.Error())
	}
	defer func() { _ = removeSessionNet(context.Background(), network) }()
	mounts, release, err := d.verifyMounts(ctx, job, filepath.Join(d.Config.StateDir, "siblings", name))
	defer release()
	if err != nil {
		return job.NotRun(err.Error())
	}
	cpuset, err := cpusetFor(ctx, job.CPUs)
	if err != nil {
		return job.NotRun(err.Error())
	}
	job.Starting("a container whose only network reaches emu's registry proxy")
	start := time.Now()
	run := dockercli.DockerContext(ctx, verifyArgs(job, name, image, network, deadline, cpuset, mounts)...)
	r := driver.RunVerify(job, image, "docker run", run, func() error { return dockercli.DockerQuiet(context.Background(), "stop", "-t", "5", name) })
	if r.Executed() && (r.Exit != 0 || r.TimedOut) {
		r.FetchErrors = fetchErrors(ctx, subnet, start)
	}
	return r
}
