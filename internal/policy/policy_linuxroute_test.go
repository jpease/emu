package policy

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// vm_mem caps every VM's memory (D-402, D-650), global only, and policy show prints it with its source. Its old name is
// refused, naming the new one.
func TestPolicyVMMem(t *testing.T) {
	p, err := ParsePolicy("p.toml", "vm_mem = \"24g\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := p.VMMemSetting(), (Effective{"vm_mem", "24g", FromGlobal}); p.VMMem != sys.Mem(24*sys.GiB) || got != want {
		t.Errorf("mem %s, show %+v, want %+v", p.VMMem, got, want)
	}
	if p, err := ParsePolicy("p.toml", ""); err != nil || p.VMMem != 0 || p.VMMemSetting().Source != FromDefault {
		t.Errorf("unset: %v, %+v", err, p)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"the removed route switch", `linux_route = "vm"`, "unknown key(s) linux_route"},
		{"route in a repo table", "[repo.\"/r\"]\nlinux_route = \"vm\"", `unknown key(s) repo."/r".linux_route`},
		{"the old name", `linux_vm_mem = "24g"`, "unknown key(s) linux_vm_mem; linux_vm_mem is now vm_mem"},
		{"memory not a size", `vm_mem = "lots"`, "vm_mem: must be a size of at least 1g"},
		{"memory below a GiB", `vm_mem = "512m"`, "vm_mem: must be a size of at least 1g"},
		{"memory in a repo table", "[repo.\"/r\"]\nvm_mem = \"8g\"", `unknown key(s) repo."/r".vm_mem`},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}
