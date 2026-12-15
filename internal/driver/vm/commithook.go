package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"

	"github.com/jpease/emu/internal/driver"
)

// The layout's hooks is where a VM session sees emu's git hooks (driver.CommitHooks, #251): root-owned and read-only
// under the layout's varDir, outside the agent's home and the clone, installed as the GitHub context is, and named by
// core.hooksPath in the session's git settings (driver.GitConfigEnv). The guest is a fresh clone of the golden at
// every session, so a session without hooks has none there.

// hooksInstall installs the tar on stdin at the layout's hooks as root, through the guest admin's sudo.
// installScript's a=rX keeps the execute bit the hooks carry in the tar and drops every write bit.
func (l layout) hooksInstall() string { return l.rootInstall(l.hooks) }

// hooksTar is files as a tar, each with its own mode.
func hooksTar(files []driver.HookFile) ([]byte, error) {
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, f := range files {
		h := &tar.Header{Name: f.Name, Typeflag: tar.TypeReg, Mode: int64(f.Mode), Size: int64(len(f.Body))}
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := tw.Write([]byte(f.Body)); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// hooksIn installs the session's commit hooks at the layout's hooks as root, in the session's fresh clone; nothing
// when the repo's policy sets none.
func (s *session) hooksIn(ctx context.Context) error {
	if len(s.p.hooks) == 0 {
		return nil
	}
	b, err := hooksTar(s.p.hooks)
	if err != nil {
		return err
	}
	if err := s.push.ssh(ctx, s.p.admin, s.lay().hooksInstall(), cmdIO{stdin: bytes.NewReader(b)}); err != nil {
		return fmt.Errorf("copy the commit hooks into the guest: %w", err)
	}
	return nil
}
