package docker

import (
	"context"
	"os"
	"strings"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// parseNames splits the output of `docker ps --format {{.Names}}` into container names.
func parseNames(out string) []string { return strings.Fields(out) }

// liveSessions lists this instance's running containers labelled with slug. A failing docker is an error, never "none".
func liveSessions(ctx context.Context, slug repo.Slug) ([]string, error) {
	out, err := sys.OutputCmd(ctx, dockercli.Docker(listArgs("{{.Names}}", "ps", "--filter", "label="+slugLabel(slug))...))
	if err != nil {
		return nil, sys.Errorf("cannot list running sessions: %v", err)
	}
	return parseNames(string(out)), nil
}

// discardWorkspace removes a repo's container workspace volume (--fresh); HOME is kept.
func discardWorkspace(idle workspace.Idle) error {
	ws := workspaceVolume(idle.Slug)
	exists, err := dockercli.VolumeExists(context.Background(), ws)
	if err != nil || !exists {
		return err
	}
	sys.Info("removing workspace volume %s", ws)
	if err := dockercli.Docker("volume", "rm", ws).Run(); err != nil {
		return sys.Errorf("cannot remove %s: %v", ws, err)
	}
	return nil
}

// stateVolumes are the volumes Destroy removes at a scope other than --fresh's: HOME alone for clean --home, the
// workspace and HOME for rm.
func stateVolumes(slug repo.Slug, scope driver.Scope) []string {
	if scope == driver.ScopeHome {
		return []string{homeVolume(slug)}
	}
	return []string{workspaceVolume(slug), homeVolume(slug)}
}

// removeVolumes deletes those of vols that exist; it deletes none when Docker cannot say which do.
func removeVolumes(vols []string) error {
	args := []string{"volume", "rm"}
	for _, v := range vols {
		exists, err := dockercli.VolumeExists(context.Background(), v)
		if err != nil {
			return err
		}
		if exists {
			args = append(args, v)
		}
	}
	if len(args) == 2 {
		return nil
	}
	cmd := dockercli.Docker(args...)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
