package docker

import (
	"bytes"
	"context"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// LegacyVolume is what `emu doctor --legacy` reports of one workspace volume of the old container route.
type LegacyVolume struct {
	Volume string // emu-ws-<slug>
	Repo   string // the host repo it was seeded from; "" when the volume has no label
	// Missing counts the commits reachable from the volume's refs that the host repo lacks, and Branches names its local
	// branches whose tip is among them.
	Missing  int
	Branches []string
	// Uncommitted counts the files `git status` lists in the volume's clone.
	Uncommitted int
	// Problem is why the volume could not be read ("" when it was).
	Problem string
}

// legacyClone is where the old container route kept a workspace's repo inside its volume (DECISIONS: "the repo is
// `/work/repo`").
const legacyClone = "/work/repo"

// legacyScript prints what the report needs of the clone at legacyClone, one fact per line: "dirty N", "ref SHA NAME" and
// "commit SHA". A git command that fails prints "fail WHAT" and ends the scan, so a failed read never passes for an
// empty one. It only reads: GIT_OPTIONAL_LOCKS=0 keeps `git status` from refreshing the index, and the volume is
// mounted read-only anyway.
const legacyScript = `export GIT_OPTIONAL_LOCKS=0
git rev-parse --git-dir >/dev/null 2>&1 || { echo nogit; exit 0; }
st=$(git status --porcelain 2>/dev/null) || { echo "fail git status"; exit 0; }
refs=$(git for-each-ref --format='ref %(objectname) %(refname)' 2>/dev/null) || { echo "fail git for-each-ref"; exit 0; }
revs=$(git rev-list --all 2>/dev/null) || { echo "fail git rev-list"; exit 0; }
if [ -n "$st" ]; then n=$(printf '%s\n' "$st" | wc -l | tr -d ' '); else n=0; fi
echo "dirty $n"
[ -z "$refs" ] || printf '%s\n' "$refs"
[ -z "$revs" ] || printf '%s\n' "$revs" | sed 's/^/commit /'
echo end`

// legacyArgs is the `docker run` that reads volume: a helper (no network, hardened, capped, removed on exit) with the
// volume mounted read-only at /work and the old route's clone at /work/repo as the working directory.
func legacyArgs(volume, image string) []string {
	a := helperArgs("--mount", "type=volume,source="+volume+",destination=/work,readonly", "-w", legacyClone)
	return append(a, image, "sh", "-c", legacyScript)
}

// legacyHost is the legacy report's view of the machine: what Docker lists and runs, and whether the host repo has a
// commit. Tests replace it.
type legacyHost struct {
	// Volumes lists the workspace volumes with their repo labels (volume name to repo path).
	Volumes func(ctx context.Context) (map[string]string, error)
	// Git runs the container of args and returns its output.
	Git func(ctx context.Context, args []string) ([]byte, error)
	// Lacks returns the shas of shas that the git repo at root does not hold.
	Lacks func(ctx context.Context, root string, shas []string) ([]string, error)
}

// ScanLegacy reads each workspace volume of the old container route, one container at a time, and calls each with its
// report as it finishes. It never writes to a volume or to the host repo: the containers have no network and mount the
// volume read-only, and the host side only asks `git cat-file` what it holds.
func ScanLegacy(ctx context.Context, c *config.Config, each func(LegacyVolume)) error {
	return scanLegacy(ctx, legacyHost{
		Volumes: legacyVolumes,
		// The Docker of a macOS host, whose sessions the policy's container runtime is not about.
		Git: func(ctx context.Context, args []string) ([]byte, error) {
			return newHelperIn(ctx, "", args).Output(probeOutputLimit)
		},
		Lacks: hostLacks,
	}, c.Image, each)
}

func scanLegacy(ctx context.Context, h legacyHost, image string, each func(LegacyVolume)) error {
	vols, err := h.Volumes(ctx)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(vols))
	for n := range vols {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		v := LegacyVolume{Volume: n, Repo: vols[n]}
		out, err := h.Git(ctx, legacyArgs(n, image))
		if err != nil {
			v.Problem = "cannot read the volume: " + firstLineOf(err.Error())
		} else {
			v.fill(ctx, h, out)
		}
		each(v)
	}
	return nil
}

type legacyRef struct{ sha, name string }

// legacyScan is what legacyScript printed: the facts it lists, and a problem when the clone could not be read, or the
// script did not reach its last line.
type legacyScan struct {
	dirty   int
	refs    []legacyRef
	commits []string
	problem string
}

// parseLegacy reads legacyScript's output.
func parseLegacy(out []byte) legacyScan {
	var s legacyScan
	finished := false
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) > 0 && f[0] == "fail":
			s.problem = "cannot read the clone: " + strings.Join(f[1:], " ") + " failed in the volume"
			return s
		case line == "end":
			finished = true
		case line == "nogit":
			s.problem = "no git clone at " + legacyClone
			return s
		case len(f) == 2 && f[0] == "dirty":
			s.dirty, _ = strconv.Atoi(f[1])
		case len(f) == 3 && f[0] == "ref":
			s.refs = append(s.refs, legacyRef{f[1], f[2]})
		case len(f) == 2 && f[0] == "commit":
			s.commits = append(s.commits, f[1])
		}
	}
	if !finished {
		s.problem = "the clone scan did not finish: its commits and files are unknown"
	}
	return s
}

// fill reads the container's output into v and asks the host repo which commits it lacks.
func (v *LegacyVolume) fill(ctx context.Context, h legacyHost, out []byte) {
	scan := parseLegacy(out)
	if scan.problem != "" {
		v.Problem = scan.problem
		return
	}
	v.Uncommitted = scan.dirty
	refs, commits := scan.refs, scan.commits
	if v.Repo == "" {
		v.Problem = "cannot compare its commits: the volume names no host repo"
		return
	}
	lacks, err := h.Lacks(ctx, v.Repo, commits)
	if err != nil {
		v.Problem = "cannot compare with " + v.Repo + ": " + firstLineOf(err.Error())
		return
	}
	gone := make(map[string]bool, len(lacks))
	for _, s := range lacks {
		gone[s] = true
	}
	v.Missing = len(lacks)
	for _, r := range refs {
		if name, ok := strings.CutPrefix(r.name, "refs/heads/"); ok && gone[r.sha] {
			v.Branches = append(v.Branches, name)
		}
	}
}

// legacyVolumes is this instance's workspace volumes (emu-ws-<slug>) with the repo label each carries.
func legacyVolumes(ctx context.Context) (map[string]string, error) {
	docker := func(args ...string) ([]byte, error) { return sys.OutputCmd(ctx, dockercli.DockerContext(ctx, args...)) }
	out, err := docker(listArgs("{{.Name}}", "volume", "ls", "--filter", "label=emu=1")...)
	if err != nil {
		return nil, sys.Errorf("docker volume ls failed")
	}
	var names []string
	for _, n := range strings.Fields(string(out)) {
		if s, ok := volumeSlug(n); ok && n == workspaceVolume(s) {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	out, err = docker(append([]string{"volume", "inspect"}, names...)...)
	if err != nil {
		return nil, sys.Errorf("docker volume inspect failed")
	}
	info, err := parseVolumeInspect(out)
	if err != nil {
		return nil, err
	}
	vols := make(map[string]string, len(info))
	for _, v := range info {
		vols[v.Name] = v.Labels["emu.repo"]
	}
	return vols, nil
}

// hostLacks asks the git repo at root which of shas it does not hold (`git cat-file --batch-check` prints "<sha>
// missing" for each). It reads the repo and writes nothing.
func hostLacks(ctx context.Context, root string, shas []string) ([]string, error) {
	if len(shas) == 0 {
		return nil, nil
	}
	cmd := exec.CommandContext(ctx, "git", "-C", root, "cat-file", "--batch-check")
	cmd.Stdin = strings.NewReader(strings.Join(shas, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var lacks []string
	for _, line := range bytes.Split(out, []byte("\n")) {
		if f := strings.Fields(string(line)); len(f) == 2 && f[1] == "missing" {
			lacks = append(lacks, f[0])
		}
	}
	return lacks, nil
}

func firstLineOf(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}
