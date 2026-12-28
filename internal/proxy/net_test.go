package proxy

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestParseNetProfile(t *testing.T) {
	for in, want := range map[string]NetProfile{"llm": NetLLM, "dev": NetDev} {
		if got, err := ParseNetProfile(in); err != nil || got != want {
			t.Errorf("ParseNetProfile(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "swift", "LLM", "llm "} {
		if _, err := ParseNetProfile(in); err == nil {
			t.Errorf("ParseNetProfile(%q) must fail", in)
		}
	}
}

// compose.yaml publishes the keys listener, each VM slot's listeners and the slots' verify listeners at their default
// host ports and probes squid.conf's last listener, which Squid would skip first if it had too many; the ports must be
// the constants, and the variables those setPortEnv sets.
func TestListenerPortsPinned(t *testing.T) {
	h := PortsAt(DefaultPortBase)
	first, last := VMVerifyListener(0), VMVerifyListener(MacVMSlots-1)
	ls := squidListeners()
	wants := []string{
		fmt.Sprintf(`"127.0.0.1:${%s:-%d}:%d"`, ProxyPortKeysEnv, h.Of(ListenerKeys), SquidPortKeys),
		fmt.Sprintf("/dev/tcp/127.0.0.1/$${EMU_PROBE_PORT:-%d}", ls[len(ls)-1].Port),
		fmt.Sprintf(`"127.0.0.1:${%s:-%d}-${%s:-%d}:%d-%d"`, proxyPortVMVerifyFirstEnv, h.Of(first), proxyPortVMVerifyLastEnv, h.Of(last),
			first.Port, last.Port),
		fmt.Sprintf(`"127.0.0.1:${%s:-%d}-${%s:-%d}:%d-%d"`, proxyPortVMLinuxFirstEnv, h.Of(Listener{Port: vmLinuxFirst}),
			proxyPortVMLinuxLastEnv, h.Of(Listener{Port: vmLinuxLast()}), vmLinuxFirst, vmLinuxLast()),
	}
	for s := range MacVMSlots {
		first, last := vmPortEnvs(s)
		wants = append(wants, fmt.Sprintf(`"127.0.0.1:${%s:-%d}-${%s:-%d}:%d-%d"`, first, h.Of(Listener{Port: vmSlotFirst(s)}),
			last, h.Of(Listener{Port: vmSlotLast(s)}), vmSlotFirst(s), vmSlotLast(s)))
	}
	b, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range wants {
		if !strings.Contains(string(b), w) {
			t.Errorf("compose.yaml lacks %q", w)
		}
	}
	for k := range portEnv(h) {
		if !strings.Contains(string(b), "${"+k+":-") {
			t.Errorf("compose.yaml does not read %s", k)
		}
	}
}

// The second Squid runs in the proxy VM alone, so raising the number of slots moves no host port: every port that
// compose.yaml publishes belongs to the first Squid's listeners or the Go module proxy and lies within portSpan of the
// base, and the second's ports are above them all.
func TestSecondSquidHasNoHostPort(t *testing.T) {
	if portSpan != 119 || maxPortBase != 65416 {
		t.Errorf("span %d, highest base %d; want 119 and 65416, which the docs name", portSpan, maxPortBase)
	}
	h := PortsAt(maxPortBase)
	for _, l := range squidListeners() {
		if p := h.Of(l); p < maxPortBase || p > 65535 {
			t.Errorf("%s is published at %d with the highest base", l, p)
		}
	}
	for _, p := range portEnv(PortsAt(DefaultPortBase)) {
		if p > DefaultPortBase+portSpan {
			t.Errorf("port %d is published above the span", p)
		}
	}
	for _, l := range secondSquidListeners() {
		if l.Port <= DefaultPortBase+portSpan {
			t.Errorf("%s of the second Squid is within the published span", l)
		}
	}
}

func defaultTestPools(t *testing.T) Pools {
	t.Helper()
	ps, err := ParsePools("", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

// Every slot stays inside its own pool and the pools do not overlap; proxy/squid.conf.in serves the pools as
// source ACLs.
func TestSlotSubnet(t *testing.T) {
	ps := defaultTestPools(t)
	tests := []struct {
		p    NetProfile
		slot int
		want string
	}{
		{NetLLM, 0, "172.30.64.0/28"},
		{NetLLM, 1, "172.30.64.16/28"},
		{NetLLM, 16, "172.30.65.0/28"},
		{NetLLM, 1023, "172.30.127.240/28"},
		{NetLLM, 1024, "172.30.64.0/28"},
		{NetDev, 0, "172.30.128.0/28"},
		{NetDev, 1023, "172.30.191.240/28"},
	}
	for _, tc := range tests {
		if got := ps.Of(tc.p).Slot(tc.slot).String(); got != tc.want {
			t.Errorf("%s slot %d = %s, want %s", tc.p, tc.slot, got, tc.want)
		}
	}
	for _, p := range []NetProfile{NetLLM, NetDev} {
		pool := ps.Of(p)
		for _, slot := range []int{-1000, -1, 0, 1, 511, pool.slots() - 1, pool.slots(), 1 << 40} {
			if s := pool.Slot(slot); !pool.prefix.Contains(s.Addr()) || s.Bits() != SessionSubnetBits {
				t.Errorf("%s slot %d = %s escapes %s", p, slot, s, pool)
			}
		}
	}
}
