package emu

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/importer"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// emu land --task run in a linked worktree finds the task under the main checkout and lands into the worktree's
// checked-out branch, the work tree it ran in (D-240); a name the repo has no task of is refused naming the main
// checkout.
func TestLandTaskFromALinkedWorktree(t *testing.T) {
	s := newSeriesRepo(t)
	wt := filepath.Join(filepath.Dir(s.host), filepath.Base(s.host)+"-wt")
	gitT(t, s.host, "worktree", "add", "-q", "-b", "review", wt, s.head)
	f := &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips[:1], Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}}
	useConfirmer(t, f)
	o, err := importer.ParseLand([]string{"--task", "a", "--branch", "a", wt})
	if err != nil {
		t.Fatal(err)
	}
	if err := Land(s.c, o, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(wt, "a.txt")); err != nil {
		t.Errorf("task a's file is not in the worktree: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(s.host, "a.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("task a's file landed in the main checkout: %v", err)
	}
	if lands, _ := s.landed(t); len(lands) != 1 || lands[0].Task != "a" {
		t.Errorf("land lines %+v; want one of task a", lands)
	}

	o, err = importer.ParseLand([]string{"--task", "nope", "--branch", "a", wt})
	if err != nil {
		t.Fatal(err)
	}
	if err := Land(s.c, o, nil); err == nil || !strings.Contains(err.Error(), s.host+" has no task nope") {
		t.Errorf("land of a missing task from the worktree: %v; want a refusal naming the main checkout", err)
	}
	name, _ := repopkg.ParseTaskName("b")
	if tk, err := findTask(s.c, repopkg.Path{Root: wt}, name); err != nil || tk.Slug != s.slugs["b"] {
		t.Errorf("findTask from the worktree = %+v, %v; want task b of the main checkout", tk, err)
	}
}
