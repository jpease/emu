package docker

import (
	"context"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
)

// upTo is the CPU numbers 0 to n-1.
func upTo(n int) []int {
	l := make([]int, n)
	for i := range l {
		l[i] = i
	}
	return l
}

// Each start takes the ceil(cpus) cores the live emu containers use least, lowest first on a tie, so concurrent
// sessions get different cores while the VM has enough and share the least-used ones after that. A set holding every
// core is no set.
func TestPickCPUSet(t *testing.T) {
	sparse := []int{3, 7, 12, 15}
	for _, tc := range []struct {
		name  string
		cpus  float64
		avail []int
		live  []string
		want  string
	}{
		{"no live session", 3, upTo(8), nil, "0,1,2"},
		{"one live session", 3, upTo(8), []string{"0,1,2"}, "3,4,5"},
		{"two live sessions: cores run out, the least used are shared", 3, upTo(8), []string{"0,1,2", "3,4,5"}, "0,6,7"},
		{"a shared core counts twice", 2, upTo(4), []string{"0,1", "0,2", "3"}, "1,2"},
		{"fractional cpus round up", 2.5, upTo(8), nil, "0,1,2"},
		{"under one cpu takes one core", 0.5, upTo(8), []string{"0"}, "1"},
		{"one core short of all", 7, upTo(8), nil, "0,1,2,3,4,5,6"},
		{"cpus equal to the cores", 8, upTo(8), nil, ""},
		{"fractional cpus rounding up to the cores", 7.5, upTo(8), nil, ""},
		{"cpus above the cores", 12, upTo(8), nil, ""},
		{"a single-core VM", 1, upTo(1), nil, ""},
		{"unreadable live sets count for nothing", 2, upTo(8), []string{"x", "0-3", "1,,2", "01", "+1", "8", "1,1", "-1"}, "0,1"},
		{"sparse numbers", 3, sparse, nil, "3,7,12"},
		{"sparse numbers, two live sets", 2, []int{0, 2, 4, 6}, []string{"0,2", "1"}, "4,6"},
		{"cpus equal to sparse cores", 4, sparse, nil, ""},
	} {
		if got := pickCPUSet(tc.cpus, tc.avail, tc.live); got != tc.want {
			t.Errorf("%s: pickCPUSet(%v, %v, %q) = %q, want %q", tc.name, tc.cpus, tc.avail, tc.live, got, tc.want)
		}
	}
}

// A label emu did not write as cpusetArgs writes it is read as no set at all, never as part of one.
func TestParseCPUSet(t *testing.T) {
	for _, tc := range []struct {
		v     string
		avail []int
		want  []int
	}{
		{"0", upTo(8), []int{0}},
		{"0,3,7", upTo(8), []int{0, 3, 7}},
		{"7,0", upTo(8), []int{7, 0}},
		{"", upTo(8), nil},
		{"x", upTo(8), nil},
		{"0-3", upTo(8), nil},
		{"0,", upTo(8), nil},
		{"1,,2", upTo(8), nil},
		{" 1", upTo(8), nil},
		{"01", upTo(8), nil},
		{"+1", upTo(8), nil},
		{"-1", upTo(8), nil},
		{"8", upTo(8), nil},
		{"0,8", upTo(8), nil},
		{"1,1", upTo(8), nil},
		{"3,12", []int{3, 7, 12, 15}, []int{3, 12}},
		{"0", []int{3, 7, 12, 15}, nil},
	} {
		if got := parseCPUSet(tc.v, tc.avail); !slices.Equal(got, tc.want) {
			t.Errorf("parseCPUSet(%q, %v) = %v, want %v", tc.v, tc.avail, got, tc.want)
		}
	}
}

// The engine's CPU numbers come from the first host file that lists as many CPUs as the engine reports; a list of
// another length is another host's and is ignored.
func TestEngineCPUList(t *testing.T) {
	for _, tc := range []struct {
		name  string
		n     int
		files map[string]string
		want  []int
	}{
		{"sparse list", 4, map[string]string{cpuListFiles[0]: "3,7,12,15\n"}, []int{3, 7, 12, 15}},
		{"more CPUs than the engine's", 4, map[string]string{cpuListFiles[0]: "0-15\n"}, []int{0, 1, 2, 3}},
		{"no file", 2, nil, []int{0, 1}},
		{"the second file has the engine's count", 2, map[string]string{cpuListFiles[0]: "0-7\n", cpuListFiles[1]: "4,6\n"}, []int{4, 6}},
	} {
		read := func(f string) ([]byte, error) {
			if s, ok := tc.files[f]; ok {
				return []byte(s), nil
			}
			return nil, fs.ErrNotExist
		}
		if got := engineCPUList(tc.n, read); !slices.Equal(got, tc.want) {
			t.Errorf("%s: engineCPUList(%d) = %v, want %v", tc.name, tc.n, got, tc.want)
		}
	}
}

func TestParseCPUList(t *testing.T) {
	for s, want := range map[string][]int{"0-3,8,10-11": {0, 1, 2, 3, 8, 10, 11}, "5": {5}} {
		if got, ok := parseCPUList(s); !ok || !slices.Equal(got, want) {
			t.Errorf("parseCPUList(%q) = %v, %v; want %v", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "a", "3-1", "1,1", "1,", "-1"} {
		if got, ok := parseCPUList(s); ok {
			t.Errorf("parseCPUList(%q) = %v, want it refused", s, got)
		}
	}
}

// A session and a verify container with a set are pinned to it and labelled with it, so the next start counts its
// cores; without one they get neither.
func TestCPUSetArgs(t *testing.T) {
	o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetDev}
	h := containerHost{term: "xterm", pid: 7, now: time.Unix(1795000000, 0), cpus: cpuPlan{set: "3,4,5"}}
	p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", h)
	if err != nil {
		t.Fatal(err)
	}
	session := optionsBeforeImage(t, p.args)
	verify := optionsBeforeImage(t, verifyArgs(verifyJob(), "emu-verify-x", "img", "emu-verify-x-vnet", Deadline{Unix: 1795000000}, cpuPlan{set: "3,4,5"}, nil))
	for name, opts := range map[string][]string{"session": session, "verify": verify} {
		if !hasPair(opts, "--cpuset-cpus", "3,4,5") || !hasPair(opts, "--label", cpusetLabel+"=3,4,5") {
			t.Errorf("%s: no CPU set or label in %q", name, opts)
		}
	}

	h.cpus = cpuPlan{}
	if p, err = planContainer(&o, repo.SlugFor("/r/s"), "img", h); err != nil {
		t.Fatal(err)
	}
	session = optionsBeforeImage(t, p.args)
	verify = optionsBeforeImage(t, verifyArgs(verifyJob(), "emu-verify-x", "img", "emu-verify-x-vnet", Deadline{Unix: 1795000000}, cpuPlan{}, nil))
	for name, opts := range map[string][]string{"session": session, "verify": verify} {
		if slices.Contains(opts, "--cpuset-cpus") || slices.ContainsFunc(opts, func(a string) bool { return strings.HasPrefix(a, cpusetLabel+"=") }) {
			t.Errorf("%s: a CPU set without one planned: %q", name, opts)
		}
	}
}

// Docker refuses a --cpus above the engine's CPUs, so a session, a verify run and a helper get at most that many.
func TestCPUsLoweredToTheEngines(t *testing.T) {
	for _, engine := range []string{"2", "1"} {
		t.Run(engine, func(t *testing.T) {
			if _, child := inFakeDocker(t, `case "$1" in info) echo "`+engine+` 8589934592";; esac`); !child {
				return
			}
			ctx := context.Background()
			cpus, err := cpusetFor(ctx, "3")
			if err != nil {
				t.Fatal(err)
			}
			o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetDev}
			p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", containerHost{term: "xterm", pid: 7, cpus: cpus})
			if err != nil {
				t.Fatal(err)
			}
			job := verifyJob()
			job.CPUs = "3"
			for name, args := range map[string][]string{
				"session": p.args,
				"verify":  verifyArgs(job, "emu-verify-x", "img", "emu-verify-x-vnet", Deadline{Unix: 1795000000}, cpus, nil),
				"helper":  newHelper(ctx, &config.Config{}, helperArgs()).Cmd.Args,
			} {
				if !hasPair(args, "--cpus", engine) {
					t.Errorf("%s: want --cpus %s in %q", name, engine, args)
				}
			}
			if !hasPair(p.args, "-e", "EMU_CPUS="+engine) || o.CPUs != "3" {
				t.Errorf("the session does not report %s CPUs, or the caller's options changed to %s: %q", engine, o.CPUs, p.args)
			}
		})
	}
}
