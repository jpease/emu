package emu

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// importLandRepo is a host repo whose workspace holds one commit it lacks, exported by a stand-in backend.
type importLandRepo struct {
	c               *config.Config
	host, head, tip string
	imports         int // successful imports ImportAndLand reported
}

// newImportLandRepo makes one whose commit adds file. Tests that use it are serial: an import points the whole
// process's git at its quarantine (GIT_OBJECT_DIRECTORY).
func newImportLandRepo(t *testing.T, file string) *importLandRepo {
	t.Helper()
	host, agent := agentClone(t)
	writeFile(t, agent, file)
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "agent work")
	bundle, err := runExport(t, agent)
	if err != nil {
		t.Fatal(err)
	}
	old := hostDrivers
	hostDrivers = func(*config.Config) driver.Registry {
		return driver.Registry{Container: withDefaults{&fakeBackend{kind: workspace.KindContainer, bundle: bundle}}}
	}
	t.Cleanup(func() { hostDrivers = old })
	return &importLandRepo{c: &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), ExeDir: t.TempDir()},
		host: host, head: gitT(t, host, "rev-parse", "HEAD"), tip: gitT(t, agent, "rev-parse", "HEAD")}
}

func (r *importLandRepo) run(t *testing.T) (string, error) {
	t.Helper()
	o, err := importer.ParseLand([]string{"--import", r.host})
	if err != nil {
		t.Fatal(err)
	}
	var lerr error
	out := stdoutOf(t, func() { lerr = ImportAndLand(r.c, o, nil, func(repopkg.Path) { r.imports++ }) })
	return out, lerr
}

// imported is the commits of the refs under refs/agent/.
func (r *importLandRepo) imported(t *testing.T) string {
	t.Helper()
	return gitT(t, r.host, "for-each-ref", "--format=%(objectname)", "refs/agent/")
}

// One call imports the workspace, prints the ready branch's diff and opens one window; confirmed, the commit is on the
// checked-out branch.
func TestImportAndLand(t *testing.T) {
	r := newImportLandRepo(t, "new.txt")
	f := &fakeConfirmer{ok: importer.Confirmed{Commits: []string{r.tip}, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}}
	useConfirmer(t, f)
	out, err := r.run(t)
	if err != nil {
		t.Fatal(err)
	}
	if head := gitT(t, r.host, "rev-parse", "HEAD"); head != r.tip || r.imports != 1 || r.imported(t) != r.tip {
		t.Errorf("HEAD %s, imports %d, refs %q; want %s imported and landed", head, r.imports, r.imported(t), r.tip)
	}
	if !strings.Contains(out, "+new.txt") {
		t.Errorf("the diff was not printed:\n%s", out)
	}
	// stdout is a pipe here, so nobody read the diff at a terminal, and the window says so.
	if len(f.shown) != 1 || len(f.shown[0].Landings) != 1 || f.shown[0].Landings[0].Reviewed {
		t.Errorf("shown %+v; want one window with one commit, not marked as read", f.shown)
	}
}

// At a terminal the window says that the diff it just showed was read.
func TestImportAndLandMarksTheDiffRead(t *testing.T) {
	r := newImportLandRepo(t, "new.txt")
	t.Setenv("GIT_PAGER", "cat")
	f := &fakeConfirmer{err: errStopRun}
	useConfirmer(t, f)
	o, err := importer.ParseLand([]string{"--import", r.host})
	if err != nil {
		t.Fatal(err)
	}
	withPseudoTerminal(t)
	if err := ImportAndLand(r.c, o, nil, func(repopkg.Path) {}); !errors.Is(err, errStopRun) {
		t.Fatal(err)
	}
	if len(f.shown) != 1 || !f.shown[0].Landings[0].Reviewed {
		t.Errorf("shown %+v; want the diff marked as read", f.shown)
	}
}

// Where the flow stops: a cancelled window and a dirty host tree keep the imported ref, a blocked import writes none.
// No branch changes, and only the first opens the window.
func TestImportAndLandStops(t *testing.T) {
	cancelled := sys.RefuseNoTry("the landing was not confirmed; nothing landed")
	for _, tc := range []struct {
		name, file, want string
		dirty            bool
		windows, imports int
	}{
		{"cancelled", "new.txt", cancelled.Error(), false, 1, 1},
		{"dirty host tree", "new.txt", "uncommitted changes", true, 0, 1},
		{"blocked import", ".claude/settings.json", "agent config", false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newImportLandRepo(t, tc.file)
			if tc.dirty {
				if err := os.WriteFile(filepath.Join(r.host, "f.txt"), []byte("mine\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			f := &fakeConfirmer{err: cancelled}
			useConfirmer(t, f)
			_, err := r.run(t)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v; want %q", err, tc.want)
			}
			ref := map[int]string{0: "", 1: r.tip}[tc.imports]
			if len(f.shown) != tc.windows || r.imports != tc.imports || r.imported(t) != ref || gitT(t, r.host, "rev-parse", "HEAD") != r.head {
				t.Errorf("windows %d, imports %d, refs %q", len(f.shown), r.imports, r.imported(t))
			}
		})
	}
}

// A branch of the repo's own workspace that verify flagged stops the flow before the window, whatever its base did,
// also beside a branch that is ready.
func TestImportAndLandStopsAtAFlaggedVerify(t *testing.T) {
	for _, baseExit := range []int{0, 1} {
		r := newLandRepo(t)
		slug, err := repopkg.SlugOf(repopkg.Path{Root: r.host})
		if err != nil {
			t.Fatal(err)
		}
		agent := filepath.Join(t.TempDir(), "mine")
		gitT(t, r.host, "clone", "-q", r.host, agent)
		writeFile(t, agent, "mine.txt")
		gitT(t, agent, "add", "-A")
		gitT(t, agent, "commit", "-qm", "mine")
		gitT(t, r.host, "fetch", "-q", agent, "+HEAD:refs/agent/"+slug.String()+"/mine")
		if err := os.WriteFile(filepath.Join(r.c.ConfigDir, policy.PolicyFile), []byte(fmt.Sprintf("[repo.%q]\nverify = \"make check\"\n", r.host)), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := policy.LoadPolicy(r.c.ConfigDir)
		if err != nil {
			t.Fatal(err)
		}
		storeFlagged(t, r, slug, verificationOf(r.c, p, r.host, slug).Key(), map[string]int{r.tip: baseExit})
		f := &fakeConfirmer{err: errStopRun}
		useConfirmer(t, f)
		var lerr error
		out := stdoutOf(t, func() { lerr = Land(r.c, importer.LandOptions{RepoArg: r.host, Import: true}, nil) })
		var ref sys.Refusal
		if !errors.As(lerr, &ref) || !strings.Contains(ref.What, "verify flagged feat") || ref.Try != "emu review --branch feat "+r.host || len(f.shown) != 0 {
			t.Errorf("base exit %d: err %v, %d windows; want a refusal that names feat", baseExit, lerr, len(f.shown))
		}
		if strings.Contains(out, "+mine.txt") {
			t.Errorf("base exit %d: a diff was printed:\n%s", baseExit, out)
		}
		r.unlanded(t)
	}
}

// The question at a session's end is asked only at a terminal, with work the host lacks. A bare Enter runs nothing and
// names the command for later; a yes frees the workspace's lock before the flow, whose failure is printed.
func TestOfferLand(t *testing.T) {
	root := repopkg.Path{Root: "/r/my app"}
	work, tty := workspace.WorkState{Commits: 2}, sys.Console{TTY: true, OutTTY: true}
	for _, tc := range []struct {
		name   string
		st     workspace.WorkState
		con    sys.Console
		answer string
		want   []string // what ran, in order
		asked  bool
	}{
		{"yes", work, tty, "y\n", []string{"unlock", "land /r/my app"}, true},
		{"bare Enter", work, tty, "\n", nil, true},
		{"clean workspace", workspace.WorkState{}, tty, "y\n", nil, false},
		{"unmeasurable", workspace.WorkState{Unknown: "probe failed"}, tty, "y\n", nil, false},
		{"no terminal on stdin", work, sys.Console{OutTTY: true}, "y\n", nil, false},
		{"stdout piped", work, sys.Console{TTY: true}, "y\n", nil, false},
		{"--no-input", work, sys.Console{TTY: true, OutTTY: true, NoInput: true}, "y\n", nil, false},
	} {
		var out strings.Builder
		var ran []string
		tc.con.In, tc.con.Out = strings.NewReader(tc.answer), &out
		stderr := captureStderr(t, func() {
			offerLand(root, repopkg.WorkspaceName{}, func() { ran = append(ran, "unlock") }, tc.st, tc.con, func(repoArg string, _ repopkg.WorkspaceName) error {
				ran = append(ran, "land "+repoArg)
				return errors.New("boom")
			})
		})
		if asked := strings.Contains(out.String(), "Review and land now? [y/N]"); asked != tc.asked || !slices.Equal(ran, tc.want) {
			t.Errorf("%s: asked %v, ran %q; want %v, %q", tc.name, asked, ran, tc.asked, tc.want)
		}
		if later := strings.Contains(stderr, "emu land --import '/r/my app'"); later != (tc.asked && tc.want == nil) {
			t.Errorf("%s: stderr %q", tc.name, stderr)
		}
		if failed := strings.Contains(stderr, "error: boom"); failed != (tc.want != nil) {
			t.Errorf("%s: stderr %q", tc.name, stderr)
		}
	}
}
