package docker

import (
	"os"
	"path/filepath"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
)

// containerHooks is where a container session sees emu's git hooks (driver.CommitHooks): a read-only bind
// mount outside the workspace and HOME, named by core.hooksPath in the session's git settings (driver.GitConfigEnv).
const containerHooks = "/emu-hooks"

// stageHooks writes o's commit hooks into a new temp directory for the session to mount; "" when the repo's policy
// sets none. The returned function removes the directory; it is never nil.
func stageHooks(c *config.Config, o *driver.RunOptions) (string, func(), error) {
	files := driver.CommitHooks(o)
	if len(files) == 0 {
		return "", func() {}, nil
	}
	dir, err := c.MkTemp(config.TempHooks, 0o755)
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.Name), []byte(f.Body), f.Mode); err != nil {
			cleanup()
			return "", func() {}, err
		}
	}
	if err := shareTree(dir); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return dir, cleanup, nil
}

// hooksArgs mount the staged hooks directory read-only at containerHooks; none without one.
func hooksArgs(dir string) []string {
	if dir == "" {
		return nil
	}
	return []string{"-v", dir + ":" + containerHooks + ":ro"}
}
