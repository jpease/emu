package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// commitOnTop makes the commit the owner makes after a landing: merging, one of their own; applying, the staged
// changes the landing left.
func (f *landFixture) commitOnTop(t *testing.T, apply bool) string {
	t.Helper()
	if !apply {
		writeFile(t, f.host, "after.txt")
		gitT(t, f.host, "add", "-A")
	}
	gitT(t, f.host, "commit", "-qm", "after the landing")
	return gitT(t, f.host, "rev-parse", "HEAD")
}

// editJournal rewrites the journal a kill left, as a process running as the owner could.
func editJournal(t *testing.T, path string, edit func(*LandJournal)) {
	t.Helper()
	j, err := readJournal(path)
	if err != nil || j == nil {
		t.Fatalf("journal = %+v, %v", j, err)
	}
	edit(j)
	if err := writeJSONFile(path, j); err != nil {
		t.Fatal(err)
	}
}

// A landing the owner has built on is recorded, once, by the next emu land, and its journal goes: the kill came
// after the merge (the journal still says started) or after the journal said landed, and the owner has committed
// since. --abort never throws the later commit away, and says what to run instead.
func TestLandRerunRecordsALandingTheOwnerBuiltOn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		apply bool
		point string
	}{
		{"merge applied", false, "applied"},
		{"merge landed", false, landLanded},
		{"apply landed", true, landLanded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLandFixture(t)
			c := &config.Config{StateDir: t.TempDir()}
			note := func(j LandJournal) {
				workspace.NoteTaskLand(c, workspace.TaskAction{Root: repopkg.Path{Root: j.Root}}, j.ID, j.Branch, j.Commit, j.Mode, j.Method, j.Series)
			}
			p := f.plan(t, tc.apply)
			killAt(t, f, tc.point)
			if err := f.land(p); !errors.Is(err, errKilled) {
				t.Fatalf("err = %v, want the kill", err)
			}
			after := f.commitOnTop(t, tc.apply)

			_, err := ResumeLand(f.journal, f.host, true, func(LandJournal) { t.Error("an abort recorded a landing") })
			if err == nil || !strings.Contains(err.Error(), "nothing undone") || !strings.Contains(err.Error(), "emu land --branch feat") || !exists(f.journal) {
				t.Fatalf("abort: err = %v, journal kept %v", err, exists(f.journal))
			}

			var done bool
			out := captureStdout(t, func() { done, err = ResumeLand(f.journal, f.host, false, note) })
			if err != nil || !done || exists(f.journal) {
				t.Fatalf("rerun: done %v, err %v, journal kept %v", done, err, exists(f.journal))
			}
			if want := "had completed, and main has moved on to " + short12(after) + " since; it is now recorded"; !strings.Contains(out, want) {
				t.Errorf("output = %q, want it to say %q", out, want)
			}
			if h := gitT(t, f.host, "rev-parse", "HEAD"); h != after {
				t.Errorf("HEAD = %s, want the owner's commit %s", h, after)
			}
			if done, err := ResumeLand(f.journal, f.host, false, note); done || err != nil {
				t.Errorf("a second rerun: done %v, err %v; want nothing left to do", done, err)
			}
			es, err := workspace.ReadSessions(c, repopkg.Slug{})
			if err != nil || len(es) != 1 || es[0].Action != workspace.ActionLand || es[0].Commit != f.tip {
				t.Fatalf("record = %+v, %v; want one land line", es, err)
			}
		})
	}
}

// A journal whose landing is not on the branch cannot be put back, and a rerun says so and keeps it; --abort drops it,
// after saying what it drops, and leaves the branch and the owner's commits as they are. Then a landing can start.
func TestLandAbortDropsAJournalWhoseLandingIsNotOnTheBranch(t *testing.T) {
	for _, tc := range []struct {
		name   string
		apply  bool
		point  string
		move   func(t *testing.T, f *landFixture)
		lands  bool // a landing after the drop goes through
		reason string
	}{
		{"committed before the merge ran", false, landStarted, func(t *testing.T, f *landFixture) { f.commitOnTop(t, false) }, true, "main moved to"},
		{"reset to before the landing", false, landLanded, func(t *testing.T, f *landFixture) { gitT(t, f.host, "reset", "-q", "--hard", f.head+"~1") }, true, "main moved to"},
		{"switched to another branch", false, landLanded, func(t *testing.T, f *landFixture) { gitT(t, f.host, "checkout", "-q", "-b", "other") }, false, "no longer on main"},
		{"apply committed before it reported landed", true, "applied", func(t *testing.T, f *landFixture) { f.commitOnTop(t, true) }, false, "main moved to"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLandFixture(t)
			p := f.plan(t, tc.apply)
			killAt(t, f, tc.point)
			if err := f.land(p); !errors.Is(err, errKilled) {
				t.Fatalf("err = %v, want the kill", err)
			}
			tc.move(t, f)
			head, main := gitT(t, f.host, "rev-parse", "HEAD"), gitT(t, f.host, "rev-parse", "refs/heads/main")

			done, err := ResumeLand(f.journal, f.host, false, func(LandJournal) { t.Error("recorded a landing that is not on the branch") })
			if err == nil || !done || !strings.Contains(err.Error(), "emu land --abort") || !exists(f.journal) {
				t.Fatalf("rerun: done %v, err %v, journal kept %v; want a refusal that names --abort", done, err, exists(f.journal))
			}

			out := captureStdout(t, func() {
				done, err = ResumeLand(f.journal, f.host, true, func(LandJournal) { t.Error("an abort recorded a landing") })
			})
			if err != nil || !done || exists(f.journal) {
				t.Fatalf("abort: done %v, err %v, journal kept %v", done, err, exists(f.journal))
			}
			if !strings.Contains(out, "Dropped the journal of the interrupted landing of "+short12(f.tip)) || !strings.Contains(out, tc.reason) {
				t.Errorf("output = %q", out)
			}
			if h, m := gitT(t, f.host, "rev-parse", "HEAD"), gitT(t, f.host, "rev-parse", "refs/heads/main"); h != head || m != main {
				t.Errorf("HEAD %s and main %s, want %s and %s: dropping the journal moved a ref", h, m, head, main)
			}
			if tc.lands {
				landInterrupt = func(string) error { return nil }
				if err := f.land(f.plan(t, tc.apply)); err != nil || len(f.recorded) != 1 {
					t.Fatalf("landing after the drop: %v, recorded %d", err, len(f.recorded))
				}
			}
		})
	}
}

// A journal file that holds no landing emu can act on does not block emu land or --abort: it is removed, with a
// note. Fields that git or the file system would read as an option or a path outside the work tree count.
func TestResumeLandRemovesAJournalThatHoldsNoLanding(t *testing.T) {
	sha := strings.Repeat("a", 40)
	valid := LandJournal{Ref: "refs/heads/main", Head: sha, Commit: sha, Tree: sha, Mode: workspace.LandMerge, Step: landStarted, Paths: []string{"f.txt", "dir/sub/new.txt"}}
	with := func(edit func(*LandJournal)) LandJournal {
		j := valid
		j.Paths = append([]string(nil), valid.Paths...)
		edit(&j)
		return j
	}
	path := filepath.Join(t.TempDir(), "land", "j.json")
	if err := writeJSONFile(path, valid); err != nil {
		t.Fatal(err)
	}
	if j, err := readJournal(path); err != nil || j == nil {
		t.Fatalf("a journal as emu writes it is refused: %v", err)
	}

	cases := map[string]string{
		"zero bytes":     "",
		"blank":          " \n",
		"torn":           `{"id": "ab", "ref": "refs/he`,
		"null":           "null",
		"empty object":   "{}",
		"an array":       "[]",
		"binary garbage": "\x00\x01\x02",
	}
	for name, j := range map[string]LandJournal{
		"ref not under refs/heads": with(func(j *LandJournal) { j.Ref = "main" }),
		"ref a tag":                with(func(j *LandJournal) { j.Ref = "refs/tags/v1" }),
		"ref with no branch":       with(func(j *LandJournal) { j.Ref = "refs/heads/" }),
		"ref an option":            with(func(j *LandJournal) { j.Ref = "refs/heads/-d" }),
		"ref with dots":            with(func(j *LandJournal) { j.Ref = "refs/heads/a..b" }),
		"head an option":           with(func(j *LandJournal) { j.Head = "-d" }),
		"commit not hex":           with(func(j *LandJournal) { j.Commit = strings.Repeat("g", 40) }),
		"tree too short":           with(func(j *LandJournal) { j.Tree = sha[:39] }),
		"result an option":         with(func(j *LandJournal) { j.Result = "--stdin" }),
		"path above the tree":      with(func(j *LandJournal) { j.Paths = append(j.Paths, "../victim") }),
		"path through the parent":  with(func(j *LandJournal) { j.Paths = append(j.Paths, "dir/../../victim") }),
		"absolute path":            with(func(j *LandJournal) { j.Paths = append(j.Paths, "/etc/hosts") }),
		"empty path":               with(func(j *LandJournal) { j.Paths = append(j.Paths, "") }),
		"the tree itself":          with(func(j *LandJournal) { j.Paths = append(j.Paths, ".") }),
	} {
		b, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		cases[name] = string(b)
	}
	for name, content := range cases {
		for _, abort := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s abort=%v", name, abort), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "land", "j.json")
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
				var done bool
				var err error
				out := captureStdout(t, func() {
					done, err = ResumeLand(path, t.TempDir(), abort, func(LandJournal) { t.Error("recorded a landing") })
				})
				if err != nil || done != abort || exists(path) {
					t.Fatalf("abort %v: done %v, err %v, file kept %v", abort, done, err, exists(path))
				}
				if !strings.Contains(out, "Removed the landing journal "+path) {
					t.Errorf("output = %q", out)
				}
			})
		}
	}
}

// An empty journal, as a power loss leaves one, does not stop the next landing.
func TestLandGoesAheadAfterAnEmptyJournal(t *testing.T) {
	f := newLandFixture(t)
	if err := os.MkdirAll(filepath.Dir(f.journal), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.journal, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if done, err := ResumeLand(f.journal, f.host, false, func(LandJournal) { t.Error("recorded a landing") }); err != nil || done {
		t.Fatalf("resume: done %v, err %v; want the landing to go ahead", done, err)
	}
	if err := f.land(f.plan(t, false)); err != nil || len(f.recorded) != 1 || exists(f.journal) {
		t.Fatalf("landing: %v, recorded %d, journal kept %v", err, len(f.recorded), exists(f.journal))
	}
}

// A journal read back from disk steers nothing outside the landing: one whose path leaves the work tree removes no
// file there, and one whose head is a git option moves no ref.
func TestResumeLandDoesNotActOnAForgedJournal(t *testing.T) {
	t.Run("path outside the work tree", func(t *testing.T) {
		f := newLandFixture(t)
		killAt(t, f, landStarted)
		if err := f.land(f.plan(t, false)); !errors.Is(err, errKilled) {
			t.Fatalf("err = %v, want the kill", err)
		}
		victim := filepath.Join(f.host, "..", "victim.txt")
		if err := os.WriteFile(victim, []byte("keep\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		editJournal(t, f.journal, func(j *LandJournal) { j.Paths = append(j.Paths, "../victim.txt") })
		captureStdout(t, func() {
			if done, err := ResumeLand(f.journal, f.host, true, func(LandJournal) {}); err != nil || !done {
				t.Errorf("abort = %v, %v", done, err)
			}
		})
		if _, err := os.Stat(victim); err != nil {
			t.Errorf("a file outside the work tree was removed: %v", err)
		}
	})
	t.Run("head an option", func(t *testing.T) {
		f := newLandFixture(t)
		killAt(t, f, landStarted)
		if err := f.land(f.plan(t, false)); !errors.Is(err, errKilled) {
			t.Fatalf("err = %v, want the kill", err)
		}
		editJournal(t, f.journal, func(j *LandJournal) { j.Head, j.Commit = "-d", f.head })
		captureStdout(t, func() {
			if done, err := ResumeLand(f.journal, f.host, true, func(LandJournal) {}); err != nil || !done {
				t.Errorf("abort = %v, %v", done, err)
			}
		})
		if m := gitT(t, f.host, "rev-parse", "refs/heads/main"); m != f.head {
			t.Errorf("main = %s, want %s", m, f.head)
		}
	})
}

// A landing in progress keeps blocking: a new landing refuses while the journal a kill left exists, and leaves the
// journal and the host as the kill left them. A rerun puts back a merge killed partway, and the host is as before.
func TestLandInProgressJournalStillBlocksAndResumes(t *testing.T) {
	t.Run("blocks a new landing", func(t *testing.T) {
		f := newLandFixture(t)
		p := f.plan(t, false)
		killAt(t, f, landStarted)
		if err := f.land(p); !errors.Is(err, errKilled) {
			t.Fatalf("err = %v, want the kill", err)
		}
		before, err := os.ReadFile(f.journal)
		if err != nil {
			t.Fatal(err)
		}
		landInterrupt = func(string) error { return nil }
		if err := f.land(p); err == nil || !strings.Contains(err.Error(), "interrupted landing") || !strings.Contains(err.Error(), "emu land --abort") {
			t.Fatalf("err = %v, want a refusal that names --abort", err)
		}
		if after, err := os.ReadFile(f.journal); err != nil || string(after) != string(before) {
			t.Errorf("the journal changed: %v", err)
		}
		if h := gitT(t, f.host, "rev-parse", "HEAD"); h != f.head || len(f.recorded) != 0 {
			t.Errorf("HEAD %s, recorded %d", h, len(f.recorded))
		}
	})
	t.Run("rerun undoes a merge killed partway", func(t *testing.T) {
		f := newLandFixture(t)
		killAt(t, f, "mid-merge")
		if err := f.land(f.plan(t, false)); !errors.Is(err, errKilled) {
			t.Fatalf("err = %v, want the kill", err)
		}
		if done, err := ResumeLand(f.journal, f.host, false, func(LandJournal) { t.Error("recorded an incomplete landing") }); err != nil || done {
			t.Fatalf("rerun: done %v, err %v; want it undone and the new landing to go ahead", done, err)
		}
		f.untouched(t)
	})
}

// An operation of the owner's own in progress while a journal is left is not the landing's to undo: a rerun refuses
// and changes nothing, and --abort drops the journal and leaves the operation and what is staged as they are.
func TestLandLeavesTheOwnersOperationAlone(t *testing.T) {
	// topic commits text to f.txt on a branch off main's parent, which conflicts with a change of f.txt on main.
	topic := func(t *testing.T, f *landFixture, text string) {
		t.Helper()
		gitT(t, f.host, "switch", "-q", "-c", "topic", "HEAD~1")
		writeContent(t, f.host, "f.txt", text)
		gitT(t, f.host, "commit", "-qam", "topic")
		gitT(t, f.host, "switch", "-q", "main")
	}
	// stops runs a git command that must stop on a conflict.
	stops := func(t *testing.T, f *landFixture, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", f.host}, args...)...).CombinedOutput(); err == nil {
			t.Fatalf("git %q did not conflict: %s", args, out)
		}
	}
	for _, tc := range []struct {
		name  string
		apply bool
		head  string // the file that marks the operation
		start func(t *testing.T, f *landFixture)
	}{
		{"merge with a staged resolution", false, "MERGE_HEAD", func(t *testing.T, f *landFixture) {
			topic(t, f, "topic\n")
			writeContent(t, f.host, "f.txt", "main\n")
			gitT(t, f.host, "commit", "-qam", "main")
			// The journal must hold the branch as it is now, so that the operation alone tells it apart.
			editJournal(t, f.journal, func(j *LandJournal) { j.Head = gitT(t, f.host, "rev-parse", "HEAD") })
			stops(t, f, "merge", "-q", "topic")
			writeContent(t, f.host, "f.txt", "resolved\n")
			gitT(t, f.host, "add", "f.txt")
		}},
		{"cherry-pick on a conflict", false, "CHERRY_PICK_HEAD", func(t *testing.T, f *landFixture) {
			topic(t, f, "topic\n")
			writeContent(t, f.host, "f.txt", "main\n")
			gitT(t, f.host, "commit", "-qam", "main")
			editJournal(t, f.journal, func(j *LandJournal) { j.Head = gitT(t, f.host, "rev-parse", "HEAD") })
			stops(t, f, "cherry-pick", "topic")
		}},
		{"revert on a conflict", false, "REVERT_HEAD", func(t *testing.T, f *landFixture) {
			writeContent(t, f.host, "f.txt", "one\n")
			gitT(t, f.host, "commit", "-qam", "one")
			writeContent(t, f.host, "f.txt", "two\n")
			gitT(t, f.host, "commit", "-qam", "two")
			editJournal(t, f.journal, func(j *LandJournal) { j.Head = gitT(t, f.host, "rev-parse", "HEAD") })
			stops(t, f, "revert", "--no-edit", "HEAD~1")
		}},
		{"merge during an apply landing", true, "MERGE_HEAD", func(t *testing.T, f *landFixture) {
			gitT(t, f.host, "merge", "-q", "--no-commit", "--no-ff", f.tip)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLandFixture(t)
			killAt(t, f, landStarted)
			if err := f.land(f.plan(t, tc.apply)); !errors.Is(err, errKilled) {
				t.Fatalf("err = %v, want the kill", err)
			}
			tc.start(t, f)
			state := func() string {
				t.Helper()
				op, err := os.ReadFile(filepath.Join(f.host, ".git", tc.head))
				if err != nil {
					t.Fatalf("the owner's operation is gone: %v", err)
				}
				return string(op) + gitT(t, f.host, "status", "--porcelain") + "\n" + gitT(t, f.host, "ls-files", "-s")
			}
			before := state()
			journal, err := os.ReadFile(f.journal)
			if err != nil {
				t.Fatal(err)
			}

			done, err := ResumeLand(f.journal, f.host, false, func(LandJournal) { t.Error("recorded") })
			var r sys.Refusal
			if !done || !errors.As(err, &r) || !strings.Contains(r.Try, "emu land --abort") || !strings.Contains(r.What, tc.head) {
				t.Fatalf("rerun: done %v, err %v; want a refusal that names --abort", done, err)
			}
			if kept, err := os.ReadFile(f.journal); err != nil || string(kept) != string(journal) || state() != before {
				t.Errorf("the rerun changed the journal (%v) or the host:\n%s\nwant\n%s", err, state(), before)
			}

			captureStdout(t, func() { done, err = ResumeLand(f.journal, f.host, true, func(LandJournal) { t.Error("recorded") }) })
			if err != nil || !done || exists(f.journal) {
				t.Fatalf("abort: done %v, err %v, journal kept %v", done, err, exists(f.journal))
			}
			if got := state(); got != before {
				t.Errorf("the abort changed the host:\n%s\nwant\n%s", got, before)
			}
		})
	}
}
