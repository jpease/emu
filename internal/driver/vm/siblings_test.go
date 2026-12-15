package vm

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/siblings"
)

// The repo root is /Users/agent/work/repo: ../../acme/scripts is in the agent's home, ../../../acme/scripts in
// another account's; both are installed as root. The agent's startup files, workspace and emu's files are not
// places for one.
func TestGuestSiblingPaths(t *testing.T) {
	got, err := macLayout.siblingPaths([]string{"../../acme/scripts", "../../../org/scripts"})
	if err != nil || got[0] != "/Users/agent/acme/scripts" || got[1] != "/Users/org/scripts" {
		t.Errorf("siblingPaths = %v, %v", got, err)
	}
	for _, rel := range []string{"../x/y", "../repo", "../.emu-verify-repo", "../.context.AbC123", "../../.ssh/x", "../../Library/x", "../../work/x/y", "../../..", "../../../..", "../../../Shared/x", "../../../../etc", "../../../../usr/x", "../.."} {
		if _, err := macLayout.siblingPaths([]string{rel}); err == nil {
			t.Errorf("%s: placed in the guest without an error", rel)
		}
	}
}

// An entry one level up lands at ~/work/NAME, beside the clone; the script lets that one agent-owned parent through.
func TestGuestSiblingBesideTheRepo(t *testing.T) {
	got, err := macLayout.siblingPaths([]string{"../tools"})
	if err != nil || len(got) != 1 || got[0] != "/Users/agent/work/tools" {
		t.Errorf("siblingPaths = %v, %v", got, err)
	}
	for _, name := range siblings.WorkReserved {
		if _, err := macLayout.siblingPaths([]string{"../" + name}); err == nil {
			t.Errorf("../%s: placed in ~/work", name)
		}
	}
	file := filepath.Join(t.TempDir(), siblingsDone)
	if err := writeSiblingRecord(file, []string{"/Users/agent/work/tools", "/Users/agent/work/repo", "/Users/agent/work/a/b"}); err != nil {
		t.Fatal(err)
	}
	if rec, _ := macLayout.readSiblingRecord(file); len(rec) != 1 || rec[0] != "/Users/agent/work/tools" {
		t.Errorf("record = %v; only ~/work/NAME, not emu's own names, may be deleted", rec)
	}
	if !strings.Contains(macLayout.siblingsScript(), `"$PWD/$c" != "$agent/work"`) {
		t.Error("the script does not accept ~/work as the one agent-owned parent")
	}
}

// The script runs as root and installs read-only: the copy is root-owned with every write bit dropped, deleted and
// placed fresh, and it refuses paths outside /Users.
func TestSiblingsScriptInstallsRootOwnedReadOnly(t *testing.T) {
	for _, want := range []string{"chown -R root:wheel", "chmod -R a=rX", "cd -P", `/bin/rm -rf -- "./$leaf"`, `"$users"/?*`, "mktemp -d /private/var/emu-siblings."} {
		if !strings.Contains(macLayout.siblingsScript(), want) {
			t.Errorf("script lacks %q", want)
		}
	}
	c := macLayout.siblingsCommand([]string{"/Users/agent/acme/scripts"}, []string{"/Users/agent/old"})
	if !strings.HasPrefix(c, "'/usr/bin/sudo' '-n' '/bin/bash' '-c'") && !strings.HasPrefix(c, "/usr/bin/sudo -n /bin/bash -c") {
		t.Errorf("not run through the admin's sudo: %s", c)
	}
	for _, want := range []string{"/Users/agent/acme/scripts", "--", "/Users/agent/old"} {
		if !strings.Contains(c, want) {
			t.Errorf("command lacks %q: %s", want, c)
		}
	}
}

// A copy the agent's home holds is root-owned, which the home.tar the store keeps leaves out; nothing the siblings
// install lies in the repo.tar or in an export of the clone.
func TestSiblingsNeverInHomeOrRepoTar(t *testing.T) {
	if !strings.Contains(builtinHomeTar, "! -user root") {
		t.Errorf("home.tar keeps root-owned top-level entries: %s", builtinHomeTar)
	}
	if !strings.Contains(macLayout.repoTarCommand(), "-cf - repo") {
		t.Errorf("repo.tar holds more than the clone: %s", macLayout.repoTarCommand())
	}
}

func TestQueueSiblings(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "a", "b", "repo")
	scripts := filepath.Join(base, "org", "scripts")
	for _, d := range []string{root, scripts} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(scripts, "gate.sh"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	plan, err := siblings.Check(root, t.TempDir(), nil, []string{"../../../org/scripts"})
	if err != nil {
		t.Fatal(err)
	}
	w := wsDir(filepath.Join(base, "ws"))
	if err := w.ensure(); err != nil {
		t.Fatal(err)
	}
	if err := macLayout.queueSiblings(w, plan); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(w.pending(siblingsList)); string(b) != "/Users/org/scripts\n" {
		t.Errorf("list = %q", b)
	}
	if !w.has(w.pending(siblingsTar)) {
		t.Error("no tar queued")
	}
	// A refresh that queued nothing last time and has no record queues nothing now; one with a record queues the
	// removal alone.
	if err := macLayout.queueSiblings(w, siblings.Plan{}); err != nil || w.has(w.pending(siblingsList)) || w.has(w.pending(siblingsTar)) {
		t.Errorf("empty plan without a record queued something: %v", err)
	}
	if err := writeSiblingRecord(w.path(siblingsDone), []string{"/Users/org/scripts", "/etc/passwd", "../x"}); err != nil {
		t.Fatal(err)
	}
	if rec, _ := macLayout.readSiblingRecord(w.path(siblingsDone)); len(rec) != 1 || rec[0] != "/Users/org/scripts" {
		t.Errorf("record kept %v; a line that is not a sibling path must be dropped", rec)
	}
	if err := macLayout.queueSiblings(w, siblings.Plan{}); err != nil || !w.has(w.pending(siblingsList)) || w.has(w.pending(siblingsTar)) {
		t.Errorf("a dropped sibling with a record must queue its removal only: %v", err)
	}
}

// runSiblings runs the script body under bash against a temp tree standing in for /Users, as the current user
// (standing in for root through rootuid; chown and chmod are stubbed) with one copy "x" in the tar; it returns the
// output and error.
func runSiblings(t *testing.T, users string, rootuid int, paths, prev []string) (string, error) {
	t.Helper()
	stageRoot := t.TempDir()
	script := strings.NewReplacer(
		"users=/Users\nrootuid=0", fmt.Sprintf("users=%s\nrootuid=%d", users, rootuid),
		"/private/var/emu-siblings.", stageRoot+"/s.",
		"/usr/sbin/chown -R root:wheel", "true",
		"/bin/chmod -R a=rX", "true", // a read-only directory cannot be renamed by a non-root user
	).Replace(macLayout.siblingsScript())
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "gate.sh"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	var tarOut bytes.Buffer
	tc := exec.Command("tar", "-cf", "-", "-C", src, "--transform", "s,^\\.,0,", ".")
	if out, err := exec.Command("tar", "--version").CombinedOutput(); err == nil && !strings.Contains(string(out), "GNU") {
		tc = exec.Command("tar", "-cf", "-", "-s", ",^\\.,0,", "-C", src, ".")
	}
	tc.Stdout = &tarOut
	if err := tc.Run(); err != nil {
		t.Fatal(err)
	}
	args := append(append([]string{"-c", script, "emu"}, paths...), "--")
	args = append(args, prev...)
	cmd := exec.Command("bash", args...)
	cmd.Stdin = &tarOut
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestSiblingsScriptWalk(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	mk := func() string {
		d, _ := filepath.EvalSymlinks(t.TempDir())
		if err := os.MkdirAll(filepath.Join(d, "agent"), 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}
	uid := os.Getuid()

	t.Run("clean", func(t *testing.T) {
		u := mk()
		out, err := runSiblings(t, u, uid, []string{u + "/agent/A/B"}, nil)
		if err != nil {
			t.Fatalf("clean tree: %v\n%s", err, out)
		}
		if b, _ := os.ReadFile(filepath.Join(u, "agent/A/B/gate.sh")); string(b) != "x" {
			t.Errorf("copy not installed: %q", b)
		}
		// A second refresh replaces it, and a removal-only refresh deletes it.
		if out, err := runSiblings(t, u, uid, []string{u + "/agent/A/B"}, []string{u + "/agent/A/B"}); err != nil {
			t.Fatalf("refresh: %v\n%s", err, out)
		}
		if out, err := runSiblings(t, u, uid, nil, []string{u + "/agent/A/B"}); err != nil {
			t.Fatalf("removal: %v\n%s", err, out)
		}
		if _, err := os.Lstat(filepath.Join(u, "agent/A/B")); err == nil {
			t.Error("removal left the copy")
		}
	})

	t.Run("work parent", func(t *testing.T) {
		// ~/work is agent-owned; a copy directly in it installs, one a level deeper or a parent below it that the agent
		// owns does not.
		u := mk()
		if err := os.MkdirAll(filepath.Join(u, "agent", "work"), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := runSiblings(t, u, uid+1, []string{u + "/agent/work/tools"}, nil); err != nil {
			t.Fatalf("work/NAME: %v\n%s", err, out)
		}
		if b, _ := os.ReadFile(filepath.Join(u, "agent/work/tools/gate.sh")); string(b) != "x" {
			t.Errorf("copy not installed: %q", b)
		}
		if out, err := runSiblings(t, u, uid+1, nil, []string{u + "/agent/work/tools"}); err != nil {
			t.Fatalf("removal: %v\n%s", err, out)
		}
		if _, err := os.Lstat(filepath.Join(u, "agent/work/tools")); err == nil {
			t.Error("removal left the copy")
		}
		if out, err := runSiblings(t, u, uid+1, []string{u + "/agent/work/a/b"}, nil); err == nil {
			t.Errorf("a path two levels into ~/work installed:\n%s", out)
		}
	})

	t.Run("symlinked parent", func(t *testing.T) {
		u := mk()
		victim := t.TempDir()
		if err := os.MkdirAll(filepath.Join(victim, "B"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victim, filepath.Join(u, "agent", "A")); err != nil {
			t.Fatal(err)
		}
		out, err := runSiblings(t, u, uid, []string{u + "/agent/A/B"}, nil)
		if err == nil || !strings.Contains(out, u+"/agent/A/B") || !strings.Contains(out, "symbolic link") {
			t.Errorf("symlinked parent: err %v, out %q", err, out)
		}
		if _, err := os.Stat(filepath.Join(victim, "B")); err != nil {
			t.Error("the link's target was touched")
		}
		if out, err := runSiblings(t, u, uid, nil, []string{u + "/agent/A/B"}); err == nil {
			t.Errorf("removal through a link ran: %s", out)
		}
	})

	t.Run("agent-owned parent", func(t *testing.T) {
		u := mk()
		if err := os.MkdirAll(filepath.Join(u, "agent", "A", "B"), 0o755); err != nil {
			t.Fatal(err)
		}
		// rootuid names an owner nobody here is, so the agent-owned A is refused.
		out, err := runSiblings(t, u, uid+1, []string{u + "/agent/A/B"}, nil)
		if err == nil || !strings.Contains(out, "not owned by root") || !strings.Contains(out, u+"/agent/A/B") {
			t.Errorf("agent-owned parent: err %v, out %q", err, out)
		}
		if _, err := os.Stat(filepath.Join(u, "agent/A/B")); err != nil {
			t.Error("the agent-owned directory was deleted")
		}
	})
}
