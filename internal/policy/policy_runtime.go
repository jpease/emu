package policy

import (
	"fmt"
	"regexp"
)

// runtimeName is a name Docker lists a container runtime under, such as "runsc" or "io.containerd.runsc.v1".
var runtimeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// parseContainerRuntime checks the global container_runtime key (D-736).
func (p *Policy) parseContainerRuntime(name string, v *string) []error {
	if v == nil {
		return nil
	}
	if !runtimeName.MatchString(*v) {
		return []error{fmt.Errorf("%s: container_runtime: must be the name of a runtime \"docker info\" lists, such as \"runsc\", got %q", name, *v)}
	}
	p.ContainerRuntime = *v
	return nil
}

// ContainerRuntimeSetting is container_runtime as `emu policy show` prints it.
func (p *Policy) ContainerRuntimeSetting() Effective {
	if p.ContainerRuntime != "" {
		return Effective{"container_runtime", p.ContainerRuntime, FromGlobal}
	}
	return Effective{"container_runtime", "(unset: Docker's default)", FromDefault}
}
