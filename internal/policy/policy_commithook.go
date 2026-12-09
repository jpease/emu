package policy

import "github.com/jpease/emu/internal/driver"

// resolveCommitHooks checks commit_hook and commit_msg_hook into r: the repo-only commands emu's git hooks run in the
// session, at pre-commit and at commit-msg with the message file as $1 (#251, DECISIONS D-133). Each is one command
// line, as verify is, and like it is read only from the host's policy, never from the repo.
func resolveCommitHooks(s policySettings, r *settings, check func(key string, err error)) {
	r.commitHook = resolveCommandLine("commit_hook", s.CommitHook, check)
	r.commitMsgHook = resolveCommandLine("commit_msg_hook", s.CommitMsgHook, check)
}

// applyCommitHooks sets o's commit hooks from the repo's table and returns them as `emu policy show` lists them.
func applyCommitHooks(o *driver.RunOptions, table settings) []Effective {
	o.CommitHook, o.CommitMsgHook = table.commitHook, table.commitMsgHook
	var out []Effective
	for _, k := range []struct{ key, cmd string }{{"commit_hook", o.CommitHook}, {"commit_msg_hook", o.CommitMsgHook}} {
		if k.cmd != "" {
			out = append(out, Effective{k.key, k.cmd, FromRepo})
		}
	}
	return out
}
