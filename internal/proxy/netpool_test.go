package proxy

import (
	"net/netip"
	"strings"
	"testing"
)

func TestParsePool(t *testing.T) {
	tests := []struct {
		in      string
		wantErr string // "" = accepted
	}{
		{"172.30.64.0/18", ""},
		{"10.200.0.0/16", ""},
		{"192.168.96.0/24", ""},
		{"192.168.96.0/25", "too small to split into the 16 slices"},
		{"192.168.96.0/28", "use a /24 or larger"},
		{"172.30.64.1/18", "host bits"},
		{"8.8.8.0/24", "private"},
		{"172.30.0.0/12", "host bits"},
		{"10.0.0.0/8", "between /16 and /24"},
		{"172.30.64.0/29", "too small"},
		{"fd00::/64", "IPv4"},
		{"nonsense", "not a CIDR"},
		{"", "not a CIDR"},
	}
	for _, tc := range tests {
		_, err := parsePool(tc.in)
		switch {
		case tc.wantErr == "" && err != nil:
			t.Errorf("parsePool(%q) = %v", tc.in, err)
		case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
			t.Errorf("parsePool(%q) error = %v, want one containing %q", tc.in, err, tc.wantErr)
		}
	}
}

func TestParsePools(t *testing.T) {
	ps, err := ParsePools("", "", "")
	if err != nil || ps.LLM.String() != defaultPoolLLM || ps.Dev.String() != defaultPoolDev {
		t.Fatalf("defaults = %v, %v", ps, err)
	}
	ps, err = ParsePools("10.1.0.0/16", "10.2.0.0/16", "")
	if err != nil || ps.Of(NetLLM).String() != "10.1.0.0/16" || ps.Of(NetDev).String() != "10.2.0.0/16" {
		t.Fatalf("custom = %v, %v", ps, err)
	}
	for _, c := range [][2]string{{"10.1.0.0/16", "10.1.128.0/17"}, {"10.1.0.0/16", "10.1.0.0/16"}} {
		if _, err := ParsePools(c[0], c[1], ""); err == nil || !strings.Contains(err.Error(), "overlap") {
			t.Errorf("parsePools(%q, %q) = %v, want overlap", c[0], c[1], err)
		}
	}
	if _, err := ParsePools("bad", "", ""); err == nil || !strings.Contains(err.Error(), PoolLLMEnv) {
		t.Errorf("error must name %s, got %v", PoolLLMEnv, err)
	}
	if _, err := ParsePools("", "bad", ""); err == nil || !strings.Contains(err.Error(), PoolDevEnv) {
		t.Errorf("error must name %s, got %v", PoolDevEnv, err)
	}
	if _, err := ParsePools("", "", "bad"); err == nil || !strings.Contains(err.Error(), PoolMCPEnv) {
		t.Errorf("error must name %s, got %v", PoolMCPEnv, err)
	}
	if ps, err := ParsePools("", "", ""); err != nil || ps.MCP.String() != defaultPoolMCP {
		t.Errorf("default MCP pool %v, %v", ps.MCP, err)
	}
	for _, c := range [][3]string{{"10.1.0.0/16", "10.2.0.0/16", "10.1.64.0/18"}, {"10.1.0.0/16", "10.2.0.0/16", "10.2.0.0/16"}, {"", "", "172.30.64.0/18"}} {
		if _, err := ParsePools(c[0], c[1], c[2]); err == nil || !strings.Contains(err.Error(), "overlap") || !strings.Contains(err.Error(), PoolMCPEnv) {
			t.Errorf("ParsePools(%q) = %v, want an overlap naming %s", c, err, PoolMCPEnv)
		}
	}
}

func TestAllocate(t *testing.T) {
	pool := Pool{prefix: netip.MustParsePrefix("10.9.0.0/26")} // four /28 slots, as a slice of a /23 pool has
	pf := func(s ...string) []netip.Prefix {
		var out []netip.Prefix
		for _, x := range s {
			out = append(out, netip.MustParsePrefix(x))
		}
		return out
	}
	tests := []struct {
		name   string
		start  int
		used   []netip.Prefix
		want   int
		wantOK bool
	}{
		{"empty pool", 0, nil, 0, true},
		{"start honoured", 2, nil, 2, true},
		{"start wraps", 5, nil, 1, true},
		{"negative start", -1, nil, 3, true},
		{"skips used", 0, pf("10.9.0.0/28", "10.9.0.16/28"), 2, true},
		{"wraps past the end", 3, pf("10.9.0.48/28"), 0, true},
		{"larger network covers slots", 0, pf("10.9.0.0/27"), 2, true},
		{"network covering part of a slot", 0, pf("10.9.0.8/29"), 1, true},
		{"unrelated and IPv6 ignored", 1, pf("192.168.0.0/16", "fd00::/8"), 1, true},
		{"full", 0, pf("10.9.0.0/26"), 0, false},
	}
	for _, tc := range tests {
		got, ok := pool.Allocate(tc.start, tc.used)
		if ok != tc.wantOK || ok && got != tc.want {
			t.Errorf("%s: allocate(%d) = %d, %v; want %d, %v", tc.name, tc.start, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestParseSubnets(t *testing.T) {
	got, err := parseSubnets("172.17.0.0/16 \n\n172.30.64.0/28 fd00::/64 \n")
	if err != nil || len(got) != 3 || got[1].String() != "172.30.64.0/28" {
		t.Errorf("parseSubnets = %v, %v", got, err)
	}
	if got, err := parseSubnets("  \n"); err != nil || len(got) != 0 {
		t.Errorf("empty = %v, %v", got, err)
	}
	if _, err := parseSubnets("172.17.0.0/16 junk"); err == nil {
		t.Error("junk must fail")
	}
}

// Each pool splits into sixteen equal slices that cover it without overlapping; every class's session slice and the
// keys slice of both pools are pairwise disjoint, and a slot allocated in a slice stays in it.
func TestPoolSlices(t *testing.T) {
	if len(classes) >= keysSlice+1 {
		t.Fatalf("%d classes leave no slice for the key forwarders", len(classes))
	}
	for _, pools := range []string{"", "10.1.0.0/16 10.2.0.0/16", "192.168.10.0/24 192.168.11.0/24"} {
		llm, dev, _ := strings.Cut(pools, " ")
		ps, err := ParsePools(llm, dev, "")
		if err != nil {
			t.Fatal(err)
		}
		var all []Pool
		for _, p := range []NetProfile{NetLLM, NetDev} {
			var parts []Pool
			for i := range poolSlices {
				parts = append(parts, ps.Of(p).slice(i))
			}
			for _, c := range classes {
				if ps.Session(p, c) != parts[c.index()] {
					t.Errorf("%s: class %s is not on slice %d", p, c, c.index())
				}
			}
			if ps.Keys(p) != parts[keysSlice] {
				t.Errorf("%s: the keys slice is not the last", p)
			}
			size := 0
			for _, s := range parts {
				if !ps.Of(p).prefix.Contains(s.prefix.Addr()) || s.prefix.Bits() != ps.Of(p).prefix.Bits()+sliceBits {
					t.Errorf("%s slice %s is not a sixteenth of %s", p, s, ps.Of(p))
				}
				size += s.slots()
			}
			if size != ps.Of(p).slots() {
				t.Errorf("%s: slices hold %d slots, the pool %d", p, size, ps.Of(p).slots())
			}
			all = append(all, parts...)
		}
		for i, a := range all {
			for _, b := range all[i+1:] {
				if a.prefix.Overlaps(b.prefix) {
					t.Errorf("%q: slices %s and %s overlap", pools, a, b)
				}
			}
		}
		s := ps.Session(NetDev, ClassOf("codex", true))
		slot, ok := s.Allocate(3, nil)
		if !ok || !s.prefix.Contains(s.Slot(slot).Addr()) {
			t.Errorf("%q: slot %d of %s escapes it", pools, slot, s)
		}
	}
}

func TestPoolContains(t *testing.T) {
	pl, err := parsePool("172.30.128.0/18")
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]bool{
		"172.30.128.16/28": true, "172.30.191.240/28": true, "172.30.64.16/28": false, "172.30.192.0/28": false, "172.30.0.0/16": false,
	} {
		if got := pl.Contains(netip.MustParsePrefix(in)); got != want {
			t.Errorf("Contains(%s) = %v, want %v", in, got, want)
		}
	}
}
