package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"os"

	"github.com/jpease/emu/internal/driver"
)

// guestPrecheck is where a macOS VM session sees the import pre-check (driver.PrecheckFor, #281): root-owned and
// read-only under /private/var, outside the agent's home and the clone, installed as the commit hooks are, and named
// by EMU_PRECHECK. guestPlatform is the helper the guest runs.
const (
	guestPrecheck = "/private/var/emu-precheck"
	guestPlatform = "darwin-arm64"
)

// precheckInstall installs the tar on stdin at guestPrecheck as root, through the guest admin's sudo;
// ghContextScript's a=rX keeps the helper's execute bit and drops every write bit.
var precheckInstall = remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c", ghContextScript, "emu", guestPrecheck)

// precheckTar is the helper (executable) and its policy as a tar.
func precheckTar(pc *driver.Precheck) ([]byte, error) {
	helper, err := os.ReadFile(pc.Helper)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, f := range []struct {
		name string
		data []byte
		mode int64
	}{{driver.PrecheckExe, helper, 0o555}, {driver.PrecheckPolicyFile, pc.Policy, 0o444}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Typeflag: tar.TypeReg, Mode: f.mode, Size: int64(len(f.data))}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// precheckIn installs the session's import pre-check at guestPrecheck as root, in the session's fresh clone; nothing
// when the session has none.
func (s *session) precheckIn(ctx context.Context) error {
	if s.p.precheck == nil {
		return nil
	}
	b, err := precheckTar(s.p.precheck)
	if err != nil {
		return err
	}
	if err := s.push.ssh(ctx, s.p.admin, precheckInstall, cmdIO{stdin: bytes.NewReader(b)}); err != nil {
		return fmt.Errorf("copy the import pre-check into the guest: %w", err)
	}
	return nil
}
