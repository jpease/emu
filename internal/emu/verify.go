package emu

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/linuximage"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// stageVerify writes the session's emu-verify (DECISIONS D-145) into dir, its context directory, which the
// session sees read-only at $EMU_CONTEXT: the script, executable, and beside it, read-only, the repo's policy verify
// command, its time limit in seconds (verify_timeout or the default, D-191), its policy include paths (NUL-terminated;
// not --include, which emu import's run lacks too) and its base, the inputs emu import's run takes from host policy.
// Nothing when the policy sets no verify. The files go with dir.
func stageVerify(dir string, o *driver.RunOptions) error {
	if o.Verify == "" {
		return nil
	}
	limit := o.VerifyTimeout
	if limit <= 0 {
		limit = driver.VerifyTimeout
	}
	files := []driver.HookFile{{Name: wsscript.VerifyExe, Body: wsscript.VerifySessionScript, Mode: 0o555},
		{Name: wsscript.VerifyCommandFile, Body: o.Verify, Mode: 0o444},
		{Name: wsscript.VerifyTimeoutFile, Body: strconv.FormatInt(int64(limit/time.Second), 10), Mode: 0o444}}
	if len(o.RepoInclude) > 0 {
		files = append(files, driver.HookFile{Name: wsscript.VerifyIncludeFile, Body: strings.Join(o.RepoInclude, "\x00") + "\x00", Mode: 0o444})
	}
	if o.Base != nil {
		files = append(files, driver.HookFile{Name: wsscript.VerifyBaseFile, Body: o.Base.String(), Mode: 0o444})
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.Name), []byte(f.Body), f.Mode); err != nil {
			return err
		}
	}
	return nil
}

// verificationOf is root's verify command for emu review: the host policy's verify and image keys, the policy inputs a
// session of the repo gets (include, env, siblings, base, shm: they key the stored results), its verify_timeout,
// verify_allow (D-191) and verify_docker (D-360) with the engine's sources (D-473), keyed too, docker_mem, and the
// results file. Nothing is read from the repo.
func verificationOf(c *config.Config, p *policy.Policy, root string, slug repopkg.Slug) importer.Verification {
	keys := p.Repo(root)
	v := importer.Verification{Command: keys.Verify, Image: p.RepoImage(root), Store: importer.VerifyStore(c.StateDir, slug),
		BaseStore: importer.VerifyBaseStore(c.StateDir, slug), Combined: importer.VerifyCombinedStore(c.StateDir, slug),
		Reviewed: workspace.ReviewedRecordPath(c, slug), Published: workspace.PublishedRecordPath(c, slug),
		Landed: workspace.LandedCachePath(c, slug), Analyses: workspace.AnalysisCachePath(c, slug)}
	v.Report = keys.VerifyReport
	v.Push = keys.PushRemote != "" && !keys.PushRepo.IsZero()
	v.Timeout = keys.VerifyTimeout.Duration()
	if v.Docker = keys.VerifyDocker; v.Docker {
		if keys.DockerMem != nil {
			v.DockerMem = *keys.DockerMem
		}
		// The engine is the Linux image's Docker Engine, pinned by that image's sources (D-473); an unreadable digest
		// keys as none, which only makes a stored result miss.
		v.Engine, _ = linuximage.Assets(shipped.Assets)
	}
	for _, h := range keys.VerifyAllow {
		v.Hosts = append(v.Hosts, string(h))
	}
	v.SeedDir = func() (string, error) { return c.MkTemp(config.TempVerifySeed, 0o755) }
	v.ScratchRepo = func() (string, error) { return c.MkTemp(config.TempVerifyRepo, 0o700) }
	if keys.Base != nil {
		v.Trunk = keys.Base.String()
	}
	var o driver.RunOptions
	p.Apply(&o, root, driver.Defaults{})
	v.IncludeRels, v.Env, v.SiblingRels = o.RepoInclude, driver.PolicyEnv(o.Env), o.Siblings
	if o.Shm != nil {
		v.Shm = *o.Shm
	}
	return v
}

// importVerification is verificationOf for emu import, run by d, the backend the import exported from, with the cpus
// and mem the repo's sessions get there from the policy (no flags), and the include paths and siblings checked on the
// host as emu run checks them. A policy input the host refuses (a missing include path, a sibling holding
// credentials, verify_docker off the Linux VM route) is Unready: the run does not happen, and says why. d decides
// whether and how it runs the command.
func importVerification(c *config.Config, p *policy.Policy, root string, slug repopkg.Slug, d driver.Driver) (importer.Verification, error) {
	v := verificationOf(c, p, root, slug)
	opts, _, err := ScanRunArgs(nil)
	if err != nil {
		return v, err
	}
	p.Apply(&opts, root, d.Defaults())
	v.CPUs, v.Mem, v.Verifier = opts.CPUs, opts.MemOr(d.Defaults().Mem), d
	path := repopkg.Path{Root: root}
	opts.Include = nil // the --include flag is a session's own
	if err := policy.DockerRefusal("verify_docker", d.Kind()); v.Docker && err != nil {
		v.Unready = err.Error()
	} else if v.Include, err = checkedIncludes(path, &opts, repopkg.BuildOf(context.Background(), root, opts.BuildOutput)); err != nil {
		v.Unready = err.Error()
	} else if v.Siblings, err = checkSiblings(c, root, opts.Siblings); err != nil {
		v.Unready = err.Error()
	}
	return v, nil
}

// Verify runs the repo's policy verify command on the host's backend for the repo, as emu import does, against the
// repo's HEAD or an imported branch (importer.VerifyManual), which with --task is one imported from that task's
// workspace (refs/agent/<task slug>/*, results kept under the task's slug). It reads no workspace and runs nothing from the repo on the
// host.
func Verify(c *config.Config, o importer.VerifyOptions) error {
	root, err := repopkg.ResolveRepo(context.Background(), o.RepoArg)
	if err != nil {
		return err
	}
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		return err
	}
	if o.Task != nil {
		t, err := findTask(c, root, *o.Task)
		if err != nil {
			return err
		}
		if root, err = taskRoot(c, t); err != nil {
			return err
		}
		slug = t.Slug
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		return err
	}
	d, err := Drivers(c).For(context.Background(), root, false)
	if err != nil {
		return err
	}
	v, err := importVerification(c, p, root.String(), slug, d)
	if err != nil {
		return err
	}
	return importer.VerifyManualTo(os.Stdout, o.JSON, root.String(), slug, o.Task, o.Branch, o.RepoArg, v)
}
