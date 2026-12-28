package docker

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// ProbeDriver runs statusScript (its first argument) once per job in a network-less container. Stdin lists the
// jobs: a line "<n> <patterns> <haves>", then that many pattern lines and have lines. Job n's volume is mounted at
// /ws/n. Each job's report is a line "== <n> <exit status>" followed by the script's output. runProbes gives each
// container one job.
const ProbeDriver = `
script=$1
while read -r n np nh; do
  pats=()
  for ((i = 0; i < np; i++)); do IFS= read -r p; pats+=("$p"); done
  haves=$(mktemp)
  for ((i = 0; i < nh; i++)); do IFS= read -r h; printf '%s\n' "$h"; done > "$haves"
  out=$(EMU_REPO=/ws/$n/repo bash -c "$script" emu "${pats[@]}" < "$haves")
  rc=$?
  rm -f "$haves"
  echo "== $n $rc"
  [ -z "$out" ] || printf '%s\n' "$out"
done
`

// ProbeJob is one workspace's status probe: its volume, the build-output patterns and the host's haves (see
// statusScript). Patterns and haves are single lines.
type ProbeJob struct {
	volume   string
	Patterns []string
	Haves    []string
}

// probeDockerArgs runs probeDriver in image with job's volume, and no other, mounted read-only at /ws/0: the status
// script runs the workspace's own git filters (D-007), which must not read another repo's workspace (D-010).
func probeDockerArgs(image string, job ProbeJob) []string {
	args := helperArgs("-i", "-v", job.volume+":/ws/0:ro")
	return append(args, image, "bash", "-c", ProbeDriver, "emu", wsscript.StatusScript)
}

// ProbeStdin is probeDriver's input for jobs.
func ProbeStdin(jobs []ProbeJob) string {
	var b strings.Builder
	for i, j := range jobs {
		fmt.Fprintf(&b, "%d %d %d\n", i, len(j.Patterns), len(j.Haves))
		for _, l := range append(append([]string{}, j.Patterns...), j.Haves...) {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

var probeHeader = regexp.MustCompile(`^== ([0-9]+) ([0-9]+)$`)

// ParseProbes splits probeDriver's output into one run per job. A job without a report, because the container
// failed or stopped early, takes the container's exit status (1 when that was 0), so it reads as a failed probe. Every
// job reads as ProbeTampered when a header is repeated or names a job the container was not given: the driver prints
// neither, so a git filter of the workspace wrote it to the container's stdout to forge a report.
func ParseProbes(out string, n, containerRC int) []workspace.ProbeRun {
	lostRC := containerRC
	if lostRC == 0 {
		lostRC = 1
	}
	n = max(n, 0)
	runs := make([]workspace.ProbeRun, n)
	for i := range runs {
		runs[i].RC = lostRC
	}
	seen := make([]bool, n)
	cur := -1
	var body []string
	flush := func() {
		if cur >= 0 {
			runs[cur].Out = strings.Join(body, "\n")
		}
	}
	for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		m := probeHeader.FindStringSubmatch(l)
		if m == nil {
			body = append(body, l)
			continue
		}
		flush()
		cur, body = -1, nil
		i, err := strconv.Atoi(m[1])
		if err != nil || i >= n || seen[i] {
			for k := range runs {
				runs[k] = workspace.ProbeRun{RC: workspace.ProbeTampered}
			}
			return runs
		}
		rc, _ := strconv.Atoi(m[2])
		seen[i], cur, runs[i].RC = true, i, rc
	}
	flush()
	return runs
}

// probeParallel is how many probe containers run at once: one container per workspace keeps the workspaces apart,
// and running a few together keeps emu ls from paying each container's start in turn. 4 is a proposal, not measured.
const probeParallel = 4

// runProbes runs each job in a container of its own, probeParallel at a time. ctx is only the trace parent: the
// probes are not cancelled with it.
func runProbes(ctx context.Context, c *config.Config, jobs []ProbeJob) []workspace.ProbeRun {
	runs := make([]workspace.ProbeRun, len(jobs))
	slots := make(chan struct{}, probeParallel)
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			runs[i] = runProbe(ctx, c, j)
		})
	}
	wg.Wait()
	return runs
}

// runProbe runs job in its own container.
func runProbe(ctx context.Context, c *config.Config, job ProbeJob) workspace.ProbeRun {
	h := newHelper(context.WithoutCancel(ctx), c, probeDockerArgs(c.Image, job))
	h.Cmd.Stdin = strings.NewReader(ProbeStdin([]ProbeJob{job}))
	out, err := h.Output(probeOutputLimit)
	if h.TimedOut() {
		sys.Warn("%v", h.Fail("status probe"))
	}
	if errors.Is(err, errOutputCap) {
		sys.Warn("workspace reported as unknown: the status probe's output is over %s", probeOutputLimit)
	}
	return ParseProbes(string(out), 1, sys.StatusOf(err))[0]
}
