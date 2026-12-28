package vm

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// openTask makes a task of the rig's repo and points the rig at its workspace.
func (r *rig) openTask(name string) {
	r.t.Helper()
	n, err := repo.ParseTaskName(name)
	if err != nil {
		r.t.Fatal(err)
	}
	tk, _, err := workspace.OpenTask(r.c, repo.Path{Root: r.root}, n, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	r.slug = tk.Slug
}

// A HOME or clone that cannot be checked names the commands for its own workspace, a task's here.
func TestUncheckedHintsNameTheTasksWorkspace(t *testing.T) {
	r := newRig(t)
	r.openTask("fix-login")
	w := r.d.ws(r.slug)
	for _, f := range []string{homeTar, repoTar} {
		writeFile(t, w.path(f), strings.Repeat("not a tar", 100))
	}
	out := captureStderr(t, func() { r.d.noteChanges(w, r.slug) })
	for _, try := range []string{"  try: emu clean --home " + r.slug.String() + "\n", "  try: emu rm " + r.slug.String() + "\n"} {
		if !strings.Contains(out, try) {
			t.Errorf("no %q in:\n%s", try, out)
		}
	}
}

// The recovery hints for a task's workspace name the task: without it each command acts on the repo's own workspace.
// emu run takes no task, so the discard is emu rm of the task's workspace.
func TestRecoveryHintsNameTheTask(t *testing.T) {
	r := newRig(t)
	r.openTask("fix-login")
	r.seed()
	r.leftoverClone(999)
	r.guestSeeded = true
	ok := r.d.fx.r
	r.d.fx.r = runnerFunc(func(ctx context.Context, name string, args []string, c cmdIO) error {
		if name == sshPath && args[len(args)-1] == macLayout.catCommand() {
			return exitCode(1)
		}
		return ok.run(ctx, name, args, c)
	})
	const imp = "emu import --task fix-login"
	discard := "emu rm --force " + r.slug.String()

	job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
	_, runErr := r.runSession(r.opts())
	for what, err := range map[string]error{"import": r.d.Export(context.Background(), r.idle(), job), "run": runErr} {
		if err == nil || !strings.Contains(err.Error(), imp) || !strings.Contains(err.Error(), discard) ||
			strings.Contains(err.Error(), "emu run --fresh") {
			t.Errorf("%s: %v; want %q and %q", what, err, imp, discard)
		}
	}
	var ref sys.Refusal
	if _, _, err := r.d.readOutbox(r.slug); !errors.As(err, &ref) || ref.Try != imp {
		t.Errorf("outbox: %v; want try %q", err, imp)
	}
	if got := (&exporter{s: &session{d: r.d, p: sessionPlan{slug: r.slug}}}).importTry(); !strings.Contains(got, imp) {
		t.Errorf("importTry = %q; want %q", got, imp)
	}
	r.d.plat = &linux
	old := sessionPlan{slug: r.slug, vmDir: r.vmDir}
	if err := r.d.recoverClone(context.Background(), old, t.TempDir()); err == nil || !strings.Contains(err.Error(), imp+" with the emu") {
		t.Errorf("clone from before vsock: %v; want %q", err, imp)
	}
}
