package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// upgradeHost is a fakeHost emu setup has finished, with what emu upgrade asks besides.
type upgradeHost struct {
	*fakeHost
	live       int
	clones     []vmdriver.UnexportedClone
	pf         bool     // emu vm install has run
	pfProblems []string // and what is wrong with its work
	macStale   bool
	macErr     error
	proxyStale bool
	starts     string // the emu command during which a session starts
}

func newUpgradeHost(t *testing.T, goos string) *upgradeHost {
	t.Helper()
	h := &upgradeHost{fakeHost: newFakeHost(t, goos)}
	h.path = filepath.Join(h.home, ".local", "bin")
	h.secrets = []string{testToken}
	if err := h.setup(); err != nil {
		t.Fatal(err)
	}
	h.bundle, h.base = true, true
	return h
}

func (h *upgradeHost) upgrade() error { return h.command().run(context.Background()) }

// command is an emu upgrade on h, with what it did before forgotten.
func (h *upgradeHost) command() hostUpgrade {
	h.calls = nil
	h.agents.calls = []string{"install"} // the reaper setup loaded
	h.out.Reset()
	h.con.Reset()
	u := hostUpgrade{hostSteps: h.steps("emu upgrade"), conf: h.conf,
		live:        func(context.Context) (int, error) { return h.live, nil },
		unexported:  func(context.Context) ([]vmdriver.UnexportedClone, error) { return h.clones, nil },
		pfInstalled: func() bool { return h.pf },
		staleMacGolden: func(context.Context) (bool, error) {
			return h.macStale, h.macErr
		},
		staleProxy: func(context.Context) (bool, error) { return h.proxyStale, nil }}
	u.env.PFHelper = func(context.Context) ([]string, string, error) { return h.pfProblems, "", nil }
	emu := u.emu
	u.emu = func(args ...string) error {
		err := emu(args...)
		line := strings.Join(args, " ")
		if line == h.starts {
			h.live = 1
		}
		if err != nil {
			return err
		}
		switch line {
		case "vm install":
			h.pfProblems = nil
		case "vm golden provision":
			h.macStale = false
		case "reload":
			h.proxyStale = false
		}
		return nil
	}
	return u
}

// newBuild gives the directory emu runs from another emu than the installed one.
func (h *upgradeHost) newBuild() {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.src, "emu"), []byte("new emu"), 0o755); err != nil {
		h.t.Fatal(err)
	}
}

// A changed image/ leaves the image and the golden behind; the upgrade makes both, and a second one does nothing.
func TestUpgradeRebuildsTheImagesThenDoesNothing(t *testing.T) {
	for _, tc := range []struct {
		goos  string
		steps []string
	}{
		{"darwin", []string{"build refresh", "vm golden linux", "reload", "doctor"}},
		{"linux", []string{"build refresh", "doctor"}},
	} {
		h := newUpgradeHost(t, tc.goos)
		h.newBuild()
		h.base, h.golden = false, false
		if err := h.upgrade(); err != nil {
			t.Fatalf("%s: %v\n%s", tc.goos, err, h.out.String())
		}
		if !slices.Equal(h.calls, tc.steps) {
			t.Errorf("%s: emu commands %q, want %q", tc.goos, h.calls, tc.steps)
		}
		if got := h.read(filepath.Join(h.home, ".local", "bin", "emu")); got != "new emu" {
			t.Errorf("%s: installed emu %q", tc.goos, got)
		}
		if err := h.upgrade(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(h.calls, []string{"doctor"}) || len(h.agents.calls) != 1 || !strings.Contains(h.out.String(), "nothing to do") {
			t.Errorf("%s: nothing was stale, yet it ran %q, scheduler %q:\n%s", tc.goos, h.calls, h.agents.calls, h.out.String())
		}
	}
}

// Work an upgrade could strand stops it before anything changes, the install included.
func TestUpgradeStopsAtLiveSessionsAndUnexportedWork(t *testing.T) {
	repoWS := workspace.Info{Repo: "/src/my app"}
	task := workspace.Info{Repo: "/src/app", Task: "docs"}
	for _, tc := range []struct {
		name    string
		live    int
		clones  []vmdriver.UnexportedClone
		same    bool // the running build is installed already
		want    []string
		without string
	}{
		{name: "a live session", live: 2, want: []string{"2 session(s) live", "try: emu ls"}},
		{name: "unexported clones", clones: []vmdriver.UnexportedClone{{Workspace: repoWS, Clone: "/vm/a.bundle"}, {Workspace: task, Clone: "/vm/b.bundle"}},
			want: []string{"/vm/a.bundle", "try: emu import '/src/my app'", "try: emu import --task docs /src/app"}, without: "emu reap"},
		{name: "a clone with no record", clones: []vmdriver.UnexportedClone{{Workspace: task, Clone: "/vm/b.bundle", Unrecorded: true}},
			want: []string{"try: emu import --task docs /src/app", "try: emu reap"}},
		{name: "vm_dir missing", clones: []vmdriver.UnexportedClone{{Workspace: repoWS, Clone: "vm_dir is missing: /Volumes/x", Away: true}},
			want: []string{"vm_dir is missing: /Volumes/x", "fix: mount"}, without: "emu import"},
		{name: "a clone this emu's reaper deletes", clones: []vmdriver.UnexportedClone{{Workspace: task, Clone: "/vm/b.bundle", Unrecorded: true}}, same: true},
	} {
		h := newUpgradeHost(t, "darwin")
		if !tc.same {
			h.newBuild()
		}
		h.live, h.clones, h.base, h.golden = tc.live, tc.clones, false, false
		err := h.upgrade()
		if tc.want == nil {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: the upgrade went on", tc.name)
			continue
		}
		for _, w := range tc.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q lacks %q", tc.name, err, w)
			}
		}
		if tc.without != "" && strings.Contains(err.Error(), tc.without) {
			t.Errorf("%s: %q names %q", tc.name, err, tc.without)
		}
		if len(h.calls) != 0 || h.read(filepath.Join(h.home, ".local", "bin", "emu")) != "binary emu" {
			t.Errorf("%s: something changed: %q", tc.name, h.calls)
		}
	}
}

// The step that uses sudo runs after a yes. A no leaves it and the provisioning that needs it to the owner, and
// --no-input stops there with the command.
func TestUpgradeAsksBeforeSudo(t *testing.T) {
	host := func() *upgradeHost {
		h := newUpgradeHost(t, "darwin")
		h.pf, h.pfProblems, h.macStale = true, []string{"/usr/local/libexec/emu-vm/vm-pf differs"}, true
		return h
	}
	h := host()
	h.answers.lines = []string{"y", "y"}
	if err := h.upgrade(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"vm install", "reload", "vm golden provision", "doctor"}; !slices.Equal(h.calls, want) {
		t.Errorf("yes: emu commands %q, want %q", h.calls, want)
	}

	h = host()
	h.answers.lines = []string{"n"}
	if err := h.upgrade(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.calls, []string{"doctor"}) || !strings.Contains(h.out.String(), "try: emu vm install") ||
		!strings.Contains(h.out.String(), "try: emu vm golden provision") {
		t.Errorf("no: emu commands %q, output:\n%s", h.calls, h.out.String())
	}

	h = host()
	h.noInput = true
	var r sys.Refusal
	if err := h.upgrade(); !errors.As(err, &r) || r.Try != "emu vm install" || len(h.calls) != 0 {
		t.Errorf("--no-input: %v, emu commands %q; want a refusal that names emu vm install", err, h.calls)
	}
}

// Provisioning the macOS golden takes an hour or more, so it runs after a yes. A no leaves it to the owner and the upgrade
// goes on. --no-input stops there with the command, once every other step has run.
func TestUpgradeAsksBeforeProvisioning(t *testing.T) {
	host := func(answers ...string) *upgradeHost {
		h := newUpgradeHost(t, "darwin")
		h.pf, h.macStale, h.base, h.golden = true, true, false, false
		h.answers.lines = answers
		return h
	}
	made := []string{"build refresh", "vm golden linux", "reload"}
	h := host("y")
	if err := h.upgrade(); err != nil || !slices.Equal(h.calls, append(slices.Clone(made), "vm golden provision", "doctor")) {
		t.Errorf("yes: %v, emu commands %q", err, h.calls)
	}
	h = host("n")
	if err := h.upgrade(); err != nil || !slices.Equal(h.calls, append(slices.Clone(made), "doctor")) ||
		!strings.Contains(h.out.String(), "try: emu vm golden provision") || !strings.Contains(h.out.String(), "apart from what you left out") {
		t.Errorf("no: %v, emu commands %q, output:\n%s", err, h.calls, h.out.String())
	}
	h = host()
	h.noInput = true
	var r sys.Refusal
	if err := h.upgrade(); !errors.As(err, &r) || r.Try != "emu vm golden provision" || !slices.Equal(h.calls, made) {
		t.Errorf("--no-input: %v, emu commands %q; want a refusal that names emu vm golden provision after %q", err, h.calls, made)
	}
}

// A host without the macOS VM route is not asked about it, and one whose Xcode is gone keeps its golden.
func TestUpgradeLeavesTheMacOSRouteAlone(t *testing.T) {
	h := newUpgradeHost(t, "darwin")
	h.pfProblems = []string{"vm-pf is missing"}
	if err := h.upgrade(); err != nil || !slices.Equal(h.calls, []string{"doctor"}) {
		t.Errorf("route not set up: %v, emu commands %q", err, h.calls)
	}
	h.pf, h.pfProblems, h.macErr = true, nil, errors.New("no Xcode")
	if err := h.upgrade(); err != nil || !slices.Equal(h.calls, []string{"doctor"}) || !strings.Contains(h.out.String(), "no Xcode") {
		t.Errorf("no Xcode: %v, emu commands %q, output:\n%s", err, h.calls, h.out.String())
	}
}

// An older allowlist or an edited image extension is enough for its step alone.
func TestUpgradeRunsOnlyTheStaleSteps(t *testing.T) {
	h := newUpgradeHost(t, "linux")
	h.proxyStale = true
	if err := h.upgrade(); err != nil || !slices.Equal(h.calls, []string{"reload", "doctor"}) {
		t.Errorf("stale proxy: %v, emu commands %q", err, h.calls)
	}
	h.extensions = []string{"web-test"}
	if err := h.upgrade(); err != nil || !slices.Equal(h.calls, []string{"build refresh", "doctor"}) {
		t.Errorf("edited extension: %v, emu commands %q", err, h.calls)
	}
}

// A [repo] table this build refuses stops the upgrade before anything changes.
func TestUpgradeLoadsTheWholePolicyBeforeInstalling(t *testing.T) {
	h := newUpgradeHost(t, "linux")
	h.newBuild()
	if err := os.MkdirAll(h.conf.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	table := "[repo.\"" + filepath.Join(h.home, "gone") + "\"]\n"
	if err := os.WriteFile(filepath.Join(h.conf.ConfigDir, "policy.toml"), []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	err := h.upgrade()
	if err == nil || !strings.Contains(err.Error(), "the path does not exist") || !strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("error %v, want the table's fault with nothing changed", err)
	}
	if len(h.calls) != 0 || h.read(filepath.Join(h.home, ".local", "bin", "emu")) != "binary emu" {
		t.Errorf("something changed: %q", h.calls)
	}
}

// A session that starts during a long step stops the upgrade before the step that would cut it off, and the run after
// it takes that step.
func TestUpgradeLooksForSessionsAgain(t *testing.T) {
	for _, tc := range []struct {
		name, starts string
		ran, rest    []string
	}{
		{"before the proxy", "vm golden linux",
			[]string{"build refresh", "vm golden linux"}, []string{"reload", "vm golden provision", "doctor"}},
		{"before provisioning", "reload",
			[]string{"build refresh", "vm golden linux", "reload"}, []string{"vm golden provision", "doctor"}},
	} {
		h := newUpgradeHost(t, "darwin")
		h.macStale, h.base, h.golden, h.starts = true, false, false, tc.starts
		h.answers.lines = []string{"y"}
		var r sys.Refusal
		if err := h.upgrade(); !errors.As(err, &r) || r.Try != "emu ls" || !slices.Equal(h.calls, tc.ran) {
			t.Errorf("%s: %v, emu commands %q, want a refusal after %q", tc.name, err, h.calls, tc.ran)
		}
		h.live, h.starts, h.answers.lines = 0, "", []string{"y"}
		if err := h.upgrade(); err != nil || !slices.Equal(h.calls, tc.rest) {
			t.Errorf("%s, run again: %v, emu commands %q, want %q", tc.name, err, h.calls, tc.rest)
		}
	}
}

// A reload that failed is taken by the next run, though nothing else is out of date by then, and not by the one after.
func TestUpgradeRetriesAFailedReload(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		h := newUpgradeHost(t, goos)
		h.fail = "reload"
		if goos == "darwin" {
			h.base, h.golden = false, false
		} else {
			h.proxyStale = true
		}
		if err := h.upgrade(); err == nil {
			t.Fatalf("%s: a failed reload passed", goos)
		}
		// The restart got far enough that the proxy no longer reads as old.
		h.fail, h.proxyStale = "", false
		if err := h.upgrade(); err != nil || !slices.Equal(h.calls, []string{"reload", "doctor"}) {
			t.Errorf("%s: run again: %v, emu commands %q", goos, err, h.calls)
		}
		if err := h.upgrade(); err != nil || !slices.Equal(h.calls, []string{"doctor"}) {
			t.Errorf("%s: third run: %v, emu commands %q", goos, err, h.calls)
		}
	}
}

// --dry-run names the steps a run would take and what stands in its way, asks nothing and changes nothing.
func TestUpgradeDryRun(t *testing.T) {
	h := newUpgradeHost(t, "darwin")
	h.newBuild()
	h.live, h.base, h.golden, h.macStale = 2, false, false, true
	h.pf, h.pfProblems = true, []string{"vm-pf differs"}
	if err := h.command().dryRun(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"new build", "emu install", "emu vm install", "emu build refresh", "emu vm golden linux", "emu reload",
		"emu vm golden provision", "sudo: needed", "provisioning: needed", "2 session(s) live"} {
		if !strings.Contains(h.out.String(), w) {
			t.Errorf("the output lacks %q:\n%s", w, h.out.String())
		}
	}
	if len(h.calls) != 0 || h.con.Len() != 0 || h.read(filepath.Join(h.home, ".local", "bin", "emu")) != "binary emu" {
		t.Errorf("it changed or asked something: %q %q", h.calls, h.con.String())
	}
	if _, err := os.Stat(h.conf.StateDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("it wrote state: %v", err)
	}

	h = newUpgradeHost(t, "linux")
	if err := h.command().dryRun(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"nothing to do", "sudo: not needed", "blockers: none"} {
		if !strings.Contains(h.out.String(), w) {
			t.Errorf("an up-to-date host: the output lacks %q:\n%s", w, h.out.String())
		}
	}
}

// A build whose images step fails stops before the later steps, and names the way on.
func TestUpgradeStopsAtAFailedStep(t *testing.T) {
	h := newUpgradeHost(t, "linux")
	h.base, h.fail = false, "build refresh"
	err := h.upgrade()
	if err == nil || !strings.Contains(err.Error(), "emu build refresh") || !strings.Contains(err.Error(), "run emu upgrade again") {
		t.Errorf("error %v, want the failed command and the way on", err)
	}
	if !slices.Equal(h.calls, []string{"build refresh"}) {
		t.Errorf("emu commands %q", h.calls)
	}
	if bytes.Contains(h.out.Bytes(), []byte("up to date with")) {
		t.Errorf("the output says it is done:\n%s", h.out.String())
	}
}
