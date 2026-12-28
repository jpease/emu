package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// A quarantined repo's drafts came from the suspect session: --file refuses, with or without --yes and at a terminal,
// naming emu log; listing still works.
func TestOutboxFileRefusedWhileQuarantined(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "one"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	root, err := repo.ResolveRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	slug, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	c := &config.Config{StateDir: t.TempDir()}
	if err := workspace.RefuseQuarantined(c, slug); err != nil {
		t.Fatalf("not yet quarantined: %v", err)
	}
	if _, err := workspace.SetQuarantine(c, slug, root); err != nil {
		t.Fatal(err)
	}
	ob := outbox{root: root, target: ghctx.Repo{Owner: "acme", Name: "tracker"}, quarantined: workspace.RefuseQuarantined(c, slug),
		drafts: []ghctx.Draft{{File: "a.md", Op: ghctx.Create, Title: "t", Body: "b", Sum: "1"}}}
	tty := sys.Console{In: strings.NewReader("y\n"), Out: io.Discard, TTY: true, OutTTY: true}
	for name, err := range map[string]error{
		"--file":       ob.file(false, reviewedSet{}, tty),
		"--file --yes": ob.file(true, someReviewed, tty),
	} {
		var r sys.Refusal
		if !errors.As(err, &r) || r.Try != "emu log "+sys.ShellQuote(root.String()) || !strings.Contains(r.What, "quarantined") {
			t.Errorf("%s: %v, want the quarantine refusal naming emu log", name, err)
		}
	}
	var b bytes.Buffer
	ob.list(&b)
	if !strings.Contains(b.String(), "a.md") {
		t.Errorf("listing while quarantined = %q", b.String())
	}
}

// Quarantining the repo covers its tasks (D-240): --file --yes with the reviewed checksum of a task's draft is refused
// while the repo or the task's own workspace is quarantined, naming emu log, and sends and records nothing (D-340).
func TestOutboxTaskFileRefusedWhileQuarantined(t *testing.T) {
	for _, which := range []string{"repo", "task"} {
		t.Run(which, func(t *testing.T) {
			f := newTaskOutbox(t)
			marked := f.parent
			if which == "task" {
				marked = f.task.Slug
			}
			if _, err := workspace.SetQuarantine(f.c, marked, repo.Path{Root: f.root}); err != nil {
				t.Fatal(err)
			}
			obs, err := f.h.load(f.c, f.root, repo.WorkspaceName{}, &f.name)
			if err != nil || len(obs) != 1 {
				t.Fatalf("load: %d outboxes, %v", len(obs), err)
			}
			ob := obs[0]
			gh := &recordingGH{}
			ob.gh, ob.scan = gh, func(string) ghctx.ScanResult { return ghctx.ScanResult{} }
			d := ob.drafts[0]
			var r sys.Refusal
			err = ob.file(true, reviewedSet{sums: map[string]string{d.File: d.Sum}}, quietConsole())
			if !errors.As(err, &r) || r.Try != "emu log "+sys.ShellQuote(f.root) || !strings.Contains(r.What, "workspace "+marked.String()+" is quarantined") {
				t.Errorf("--file --yes: %v; want the quarantine refusal of %s naming emu log", err, marked)
			}
			if len(gh.created) != 0 {
				t.Errorf("%d issues created while quarantined", len(gh.created))
			}
			for _, s := range []repo.Slug{f.task.Slug, f.parent} {
				if _, err := os.Stat(workspace.OutboxRecordPath(f.c, s)); !os.IsNotExist(err) {
					t.Errorf("record of %s written: %v", s, err)
				}
			}
			var b bytes.Buffer
			ob.list(&b)
			if !strings.Contains(b.String(), "rm-archive.md") {
				t.Errorf("listing while quarantined = %q", b.String())
			}
			if a := ob.doc().AllowedActions; len(a) != 0 {
				t.Errorf("--json allowed_actions while quarantined = %+v", a)
			}
		})
	}
}
