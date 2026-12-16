package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// linux_vm_mem caps the Linux VMs' memory (D-402), global only, and policy show prints it with its source. The route
// switch linux_route is gone (D-512): a policy that still sets it is refused, naming the line to delete.
func TestPolicyLinuxVMMem(t *testing.T) {
	p, err := ParsePolicy("p.toml", "linux_vm_mem = \"24g\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := p.LinuxSettings(), []Effective{{"linux_vm_mem", "24g", FromGlobal}}; p.LinuxVMMem != sys.Mem(24*sys.GiB) || !slices.Equal(got, want) {
		t.Errorf("mem %s, show %+v, want %+v", p.LinuxVMMem, got, want)
	}
	if p, err := ParsePolicy("p.toml", ""); err != nil || p.LinuxVMMem != 0 || p.LinuxSettings()[0].Source != FromDefault {
		t.Errorf("unset: %v, %+v", err, p)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"the removed route switch", `linux_route = "vm"`, "linux_route was removed"},
		{"the removed route switch, off", `linux_route = "container"`, "delete the line"},
		{"route in a repo table", "[repo.\"/r\"]\nlinux_route = \"vm\"", `unknown key(s) repo."/r".linux_route`},
		{"memory not a size", `linux_vm_mem = "lots"`, "linux_vm_mem: must be a size of at least 1g"},
		{"memory below a GiB", `linux_vm_mem = "512m"`, "linux_vm_mem: must be a size of at least 1g"},
		{"memory in a repo table", "[repo.\"/r\"]\nlinux_vm_mem = \"8g\"", `unknown key(s) repo."/r".linux_vm_mem`},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}
