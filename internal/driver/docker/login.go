package docker

import (
	"github.com/jpease/emu/internal/login"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/wsscript"
)

// loginDir is where a container session sees the login files emu run staged: outside the workspace and HOME
// volumes and read-only, so the session cannot change the host's copy and none of it reaches an export or HOME. The
// login store itself is never mounted: the directory holds the session's private files only.
const loginDir = "/emu-login"

// loginArgs mount the staged directory read-only at loginDir for a tool with a shared login; none for "" or another
// tool.
func loginArgs(t tool.Tool, dir string) []string {
	if dir == "" || login.LinkArgs(string(t)) == nil {
		return nil
	}
	return []string{"-v", dir + ":" + loginDir + ":ro"}
}

// loginCommand is cmd preceded by the link step (wsscript.LoginLinkScript) for a tool with a shared login: the staged
// files are linked into HOME, or an earlier session's links removed when none are staged. Another tool's cmd is
// unchanged.
func loginCommand(t tool.Tool, cmd []string) []string {
	links := login.LinkArgs(string(t))
	if links == nil {
		return cmd
	}
	a := append([]string{"bash", "-c", wsscript.LoginLinkScript, "emu", loginDir}, links...)
	return append(append(a, "--"), cmd...)
}
