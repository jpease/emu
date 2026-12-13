package docker

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
)

// Each start takes the ceil(cpus) cores the live emu containers use least, lowest first on a tie, so concurrent
// sessions get different cores while the VM has enough and share the least-used ones after that. A set holding every
// core is no set.
func TestPickCPUSet(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cpus  float64
		cores int
		live  []string
		want  string
	}{
		{"no live session", 3, 8, nil, "0,1,2"},
		{"one live session", 3, 8, []string{"0,1,2"}, "3,4,5"},
		{"two live sessions: cores run out, the least used are shared", 3, 8, []string{"0,1,2", "3,4,5"}, "0,6,7"},
		{"a shared core counts twice", 2, 4, []string{"0,1", "0,2", "3"}, "1,2"},
		{"fractional cpus round up", 2.5, 8, nil, "0,1,2"},
		{"under one cpu takes one core", 0.5, 8, []string{"0"}, "1"},
		{"one core short of all", 7, 8, nil, "0,1,2,3,4,5,6"},
		{"cpus equal to the cores", 8, 8, nil, ""},
		{"fractional cpus rounding up to the cores", 7.5, 8, nil, ""},
		{"cpus above the cores", 12, 8, nil, ""},
		{"a single-core VM", 1, 1, nil, ""},
		{"unreadable live sets count for nothing", 2, 8, []string{"x", "0-3", "1,,2", "01", "+1", "8", "1,1", "-1"}, "0,1"},
	} {
		if got := pickCPUSet(tc.cpus, tc.cores, tc.live); got != tc.want {
			t.Errorf("%s: pickCPUSet(%v, %d, %q) = %q, want %q", tc.name, tc.cpus, tc.cores, tc.live, got, tc.want)
		}
	}
}

// A label emu did not write as cpusetArgs writes it is read as no set at all, never as part of one.
func TestParseCPUSet(t *testing.T) {
	for _, tc := range []struct {
		v    string
		want []int
	}{
		{"0", []int{0}},
		{"0,3,7", []int{0, 3, 7}},
		{"7,0", []int{7, 0}},
		{"", nil},
		{"x", nil},
		{"0-3", nil},
		{"0,", nil},
		{"1,,2", nil},
		{" 1", nil},
		{"01", nil},
		{"+1", nil},
		{"-1", nil},
		{"8", nil},
		{"0,8", nil},
		{"1,1", nil},
	} {
		if got := parseCPUSet(tc.v, 8); !slices.Equal(got, tc.want) {
			t.Errorf("parseCPUSet(%q, 8) = %v, want %v", tc.v, got, tc.want)
		}
	}
}

// A session and a verify container with a set are pinned to it and labelled with it, so the next start counts its
// cores; without one they get neither.
func TestCPUSetArgs(t *testing.T) {
	o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetDev}
	h := containerHost{term: "xterm", pid: 7, now: time.Unix(1795000000, 0), cpuset: "3,4,5"}
	p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", h)
	if err != nil {
		t.Fatal(err)
	}
	session := optionsBeforeImage(t, p.args)
	verify := optionsBeforeImage(t, verifyArgs(verifyJob(), "emu-verify-x", "img", "emu-verify-x-vnet", Deadline(1795000000), "3,4,5", nil))
	for name, opts := range map[string][]string{"session": session, "verify": verify} {
		if !hasPair(opts, "--cpuset-cpus", "3,4,5") || !hasPair(opts, "--label", cpusetLabel+"=3,4,5") {
			t.Errorf("%s: no CPU set or label in %q", name, opts)
		}
	}

	h.cpuset = ""
	if p, err = planContainer(&o, repo.SlugFor("/r/s"), "img", h); err != nil {
		t.Fatal(err)
	}
	session = optionsBeforeImage(t, p.args)
	verify = optionsBeforeImage(t, verifyArgs(verifyJob(), "emu-verify-x", "img", "emu-verify-x-vnet", Deadline(1795000000), "", nil))
	for name, opts := range map[string][]string{"session": session, "verify": verify} {
		if slices.Contains(opts, "--cpuset-cpus") || slices.ContainsFunc(opts, func(a string) bool { return strings.HasPrefix(a, cpusetLabel+"=") }) {
			t.Errorf("%s: a CPU set without one planned: %q", name, opts)
		}
	}
}
