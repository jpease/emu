package workspace

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func TestParseProbe(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 64)
	for _, tc := range []struct {
		out  string
		want probe
		ok   bool
	}{
		{"-\n", probe{}, true},
		{a + "\n", probe{tree: a}, true},
		{"-\n" + a + "\n" + b + "\n", probe{candidates: []string{a, b}}, true},
		{"", probe{}, false},
		{"x\n", probe{}, false},
		{"-\nnot-a-sha\n", probe{}, false},
		{"-\n\n", probe{}, false},
	} {
		got, err := parseProbe(tc.out)
		if (err == nil) != tc.ok || got.tree != tc.want.tree || strings.Join(got.candidates, ",") != strings.Join(tc.want.candidates, ",") {
			t.Errorf("parseProbe(%q) = %+v, %v; want %+v ok=%v", tc.out, got, err, tc.want, tc.ok)
		}
	}
}

func TestHaves(t *testing.T) {
	all := []string{"c0", "c1", "c2", "c3", "c4", "c5", "c6", "c7", "c8"}
	if got := strings.Join(haves([]string{"t"}, all), ","); got != "t,c0,c1,c3,c7" {
		t.Errorf("haves = %s", got)
	}
	if got := haves(nil, nil); len(got) != 0 {
		t.Errorf("haves of an empty repo = %v", got)
	}
}

func TestProbeOutcome(t *testing.T) {
	tree, other := strings.Repeat("a", 40), strings.Repeat("b", 40)
	known, mine := strings.Repeat("c", 40), strings.Repeat("d", 40)
	host := HostView{lacks: func(cs []string) (int, error) {
		n := 0
		for _, c := range cs {
			if c != known {
				n++
			}
		}
		return n, nil
	}}
	withWip := HostView{lacks: host.lacks, wipTrees: map[string]bool{tree: true}}
	for _, tc := range []struct {
		out  string
		rc   int
		host HostView
		want WorkState
	}{
		{"-\n", 0, host, WorkState{}},
		{"-\n" + known + "\n", 0, host, WorkState{}},
		{"-\n" + known + "\n" + mine + "\n", 0, host, WorkState{Commits: 1}},
		{tree + "\n", 0, host, WorkState{Dirty: true}},
		{tree + "\n", 0, withWip, WorkState{}},
		{other + "\n" + mine + "\n", 0, withWip, WorkState{Commits: 1, Dirty: true}},
		// A linked worktree's uncommitted work counts unless its tree is on an imported WIP branch.
		{"-\nworktree " + other + "\n", 0, withWip, WorkState{Dirty: true}},
		{"-\nworktree " + tree + "\n" + known + "\n", 0, withWip, WorkState{}},
		{"-\nworktree x\n", 0, host, WorkState{Unknown: "unreadable status"}},
		{"-\nnested 2\n", 0, host, WorkState{Nested: 2}},
		{"-\nworktree " + other + "\nnested 1\n" + mine + "\n", 0, withWip, WorkState{Commits: 1, Dirty: true, Nested: 1}},
		{"-\nnested 0\n", 0, host, WorkState{Unknown: "unreadable status"}},
		{"-\nnested x\n", 0, host, WorkState{Unknown: "unreadable status"}},
		{"-\nnested 1\nnested 1\n", 0, host, WorkState{Unknown: "unreadable status"}},
		{"", ProbeUnseeded, host, WorkState{}},
		{"", ProbeTampered, host, WorkState{Unknown: "probe output was tampered with"}},
		{"x\n", 0, host, WorkState{Unknown: "unreadable status"}},
		{"", 1, host, WorkState{Unknown: "status failed, exit status 1"}},
		// A host that cannot be asked, or has no reader, never makes work read as imported.
		{"-\n" + known + "\n", 0, HostView{lacks: func([]string) (int, error) { return 0, errors.New("git failed") }}, WorkState{Unknown: "cannot read the repo's commits"}},
		{"-\n" + known + "\n" + mine + "\n", 0, HostView{}, WorkState{Commits: 2}},
	} {
		if got := ProbeOutcome(tc.out, tc.rc, tc.host); got != tc.want {
			t.Errorf("probeOutcome(%q, %d) = %+v, want %+v", tc.out, tc.rc, got, tc.want)
		}
	}
}

func TestWorkStateString(t *testing.T) {
	for _, tc := range []struct {
		s    WorkState
		want string
	}{
		{WorkState{}, "none"},
		{WorkState{Commits: 1}, "1 commit"},
		{WorkState{Commits: 4, Dirty: true}, "4 commits, uncommitted changes"},
		{WorkState{Dirty: true}, "uncommitted changes"},
		{WorkState{Unknown: "repo moved or deleted"}, "unknown (repo moved or deleted)"},
		{WorkState{Nested: 1}, "1 nested git repository"},
		{WorkState{Commits: 1, Dirty: true, Nested: 2}, "1 commit, uncommitted changes, 2 nested git repositories"},
	} {
		if got := tc.s.String(); got != tc.want {
			t.Errorf("%+v.String() = %q, want %q", tc.s, got, tc.want)
		}
	}
}

func TestRemovable(t *testing.T) {
	w := Info{Kind: KindContainer, Slug: repo.SlugFor("/r/a")}
	for _, tc := range []struct {
		s     WorkState
		force bool
		ok    bool
	}{
		{WorkState{}, false, true},
		{WorkState{Commits: 1}, false, false},
		{WorkState{Dirty: true}, false, false},
		{WorkState{Unknown: "repo moved or deleted"}, false, false},
		{WorkState{Commits: 1, Dirty: true}, true, true},
		{WorkState{Unknown: "x"}, true, true},
	} {
		err := Removable(w, tc.s, tc.force, "emu rm --force r")
		if (err == nil) != tc.ok {
			t.Errorf("removable(%+v, force=%v) = %v, want ok=%v", tc.s, tc.force, err, tc.ok)
		}
		var r sys.Refusal
		if err != nil && !errors.As(err, &r) {
			t.Errorf("removable(%+v) = %v, want a sys.Refusal naming a command", tc.s, err)
		}
	}
}

// A task's work is brought back by importing the task.
func TestRemovableNamesTheTaskToImport(t *testing.T) {
	for _, tc := range []struct{ repo, want string }{
		{"/r/app", "emu import --task fix /r/app"},
		{"/r/my app", "emu import --task fix '/r/my app'"},
		{"", "emu import --task fix"},
	} {
		w := Info{Kind: KindContainer, Slug: repo.SlugFor("/r/app"), Repo: tc.repo, Task: "fix"}
		var r sys.Refusal
		if err := Removable(w, WorkState{Commits: 1}, false, "emu rm --force a"); !errors.As(err, &r) || r.Try != tc.want {
			t.Errorf("task of %q: %v, want try: %s", tc.repo, err, tc.want)
		}
	}
}

// Work that exists is sent to emu import first; work that cannot be measured has only --force.
func TestRemovableNamesTheFix(t *testing.T) {
	w := Info{Kind: KindContainer, Slug: repo.SlugFor("/r/a"), Repo: "/r/a"}
	var r sys.Refusal
	if err := Removable(w, WorkState{Commits: 1}, false, "emu rm --force a"); !errors.As(err, &r) || r.Try != "emu import /r/a" {
		t.Errorf("unimported work: %v, want try: emu import /r/a", err)
	}
	if err := Removable(w, WorkState{Unknown: "x"}, false, "emu rm --force a"); !errors.As(err, &r) || r.Try != "emu rm --force a" {
		t.Errorf("unmeasurable work: %v, want try: emu rm --force a", err)
	}
	if err := Removable(w, WorkState{Nested: 1}, false, "emu rm --force a"); !errors.As(err, &r) || r.Try != "emu rm --force a" ||
		!strings.Contains(err.Error(), "emu import cannot bring nested repositories back") {
		t.Errorf("nested repository only: %v, want try: emu rm --force a", err)
	}
	if err := Removable(w, WorkState{Nested: 1}, true, "emu rm --force a"); err != nil {
		t.Errorf("forced: %v", err)
	}
}

func TestGCPolicySelects(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	day := sys.Age(24 * time.Hour)
	old := Info{LastUsed: now.Add(-40 * 24 * time.Hour), Size: 3 * sys.GiB, Sized: true}
	recent := Info{LastUsed: now.Add(-time.Hour), Size: 3 * sys.GiB, Sized: true}
	for _, tc := range []struct {
		name string
		p    gcPolicy
		w    Info
		want bool
	}{
		{"old enough", gcPolicy{olderThan: 30 * day}, old, true},
		{"too recent", gcPolicy{olderThan: 30 * day}, recent, false},
		{"date unknown", gcPolicy{olderThan: 30 * day}, Info{Size: 3 * sys.GiB, Sized: true}, false},
		{"large enough", gcPolicy{largerThan: 2 * sys.GiB}, recent, true},
		{"too small", gcPolicy{largerThan: 4 * sys.GiB}, old, false},
		{"size unknown", gcPolicy{largerThan: 1}, Info{LastUsed: old.LastUsed}, false},
		{"both match", gcPolicy{olderThan: 30 * day, largerThan: 2 * sys.GiB}, old, true},
		{"one of two", gcPolicy{olderThan: 30 * day, largerThan: 2 * sys.GiB}, recent, false},
	} {
		if got := tc.p.Selects(tc.w, now); got != tc.want {
			t.Errorf("%s: selects = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestParseGC(t *testing.T) {
	got, err := ParseGC([]string{"--larger-than", "2g", "--delete", "--older-than", "30d"})
	want := GCOptions{Policy: gcPolicy{olderThan: sys.Age(30 * 24 * time.Hour), largerThan: 2 * sys.GiB}, Delete: true}
	if err != nil || got != want {
		t.Errorf("parseGC = %+v, %v; want %+v", got, err, want)
	}
	for _, bad := range [][]string{nil, {"--delete"}, {"--older-than"}, {"--older-than", "0d"}, {"--larger-than", "x"}, {"repo"}} {
		if _, err := ParseGC(bad); err == nil {
			t.Errorf("parseGC(%q) accepted", bad)
		}
	}
}

func TestParseRm(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want RmOptions
	}{
		{nil, RmOptions{Target: "."}},
		{[]string{"x-abc123"}, RmOptions{Target: "x-abc123"}},
		{[]string{"x-abc123", "--force"}, RmOptions{Target: "x-abc123", Force: true}},
		// --archive takes the next word as its directory, even one starting with -, and implies --force.
		{[]string{"--archive", "/saved", "x-abc123"}, RmOptions{Target: "x-abc123", Force: true, Archive: "/saved"}},
		{[]string{"x-abc123", "--archive", "-d"}, RmOptions{Target: "x-abc123", Force: true, Archive: "-d"}},
	} {
		if got, err := ParseRm(tc.args); err != nil || got != tc.want {
			t.Errorf("parseRm(%q) = %+v, %v; want %+v", tc.args, got, err, tc.want)
		}
	}
	for _, bad := range [][]string{{"-f"}, {"a", "b"}, {"--archive"}, {"a", "--archive", ""}, {"--archive", "/d", "a", "b"}} {
		if _, err := ParseRm(bad); err == nil {
			t.Errorf("parseRm(%q) accepted", bad)
		}
	}
}

func TestAgo(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		t    time.Time
		want string
	}{
		{time.Time{}, "-"},
		{now.Add(time.Minute), "0m ago"},
		{now.Add(-5 * time.Minute), "5m ago"},
		{now.Add(-30 * time.Hour), "30h ago"},
		{now.Add(-72 * time.Hour), "3d ago"},
	} {
		if got := ago(now, tc.t); got != tc.want {
			t.Errorf("ago(%v) = %q, want %q", tc.t, got, tc.want)
		}
	}
}

func TestOtherStorageText(t *testing.T) {
	for _, tc := range []struct {
		volumes, dirs []string
		want          string
	}{
		{nil, nil, ""},
		{[]string{"emu-home-claude", "emu-x"}, nil,
			"other emu volumes (no repo's workspace; remove with docker volume rm):\n  emu-home-claude\n  emu-x\n"},
		{nil, []string{"/vm/sessions/x"},
			"other macOS VM entries (stray session clones, scratch bundles or files in vm_dir or the workspace store; no repo's workspace; delete the directory once no emu VM is running):\n  /vm/sessions/x\n"},
	} {
		if got := OtherStorageText(tc.volumes, tc.dirs); got != tc.want {
			t.Errorf("OtherStorageText(%q, %q) = %q, want %q", tc.volumes, tc.dirs, got, tc.want)
		}
	}
	if got := OtherStorageText([]string{"v"}, []string{"/d"}); strings.Contains(got, "docker volume rm):\n  /d") || !strings.Contains(got, "  v\n") {
		t.Errorf("both backends: %q", got)
	}
}

func TestProbeOutcomeUnexported(t *testing.T) {
	st := ProbeOutcome("", ProbeUnexported, HostView{})
	if st.Unknown == "" || !strings.Contains(st.Unknown, "emu import") || st.Clean() {
		t.Errorf("unexported clone = %+v, want an unknown state naming emu import", st)
	}
}

func TestGCLine(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	w := Info{Kind: KindContainer, Slug: repo.SlugFor("/r/a"), Size: sys.GiB, Sized: true, LastUsed: now.Add(-72 * time.Hour)}
	for _, tc := range []struct {
		name  string
		kept  string
		err   error
		del   bool
		line  string
		taken bool
	}{
		{"failed", "", sys.Errorf("boom"), true, "failed        " + w.String() + ": boom\n", false},
		{"kept", "in use", nil, true, "keep          " + w.String() + " (1g): in use\n", false},
		{"removed", "", nil, true, "removed       " + w.String() + " (1g, last used 3d ago)\n", true},
		{"report only", "", nil, false, "would remove  " + w.String() + " (1g, last used 3d ago)\n", true},
	} {
		line, taken := GCLine(w, tc.kept, tc.err, tc.del, now)
		if line != tc.line || taken != tc.taken {
			t.Errorf("%s: gcLine = %q, %v; want %q, %v", tc.name, line, taken, tc.line, tc.taken)
		}
	}
}

func TestGCSummary(t *testing.T) {
	two := []Info{{Size: sys.GiB, Sized: true}, {Size: sys.GiB, Sized: true}}
	for _, tc := range []struct {
		taken []Info
		del   bool
		want  string
	}{
		{nil, true, "nothing to remove\n"},
		{nil, false, "nothing to remove\n"},
		{two, true, "reclaimed 2g\n"},
		{two, false, "would reclaim 2g; rerun with --delete to remove them\n"},
	} {
		if got := GCSummary(tc.taken, tc.del); got != tc.want {
			t.Errorf("gcSummary(%d, %v) = %q, want %q", len(tc.taken), tc.del, got, tc.want)
		}
	}
}

// emu gc --json: one row per selected workspace with what became of it, the reclaimed size a lower bound when a size
// is unknown, and [] rather than null for none.
func TestGCDoc(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	sized := Info{Kind: "container", Slug: repo.Slug{S: "a"}, Size: 2 * sys.MiB, Sized: true, Repo: "/r/a\nforged", LastUsed: now}
	unsized := Info{Kind: "macos", Slug: repo.Slug{S: "b"}}
	d := NewGCDoc(true)
	if b, _ := json.Marshal(d); !strings.Contains(string(b), `"workspaces":[]`) || !strings.Contains(string(b), `"go_mod_cache":null`) {
		t.Errorf("empty doc = %s", b)
	}
	d.Add(sized, "", nil, true)
	d.Add(unsized, "in use", nil, false)
	d.Add(unsized, "", errors.New("volume \x1b[31m busy"), false)
	got := []string{d.Workspaces[0].Action, d.Workspaces[1].Action, d.Workspaces[2].Action}
	if !slices.Equal(got, []string{"removed", "keep", "failed"}) || d.ReclaimedBytes != int64(2*sys.MiB) || !d.ReclaimedExact {
		t.Errorf("doc = %+v", d)
	}
	if r := d.Workspaces[0]; r.SizeBytes == nil || *r.SizeBytes != int64(2*sys.MiB) || r.LastUsed == nil || strings.Contains(r.Repo, "\n") {
		t.Errorf("row = %+v", r)
	}
	if r := d.Workspaces[1]; r.SizeBytes != nil || r.LastUsed != nil || r.Reason != "in use" {
		t.Errorf("unmeasured row = %+v", r)
	}
	if r := d.Workspaces[2]; strings.Contains(r.Reason, "\x1b") {
		t.Errorf("failure reason %q has an escape character", r.Reason)
	}
	d.Add(unsized, "", nil, true)
	if d.ReclaimedExact || d.Workspaces[3].Action != "removed" {
		t.Errorf("an unmeasured workspace makes the total a lower bound: %+v", d)
	}
	if o, err := ParseGC([]string{"--json", "--older-than", "30d"}); err != nil || !o.JSON {
		t.Errorf("ParseGC --json = %+v, %v", o, err)
	}
	if _, err := ParseGC([]string{"--json"}); err == nil {
		t.Error("--json alone names no criterion")
	}
}
