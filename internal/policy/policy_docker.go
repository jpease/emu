package policy

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// dockerRefused is the note `emu policy show` puts beside a docker or verify_docker that is on, on every route but the
// Linux VM route: its sessions and verify runs are refused (DECISIONS D-360, D-470).
const dockerRefused = " (refused until emu has its engine VM)"

// resolveDocker checks the repo-only docker, verify_docker and docker_mem keys (DECISIONS D-360,
// docs/design-docker-tests.md section 7): in-session Docker for the repo's sessions and tasks and for its verify runs,
// and the memory of that engine. verify_docker needs verify (not docker), docker_mem needs one of the two switches on
// (D-092: a key that cannot act is an error), and neither switch goes with route = "macos", whose sessions and verify
// runs have no Docker engine. The run-time refusal is DockerRefusal.
func resolveDocker(s policySettings, r *settings, check func(key string, err error)) {
	r.docker = s.Docker != nil && *s.Docker
	r.verifyDocker = s.VerifyDocker != nil && *s.VerifyDocker
	if s.VerifyDocker != nil && s.Verify == nil {
		check("verify_docker", errors.New("needs verify: it gives the verify command a Docker engine"))
	}
	if s.DockerMem != nil {
		z, err := sys.ParseSize(*s.DockerMem)
		switch {
		case err != nil:
			check("docker_mem", fmt.Errorf("%q is not a size (use e.g. 4g, 2048m)", *s.DockerMem))
		case !r.docker && !r.verifyDocker:
			check("docker_mem", errors.New("needs docker = true or verify_docker = true: it is the memory of their Docker engine"))
		default:
			m := sys.Mem(z)
			r.dockerMem = &m
		}
	}
	if r.route != nil && *r.route == repo.RouteApple {
		for _, k := range []struct {
			name string
			on   bool
		}{{"docker", r.docker}, {"verify_docker", r.verifyDocker}} {
			if k.on {
				check(k.name, errors.New(`the macOS VM route (route = "macos") has no Docker engine; in-session Docker is for the container route`))
			}
		}
	}
}

// DockerRefusal is why a session (key docker) or a verify run (key verify_docker) of a repo whose policy turns the
// key on cannot have its Docker engine, on a backend of kind on a host running goos (a runtime.GOOS value), or nil on
// the Linux VM route, whose session VMs start their own engine (DECISIONS D-470). Every other route refuses (D-012,
// D-360): an engine inside Docker Desktop's VM would share that kernel with every other container. A Linux host has no
// engine VM (it is a macOS design, so an engine there runs on the host's own kernel) and no reaper emu installs to stop
// an engine at its deadline. The macOS VM route has no Docker engine at all. The refusal names the precondition; no
// command gets past it, only taking the key out of the policy does.
func DockerRefusal(key string, kind workspace.Kind, goos string) error {
	what := "policy key " + key + " (repo-only) asks for in-session Docker"
	switch {
	case kind == workspace.KindLinuxVM:
		return nil
	case kind == workspace.KindMacOS:
		what += `, which the macOS VM route has no engine for: it is for the container route (route = "container"), and needs emu's engine VM there`
	case goos != "darwin":
		what += ", which needs an isolated engine emu does not have on " + goos + ": the engine VM is a macOS design, so an engine here would share the host's own kernel, and emu installs no reaper here to stop it at its deadline"
	default:
		what += ", which needs emu's engine VM, not built yet: until then a session's Docker engine would share Docker Desktop's kernel with every other container"
	}
	return sys.RefuseNoTry(what + "; remove " + key + " from the repo's table in policy.toml to go on without Docker")
}

// dockerClientNames are the variables that choose the engine a Docker client talks to; with the TESTCONTAINERS_
// prefix (dockerClientVar) a repo's policy env may not set them (D-361).
var dockerClientNames = []string{"DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG"}

// dockerClientVar reports whether a policy env name would redirect a session's Docker client or a Testcontainers
// library to another engine: DOCKER_HOST, DOCKER_CONTEXT, DOCKER_CONFIG and the whole TESTCONTAINERS_ family, refused
// as D-155 refuses GIT_CONFIG_* (docs/design-docker-tests.md section 7.1).
func dockerClientVar(n string) bool {
	return slices.Contains(dockerClientNames, n) || strings.HasPrefix(n, "TESTCONTAINERS_")
}

// DockerSettings are root's docker, verify_docker and docker_mem as `emu policy show` prints them for a repo whose
// sessions run on a backend of kind: each switch only when the repo's table turns it on, with the note that it is
// refused on every route but the Linux VM route, and docker_mem when set or, with a switch on, its default mem, the
// memory the repo's sessions get.
func (p *Policy) DockerSettings(root string, mem sys.Mem, kind workspace.Kind) []Effective {
	t := p.table(root)
	note := dockerRefused
	if kind == workspace.KindLinuxVM {
		note = ""
	}
	var out []Effective
	for _, k := range []struct {
		name string
		on   bool
	}{{"docker", t.docker}, {"verify_docker", t.verifyDocker}} {
		if k.on {
			out = append(out, Effective{k.name, "true" + note, FromRepo})
		}
	}
	switch {
	case t.dockerMem != nil:
		out = append(out, Effective{"docker_mem", t.dockerMem.String(), FromRepo})
	case len(out) > 0:
		out = append(out, Effective{"docker_mem", mem.String() + " (as mem)", FromDefault})
	}
	return out
}
