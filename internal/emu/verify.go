package emu

import (
	"context"
	"fmt"
	"io"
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
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// stageVerify writes the session's emu-verify (DECISIONS D-145) into dir, its context directory, which the
// session sees read-only at $EMU_CONTEXT: the script, executable, and beside it, read-only, the repo's policy verify
// command, its time limit in seconds (verify_timeout or the default, D-191), its environment for the registry proxy at
// registry (driver.SessionVerifyEnv), its policy include paths (NUL-terminated; not --include, which emu import's run
// lacks too) and its base, the inputs emu import's run takes from host policy. Nothing when the policy sets no verify.
// A session without the registry proxy gets VerifyNoRegistryFile too. The files go with dir.
func stageVerify(dir, registry string, o *driver.RunOptions) error {
	if o.Verify == "" {
		return nil
	}
	limit := o.VerifyTimeout
	if limit <= 0 {
		limit = driver.VerifyTimeout
	}
	files := []driver.HookFile{{Name: wsscript.VerifyExe, Body: wsscript.VerifySessionScript, Mode: 0o555},
		{Name: wsscript.VerifyCommandFile, Body: o.Verify, Mode: 0o444},
		{Name: wsscript.VerifyTimeoutFile, Body: strconv.FormatInt(int64(limit/time.Second), 10), Mode: 0o444},
		{Name: wsscript.VerifyEnvFile, Body: strings.Join(driver.SessionVerifyEnv(o, registry), "\n") + "\n", Mode: 0o444}}
	if !o.HasRegistry() {
		files = append(files, driver.HookFile{Name: wsscript.VerifyNoRegistryFile, Mode: 0o444})
	}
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
// verify_allow (D-191) and verify_docker (D-360) with the engine's sources (D-473) and its services (D-747), and its container_runtime (D-736), keyed too,
// docker_mem, and the results file. Nothing is read from the repo.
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
		v.Services = keys.VerifyServices
		// The engine is the Linux image's Docker Engine, pinned by that image's sources (D-473); an unreadable digest
		// keys as none, which only makes a stored result miss.
		v.Engine, _ = linuximage.Assets(shipped.Assets)
	}
	for _, h := range keys.VerifyAllow {
		v.Hosts = append(v.Hosts, string(h))
	}
	v.Runtime = p.ContainerRuntime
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
// host as emu run checks them, and with the repo's min_free. A policy input the host refuses (a missing include path, a sibling holding
// credentials or a secret, verify_docker off the Linux VM route) is Unready: the run does not happen, and says why. d decides
// whether and how it runs the command.
func importVerification(c *config.Config, p *policy.Policy, root string, slug repopkg.Slug, d driver.Driver) (importer.Verification, error) {
	v := verificationOf(c, p, root, slug)
	opts, _, err := ScanRunArgs(nil)
	if err != nil {
		return v, err
	}
	p.Apply(&opts, root, d.Defaults())
	v.CPUs, v.Mem, v.MinFree, v.Verifier = opts.CPUs, opts.MemOr(d.Defaults().Mem), opts.MinFree, d
	path := repopkg.Path{Root: root}
	opts.Include = nil // the --include flag is a session's own
	if err := policy.DockerRefusal("verify_docker", len(v.Services) > 0, d.Kind()); v.Docker && err != nil {
		v.Unready = err.Error()
	} else if v.Include, err = checkedIncludes(path, &opts, repopkg.BuildOf(context.Background(), root, opts.BuildOutput)); err != nil {
		v.Unready = err.Error()
	} else if v.Siblings, err = checkSiblings(c, root, opts.Siblings); err != nil {
		v.Unready = err.Error()
	} else if v.Command != "" {
		skipped, err := refuseSecrets(c, v.Siblings.Seed.Sources())
		if err != nil {
			v.Unready = err.Error()
		} else if skipped {
			noteUnscanned()
		}
	}
	return v, nil
}

// Verify runs the repo's policy verify command on the backend emu import does (verifyBackend), against the
// repo's HEAD or an imported branch (importer.VerifyManual), which with --task or --workspace is one imported from
// that task's or named workspace (refs/agent/<its slug>/*, results kept under that slug). It reads no workspace and runs nothing from
// the repo on the host. With --suggest it only proposes a command.
func Verify(c *config.Config, o importer.VerifyOptions) error {
	if o.Suggest {
		return suggestVerify(c, o.RepoArg, os.Stdout, os.Stderr)
	}
	root, err := repopkg.ResolveRepo(context.Background(), o.RepoArg)
	if err != nil {
		return err
	}
	slug, err := workspace.SlugOf(c, root, o.Workspace)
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
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	d, err := verifyBackend(Drivers(c), root, o.Branch)
	if err != nil {
		return err
	}
	v, err := importVerification(c, p, root.String(), slug, d)
	if err != nil {
		return err
	}
	return importer.VerifyManualTo(os.Stdout, o.JSON, root.String(), slug, o.Task, o.Branch, o.RepoArg, v)
}

// verifyBackend is the backend that verifies branch, nil for HEAD, of the repo at root: the one of the route the branch
// was imported from where the host has it, else the repo's own.
func verifyBackend(reg driver.Registry, root repopkg.Path, branch *repopkg.BranchName) (driver.Driver, error) {
	if branch != nil {
		k, _ := importer.SplitRoute(branch.Name)
		for _, d := range reg.All() {
			if d.Kind() == k {
				return d, nil
			}
		}
	}
	return reg.For(context.Background(), root, false)
}

// suggestVerify writes to out the [repo] lines that set the verify command importer.SuggestVerify proposes for the repo
// at repoArg, and to notes where it comes from and where the lines go. It writes no file: a session can edit the
// justfile, so the owner decides (D-623).
func suggestVerify(c *config.Config, repoArg string, out, notes io.Writer) error {
	ctx := context.Background()
	root, err := repopkg.ResolveRepo(ctx, repoArg)
	if err != nil {
		return err
	}
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	file, recipe, err := importer.SuggestVerify(ctx, root.String())
	if err != nil {
		return err
	}
	policyFile := filepath.Join(c.ConfigDir, policy.PolicyFile)
	table, ok := p.RepoTable(root.String())
	where := fmt.Sprintf("put the verify line in the [repo.%q] table %s has", table, policyFile)
	if !ok {
		table = p.TaskRepo(ctx, root).String() // the main checkout's table covers its linked worktrees
		where = "add these lines to " + policyFile + ", at its end"
	}
	if _, err := fmt.Fprintf(out, "[repo.%q]\nverify = %q\n", table, "just "+recipe); err != nil {
		return err
	}
	msg := fmt.Sprintf("from the %s recipe of %s at HEAD; emu ran nothing and wrote nothing\n", recipe, file)
	if set := p.Repo(root.String()).Verify; set != "" {
		msg += fmt.Sprintf("  the policy already sets verify = %q\n", set)
	}
	sys.Say(notes, sys.NoteLine, "%s  fix: %s", msg, where)
	return nil
}
