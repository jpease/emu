package schedule

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/testinstance"
)

// With vm_mem full, a tick finds no room, by the size its own arguments give, and holds no slot of the machine cap.
func TestAdmitTickWithVMMemFull(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), HostStateDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte("vm_mem = \"12g\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testinstance.HoldSlot(t, c.HostStateDir, "vm/linux-slots", "0", "web-4d5e6f session, 6 GiB, pid 2")
	_, err := admitTick(c, Record{Name: "nightly", Repo: root, Args: []string{"claude", "--mem", "5g", root}})
	if !errors.As(err, &emu.NoRoom{}) || !strings.Contains(err.Error(), "vm_mem 12 GiB") || !strings.Contains(err.Error(), "web-4d5e6f session") ||
		!strings.Contains(err.Error(), "needs 5 GiB") {
		t.Errorf("a tick of a 5 GiB session beside 6 of 12 GiB: %v; want no room, naming vm_mem and the holder", err)
	}
	if held, err := machinecap.Holders(c.HostStateDir); err != nil || len(held) != 0 {
		t.Errorf("the skipped tick holds %q, %v", held, err)
	}
}
