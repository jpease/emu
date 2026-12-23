package docker

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
)

// containerPrecheck is where a container session sees the import pre-check (driver.PrecheckFor): a read-only
// bind mount outside the workspace and HOME, named by EMU_PRECHECK.
const containerPrecheck = "/emu-precheck"

// imagePlatform is image's GOOS-GOARCH as Docker reports it; the host's architecture when Docker cannot say, as
// Docker Desktop runs images of its host's. ctx is the trace parent of its docker inspect.
func imagePlatform(ctx context.Context, image string) string {
	if info, err := dockercli.InspectImage(ctx, image); err == nil && info.OS != "" && info.Architecture != "" {
		return info.OS + "-" + info.Architecture
	}
	return "linux-" + runtime.GOARCH
}

// stagePrecheck copies the session's pre-check helper and writes its policy into a new temp directory for the
// session to mount; "" when the session has no pre-check. The returned function removes the directory; it is never
// nil.
func stagePrecheck(ctx context.Context, c *config.Config, p *importer.PrecheckPolicy, image string) (string, func(), error) {
	if p == nil {
		return "", func() {}, nil
	}
	pc := driver.PrecheckFor(c, p, imagePlatform(ctx, image))
	if pc == nil {
		return "", func() {}, nil
	}
	dir, err := c.MkTemp(config.TempPrecheck, 0o755)
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	if err := copyFile(pc.Helper, filepath.Join(dir, driver.PrecheckExe), 0o555); err != nil {
		cleanup()
		return "", func() {}, err
	}
	if err := os.WriteFile(filepath.Join(dir, driver.PrecheckPolicyFile), pc.Policy, 0o444); err != nil {
		cleanup()
		return "", func() {}, err
	}
	if err := shareTree(dir); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return dir, cleanup, nil
}

// copyFile copies src to a new file dst with mode.
func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// precheckArgs mount the staged pre-check directory read-only at containerPrecheck and name its helper; none without
// one.
func precheckArgs(dir string) []string {
	if dir == "" {
		return nil
	}
	return []string{"-v", dir + ":" + containerPrecheck + ":ro", "-e", driver.PrecheckEnv(containerPrecheck)}
}
