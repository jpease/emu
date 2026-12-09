package vm

import (
	"bytes"
	"context"
	"fmt"

	logins "github.com/jpease/emu/internal/login"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// guestLogin is where a session sees the login files emu run staged (#181): root-owned and read-only, under
// /private/var outside the agent's home, so home.tar never holds them; the agent's HOME holds only symlinks to them
// (wsscript.LoginLinkScript). The login store itself never reaches the guest: the files are the session's private ones.
const guestLogin = "/private/var/emu-login"

// loginInstall installs the tar on stdin at guestLogin as root, through the guest admin's sudo, as the GitHub context
// is installed: every write bit dropped, owned by root.
var loginInstall = remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c", ghContextScript, "emu", guestLogin)

// loginLinkCommand links the files at guestLogin into the agent's HOME for t, as the agent without its startup files;
// "" for a tool without a shared login.
func loginLinkCommand(t string) string {
	links := logins.LinkArgs(t)
	if links == nil {
		return ""
	}
	return refreshScript(wsscript.LoginLinkScript, append([]string{guestLogin}, links...)...)
}

// loginIn installs the session's staged login files and links them into the agent's HOME, for a tool with a shared
// login. Without staged files the link step still runs, so a link the restored home.tar holds from an earlier session
// is removed. It runs after home.tar is in, over the admin's login (#202).
func (s *session) loginIn(ctx context.Context) error {
	link := loginLinkCommand(string(s.p.tool))
	if link == "" {
		return nil
	}
	if s.p.loginDir != "" {
		b, err := ghContextTar(s.p.loginDir)
		if err != nil {
			return err
		}
		if err := s.push.ssh(ctx, s.p.admin, loginInstall, cmdIO{stdin: bytes.NewReader(b)}); err != nil {
			return fmt.Errorf("copy the login into the guest: %w", err)
		}
	}
	if err := s.push.ssh(ctx, s.p.admin, link, cmdIO{}); err != nil {
		return sys.Errorf("linking the login into the guest's HOME failed: %v", err)
	}
	return nil
}
