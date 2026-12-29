package importer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// landing is d's main branch as it lands into the host's work tree.
type landing struct {
	*dirtySeed
	journal   string
	recorded  []LandJournal
	interrupt func(string) error
}

func (d *dirtySeed) landing(t *testing.T) *landing {
	t.Helper()
	d.importIt(t)
	return &landing{dirtySeed: d, journal: filepath.Join(t.TempDir(), "land", "j.json")}
}

func (l *landing) land(t *testing.T) error {
	t.Helper()
	none := func(repo.Slug) Verification { return Verification{} }
	p, err := PrepareLand([]LandTarget{{Root: l.host, Parent: l.slug, Slug: l.slug, Branch: "main", RepoArg: l.host}}, noScan, none)
	if err != nil {
		return err
	}
	p.interrupt = l.interrupt
	return Land(p, Confirmed{Commits: p.commits(), Method: workspace.ConfirmedTouchID, Target: TargetLocal}, l.journal, noCheck,
		func(j LandJournal) { l.recorded = append(l.recorded, j) })
}

// tree is what the host's work tree and index hold: the status, and each file's content.
func (l *landing) tree(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(gitT(t, l.host, "status", "--porcelain", "--untracked-files=all") + "\n" + gitT(t, l.host, "diff", "--cached"))
	for _, f := range listing(t, l.host) {
		body, _ := os.ReadFile(filepath.Join(l.host, f))
		b.WriteString("\n" + f + "\n" + string(body))
	}
	return b.String()
}

// The session's commits land while the owner's changes are still uncommitted. They stay uncommitted, staged where they
// were staged, also in a file both changed. A file whose lines both changed is committed as the session left it, on top
// of the owner's change.
func TestLandKeepsUncommittedChanges(t *testing.T) {
	for _, hostWork := range []bool{false, true} {
		d := newDirtySeed(t)
		writeContent(t, d.agent, "a.txt", ten(map[int]string{1: "owner a", 8: "agent a"}))
		writeContent(t, d.agent, "b.txt", ten(map[int]string{1: "owner b", 8: "agent b"}))
		writeContent(t, d.agent, "new.txt", "owner new\nagent\n")
		writeContent(t, d.agent, "agent.txt", "agent\n")
		d.commit(t, "agent")
		if hostWork { // the landing is then a merge commit
			gitT(t, d.host, "commit", "-q", "--allow-empty", "-m", "host work", "--only")
		}
		writeContent(t, d.host, "f.txt", "changed since\n")
		head := gitT(t, d.host, "rev-parse", "HEAD")
		l := d.landing(t)
		if err := l.land(t); err != nil {
			t.Fatal(err)
		}
		if n := len(strings.Fields(gitT(t, d.host, "rev-list", "--parents", "-n1", "HEAD"))); (n == 3) != hostWork || gitT(t, d.host, "rev-parse", "HEAD^1") != head {
			t.Errorf("host work %v: HEAD has %d parents", hostWork, n-1)
		}
		for f, want := range map[string]string{"a.txt": ten(map[int]string{8: "agent a"}), "b.txt": ten(map[int]string{8: "agent b"}), "new.txt": "owner new\nagent\n"} {
			if got := gitT(t, d.host, "show", "HEAD:"+f); got+"\n" != want {
				t.Errorf("committed %s = %q, want %q", f, got, want)
			}
		}
		for f, want := range map[string]string{"a.txt": ten(map[int]string{1: "owner a", 8: "agent a"}),
			"b.txt": ten(map[int]string{1: "owner b", 8: "agent b"}), "new.txt": "owner new\nagent\n", "agent.txt": "agent\n", "f.txt": "changed since\n"} {
			if got, err := os.ReadFile(filepath.Join(d.host, f)); err != nil || string(got) != want {
				t.Errorf("%s = %q, %v; want %q", f, got, err, want)
			}
		}
		if st := gitT(t, d.host, "status", "--porcelain"); st != "M a.txt\nM  b.txt\n M f.txt" {
			t.Errorf("status = %q; want a.txt and f.txt edited, b.txt staged", st)
		}
		if len(l.recorded) != 1 || exists(l.journal) {
			t.Errorf("recorded %d, journal left %v", len(l.recorded), exists(l.journal))
		}
	}
}

// A change made since the seed that conflicts with the landing refuses it before anything is written.
func TestLandRefusesAConflictingChange(t *testing.T) {
	d := newDirtySeed(t)
	writeContent(t, d.agent, "a.txt", ten(map[int]string{1: "agent on owner a"}))
	d.commit(t, "agent")
	l := d.landing(t)
	writeContent(t, d.host, "a.txt", ten(map[int]string{1: "owner a again"}))
	before := l.tree(t)
	if err := l.land(t); err == nil || !strings.Contains(err.Error(), "your uncommitted changes to a.txt conflict") {
		t.Errorf("err = %v", err)
	}
	if after := l.tree(t); after != before || gitT(t, d.host, "rev-parse", "HEAD") != d.head {
		t.Errorf("the refused landing changed the host:\n%s\nwas\n%s", after, before)
	}
}

// A landing killed at any point, or failing in the middle, leaves the owner's changes as they were once it is undone:
// the bytes, the permissions, the mode and what was staged.
func TestLandOverEditsUndone(t *testing.T) {
	for _, point := range []string{landStarted, "set aside", "applied", "fails"} {
		t.Run(point, func(t *testing.T) {
			d := newDirtySeed(t)
			writeContent(t, d.agent, "a.txt", ten(map[int]string{1: "owner a", 8: "agent a"}))
			writeContent(t, d.agent, "b.txt", ten(map[int]string{8: "agent b"}))
			writeContent(t, d.agent, "new.txt", "owner new\nagent\n")
			d.commit(t, "agent")
			l := d.landing(t)
			writeContent(t, d.host, "b.txt", ten(map[int]string{1: "owner b", 4: "later"})) // staged and then edited
			if err := os.Chmod(filepath.Join(d.host, "new.txt"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := l.tree(t)
			killed := errors.New("killed")
			if point == "fails" {
				// A lock on the branch lets everything up to its move happen.
				lock := filepath.Join(d.host, ".git", "refs", "heads", "main.lock")
				l.interrupt = func(at string) error {
					if at == landStarted {
						return os.WriteFile(lock, nil, 0o600)
					}
					return nil
				}
				err := l.land(t)
				if err == nil || !strings.Contains(err.Error(), "nothing landed") || exists(l.journal) {
					t.Errorf("err = %v, journal left %v", err, exists(l.journal))
				}
				_ = os.Remove(lock)
			} else {
				at := point
				if point == "set aside" {
					at = landStarted
				}
				l.interrupt = func(p string) error {
					if p == at {
						return killed
					}
					return nil
				}
				if err := l.land(t); !errors.Is(err, killed) {
					t.Fatal(err)
				}
				j, err := readJournal(l.journal)
				if err != nil || j == nil {
					t.Fatalf("journal %v, %v", j, err)
				}
				if point == "set aside" {
					if err := setAside(*j, nil); err != nil {
						t.Fatal(err)
					}
					if l.tree(t) == before {
						t.Fatal("nothing was set aside")
					}
				}
				if done, err := ResumeLand(l.journal, d.host, true, func(LandJournal) { t.Error("recorded") }); err != nil || !done {
					t.Fatalf("abort: %v, %v", done, err)
				}
			}
			if after := l.tree(t); after != before || gitT(t, d.host, "rev-parse", "HEAD") != d.head {
				t.Errorf("after the undo:\n%s\nwas\n%s", after, before)
			}
			if st, err := os.Stat(filepath.Join(d.host, "new.txt")); err != nil || st.Mode().Perm() != 0o600 {
				t.Errorf("new.txt: %v, %v", st.Mode(), err)
			}
		})
	}
}

// A dirty tree still refuses a branch of a session that was seeded from commits, and emu land --apply.
func TestLandOverEditsNeedsASeedWithThem(t *testing.T) {
	d := newDirtySeed(t)
	writeContent(t, d.agent, "agent.txt", "agent\n")
	d.commit(t, "agent")
	l := d.landing(t)
	none := func(repo.Slug) Verification { return Verification{} }
	target := LandTarget{Root: l.host, Parent: l.slug, Slug: l.slug, Branch: "main", RepoArg: l.host, Apply: true}
	if _, err := PrepareLand([]LandTarget{target}, noScan, none); err == nil || !strings.Contains(err.Error(), "needs a clean tree") {
		t.Errorf("--apply: err = %v", err)
	}
	gitT(t, d.host, "update-ref", "-d", workspace.SessionTips(d.slug)+"/main")
	if err := l.land(t); err == nil || !strings.Contains(err.Error(), "needs a clean tree") {
		t.Errorf("err = %v", err)
	}
}
