package docker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// verifyArgs is the `docker run` of one verify job in image, named name, with deadline as its reap label. It is
// export's profile (no network, hardenArgs) with a session's caps and the inputs a session gets from host policy:
// its policy env, its /dev/shm, and mounts (verifyMounts), the include copy and the siblings. Nothing else of the
// host: no HOME or workspace volume, no provider keys. /work is an anonymous volume, removed with the container; HOME
// is a tmpfs.
func verifyArgs(job importer.VerifyJob, name, image string, deadline Deadline, mounts []string) []string {
	mem := job.Mem.Docker()
	a := []string{"run", "--rm", "-i", "--init", "--name", name, "--network", "none",
		"--cpus", job.CPUs, "--memory", mem, "--memory-swap", mem, "--pids-limit", "2048", "--ulimit", "nofile=8192:8192"}
	a = append(a, shmArgs(job.Shm)...)
	a = append(a, hardenArgs()...)
	a = append(a, "--mount", "type=volume,destination=/work", "--tmpfs", "/home/agent:size=1g,mode=1777,exec",
		"--label", "emu=1", "--label", slugLabel(job.Slug), "--label", deadlineLabel+"="+deadline.String())
	a = append(a, instanceLabelArgs()...)
	a = append(a, "-w", "/work", "-e", "LANG=C.UTF-8", "-e", "EMU_VERIFY=1")
	for _, kv := range job.Env {
		a = append(a, "-e", kv)
	}
	a = append(a, mounts...)
	a = append(a, image, "bash", "-c", driver.VerifyScript)
	return append(a, driver.VerifyScriptArgs(job)...)
}

// verifyMounts are the read-only mounts of job's run, from the host's policy and files: the history the run starts from
// (job.Seed, at /seed, which the run's checkout uses as an alternate object store), the include paths as one tar
// in a temporary directory at /in (the tar a session's include copy reads, repo.RecheckIncludes first), and each
// sibling at the position a session has it (siblingArgs), staged under stage. release removes both; it is safe after
// an error.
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
	if len(job.Include) > 0 {
		dir, err := driver.TarPaths(d.Config, ctx, repo.Path{Root: job.Repo}, config.TempInclude, driver.VerifyIncludeTar, job.Include)
		if err != nil {
			return nil, release, err
		}
		cleanups = append(cleanups, dir)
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

// Verify runs job in a verify container (verifyArgs) from the repo's session image, with a thin bundle of job.Ref from the
// host repo on its stdin, and stops it at driver.VerifyTimeout. The container carries that deadline (plus a grace
// minute) as its reap label, so emu reap stops it if emu import is gone.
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
	// The sibling stage and the container below are what emu reap cleans up if this process is killed.
	if err := markReapable(); err != nil {
		return job.NotRun(err.Error())
	}
	name := fmt.Sprintf(verifyNamePrefix+"%s-%d-%s", job.Slug, os.Getpid(), job.Commit[:min(12, len(job.Commit))])
	mounts, release, err := d.verifyMounts(ctx, job, filepath.Join(d.Config.StateDir, "siblings", name))
	defer release()
	if err != nil {
		return job.NotRun(err.Error())
	}
	job.Starting("a network-less container")
	run := dockercli.DockerContext(ctx, verifyArgs(job, name, image, deadlineAfter(time.Now(), sys.Timeout(driver.VerifyTimeout+time.Minute)), mounts)...)
	return driver.RunVerify(job, image, "docker run", run, func() error { return dockercli.DockerQuiet(context.Background(), "stop", "-t", "5", name) })
}
