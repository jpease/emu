package vm

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// remote is the last guest command line containing marker, "" when none did.
func (r *rig) remote(marker string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.remotes) - 1; i >= 0; i-- {
		if strings.Contains(r.remotes[i], marker) {
			return r.remotes[i]
		}
	}
	return ""
}

// inOrder reports whether want appear in got in that order, not necessarily adjacent.
func inOrder(got, want []string) bool {
	i := 0
	for _, g := range got {
		if i < len(want) && g == want[i] {
			i++
		}
	}
	return i == len(want)
}

// The tool sees the repo's policy env and emu's session variables (#79, #82) with the VM's real size, before the
// provider keys.
func TestSessionEnvironment(t *testing.T) {
	r := newRig(t)
	r.seed()
	o := r.opts()
	o.Env = map[string]string{"SKIP_PERF": "1", "DATABASE_URL": "postgresql://localhost:5433/t"}
	if rc, err := r.runSession(o); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v", rc, err)
	}
	want := envFile([]string{"DATABASE_URL=postgresql://localhost:5433/t", "SKIP_PERF=1", "EMU_SESSION=1", "EMU_TOOL=claude",
		"EMU_NET=dev", "EMU_CPUS=4", "EMU_MEM_BYTES=" + strconv.FormatInt(int64(16*sys.GiB), 10), "EMU_ROUTE=vm"})
	if got := r.stdins["receive env"]; !strings.HasPrefix(got, want) {
		t.Errorf("session environment:\n%s\nwant it to start with:\n%s", got, want)
	}
}

// A Gemini session in the VM runs with folder trust off, as on the docker route (#164): the guest's environment file
// carries GEMINI_CLI_TRUST_WORKSPACE=true after emu's own variables. A Claude session's does not.
func TestSessionEnvironmentGeminiTrustsWorkspace(t *testing.T) {
	trust := envFile([]string{tool.TrustWorkspaceEnv + "=true"})
	for _, tc := range []struct {
		tl  tool.Tool
		has bool
	}{{tool.ToolGemini, true}, {tool.ToolClaude, false}} {
		r := newRig(t)
		r.seed()
		o := r.opts()
		o.Tool = tc.tl
		if rc, err := r.runSession(o); err != nil || rc != 0 {
			t.Fatalf("%s: rc %d, %v", tc.tl, rc, err)
		}
		got := r.stdins["receive env"]
		if has := strings.Contains(got, trust); has != tc.has {
			t.Errorf("%s session environment holds %s: %v, want %v\n%s", tc.tl, trust, has, tc.has, got)
		}
		// The pinned CLIs' update switches reach every VM session too: the guest's npm prefix is not writable.
		if !strings.Contains(got, "DISABLE_AUTOUPDATER=1\n") {
			t.Errorf("%s session environment lacks DISABLE_AUTOUPDATER=1:\n%s", tc.tl, got)
		}
	}
}

// The policy's base is seeded as refs/remotes/origin/<base> and refreshed by every queued sync (#81).
func TestBaseSeededAndSynced(t *testing.T) {
	r := newRig(t)
	if out, err := exec.Command("git", "-C", r.root, "branch", "trunk").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	base := &repo.BranchName{Name: "trunk"}
	root := repo.Path{Root: r.root}
	if _, err := r.d.Seed(context.Background(), r.idle(), driver.SeedSpec{Root: root, Slug: r.slug, Base: base}); err != nil {
		t.Fatal(err)
	}
	if s, err := r.d.ws(r.slug).readSeed(); err != nil || s.Base != "trunk" {
		t.Fatalf("seed %+v, %v", s, err)
	}
	if _, err := r.runSession(r.opts()); err != nil {
		t.Fatal(err)
	}
	if seed := r.remote("git clone -q"); !strings.Contains(seed, "BASE=trunk") {
		t.Errorf("the guest's seed has no base: %s", seed)
	}
	src, err := repo.ResolveSeedSource(context.Background(), r.root, nil)
	if err == nil {
		src, err = src.WithBase(context.Background(), r.root, base)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := r.d.Sync(context.Background(), r.idle(), root, src, ""); err != nil {
		t.Fatal(err)
	}
	ss, err := r.d.ws(r.slug).syncs()
	if err != nil || len(ss) != 1 || ss[0].baseRefspec != src.BaseRefspec() || ss[0].baseRefspec == "" {
		t.Fatalf("queued sync %+v, %v; want the base refspec %s", ss, err, src.BaseRefspec())
	}
	r.events, r.guestSeeded = nil, false
	r.d.pid = 4343
	if _, err := r.runSession(r.opts()); err != nil {
		t.Fatal(err)
	}
	if sync := r.remote("fetch -q --no-tags"); !strings.Contains(sync, src.BaseRefspec()) {
		t.Errorf("the guest's sync does not refresh the base: %s", sync)
	}
}

// Context paths (#94) are copied in at every session start, left out of the export and the status probe, and the
// copies of a path the policy dropped are deleted by the next start, from the host's record.
func TestContextRefreshedEverySessionAndNeverExported(t *testing.T) {
	r := newRig(t)
	root := repo.Path{Root: r.root}
	writeFile(t, filepath.Join(r.root, "AGENTS.md"), "private context\n")
	paths, err := repo.ParseContextPaths(context.Background(), root, []string{"AGENTS.md"})
	if err != nil {
		t.Fatal(err)
	}
	session := func(ctxPaths []repo.IncludePath, raw []string) {
		t.Helper()
		if _, err := r.d.Seed(context.Background(), r.idle(), driver.SeedSpec{Root: root, Slug: r.slug, Context: ctxPaths}); err != nil {
			t.Fatal(err)
		}
		o := r.opts()
		o.Context = raw
		if rc, err := r.runSession(o); err != nil || rc != 0 {
			t.Fatalf("rc %d, %v", rc, err)
		}
	}
	record := func() []string {
		got, err := driver.ReadPathRecord(r.d.ws(r.slug).path(contextDone))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	session(paths, []string{"AGENTS.md"})
	if !inOrder(r.log(), []string{"tar context", "ssh seed", "ssh receive context", "ssh context", "ssh receive env", "start ssh tool", "ssh export"}) {
		t.Errorf("events %q: want the context copied in after the seed and before the tool", r.log())
	}
	if got := r.stdins["receive context"]; got != "TAR AGENTS.md" {
		t.Errorf("context tar %q", got)
	}
	if got := r.remote("emu context: begin"); got != macLayout.contextCommand([]string{"AGENTS.md"}, nil) {
		t.Errorf("context command %s", got)
	}
	for _, step := range []string{"git pack-objects", "EMU_REPO="} {
		if got := r.remote(step); !strings.Contains(got, "/AGENTS.md") {
			t.Errorf("%s does not leave the context copy out: %s", step, got)
		}
	}
	if got := record(); !slices.Equal(got, []string{"AGENTS.md"}) {
		t.Errorf("record %q", got)
	}

	r.events, r.remotes, r.guestSeeded = nil, nil, false
	r.d.pid = 4343
	session(nil, nil)
	if got := r.remote("emu context: begin"); got != macLayout.contextCommand(nil, []string{"AGENTS.md"}) {
		t.Errorf("a dropped context path is not deleted: %s", got)
	}
	if slices.Contains(r.log(), "ssh receive context") || len(record()) != 0 {
		t.Errorf("events %q, record %q: want nothing copied and the record gone", r.log(), record())
	}

	r.events, r.remotes, r.guestSeeded = nil, nil, false
	r.d.pid = 4444
	session(nil, nil)
	if slices.Contains(r.log(), "ssh context") {
		t.Errorf("a repo without context refreshed it: %q", r.log())
	}
}
