package importer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// dirtySeed is a host repo with uncommitted changes and a session's clone seeded with them.
type dirtySeed struct {
	host, agent, head, seed string
	slug                    repo.Slug
}

// ten is ten lines, with the text of each line n in edits instead of its number.
func ten(edits map[int]string) string {
	var b strings.Builder
	for n := range 10 {
		if e, ok := edits[n]; ok {
			b.WriteString(e + "\n")
		} else {
			b.WriteString("line " + string(rune('0'+n)) + "\n")
		}
	}
	return b.String()
}

// newDirtySeed commits a.txt and b.txt, ten lines each, and leaves an edit of line 1 of both, that of b.txt staged,
// and a staged new file new.txt.
func newDirtySeed(t *testing.T) *dirtySeed {
	t.Helper()
	host, _ := agentClone(t)
	for _, f := range []string{"a.txt", "b.txt"} {
		writeContent(t, host, f, ten(nil))
	}
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "files")
	writeContent(t, host, "a.txt", ten(map[int]string{1: "owner a"}))
	writeContent(t, host, "b.txt", ten(map[int]string{1: "owner b"}))
	writeContent(t, host, "new.txt", "owner new\n")
	gitT(t, host, "add", "b.txt", "new.txt")
	src, err := repo.ResolveSeedSource(context.Background(), host, nil)
	if err != nil {
		t.Fatal(err)
	}
	src, u, err := src.WithUncommitted(context.Background(), host, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := repo.MakeBundle(context.Background(), host, src, filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "clone", "-q", "-b", "main", "b", "agent")
	return &dirtySeed{host: host, agent: filepath.Join(dir, "agent"), head: gitT(t, host, "rev-parse", "HEAD"), seed: u.Commit, slug: repo.Slug{S: "s"}}
}

// commit makes a commit of the session's work tree.
func (d *dirtySeed) commit(t *testing.T, msg string) string {
	t.Helper()
	gitT(t, d.agent, "add", "-A")
	gitT(t, d.agent, "commit", "-qm", msg)
	return gitT(t, d.agent, "rev-parse", "HEAD")
}

func (d *dirtySeed) importIt(t *testing.T) string {
	t.Helper()
	bundle := exportHaves(t, d.host, d.agent)
	var out string
	var err error
	said := captureStderr(t, func() { out, err = importInto(t, d.host, bundle, Acceptance{Seed: d.seed}) })
	if err != nil {
		t.Fatalf("import: %v\n%s", err, out)
	}
	return out + said
}

// The import brings the session's commits without the temporary one: the report counts and shows the session's work
// alone, author and message stay, a second import of the same work gives the same commits, and the host then knows
// what the session has.
func TestImportLeavesTheSeedCommitOut(t *testing.T) {
	d := newDirtySeed(t)
	writeContent(t, d.agent, "a.txt", ten(map[int]string{1: "owner a", 8: "agent a"}))
	d.commit(t, "agent one")
	writeContent(t, d.agent, "agent.txt", "agent\n")
	tip := d.commit(t, "agent two")
	gitT(t, d.agent, "branch", "unused", d.seed)
	writeContent(t, d.agent, "wip.txt", "not committed\n")

	out := d.importIt(t)
	if !strings.Contains(out, "== main: 2 commits ahead of main") || strings.Contains(out, "also holds your uncommitted changes") {
		t.Errorf("report:\n%s", out)
	}
	got := "refs/agent/s/main"
	if log := gitT(t, d.host, "log", "--format=%s %an", d.head+".."+got); log != "agent two test\nagent one test" {
		t.Errorf("imported commits = %q", log)
	}
	if p := gitT(t, d.host, "rev-parse", got+"~2"); p != d.head {
		t.Errorf("the work starts at %s, want the host's %s", p, d.head)
	}
	if diff := gitT(t, d.host, "diff", "--name-only", d.head, got); diff != "a.txt\nagent.txt" {
		t.Errorf("imported changes = %q", diff)
	}
	if a := gitT(t, d.host, "show", got+":a.txt"); a+"\n" != ten(map[int]string{8: "agent a"}) {
		t.Errorf("a.txt = %q", a)
	}
	if u := gitT(t, d.host, "rev-parse", "refs/agent/s/unused"); u != d.head {
		t.Errorf("a branch at the temporary commit was imported at %s, want %s", u, d.head)
	}
	if w := gitT(t, d.host, "diff", "--name-only", got, "refs/agent/s/emu-wip-export"); w != "wip.txt" {
		t.Errorf("the uncommitted work of the session = %q", w)
	}
	if s := gitT(t, d.host, "rev-parse", workspace.SessionTips(d.slug)+"/main", workspace.SessionSeeds(d.slug)+"/main"); s != tip+"\n"+d.seed {
		t.Errorf("session tip and seed = %q", s)
	}
	first := gitT(t, d.host, "rev-parse", got)
	d.importIt(t)
	if again := gitT(t, d.host, "rev-parse", got); again != first {
		t.Errorf("a second import made %s of the same work, the first %s", again, first)
	}
	if hv := hostHaves(t, d.host); !strings.Contains(strings.Join(hv, " "), tip) {
		t.Errorf("the haves %q lack the session's tip", hv)
	}
}

// Work on the lines the owner had changed cannot be told from them. The import still succeeds: that file comes with
// both, the note names it, and the other files come without the owner's changes. A merge in the session and a commit
// that takes the owner's change back out are both followed.
func TestImportHoldsWhatCannotBeToldApart(t *testing.T) {
	d := newDirtySeed(t)
	writeContent(t, d.agent, "b.txt", ten(map[int]string{1: "agent on owner b"}))
	writeContent(t, d.agent, "new.txt", "owner new\nagent\n")
	d.commit(t, "on the same lines")
	gitT(t, d.agent, "checkout", "-qb", "side", d.seed)
	writeContent(t, d.agent, "a.txt", ten(nil))
	d.commit(t, "undo the owner's a")
	gitT(t, d.agent, "checkout", "-q", "main")
	gitT(t, d.agent, "merge", "-q", "--no-edit", "side")

	out := d.importIt(t)
	if !strings.Contains(out, "main also holds your uncommitted changes to these files; it changes the same lines\n  b.txt\n  new.txt\n") ||
		strings.Contains(out, "side also holds") {
		t.Errorf("report:\n%s", out)
	}
	got := "refs/agent/s/main"
	if b := gitT(t, d.host, "show", got+":b.txt"); b+"\n" != ten(map[int]string{1: "agent on owner b"}) {
		t.Errorf("b.txt = %q", b)
	}
	if diff := gitT(t, d.host, "diff", "--name-only", d.head, got); diff != "b.txt\nnew.txt" {
		t.Errorf("imported changes = %q", diff)
	}
	if n := gitT(t, d.host, "rev-list", "--count", d.head+".."+got); n != "3" {
		t.Errorf("%s commits, want 3", n)
	}
}

// A file and a directory that trade places at one path keep the whole version of the session.
func TestImportHoldsAFileTurnedDirectory(t *testing.T) {
	d := newDirtySeed(t)
	if err := os.Remove(filepath.Join(d.agent, "new.txt")); err != nil {
		t.Fatal(err)
	}
	writeContent(t, d.agent, "new.txt/x", "agent\n")
	d.commit(t, "a directory")
	d.importIt(t)
	if got := gitT(t, d.host, "ls-tree", "-r", "--name-only", "refs/agent/s/main"); !strings.Contains(got, "new.txt/x") {
		t.Errorf("tree = %q", got)
	}
}

// Without a recorded seed, or when the session dropped it from its history, nothing is made anew.
func TestImportWithoutASeedCommit(t *testing.T) {
	d := newDirtySeed(t)
	gitT(t, d.agent, "reset", "-q", "--hard", d.head)
	writeContent(t, d.agent, "agent.txt", "agent\n")
	tip := d.commit(t, "agent")
	d.importIt(t)
	if got := gitT(t, d.host, "rev-parse", "refs/agent/s/main"); got != tip {
		t.Errorf("imported %s, want the session's own %s", got, tip)
	}
	if refs := gitT(t, d.host, "for-each-ref", "refs/emu/"); refs != "" {
		t.Errorf("refs/emu/ = %q", refs)
	}
}
