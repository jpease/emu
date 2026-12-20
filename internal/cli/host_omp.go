package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jpease/emu/internal/hostprofile"
)

func prepareLeadTool(p hostprofile.Profile, bin string) error {
	if p.Tool == hostprofile.OMP {
		return prepareOMPNatives(bin, p.Env["PI_NATIVES_DIR"])
	}
	return nil
}

// prepareOMPNatives asks the installed omp to load its own addon before srt
// makes the cache read-only. --version does not load it; grep does, without a
// model, daemon, or interactive session.
func prepareOMPNatives(bin, cache string) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("emu lead: prepare omp native cache %q with %q: %w", cache, bin, err)
		}
	}()
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return err
	}
	// Use a fresh working directory and HOME, outside the target checkout.
	// Never pass the lead's credentials, settings, or daemon environment.
	home, err := os.MkdirTemp("/tmp", "omp-emu-native-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(home) }()
	const marker = "emu-native-addon-ready"
	if err := os.WriteFile(filepath.Join(home, "probe.txt"), []byte(marker+"\n"), 0o600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "grep", "^emu-native-.*-ready$", "probe.txt", "--no-gitignore")
	cmd.Dir = home
	cmd.Env = []string{
		"HOME=" + home, "TMPDIR=" + home, "PATH=" + os.Getenv("PATH"),
		"PI_CODING_AGENT_DIR=" + filepath.Join(home, "agent"), "PI_NATIVES_DIR=" + cache,
	}
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	if !bytes.Contains(out, []byte(marker)) {
		return fmt.Errorf("omp grep did not find its probe text: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
