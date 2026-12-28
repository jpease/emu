package docker

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

// containerRuntime is the Docker runtime the policy's container_runtime names for the containers that hold a session's
// files or processes: sessions, verify runs and helpers (D-736). "" is Docker's default.
func containerRuntime(c *config.Config) (string, error) {
	if c.ConfigDir == "" {
		return "", nil
	}
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil {
		return "", err
	}
	return p.ContainerRuntime, nil
}

// inRuntime is args, a `docker run`, with runtime rt.
func inRuntime(rt string, args []string) []string {
	if rt == "" {
		return args
	}
	return slices.Insert(args, 1, "--runtime", rt)
}

// checkRuntime refuses a container_runtime that Docker does not list.
func checkRuntime(ctx context.Context, c *config.Config) error {
	rt, err := containerRuntime(c)
	if err != nil || rt == "" {
		return err
	}
	have, err := dockercli.EngineRuntimes(ctx)
	if err != nil {
		return sys.Errorf("cannot read Docker's runtimes: %v", err)
	}
	if slices.Contains(have, rt) {
		return nil
	}
	return sys.RefuseNoTry(fmt.Sprintf("Docker has no runtime %q, which container_runtime in policy.toml names\n  it has: %s\n"+
		"  fix: register the runtime with the Docker daemon, or remove container_runtime", rt, strings.Join(have, ", ")))
}

// RuntimeStatus is the runtime sessions use, for emu doctor; the error is what makes emu run refuse.
func RuntimeStatus(ctx context.Context, c *config.Config) (string, error) {
	if err := checkRuntime(ctx, c); err != nil {
		return "", err
	}
	rt, err := containerRuntime(c)
	if err != nil {
		return "", err
	}
	if rt != "" {
		return rt + ", from container_runtime in policy.toml", nil
	}
	def, err := dockercli.EngineDefaultRuntime(ctx)
	if err != nil {
		return "", sys.Errorf("cannot read Docker's runtimes: %v", err)
	}
	return def + ", Docker's default", nil
}
