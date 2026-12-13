package docker

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strconv"
	"strings"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// cpusetLabel marks a session or verify container with the cores it is pinned to (its --cpuset-cpus list), so the
// next start sees which cores the live emu containers use without a state file of its own (DECISIONS D-183).
const cpusetLabel = "emu.cpuset"

// cpusetArgs pins a container to the cores in set and labels it with them; none for "".
func cpusetArgs(set string) []string {
	if set == "" {
		return nil
	}
	return []string{"--cpuset-cpus", set, "--label", cpusetLabel + "=" + set}
}

// cpusetFor picks the cores a container capped at cpus is pinned to (pickCPUSet), from the Docker engine's CPU count
// and the sets of the running emu containers. With cpus at or above the engine's CPUs it picks none and says so.
// With cpus not a positive number it picks none and leaves the error to the caller's own check of cpus. ctx is the
// trace parent of its docker calls.
func cpusetFor(ctx context.Context, cpus string) (string, error) {
	n, err := strconv.ParseFloat(cpus, 64)
	if err != nil || !(n > 0) {
		return "", nil
	}
	cores, err := dockercli.EngineCPUs(ctx)
	if err != nil {
		return "", sys.Errorf("cannot read the Docker VM's CPU count: %v", err)
	}
	live, err := liveCPUSets(ctx)
	if err != nil {
		return "", sys.Errorf("cannot read the CPU sets of emu's containers: %v", err)
	}
	set := pickCPUSet(n, cores, live)
	if set == "" {
		sys.Info("cpus %s needs all %d of the Docker VM's CPUs: no CPU set, so nproc reports %d", cpus, cores, cores)
	}
	return set, nil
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

// pickCPUSet is the --cpuset-cpus list of ceil(cpus) of the engine's cores: those the live sets (cpusetLabel
// values) use least, the lowest index first on a tie, listed in ascending order. Concurrent containers thus get
// different cores while there are enough, and share the least-used ones after that; each container's --cpus quota
// still bounds what it uses. It is "" when the set would hold every core, as a set then changes nothing. A live set
// parseCPUSet cannot read counts for nothing. cpus is positive.
func pickCPUSet(cpus float64, cores int, live []string) string {
	if cpus > float64(cores-1) { // ceil(cpus) >= cores
		return ""
	}
	n := int(math.Ceil(cpus))
	use := make([]int, cores)
	for _, v := range live {
		for _, c := range parseCPUSet(v, cores) {
			use[c]++
		}
	}
	order := make([]int, cores)
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(use[a], use[b]) })
	pick := order[:n]
	slices.Sort(pick)
	list := make([]string, n)
	for i, c := range pick {
		list[i] = strconv.Itoa(c)
	}
	return strings.Join(list, ",")
}

// parseCPUSet reads a cpusetLabel value as cpusetArgs writes it: distinct core indices below cores, in decimal without
// sign or leading zeros, separated by commas. Anything else (a range, a blank entry, a core the engine does not
// have) makes the whole value unreadable: nil.
func parseCPUSet(v string, cores int) []int {
	var set []int
	for _, f := range strings.Split(v, ",") {
		c, err := strconv.Atoi(f)
		if err != nil || c < 0 || c >= cores || f != strconv.Itoa(c) || slices.Contains(set, c) {
			return nil
		}
		set = append(set, c)
	}
	return set
}
