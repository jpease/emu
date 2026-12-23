// Package docker wraps the docker CLI.
package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/jpease/emu/internal/sys"
)

// errDockerMissing: no docker CLI on PATH or in the usual install locations. The error findDocker returns wraps it
// and adds InstallHint for the platform.
var errDockerMissing = errors.New("docker CLI not found")

// dockerPath is the docker CLI resolved once per process, or why it could not be.
type dockerPath struct {
	path string
	Err  error
}

// findDocker looks on PATH first, then where Homebrew and Docker Desktop install the CLI, so a LaunchAgent running
// with launchd's minimal PATH finds it without a PATH override.
func findDocker(goos string, lookPath func(string) (string, error), isExec func(string) bool, home string) (string, error) {
	if p, err := lookPath("docker"); err == nil {
		return p, nil
	}
	for _, p := range []string{
		"/opt/homebrew/bin/docker",
		"/usr/local/bin/docker",
		filepath.Join(home, ".docker", "bin", "docker"),
		"/Applications/Docker.app/Contents/Resources/bin/docker",
	} {
		if isExec(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("%w (%s)", errDockerMissing, InstallHint(goos))
}

var ResolvedDocker = sync.OnceValue(func() dockerPath {
	home, _ := os.UserHomeDir()
	p, err := findDocker(runtime.GOOS, exec.LookPath, func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
	}, home)
	return dockerPath{path: p, Err: err}
})

// dockerCommand builds a docker CLI command from d. When d has no CLI, the command's Run/Output return d.err.
func dockerCommand(d dockerPath, args ...string) *exec.Cmd {
	if d.Err != nil {
		cmd := exec.Command("docker", args...)
		cmd.Err = d.Err
		return cmd
	}
	return exec.Command(d.path, args...)
}

// Docker builds a docker CLI command. Every docker invocation in emu goes through docker or dockerContext.
func Docker(args ...string) *exec.Cmd { return dockerCommand(ResolvedDocker(), args...) }

// DockerContext is docker with cmdContext's cancellation (SIGTERM, so `docker run` stops its container).
func DockerContext(ctx context.Context, args ...string) *exec.Cmd {
	d := ResolvedDocker()
	if d.Err != nil {
		return dockerCommand(d, args...)
	}
	return sys.CmdContext(ctx, d.path, args...)
}

// BuildxBuilderEnv is buildx's own setting for the builder `docker build` uses, which docker reads by itself.
const BuildxBuilderEnv = "BUILDX_BUILDER"

// BuildLoadArgs are the `docker build` arguments that put the result in the local image store, where emu runs it:
// --load when BUILDX_BUILDER selects a builder, since one on the docker-container driver otherwise keeps what it
// builds in its own cache. The default builder (the docker driver) loads by itself and gets none.
func BuildLoadArgs() []string {
	if os.Getenv(BuildxBuilderEnv) != "" {
		return []string{"--load"}
	}
	return nil
}

// DockerQuiet runs docker discarding its output, reporting only success. ctx is the trace parent of its span; it does
// not cancel the command.
func DockerQuiet(ctx context.Context, args ...string) error { return sys.RunCmd(ctx, Docker(args...)) }

// NeedDocker fails unless the docker CLI exists and the daemon answers. The probe is `docker version`, not `docker
// info`: info gathers plugin and system data and costs about 0.35 s of CPU, which `emu reap` pays every 10 s.
func NeedDocker(ctx context.Context) error {
	if err := ResolvedDocker().Err; err != nil {
		return err
	}
	if _, err := ServerVersion(ctx); err != nil {
		if errors.Is(err, errNoAnswer) {
			return errDaemonHung(runtime.GOOS)
		}
		return errDaemonDown(runtime.GOOS)
	}
	return nil
}

// errDaemonDown is the error for a docker CLI whose daemon does not answer: what is wrong and how to start it.
func errDaemonDown(goos string) error {
	return sys.Errorf("Docker is not running: %s", DaemonHint(goos))
}

// errDaemonHung is the error for a docker CLI that was waited on and gave no answer: the daemon is there but stuck.
func errDaemonHung(goos string) error {
	return sys.Errorf("Docker did not answer within %s; it may be hung: restart it (%s)", versionTimeout, DaemonHint(goos))
}

// VolumeExists reports whether Docker has a volume called name. A docker that fails is an error, never "no volume".
func VolumeExists(ctx context.Context, name string) (bool, error) {
	out, err := ask(ctx, "volume", "ls", "--quiet", "--filter", "name="+name)
	if err != nil {
		return false, sys.Errorf("cannot tell whether Docker volume %s exists: %v", name, err)
	}
	return slices.Contains(strings.Fields(string(out)), name), nil
}
