package docker

import (
	"cmp"
	"context"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// cpusetLabel marks a session or verify container with the cores it is pinned to (its --cpuset-cpus list), so the
// next start sees which cores the live emu containers use without a state file of its own (DECISIONS D-183).
const cpusetLabel = "emu.cpuset"

// cpuListFiles hold the CPUs containers may use on a local engine: cgroup v2's root, cgroup v1's, the online CPUs.
var cpuListFiles = []string{
	"/sys/fs/cgroup/cpuset.cpus.effective",
	"/sys/fs/cgroup/cpuset/cpuset.cpus",
	"/sys/devices/system/cpu/online",
}

// engineCPUList is the numbers of the engine's n CPUs: the first of cpuListFiles that lists exactly n, else 0 to n-1
// (a remote engine, a VM's, or a host without these files).
func engineCPUList(n int, read func(string) ([]byte, error)) []int {
	for _, f := range cpuListFiles {
		b, err := read(f)
		if err != nil {
			continue
		}
		if l, ok := parseCPUList(strings.TrimSpace(string(b))); ok && len(l) == n {
			return l
		}
	}
	l := make([]int, n)
	for i := range l {
		l[i] = i
	}
	return l
}

// parseCPUList reads the kernel's CPU list format ("0-3,8,10-11"), ascending; ok is false for anything else.
func parseCPUList(s string) (cpus []int, ok bool) {
	for _, f := range strings.Split(s, ",") {
		first, last, ranged := strings.Cut(f, "-")
		a, err := strconv.ParseUint(first, 10, 16)
		b := a
		if err == nil && ranged {
			b, err = strconv.ParseUint(last, 10, 16)
		}
		if err != nil || b < a || len(cpus) > 0 && int(a) <= cpus[len(cpus)-1] {
			return nil, false
		}
		for c := a; c <= b; c++ {
			cpus = append(cpus, int(c))
		}
	}
	return cpus, true
}

// cpusetArgs pins a container to the cores in set and labels it with them; none for "".
func cpusetArgs(set string) []string {
	if set == "" {
		return nil
	}
	return []string{"--cpuset-cpus", set, "--label", cpusetLabel + "=" + set}
}

// cpuPlan is the CPUs of one container: its --cpus quota and the cores it is pinned to, "" for none. The zero value
// leaves the quota the container asks for.
type cpuPlan struct{ quota, set string }

// cpusetFor plans the CPUs of a container that asks for cpus, from the Docker engine's CPU count and the sets of the
// running emu containers. Docker refuses a quota above the engine's CPUs, so it is lowered to them. With cpus at or
// above the engine's CPUs it picks no cores. Both cases are said. With cpus not a positive number it plans nothing and
// leaves the error to the caller's own check of cpus. ctx is the trace parent of its docker calls.
func cpusetFor(ctx context.Context, cpus string) (cpuPlan, error) {
	n, err := strconv.ParseFloat(cpus, 64)
	if err != nil || !(n > 0) {
		return cpuPlan{}, nil
	}
	cores, err := dockercli.EngineCPUs(ctx)
	if err != nil {
		return cpuPlan{}, sys.Errorf("cannot read the Docker VM's CPU count: %v", err)
	}
	live, err := liveCPUSets(ctx)
	if err != nil {
		return cpuPlan{}, sys.Errorf("cannot read the CPU sets of emu's containers: %v", err)
	}
	p := cpuPlan{quota: cpus, set: pickCPUSet(n, engineCPUList(cores, os.ReadFile), live)}
	switch {
	case n > float64(cores):
		p.quota = strconv.Itoa(cores)
		sys.Note("cpus %s is more than the Docker VM has: lowered to %d", cpus, cores)
	case p.set == "":
		sys.Note("cpus %s takes all %d CPUs of the Docker VM: nproc reports %d", cpus, cores, cores)
	}
	return p, nil
}

// liveCPUSets are the cpusetLabel values of the running containers that carry one, whatever emu instance started
// them: every instance shares the engine's cores.
func liveCPUSets(ctx context.Context) ([]string, error) {
	out, err := sys.OutputCmd(ctx, dockercli.Docker("ps", "--filter", "label="+cpusetLabel,
		"--format", `{{.Label "`+cpusetLabel+`"}}`))
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// pickCPUSet is the --cpuset-cpus list of ceil(cpus) of the engine's cores, numbered avail: those the live sets
// (cpusetLabel values) use least, the lowest number first on a tie, listed in ascending order. Concurrent containers thus get
// different cores while there are enough, and share the least-used ones after that; each container's --cpus quota
// still bounds what it uses. It is "" when the set would hold every core, as a set then changes nothing. A live set
// parseCPUSet cannot read counts for nothing. cpus is positive.
func pickCPUSet(cpus float64, avail []int, live []string) string {
	if cpus > float64(len(avail)-1) { // ceil(cpus) >= the engine's cores
		return ""
	}
	n := int(math.Ceil(cpus))
	use := map[int]int{}
	for _, v := range live {
		for _, c := range parseCPUSet(v, avail) {
			use[c]++
		}
	}
	order := slices.Clone(avail)
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(use[a], use[b]) })
	pick := order[:n]
	slices.Sort(pick)
	list := make([]string, n)
	for i, c := range pick {
		list[i] = strconv.Itoa(c)
	}
	return strings.Join(list, ",")
}

// parseCPUSet reads a cpusetLabel value as cpusetArgs writes it: distinct core numbers of avail, in decimal without
// sign or leading zeros, separated by commas. Anything else (a range, a blank entry, a core the engine does not
// have) makes the whole value unreadable: nil.
func parseCPUSet(v string, avail []int) []int {
	var set []int
	for _, f := range strings.Split(v, ",") {
		c, err := strconv.Atoi(f)
		if err != nil || !slices.Contains(avail, c) || f != strconv.Itoa(c) || slices.Contains(set, c) {
			return nil
		}
		set = append(set, c)
	}
	return set
}
