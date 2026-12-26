//go:build vm

package vm

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// TestVMProofUIAutomation is #390's proof: vm/host/proof/ui-automation, an app with a UI test that clicks its button,
// passes in a session of a golden whose base was made with --ui-automation on. EMU_VM_PROOF_UI_AUTOMATION asks for it,
// as the number of seconds the session waits without input before the UI test (0 for none); asked for, it fails without
// a golden. The golden needs xcodegen (vm_tools).
func TestVMProofUIAutomation(t *testing.T) {
	idle := os.Getenv("EMU_VM_PROOF_UI_AUTOMATION")
	if idle == "" {
		t.Skip("set EMU_VM_PROOF_UI_AUTOMATION to the seconds to wait before the UI test, 0 for none")
	}
	_, p := enterTestInstance(t)
	if gs, err := (images{dir: p.VMDir}).goldens(); err != nil || newest(gs) == "" {
		t.Fatalf("no macOS golden in vm_dir %q (%v)", p.VMDir, err)
	}
	x := newVMIT(t)
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Join(t.TempDir(), "ui-automation-proof")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(filepath.Dir(file), "..", "..", "..", "vm", "host", "proof", "ui-automation"))); err != nil {
		t.Fatal(err)
	}
	x.git(dir, "init", "-q", "-b", "main")
	x.git(dir, "add", ".")
	x.git(dir, "commit", "-q", "-m", "one")
	root, err := repo.ResolveRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	slug, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if lock, err := workspace.LockWorkspace(x.c, slug); err == nil {
			defer lock.Release()
			_ = x.d.Destroy(context.Background(), workspace.Idle{Slug: slug}, driver.ScopeAll)
		}
	})
	o := &driver.RunOptions{Tool: tool.ToolShell, Net: proxy.NetDev, Timeout: sys.Timeout(80 * time.Minute),
		MinFree: sys.DefaultMinFree, Extra: []string{"/bin/bash", "run.sh", idle}, Given: map[string]bool{}}
	if rc, err := x.run(root, o); err != nil || rc != 0 {
		t.Fatalf("the proof failed: rc %d, %v (run.sh's header says what each status means)", rc, err)
	}
}

// TestVMProofAdhocSigning is #100's proof on the owner's host: a session on a fresh clone of EMU_VM_PROOF_REPO (an
// Xcode app repo with Automatic signing, a team and keychain entitlements) runs the repo's unmodified recipes through
// vm/host/proof/adhoc-signing.sh with EMU_VM_PROOF_PROJECT (the Xcode project's name), EMU_VM_PROOF_RUNNER (the
// repo's test script) and EMU_VM_PROOF_SUITE, and passes only when the script prints PROOF PASS. EMU_VM_PROOF_FULL
// names a whole unit-test target to run as well, for the record. The golden needs the repo's tools (vm_tools: just,
// xcodegen) and runtimes (vm_runtimes); docs/design/vm-driver.md 4.2 has the command.
func TestVMProofAdhocSigning(t *testing.T) {
	src, project := os.Getenv("EMU_VM_PROOF_REPO"), os.Getenv("EMU_VM_PROOF_PROJECT")
	runner, suite := os.Getenv("EMU_VM_PROOF_RUNNER"), os.Getenv("EMU_VM_PROOF_SUITE")
	if src == "" || project == "" || runner == "" || suite == "" {
		t.Skip("set EMU_VM_PROOF_REPO (a checkout of the repo), EMU_VM_PROOF_PROJECT (its Xcode project's name), " +
			"EMU_VM_PROOF_RUNNER (its test script, run as RUNNER -t SUITE) and EMU_VM_PROOF_SUITE (a keychain-using " +
			"-only-testing suite)")
	}
	_, file, _, _ := runtime.Caller(0)
	script, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "vm", "host", "proof", "adhoc-signing.sh"))
	if err != nil {
		t.Fatal(err)
	}
	x := newVMIT(t)
	// A clone of the owner's checkout, so the proof's workspace never is the repo's own and can be deleted after.
	dir := filepath.Join(t.TempDir(), filepath.Base(src))
	if out, err := exec.Command("git", "clone", "-q", "--no-hardlinks", src, dir).CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v\n%s", err, out)
	}
	root, err := repo.ResolveRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	slug, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("EMU_VM_PROOF_KEEP") == "" {
		t.Cleanup(func() {
			if lock, err := workspace.LockWorkspace(x.c, slug); err == nil {
				defer lock.Release()
				_ = x.d.Destroy(context.Background(), workspace.Idle{Slug: slug}, driver.ScopeAll)
			}
		})
	}
	args := []string{"/bin/bash", "-c", string(script), "adhoc-signing.sh", project, runner, suite}
	if target := os.Getenv("EMU_VM_PROOF_FULL"); target != "" {
		args = append(args, target)
	}
	o := &driver.RunOptions{Tool: tool.ToolShell, Net: proxy.NetDev, Timeout: sys.Timeout(3 * time.Hour),
		MinFree: sys.DefaultMinFree, Extra: args, Given: map[string]bool{}}
	if rc, err := x.run(root, o); err != nil || rc != 0 {
		t.Fatalf("the proof failed: rc %d, %v (its PROOF FAIL line is above; the logs are ~/proof-adhoc-*.log in %s's home.tar)", rc, err, slug)
	}
}
