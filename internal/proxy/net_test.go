package proxy

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/goproxy"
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

// compose.yaml publishes the keys and mcp listeners at their default host ports, no VM slot's, and probes the last
// listener of squid.conf, which Squid would skip first if it had too many. The variables are those portEnv sets.
func TestListenerPortsPinned(t *testing.T) {
	b, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	h := PortsAt(DefaultPortBase)
	ls := stackListeners()
	for _, w := range []string{
		fmt.Sprintf(`"127.0.0.1:${%s:-%d}:%d"`, ProxyPortKeysEnv, h.Of(ListenerKeys), SquidPortKeys),
		fmt.Sprintf(`"127.0.0.1:${%s:-%d}:%d"`, ProxyPortMCPEnv, h.Of(ListenerMCP), SquidPortMCP),
		fmt.Sprintf("/dev/tcp/127.0.0.1/$${EMU_PROBE_PORT:-%d}", ls[len(ls)-1].Port),
	} {
		if !strings.Contains(string(b), w) {
			t.Errorf("compose.yaml lacks %q", w)
		}
	}
	for k := range portEnv(h) {
		if !strings.Contains(string(b), "${"+k+":-") {
			t.Errorf("compose.yaml does not read %s", k)
		}
	}
	want := []int{SquidPortKeys, SquidPortMCP, goproxy.Port}
	if got := publishedPorts(t, string(b)); !slices.Equal(got, want) {
		t.Errorf("compose.yaml publishes the container ports %v, want %v", got, want)
	}
}

// publishedPorts are the container ports that the ports entries of the compose file or service compose publish on
// 127.0.0.1, in order.
func publishedPorts(t *testing.T, compose string) []int {
	t.Helper()
	var out []int
	for _, m := range regexp.MustCompile(`(?m)^      - "127\.0\.0\.1:.*:(\d+)(?:-(\d+))?"$`).FindAllStringSubmatch(compose, -1) {
		first, _ := strconv.Atoi(m[1])
		last := first
		if m[2] != "" {
			last, _ = strconv.Atoi(m[2])
		}
		for p := first; p <= last; p++ {
			out = append(out, p)
		}
	}
	return out
}

// Every host port lies within portSpan of the base, and the highest is 65535 at the highest base.
func TestPortSpan(t *testing.T) {
	if portSpan != 22 || maxPortBase != 65513 {
		t.Errorf("span %d, highest base %d; want 22 and 65513, which the docs name", portSpan, maxPortBase)
	}
	highest := 0
	for _, p := range portEnv(PortsAt(maxPortBase)) {
		highest = max(highest, p)
	}
	if highest != 65535 {
		t.Errorf("the highest host port at the highest base is %d, want 65535", highest)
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
