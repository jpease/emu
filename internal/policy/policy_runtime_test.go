package policy

import (
	"strings"
	"testing"
)

// container_runtime names the container route's Docker runtime, global only, and policy show prints it with its source.
func TestPolicyContainerRuntime(t *testing.T) {
	p, err := ParsePolicy("p.toml", "container_runtime = \"runsc\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := p.ContainerRuntimeSetting(), (Effective{"container_runtime", "runsc", FromGlobal}); p.ContainerRuntime != "runsc" || got != want {
		t.Errorf("runtime %q, show %+v, want %+v", p.ContainerRuntime, got, want)
	}
	if p, err := ParsePolicy("p.toml", ""); err != nil || p.ContainerRuntime != "" || p.ContainerRuntimeSetting().Source != FromDefault {
		t.Errorf("unset: %+v, %v", p, err)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"empty", `container_runtime = ""`, "container_runtime: must be"},
		{"an option", `container_runtime = "--privileged"`, "container_runtime: must be"},
		{"a path", `container_runtime = "/usr/bin/runsc"`, "container_runtime: must be"},
		{"in a repo table", "[repo.\"/r\"]\ncontainer_runtime = \"runsc\"", `unknown key(s) repo."/r".container_runtime`},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want %q", tc.name, err, tc.want)
		}
	}
}
