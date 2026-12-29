package importer

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
)

// hostFilters makes the owner's global git config define a smudge filter and a long-running process filter that each
// leave a mark in the returned directory when git runs them; the smudge one upper-cases what it writes.
func hostFilters(t *testing.T) (marks string) {
	t.Helper()
	marks = t.TempDir()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	body := "[filter \"demo\"]\n\tsmudge = touch '" + marks + "/smudge'; tr a-z A-Z\n" +
		"[filter \"proc\"]\n\tprocess = touch '" + marks + "/process'; false\n"
	if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	return marks
}

func noMarks(t *testing.T, marks string) {
	t.Helper()
	if es, _ := os.ReadDir(marks); len(es) > 0 {
		t.Errorf("a host driver ran: %v", es)
	}
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A landing whose .gitattributes selects filters the owner's git config defines writes each file as its blob, merging
// or applying, and runs none of them; the confirmation lists .gitattributes and .lfsconfig with hooks and agent
// config.
func TestLandRunsNoHostFilter(t *testing.T) {
	for _, mode := range []string{"merge", "apply"} {
		t.Run(mode, func(t *testing.T) {
			f := newLandFixture(t)
			if err := os.WriteFile(filepath.Join(f.agent, ".gitattributes"), []byte("*.txt filter=demo\n*.p filter=proc\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			writeFile(t, f.agent, ".lfsconfig")
			writeFile(t, f.agent, "y.p")
			f.tip = f.commit(t, "x.txt")
			marks := hostFilters(t)
			p := f.plan(t, mode == "apply")
			hooks := p.Confirmation.Landings[0].Untrusted.Lists[0]
			for _, want := range []string{".gitattributes  (git checkout config)", ".lfsconfig  (git checkout config)"} {
				if hooks.ID != ListHooksAndAgentConfig || !slices.Contains(hooks.Entries, want) {
					t.Errorf("%s = %q, want %q in it", hooks.ID, hooks.Entries, want)
				}
			}
			if err := f.land(p); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"x.txt", "y.p", "dir/sub/new.txt"} {
				if got := readFile(t, f.host, name); got != name+"\n" {
					t.Errorf("%s = %q, want its blob %q", name, got, name+"\n")
				}
			}
			noMarks(t, marks)
		})
	}
}

// A merge driver the owner's git config defines and the host's .gitattributes selects does not run: the path it would
// merge is a conflict, and nothing lands.
func TestLandRunsNoHostMergeDriver(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	marks := t.TempDir()
	gitT(t, f.host, "config", "merge.drv.driver", "touch '"+marks+"/merge'; cp %B %A")
	if err := os.WriteFile(filepath.Join(f.host, ".gitattributes"), []byte("f.txt merge=drv\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.host, "f.txt"), []byte("changed by the host\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, f.host, "add", "-A")
	gitT(t, f.host, "commit", "-qm", "host merge driver")
	_, err := PrepareLand([]LandTarget{f.target(false)}, noScan, f.verification)
	if err == nil || !strings.Contains(err.Error(), "conflicts with the checked-out branch") || !strings.Contains(err.Error(), "f.txt") {
		t.Errorf("err = %v, want a conflict in f.txt", err)
	}
	noMarks(t, marks)
}

// The merge emu import and emu review print for the owner turns off the same filters and merge drivers: run as
// printed, it writes the branch's files as their blobs.
func TestPrintedMergeRunsNoHostFilter(t *testing.T) {
	f := newStateFixture(t)
	if err := os.WriteFile(filepath.Join(f.agent, ".gitattributes"), []byte("*.txt filter=demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tip := f.commit(t, "x.txt")
	marks := hostFilters(t)
	gitT(t, f.host, "config", "merge.drv.driver", "touch '"+marks+"/merge'; cp %B %A")
	drivers, err := repo.DriversOff(f.host)
	if err != nil {
		t.Fatal(err)
	}
	merge := mergeCommand(f.host, tip, drivers)
	if !strings.Contains(merge, " -c filter.demo.smudge= ") || !strings.Contains(merge, " -c merge.drv.driver=false ") {
		t.Errorf("merge = %s", merge)
	}
	if out, err := exec.Command("sh", "-c", merge).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", merge, err, out)
	}
	if got := readFile(t, f.host, "x.txt"); got != "x.txt\n" {
		t.Errorf("x.txt = %q, want its blob", got)
	}
	noMarks(t, marks)
}

// A driver name git -c cannot carry is refused rather than left on.
func TestHostDriversRefusesAnUnnamableDriver(t *testing.T) {
	t.Parallel()
	host, _ := agentClone(t)
	gitT(t, host, "config", "filter.a=b.smudge", "tr a-z A-Z")
	if _, err := repo.DriversOff(host); err == nil || !strings.Contains(err.Error(), "cannot turn off") {
		t.Errorf("err = %v", err)
	}
}

// The check after a landing catches a landed file that is not its blob, and takes back git's own conversions (end of
// line, ident) so a repo using them still lands; a path git would have to quote is checked too.
func TestCheckLandedFiles(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	files := map[string]string{".gitattributes": "*.bat text eol=crlf\n*.id ident\n", "w.bat": "a\nb\n", "v.id": "$Id$\n", "q\"é.txt": "q\n"}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(f.agent, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.tip = f.commit(t, "x.txt")
	p := f.plan(t, true)
	if err := f.land(p); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, f.host, "w.bat"); got != "a\r\nb\r\n" {
		t.Fatalf("w.bat = %q: the end-of-line conversion did not happen, so the test proves nothing", got)
	}
	j := LandJournal{Root: f.host, Tree: p.Steps[0].Tree, Paths: p.Steps[0].Paths}
	if err := checkLandedFiles(j, nil); err != nil {
		t.Errorf("as landed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(f.host, "q\"é.txt"), []byte("Q\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkLandedFiles(j, nil); err == nil || !strings.Contains(err.Error(), "q\"é.txt") {
		t.Errorf("rewritten file: err = %v", err)
	}
	if err := os.Remove(filepath.Join(f.host, "x.txt")); err != nil {
		t.Fatal(err)
	}
	if err := checkLandedFiles(j, nil); err == nil {
		t.Error("a missing file that is not marked skip-worktree passed")
	}
}

// crlfSettings are the ways git's hashing converts a CRLF file that git add leaves as it is.
var crlfSettings = map[string]func(t *testing.T, f *landFixture){
	"core.autocrlf=input": func(t *testing.T, f *landFixture) { gitT(t, f.host, "config", "core.autocrlf", "input") },
	"text=auto": func(t *testing.T, f *landFixture) {
		writeContent(t, f.host, ".gitattributes", "* text=auto\n")
		gitT(t, f.host, "add", ".gitattributes")
		gitT(t, f.host, "commit", "-qm", "attributes")
		f.head = gitT(t, f.host, "rev-parse", "HEAD")
	},
}

// newCRLFFixture is a landFixture whose commit also adds run.bat, stored with CRLF.
func newCRLFFixture(t *testing.T, setting func(t *testing.T, f *landFixture)) *landFixture {
	t.Helper()
	f := newLandFixture(t)
	setting(t, f)
	writeContent(t, f.agent, "run.bat", "a\r\nb\r\n")
	f.tip = f.commit(t, "x.txt")
	if size := gitT(t, f.agent, "cat-file", "-s", "HEAD:run.bat"); size != "6" {
		t.Fatalf("run.bat is stored in %s bytes: not with CRLF, so the test proves nothing", size)
	}
	return f
}

// A file stored with CRLF is its blob byte for byte, so it lands whatever git's line-ending settings; rewritten to
// content that is neither the blob nor converts to it, it fails the check.
func TestLandCRLFFile(t *testing.T) {
	t.Parallel()
	for name, setting := range crlfSettings {
		t.Run(name, func(t *testing.T) {
			landModes(t, func(t *testing.T, apply bool) {
				f := newCRLFFixture(t, setting)
				p := f.plan(t, apply)
				if err := f.land(p); err != nil {
					t.Fatal(err)
				}
				if got := readFile(t, f.host, "run.bat"); got != "a\r\nb\r\n" || exists(f.journal) {
					t.Errorf("run.bat = %q, journal left %v", got, exists(f.journal))
				}
				writeContent(t, f.host, "run.bat", "a\nc\n")
				j := LandJournal{Root: f.host, Tree: p.Steps[0].Tree, Paths: p.Steps[0].Paths}
				if err := checkLandedFiles(j, nil); err == nil || !strings.Contains(err.Error(), "run.bat") {
					t.Errorf("rewritten: err = %v", err)
				}
			})
		})
	}
}

// The rerun's check takes a CRLF file as landed too.
func TestLandCRLFFileRerun(t *testing.T) {
	t.Parallel()
	for name, setting := range crlfSettings {
		t.Run(name, func(t *testing.T) {
			landModes(t, func(t *testing.T, apply bool) {
				f := newCRLFFixture(t, setting)
				p := f.plan(t, apply)
				killAt(t, f, landLanded)
				if err := f.land(p); !errors.Is(err, errKilled) {
					t.Fatalf("err = %v", err)
				}
				var rec []LandJournal
				done, err := ResumeLand(f.journal, f.host, false, func(j LandJournal) { rec = append(rec, j) })
				if err != nil || !done || len(rec) != 1 || readFile(t, f.host, "run.bat") != "a\r\nb\r\n" {
					t.Errorf("rerun: %v, %v, record %+v", done, err, rec)
				}
			})
		})
	}
}
