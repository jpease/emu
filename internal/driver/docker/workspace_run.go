package docker

import (
	"context"
	"strings"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// dockerOutput runs docker with args and returns its stdout; containerInventory takes it as a seam.
type dockerOutput func(args ...string) ([]byte, error)

func cliOutput(args ...string) ([]byte, error) { return dockercli.Docker(args...).Output() }

// containerInventory lists this instance's emu volumes as workspaces. Only with needSizes does it run `docker system
// df -v`, which makes the daemon size every image, container and volume; without, each workspace is unsized.
func containerInventory(docker dockerOutput, needSizes bool) ([]workspace.Info, []string, error) {
	out, err := docker(listArgs("{{.Name}}", "volume", "ls", "--filter", "label=emu=1")...)
	if err != nil {
		return nil, nil, sys.Errorf("docker volume ls failed")
	}
	names := strings.Fields(string(out))
	if len(names) == 0 {
		return nil, nil, nil
	}
	out, err = docker(append([]string{"volume", "inspect"}, names...)...)
	if err != nil {
		return nil, nil, sys.Errorf("docker volume inspect failed")
	}
	vols, err := parseVolumeInspect(out)
	if err != nil {
		return nil, nil, err
	}
	var sizes map[string]sys.Size
	if needSizes {
		out, err = docker("system", "df", "-v", "--format", "{{json .Volumes}}")
		if err != nil {
			return nil, nil, sys.Errorf("docker system df failed")
		}
		if sizes, err = parseVolumeSizes(out); err != nil {
			return nil, nil, err
		}
	}
	ws, other := containerWorkspaces(vols, sizes)
	return ws, other, nil
}

// LeftoverVolumes is this instance's emu volumes (workspaces and HOMEs) in the host's Docker, which a macOS host has no
// container route for any more (D-512): emu doctor names them with the command that removes them. ctx bounds the
// docker run.
func LeftoverVolumes(ctx context.Context) ([]string, error) {
	out, err := sys.OutputCmd(ctx, dockercli.Docker(listArgs("{{.Name}}", "volume", "ls", "--filter", "label=emu=1")...))
	if err != nil {
		return nil, sys.Errorf("docker volume ls failed")
	}
	return strings.Fields(string(out)), nil
}

// volumeNames is the set of Docker volumes that exist. ctx is the trace parent of its docker run.
func volumeNames(ctx context.Context) (map[string]bool, error) {
	out, err := sys.OutputCmd(ctx, dockercli.Docker("volume", "ls", "-q"))
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, n := range strings.Fields(string(out)) {
		set[n] = true
	}
	return set, nil
}
