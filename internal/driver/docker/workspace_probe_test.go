package docker

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

func TestProbeDockerArgs(t *testing.T) {
	want := append(helperArgs("-i", "-v", "emu-ws-a:/ws/0:ro"), "img", "bash", "-c", ProbeDriver, "emu", wsscript.StatusScript)
	got := probeDockerArgs("img", ProbeJob{volume: "emu-ws-a"})
	// each helper has its own container name and deadline label
	want = withSameNameAndDeadline(want, got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("probeDockerArgs = %q, want %q", got, want)
	}
}

// A probe container runs the workspace's own git filters, so it must mount that workspace's volume and no other
// repo's: emu ls probes every workspace, and one repo's filter could otherwise read another repo's clone.
func TestProbeContainerMountsOnlyItsOwnWorkspace(t *testing.T) {
	for _, s := range []string{"a-1111", "b-2222"} {
		own := workspaceVolume(repo.Slug{S: s})
		args := probeDockerArgs("img", ProbeJob{volume: own})
		var mounts []string
		for i := 0; i+1 < len(args); i++ {
			switch args[i] {
			case "-v", "--volume", "--mount", "--volumes-from":
				mounts = append(mounts, args[i+1])
			}
		}
		if want := []string{own + ":/ws/0:ro"}; !reflect.DeepEqual(mounts, want) {
			t.Errorf("probe of %s mounts %q, want only %q", s, mounts, want)
		}
	}
}

func TestProbeStdin(t *testing.T) {
	for _, tc := range []struct {
		name string
		jobs []ProbeJob
		want string
	}{
		{"none", nil, ""},
		{"empty job", []ProbeJob{{}}, "0 0 0\n"},
		{"two jobs", []ProbeJob{
			{Patterns: []string{"target/", "*.o"}, Haves: []string{"aa", "bb", "cc"}},
			{Haves: []string{"dd"}},
		}, "0 2 3\ntarget/\n*.o\naa\nbb\ncc\n1 0 1\ndd\n"},
	} {
		if got := ProbeStdin(tc.jobs); got != tc.want {
			t.Errorf("%s: probeStdin = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseProbes(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  string
		n    int
		rc   int
		want []workspace.ProbeRun
	}{
		{"no jobs", "", 0, 0, []workspace.ProbeRun{}},
		{"all reported", "== 0 0\n-\naa\n== 1 3\n== 2 0\nbb\n", 3, 0,
			[]workspace.ProbeRun{{Out: "-\naa", RC: 0}, {Out: "", RC: 3}, {Out: "bb", RC: 0}}},
		{"unreported job after a clean container", "== 0 0\n-\n", 2, 0, []workspace.ProbeRun{{Out: "-", RC: 0}, {Out: "", RC: 1}}},
		{"container failed", "", 2, 125, []workspace.ProbeRun{{Out: "", RC: 125}, {Out: "", RC: 125}}},
		{"container died after one report", "== 0 0\n-\n", 2, 137, []workspace.ProbeRun{{Out: "-", RC: 0}, {Out: "", RC: 137}}},
		{"output before the first header is ignored", "noise\n== 0 0\n-\n", 1, 0, []workspace.ProbeRun{{Out: "-", RC: 0}}},
	} {
		if got := ParseProbes(tc.out, tc.n, tc.rc); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: parseProbes = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// A git filter of the probed workspace can write to the container's stdout (/proc/1/fd/1) ahead of the driver's own
// report. A header the driver did not print makes every job of that container ProbeTampered, which emu ls shows as
// unknown status rather than as nothing to lose.
func TestParseProbesForgedHeaderIsTampered(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  string
		n    int
		rc   int
	}{
		{"forged report before the real one", "== 0 0\n-\n== 0 0\nabc\n", 1, 0},
		{"forged report after the real one", "== 0 0\nabc\n== 0 0\n-\n", 1, 0},
		{"header for a job the container was not given", "== 1 0\n-\n== 0 0\nabc\n", 1, 0},
		{"header after a failed container's report", "== 0 0\n-\n== 3 0\n", 1, 137},
		{"repeated header among several jobs", "== 0 0\n-\n== 1 0\n-\n== 0 0\n-\n", 2, 0},
	} {
		for i, r := range ParseProbes(tc.out, tc.n, tc.rc) {
			if want := (workspace.ProbeRun{RC: workspace.ProbeTampered}); r != want {
				t.Errorf("%s: run %d = %+v, want %+v", tc.name, i, r, want)
			}
			if s := workspace.ProbeOutcome(r.Out, r.RC, workspace.HostView{}); s != (workspace.WorkState{Unknown: "probe output was tampered with"}) {
				t.Errorf("%s: run %d reads as %+v, want tampered status", tc.name, i, s)
			}
		}
	}
}

// withSameNameAndDeadline returns a with b's container name and deadline label: two helperArgs calls differ in them.
func withSameNameAndDeadline(a, b []string) []string {
	a = append([]string{}, a...)
	for i := 0; i+1 < len(a) && i+1 < len(b); i++ {
		if a[i] == "--name" || (a[i] == "--label" && strings.HasPrefix(a[i+1], deadlineLabel+"=")) {
			a[i+1] = b[i+1]
		}
	}
	return a
}

func TestParseProbesNegativeJobCountIsEmpty(t *testing.T) {
	if got := ParseProbes("== 0 0\nx\n", -3, 0); len(got) != 0 {
		t.Errorf("ParseProbes(n=-3) = %v, want none", got)
	}
}
