package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// homeRoute is a container backend with no session running, for homeReader fakes.
type homeRoute struct{ fakeRoute }

func (*homeRoute) Live(context.Context, repo.Slug) ([]string, error) { return nil, nil }

// outboxTar is the archive a helper prints for an outbox holding the named drafts.
func outboxTar(t *testing.T, drafts map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for name, body := range drafts {
		if err := tw.WriteHeader(&tar.Header{Name: "./" + name, Mode: 0o600, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// taskOutbox is a repo with no session of its own and one task, rm-archive, whose HOME holds the draft rm-archive.md;
// the repo files to acme/tracker and allows --yes.
type taskOutbox struct {
	c      *config.Config
	root   string
	name   repo.TaskName
	task   workspace.Task
	parent repo.Slug
	h      homeReader
}

func newTaskOutbox(t *testing.T) taskOutbox {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "app")
	for _, args := range [][]string{{"init", "-q", "-b", "main", root}, {"-C", root, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "one"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	c := &config.Config{StateDir: filepath.Join(base, "state"), TmpDir: filepath.Join(base, "tmp"), ConfigDir: filepath.Join(base, "config")}
	for _, d := range []string{c.StateDir, c.TmpDir, c.ConfigDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	pol := fmt.Sprintf("[repo.%q]\nissues_repo = \"acme/tracker\"\nunattended_overrides = [\"outbox\"]\n", root)
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(pol), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := repo.ParseTaskName("rm-archive")
	if err != nil {
		t.Fatal(err)
	}
	tk, _, err := workspace.OpenTask(c, repo.Path{Root: root}, name, nil)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := repo.SlugOf(repo.Path{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	draft := "---\ntitle: Remove the archive\n---\n## Description\nbody\n"
	h := homeReader{
		routes: func(context.Context, repo.Path, repo.Slug) ([]driver.Driver, error) {
			return []driver.Driver{&homeRoute{fakeRoute{kind: workspace.KindContainer}}}, nil
		},
		read: func(_ context.Context, _ driver.Driver, slug repo.Slug) ([]byte, int, error) {
			if slug != tk.Slug {
				return nil, 0, sys.Errorf("no container HOME emu-home-%s: no container session has run for this workspace", slug)
			}
			return outboxTar(t, map[string]string{"rm-archive.md": draft}), 0, nil
		},
	}
	return taskOutbox{c: c, root: root, name: name, task: tk, parent: parent, h: h}
}

// A task's drafts are read from the task's own HOME, also when the repo never ran an interactive session (its own
// HOME does not exist): they are listed, shown and filed with the repo's issues_repo, and every command the outbox
// names carries --task NAME. What was sent goes to the task workspace's record, never the repo's (D-310).
func TestOutboxOfATaskWhoseRepoNeverRanASession(t *testing.T) {
	f := newTaskOutbox(t)
	c, root, name, tk, parent, h := f.c, f.root, f.name, f.task, f.parent, f.h
	if _, err := h.load(c, root, repo.WorkspaceName{}, nil); err == nil || !strings.Contains(err.Error(), "no container HOME emu-home-"+parent.String()) {
		t.Fatalf("the repo's own outbox: %v; want its missing HOME", err)
	}
	other, _ := repo.ParseTaskName("other")
	if _, err := h.load(c, root, repo.WorkspaceName{}, &other); err == nil || !strings.Contains(err.Error(), "has no task other") {
		t.Errorf("an unknown task: %v", err)
	}

	obs, err := h.load(c, root, repo.WorkspaceName{}, &name)
	if err != nil {
		t.Fatal(err)
	}
	if len(obs) != 1 {
		t.Fatalf("%d outboxes; want the task's one", len(obs))
	}
	ob := obs[0]
	ob.gh, ob.scan = &recordingGH{}, func(string) ghctx.ScanResult { return ghctx.ScanResult{} }
	var out bytes.Buffer
	ob.list(&out)
	if !strings.Contains(out.String(), "# outbox of task rm-archive of "+root+" (") || !strings.Contains(out.String(), "ready    rm-archive.md") ||
		!strings.Contains(out.String(), "issues_repo acme/tracker") {
		t.Errorf("list:\n%s", out.String())
	}
	out.Reset()
	if err := showOutboxes(&out, []outbox{ob.assess(context.Background())}, "rm-archive.md"); err != nil || !strings.Contains(out.String(), "title:  Remove the archive") {
		t.Errorf("show: %v\n%s", err, out.String())
	}
	doc := ob.doc()
	if doc.Task != "rm-archive" || len(doc.AllowedActions) != 1 || doc.AllowedActions[0].Command != "emu outbox --file --task rm-archive "+root {
		t.Errorf("--json: task %q, actions %+v", doc.Task, doc.AllowedActions)
	}

	// Without a terminal --file asks nothing, and names the task's draft to read.
	var r sys.Refusal
	if err := ob.file(false, reviewedSet{}, quietConsole()); !errors.As(err, &r) || r.Try != "emu outbox --show rm-archive.md --task rm-archive "+root {
		t.Errorf("--file without a terminal: %v; want a refusal naming the task's --show", err)
	}

	// --yes with the reviewed checksum files it, under the repo's unattended_overrides, into the task's record.
	gh := &recordingGH{}
	ob.gh = gh
	d := ob.drafts[0]
	if err := ob.file(true, reviewedSet{sums: map[string]string{d.File: d.Sum}}, quietConsole()); err != nil || len(gh.created) != 1 {
		t.Fatalf("--file --yes: %v, %d created; want the draft sent", err, len(gh.created))
	}
	if filed, err := ghctx.LoadFiled(workspace.OutboxRecordPath(c, tk.Slug)); err != nil || filed[d.Sum] == "" {
		t.Errorf("the task's record = %v, %v; want the draft filed", filed, err)
	}
	if _, err := os.Stat(workspace.OutboxRecordPath(c, parent)); !os.IsNotExist(err) {
		t.Errorf("the repo's own record was written: %v", err)
	}
	again, err := h.load(c, root, repo.WorkspaceName{}, &name)
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	again[0].list(&out)
	if !strings.Contains(out.String(), "filed    rm-archive.md") {
		t.Errorf("after filing:\n%s", out.String())
	}
}

func TestParseOutboxTask(t *testing.T) {
	cmd, err := ParseCommand([]string{"outbox", "--task", "fix-login", "--show", "a.md", "/r"})
	o, ok := cmd.(outboxCommand)
	if err != nil || !ok || o.task == nil || o.task.String() != "fix-login" || o.show != "a.md" || o.repo != "/r" {
		t.Errorf("= %#v, %v", cmd, err)
	}
	for _, args := range [][]string{
		{"outbox", "--task"},
		{"outbox", "--task", "Bad_Name"},
		{"outbox", "--task", "a", "--task", "b"},
	} {
		var ue sys.UsageError
		if _, err := ParseCommand(args); !errors.As(err, &ue) {
			t.Errorf("%q: %v, want a usage error", args, err)
		}
	}
}
