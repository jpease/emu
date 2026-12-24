package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/jpease/emu/internal/proxy"
)

// On a macOS host the running proxy's digest is the proxy VM's published one, only while its supervisor runs, and an
// older one is warned about as a container's is.
func TestRunningProxyDigestOfTheProxyVM(t *testing.T) {
	was := macOSHost
	t.Cleanup(func() { macOSHost = was })
	macOSHost = true
	c := allowConfig(t)
	c.StateDir = t.TempDir()
	for name, body := range map[string]string{"squid.conf.in": "@LISTENERS@\n@SOURCES@\n@BIND@\n@EGRESS@\n", "allow-swift.txt": "s.example\n"} {
		if err := os.WriteFile(filepath.Join(c.Root, "proxy", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(proxy.PoolLLMEnv, "")
	t.Setenv(proxy.PoolDevEnv, "")
	dir := filepath.Join(c.StateDir, "vm", "proxy")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"pid":1,"boot":1,"ready":true,"digest":"0123456789abcdef"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, "run.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if _, up := runningProxyDigest(context.Background(), c); up {
		t.Error("a state no supervisor holds the run lock for counts as running")
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if digest, up := runningProxyDigest(context.Background(), c); !up || digest != "0123456789abcdef" {
		t.Fatalf("runningProxyDigest: %q, %v", digest, up)
	}
	var b strings.Builder
	warnStaleProxy(&b, c, func() (string, bool) { return runningProxyDigest(context.Background(), c) })
	if !strings.Contains(b.String(), "emu reload") {
		t.Errorf("an older proxy VM: %q, want a warning naming emu reload", b.String())
	}
}

// The warning prints the count it is given: the VMs of a macOS host, whose proxy is the proxy VM, or a Linux host's
// container sessions (D-512). No sessions print nothing; a failing counter is a warning, never "none".
func TestWarnLiveSessions(t *testing.T) {
	was := macOSHost
	t.Cleanup(func() { macOSHost = was })
	for _, tc := range []struct {
		name  string
		macOS bool
		live  func(context.Context) (int, error)
		wants []string
	}{
		{"none", true, func(context.Context) (int, error) { return 0, nil }, nil},
		{"none on Linux", false, func(context.Context) (int, error) { return 0, nil }, nil},
		{"VMs on macOS", true, func(context.Context) (int, error) { return 2, nil },
			[]string{"2 VM(s) of emu's live", "`emu reload` restarts the proxy VM", "tunnel reaches it again", "open connections are reset"}},
		{"containers on Linux", false, func(context.Context) (int, error) { return 3, nil },
			[]string{"3 session(s) live", "`emu reload` restarts the proxy", "a container session's network is rejoined", "open connections are reset"}},
		{"count fails", true, func(context.Context) (int, error) { return 0, errors.New("vm_dir is unset") }, []string{"warning: vm_dir is unset"}},
	} {
		macOSHost = tc.macOS
		var b strings.Builder
		warnLiveSessions(&b, tc.live, "reload", "restarts")
		if len(tc.wants) == 0 && b.Len() != 0 {
			t.Errorf("%s: printed %q, want nothing", tc.name, b.String())
		}
		for _, w := range tc.wants {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: output %q lacks %q", tc.name, b.String(), w)
			}
		}
		if tc.macOS && strings.Contains(b.String(), "container") {
			t.Errorf("%s: a macOS host's warning names containers: %q", tc.name, b.String())
		}
	}
}
