package docker

import (
	"context"
	"encoding/json"
	"os"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/instance"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// rootsLabel is the workspace volume's label holding the root commits of the repo it was seeded from.
const rootsLabel = "emu.roots"

// seededFromStatus reads the exit status of seededProbe: 0 seeded, 1 not seeded. Anything else (docker
// failure, missing image, signal) says nothing about the volume and must not trigger a re-seed.
func seededFromStatus(code int) (bool, error) {
	switch code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}
	return false, sys.Errorf("cannot inspect workspace (exit status %d)", code)
}

// ensureSeeded leaves ws holding a complete clone of s.Root. An existing volume is trusted only if the probe
// finds the finished clone; otherwise it is seeded in place. s.Base (the policy's base key, or a task's trunk;
// s.BaseFrom names which) and s.HostIdentity are applied by a seed only; emu sync refreshes the policy's base in a
// seeded workspace. seeded says this call made the clone.
func ensureSeeded(c *config.Config, ctx context.Context, ws string, s driver.SeedSpec) (seeded bool, err error) {
	exists, err := dockercli.VolumeExists(ctx, ws)
	if err != nil {
		return false, sys.InterruptOr(ctx, err)
	}
	if exists {
		if err := checkVolumeRepo(ctx, s.Root.String(), s.Slug, ws); err != nil {
			return false, err
		}
		complete, err := workspaceSeeded(c, ctx, ws)
		if err != nil {
			return false, sys.InterruptOr(ctx, err)
		}
		if complete {
			if s.Branch != nil {
				sys.Note("--branch %s ignored: %s is already seeded (emu sync refreshes it, --fresh re-clones)", s.Branch, ws)
			}
			return false, nil
		}
		sys.Info("workspace %s was not fully seeded; seeding again", ws)
	}
	err = seedVolume(c, ctx, ws, s, !exists)
	return err == nil, sys.InterruptOr(ctx, err)
}

// checkVolumeRepo refuses a workspace volume that was seeded from another repository than the one at repo. The label
// is the volume's own record, so it holds when the host's record was dropped or overwritten. A volume made before
// the label existed has none and is trusted; the host record adopts it (workspace.Admit).
func checkVolumeRepo(ctx context.Context, repo string, slug repopkg.Slug, ws string) error {
	out, err := sys.OutputCmd(ctx, dockercli.Docker("volume", "inspect", "--format", "{{json .Labels}}", ws))
	if err != nil {
		return sys.Errorf("cannot inspect workspace volume %s", ws)
	}
	var labels map[string]string
	if err := json.Unmarshal(out, &labels); err != nil {
		return sys.Errorf("cannot read the labels of workspace volume %s", ws)
	}
	if labels[rootsLabel] == "" {
		return nil
	}
	current, err := repopkg.RootCommits(ctx, repo)
	if err != nil {
		return err
	}
	return volumeIdentityError(slug, labels, current)
}

// volumeIdentityError is the refusal when the volume's labels name another repository than the one with root
// commits current; nil when they agree or the volume carries no identity.
func volumeIdentityError(slug repopkg.Slug, labels map[string]string, current string) error {
	recordedRepo := labels["emu.repo"]
	if recordedRepo == "" {
		recordedRepo = "another path"
	}
	_, err := repopkg.CheckIdentity(slug, recordedRepo, labels[rootsLabel], current)
	return err
}

func workspaceSeeded(c *config.Config, ctx context.Context, ws string) (bool, error) {
	dargs := helperArgs()
	dargs = append(dargs, "-v", ws+":/work:ro", c.Image, "bash", "-c", wsscript.SeededProbe)
	return seededFromStatus(sys.StatusOf(newHelper(ctx, c, dargs).Run()))
}

// seedVolume clones s.Root's commits into ws; with create it makes the volume first. A volume this call made is
// removed again on failure; a pre-existing one is left for the next attempt.
func seedVolume(c *config.Config, ctx context.Context, ws string, s driver.SeedSpec, create bool) (err error) {
	repo := s.Root.String()
	if repopkg.HasUncommitted(ctx, repo) {
		sys.Note("uncommitted changes are not cloned: %s", repo)
	}
	src, err := repopkg.ResolveSeedSource(ctx, repo, s.Branch)
	if err != nil {
		return err
	}
	if src, err = src.WithBaseFrom(ctx, repo, s.Base, s.BaseFrom); err != nil {
		return err
	}
	seed, err := c.MkTemp(config.TempSeed, 0o755)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(seed) }()
	created := false
	defer func() {
		if err != nil && created {
			_ = dockercli.DockerQuiet(ctx, "volume", "rm", ws)
		}
	}()
	sys.Info("seeding %s from %s (%s, commits only)", ws, repo, src.BundleRef())
	repopkg.NoteSeedLimits(ctx, repo, src)
	bundle := seed + "/seed.bundle"
	if err := repopkg.MakeBundle(ctx, repo, src, bundle); err != nil {
		return err
	}
	if err := os.Chmod(bundle, 0o644); err != nil {
		return err
	}
	lfs := repopkg.StageLFS(ctx, repo, src.Tips(), seed+"/lfs.tar", ws)
	roots, err := repopkg.RootCommits(ctx, repo)
	if err != nil {
		return err
	}
	if create {
		args := append([]string{"volume", "create", "--label", "emu=1", "--label", "emu.repo=" + repo, "--label", rootsLabel + "=" + roots}, instance.Labels()...)
		if err := sys.RunCmd(ctx, dockercli.DockerContext(ctx, append(args, ws)...)); err != nil {
			return err
		}
		created = true
	}
	name, email := repopkg.CloneIdentity(ctx, repo, s.HostIdentity)
	dargs := helperArgs()
	dargs = append(dargs, "-v", seed+":/in:ro", "-v", ws+":/work", "-e", "HOME=/tmp",
		"-e", "GIT_NAME="+name, "-e", "GIT_EMAIL="+email, "-e", "BRANCH="+src.Branch(), "-e", "BASE="+src.Base())
	dargs = append(dargs, lfsTarArgs(lfs)...)
	dargs = append(dargs, c.Image, "bash", "-c", wsscript.SeedScript)
	return runHelper(ctx, c, "seeding", dargs)
}
