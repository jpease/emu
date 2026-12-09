package sys

import (
	"context"
	"os/exec"
	"path/filepath"
)

// A child process on a traced path is a KindChild span named from a fixed table: the program, and for docker and
// git the subcommand, each only when it is in the tables below. Argv, paths, image names and every other argument
// stay out of the trace.

var (
	traceProgs = setOf("docker", "git", "gh", "ssh", "scp", "sudo", "codesign", "tar", "emu-vm", "emu-keyproxy", "emu-mcpgw", "emu-precheck", "pfctl")

	dockerSubs = setOf("run", "create", "start", "stop", "kill", "rm", "rmi", "inspect", "exec", "cp", "ps", "version", "info", "pull",
		"build", "load", "save", "tag", "logs", "wait", "pause", "unpause", "events", "network", "volume", "image", "container", "system", "compose")
	dockerSub2  = setOf("create", "rm", "inspect", "connect", "disconnect", "ls", "prune", "df", "ps", "rename")
	composeSub2 = setOf("up", "down", "ps", "build", "pull", "logs", "run", "exec", "start", "stop", "restart", "rm", "create", "kill", "config", "images", "ls", "top", "wait", "cp", "events")

	gitSubs = setOf("clone", "fetch", "bundle", "merge-base", "merge-tree", "rev-parse", "rev-list", "status", "log", "diff", "show",
		"config", "worktree", "init", "add", "commit", "checkout", "branch", "ls-files", "ls-remote", "for-each-ref", "update-ref",
		"remote", "symbolic-ref", "cat-file", "apply", "reset", "gc", "pack-refs", "tag", "push", "pull", "merge", "am", "format-patch")
)

func setOf(s ...string) map[string]bool {
	m := make(map[string]bool, len(s))
	for _, v := range s {
		m[v] = true
	}
	return m
}

// groupSub2 returns the second-level table for a docker group (docker network ls, docker compose up), or nil.
func groupSub2(group string) map[string]bool {
	switch group {
	case "compose":
		return composeSub2
	case "network", "volume", "image", "container", "system":
		return dockerSub2
	}
	return nil
}

// cmdName names a child by the fixed tables; a program not in them is "exec other".
func cmdName(args []string) SpanName {
	if len(args) == 0 {
		return "exec other"
	}
	prog := filepath.Base(args[0])
	if !traceProgs[prog] {
		return "exec other"
	}
	var subs map[string]bool
	switch prog {
	case "docker":
		subs = dockerSubs
	case "git":
		subs = gitSubs
	default:
		return SpanName(prog)
	}
	for i := 1; i < len(args); i++ {
		if !subs[args[i]] {
			continue
		}
		name := prog + " " + args[i]
		if prog == "docker" {
			if sub2 := groupSub2(args[i]); sub2 != nil {
				for _, a := range args[i+1:] {
					if sub2[a] {
						name += " " + a
						break
					}
				}
			}
		}
		return SpanName(name)
	}
	return SpanName(prog)
}

// CmdSpan starts the span for cmd, which has not started yet. Pair it with EndCmd. Off, it returns nil without
// reading cmd.
func CmdSpan(ctx context.Context, cmd *exec.Cmd) *Span {
	if !Tracing() {
		return nil
	}
	_, s := StartSpan(ctx, cmdName(cmd.Args), WithKind(KindChild))
	return s
}

// EndCmd ends a CmdSpan after cmd finished (or failed to start), recording its exit status and CPU times.
func (s *Span) EndCmd(cmd *exec.Cmd, err error) {
	if s == nil {
		return
	}
	if ps := cmd.ProcessState; ps != nil {
		s.Set(ExitStatus(ps.ExitCode()), UserNS(ps.UserTime()), SysNS(ps.SystemTime()))
	}
	s.End(err)
}

// RunCmd, OutputCmd and CombinedOutputCmd run cmd under a CmdSpan.
func RunCmd(ctx context.Context, cmd *exec.Cmd) error {
	s := CmdSpan(ctx, cmd)
	err := cmd.Run()
	s.EndCmd(cmd, err)
	return err
}

func OutputCmd(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	s := CmdSpan(ctx, cmd)
	out, err := cmd.Output()
	s.EndCmd(cmd, err)
	return out, err
}

func CombinedOutputCmd(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	s := CmdSpan(ctx, cmd)
	out, err := cmd.CombinedOutput()
	s.EndCmd(cmd, err)
	return out, err
}
