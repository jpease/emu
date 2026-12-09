package driver

import (
	"io/fs"

	"github.com/jpease/emu/internal/wsscript"
)

// HookFile is one file emu stages read-only for a session, in its hooks directory or its context directory
// (emu-verify): its name, contents and mode.
type HookFile struct {
	Name string
	Body string
	Mode fs.FileMode
}

// CommitHooks are the files of the session's hooks directory for the repo's policy commit_hook and commit_msg_hook
// (DECISIONS D-133): per key that is set, emu's hook (wsscript.CommitHookScript) under git's name for it,
// pre-commit or commit-msg, read-only and executable, and the key's command line in a read-only file of the key's
// name. Both routes deliver the same files read-only outside the workspace and HOME, and GitConfigEnv points
// core.hooksPath at them. None when neither key is set.
func CommitHooks(o *RunOptions) []HookFile {
	var out []HookFile
	for _, h := range []struct{ hook, key, cmd string }{
		{"pre-commit", "commit_hook", o.CommitHook}, {"commit-msg", "commit_msg_hook", o.CommitMsgHook},
	} {
		if h.cmd != "" {
			out = append(out, HookFile{h.hook, wsscript.CommitHookScript, 0o555}, HookFile{h.key, h.cmd, 0o444})
		}
	}
	return out
}

// hasCommitHooks reports whether the repo's policy sets a commit hook, so the session gets core.hooksPath.
func hasCommitHooks(o *RunOptions) bool { return o.CommitHook != "" || o.CommitMsgHook != "" }
