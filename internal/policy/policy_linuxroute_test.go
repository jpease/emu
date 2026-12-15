package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// linux_route is the route switch (D-400), off unless set to "vm"; linux_vm_mem caps the Linux VMs' memory (D-402).
// Both are global only, and policy show prints them with their source.
func TestPolicyLinuxRoute(t *testing.T) {
	p, err := ParsePolicy("p.toml", "linux_route = \"vm\"\nlinux_vm_mem = \"24g\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if !p.LinuxVMRoute || p.LinuxVMMem != sys.Mem(24*sys.GiB) {
		t.Errorf("route %v, mem %s", p.LinuxVMRoute, p.LinuxVMMem)
	}
	if got, want := p.LinuxSettings(), []Effective{{"linux_route", "vm", FromGlobal}, {"linux_vm_mem", "24g", FromGlobal}}; !slices.Equal(got, want) {
		t.Errorf("show: %+v, want %+v", got, want)
	}
	for _, text := range []string{"", `linux_route = "container"`} {
		p, err := ParsePolicy("p.toml", text)
		if err != nil {
			t.Fatal(err)
		}
		s := p.LinuxSettings()
		if p.LinuxVMRoute || p.LinuxVMMem != 0 || s[0] != (Effective{"linux_route", "container", s[0].Source}) || s[1].Source != FromDefault {
			t.Errorf("%q: route %v, mem %s, show %+v", text, p.LinuxVMRoute, p.LinuxVMMem, s)
		}
	}
	for _, tc := range []struct{ name, text, want string }{
		{"a third route", `linux_route = "lima"`, `linux_route: must be "container" or "vm", got "lima"`},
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
