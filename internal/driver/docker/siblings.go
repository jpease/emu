package docker

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/siblings"
	"github.com/jpease/emu/internal/sys"
)

// containerRepo is the session's repo root: the clone in the workspace volume.
const containerRepo = "/work/repo"

// reservedTops are the top-level paths of the container's file system that a sibling copy never covers or lies in:
// the image's own, the volumes' mount points and emu's mounts.
var reservedTops = []string{"bin", "boot", "dev", "etc", "home", "lib", "lib32", "lib64", "opt", "proc", "root", "run",
	"sbin", "srv", "sys", "tmp", "usr", "var", "in", "out", strings.TrimPrefix(ghctx.SessionDir, "/"),
	strings.TrimPrefix(loginDir, "/")}

// containerRefusal is why a sibling cannot be placed at the absolute container path p, or "". A sibling lands
// outside the workspace volume and HOME, as its own read-only bind mount at a path of its own: the image's
// directories, the volumes and emu's mounts are not for it. The one exception is /work/NAME, directly beside the
// clone, nested in the workspace volume (D-184), unless emu uses NAME there.
func containerRefusal(p string) string {
	if p == "/work" || strings.HasPrefix(p, "/work/") {
		name, ok := siblings.WorkChild(p, "/work")
		if !ok {
			return "only /work/NAME, directly beside the repo, is open in /work (use ../NAME)"
		}
		return siblings.WorkRefusal(name)
	}
	top, _, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	for _, r := range reservedTops {
		if top == r {
			return "/" + r + " is the container's own; use ../../NAME"
		}
	}
	return ""
}

// siblingStage is the host directory the siblings of slug's sessions are copied into, one numbered directory per
// entry, which sessions bind-mount read-only. It lives in emu's state, outside the workspace and HOME volumes, so
// the export, status and clean containers never see it.
func siblingStage(c *config.Config, slug repo.Slug) string {
	return filepath.Join(c.StateDir, "siblings", slug.String())
}

// siblingPaths are where plan's entries land in a container session.
func siblingPaths(rels []string) ([]string, error) {
	return siblings.SessionPaths(containerRepo, rels, containerRefusal)
}

// refreshSiblings replaces slug's staged sibling copies with plan's: the old ones are removed first, so an entry
// dropped from the policy is gone from the next session.
func refreshSiblings(c *config.Config, _ context.Context, slug repo.Slug, plan siblings.Plan) error {
	dir := siblingStage(c, slug)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if plan.Empty() {
		return nil
	}
	sys.Info("copying siblings read-only into the session: %s", strings.Join(plan.Rels, " "))
	return stageSiblings(dir, plan)
}

// stageSiblings copies plan into dir, one numbered directory per entry, ready to be bind-mounted read-only. The stage
// and its parent are the owner's alone; only each numbered leaf, the bind mount's source, is world-traversable for
// the container user (dockerd resolves the path above it as root). A failed copy removes dir.
func stageSiblings(dir string, plan siblings.Plan) error {
	for _, d := range []string{filepath.Dir(dir), dir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
	}
	for i := range plan.Rels {
		if err := os.MkdirAll(filepath.Join(dir, strconv.Itoa(i)), 0o755); err != nil {
			return err
		}
	}
	if err := plan.Seed.Extract(dir); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	// Each leaf only: dir and its parent stay the owner's.
	for i := range plan.Rels {
		if err := shareTree(filepath.Join(dir, strconv.Itoa(i))); err != nil {
			_ = os.RemoveAll(dir)
			return err
		}
	}
	return nil
}

// siblingArgs are the `docker run` options that bind-mount each staged copy read-only at its session path.
func siblingArgs(stage string, paths []string) []string {
	var a []string
	for i, p := range paths {
		a = append(a, "-v", path.Join(filepath.ToSlash(stage), strconv.Itoa(i))+":"+p+":ro")
	}
	return a
}

// siblingArgsFor is siblingArgs for the policy's entries rels, which Seed has already placed and staged.
func siblingArgsFor(c *config.Config, slug repo.Slug, rels []string) ([]string, error) {
	paths, err := siblingPaths(rels)
	if err != nil {
		return nil, err
	}
	return siblingArgs(siblingStage(c, slug), paths), nil
}

// verifyNamePrefix starts the name of every verify container, and so of its sibling stage under siblings/.
const verifyNamePrefix = "emu-verify-"

// verifyStage is the whole shape of a verify container's name, emu-verify-<slug>-<pid>-<commit>. A session stage is
// named for its slug, which ends in 6 hex digits and so never matches, whatever the repo's directory is called.
var verifyStage = regexp.MustCompile(`^` + verifyNamePrefix + `.+-[0-9]+-[0-9a-f]{12}$`)

// verifyStageGrace is how long a verify stage is left alone whatever the daemon lists: the run stages its siblings
// before its container exists, so a fresh stage with no container is a run in progress.
const verifyStageGrace = 10 * time.Minute

// verifyContainerNames lists the names of this instance's containers, running or not, of verify runs.
func verifyContainerNames() ([]string, error) {
	out, err := dockercli.Docker(listArgs("{{.Names}}", "ps", "-a", "--filter", "name="+verifyNamePrefix)...).Output()
	if err != nil {
		return nil, sys.Errorf("docker ps: %v", err)
	}
	return strings.Fields(string(out)), nil
}

// reapVerifyStages removes each verify sibling stage under stateDir/siblings whose container is not in the list
// names returns, and that is older than verifyStageGrace at now: a killed verify leaves its stage behind. The
// per-repo session stages (not named as verifyStage) are never touched. If the list cannot be had, nothing
// is removed. Removal never follows a symlink: a stage that is one is unlinked, not emptied. It returns how many
// verify stages it found, removed or not.
func reapVerifyStages(stateDir string, names func() ([]string, error), now time.Time) (int, []error) {
	root := filepath.Join(stateDir, "siblings")
	ents, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, []error{err}
	}
	var stale []string
	staged := 0
	for _, e := range ents {
		if !verifyStage.MatchString(e.Name()) {
			continue
		}
		staged++
		if fi, err := os.Lstat(filepath.Join(root, e.Name())); err == nil && now.Sub(fi.ModTime()) >= verifyStageGrace {
			stale = append(stale, e.Name())
		}
	}
	if len(stale) == 0 {
		return staged, nil
	}
	live, err := names()
	if err != nil {
		return staged, []error{err}
	}
	alive := map[string]bool{}
	for _, n := range live {
		alive[n] = true
	}
	var errs []error
	for _, n := range stale {
		if alive[n] {
			continue
		}
		fmt.Fprintf(os.Stderr, "emu reap: verify container %s is gone; removing its sibling stage\n", sys.Sanitize(n))
		// RemoveAll unlinks a symlink without following it, and does not follow links inside the stage.
		if err := os.RemoveAll(filepath.Join(root, n)); err != nil {
			errs = append(errs, err)
		}
	}
	return staged, errs
}
