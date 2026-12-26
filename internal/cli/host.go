package cli

import (
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/task"
	"github.com/jpease/emu/internal/taskctl"
	"github.com/jpease/emu/internal/workspace"
)

const (
	hostUsage = `usage: emu host <setup|check|serve>

What a lead agent (Claude Code, Codex, omp on the host) reaches emu through, and the profile that confines it
(docs/design/host-tasks.md section 6):
  setup claude|codex|omp   write the tool's lock-down profile: its configuration and the srt settings that confine it
  check                    check the profiles, whether each tool runs under srt, and what a profile cannot restrict
  serve                    serve the repo's task tools (emu lead does this itself)
The lead agent itself is started with 'emu lead claude|codex|omp'; 'emu host setup' is only for its options.
'emu host <command> --help' describes one.
`
	hostServeUsage = `usage: emu host serve [repo]

Serve the repo's task tools to a lead agent as typed MCP tools, on an owner-only Unix socket, until stopped. Run it
outside the lead tool's sandbox; one server per repo. 'emu lead' runs it itself.

  repo   the git repository (default: the one containing the current directory)

Docs: {docs}/reference/host-agents.md#the-task-control-surface-emu-host-serve
`
)

func parseHostServe(args []string) (Command, error) {
	pos, err := operands(args, 1)
	if err != nil {
		return nil, err
	}
	o := hostServeCommand{RepoArg: "."}
	if len(pos) == 1 {
		o.RepoArg = pos[0]
	}
	return o, nil
}

type hostServeCommand struct{ RepoArg string }

func (o hostServeCommand) Exec(c *config.Config) error {
	h, err := task.StdHost(c)
	if err != nil {
		return err
	}
	review := func(t workspace.Task, b repo.BranchName, p importer.ReviewPath, w io.Writer) error {
		return emu.TaskBranchReview(c, t, b, p, w)
	}
	srv, err := taskctl.New(c, h, review, o.RepoArg, os.Stdout)
	if err != nil {
		return err
	}
	ln, err := taskctl.Listen(c, srv.Slug(), "")
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(stop)
	go func() {
		<-stop
		_ = ln.Close()
	}()
	sock := taskctl.SocketPath(c, srv.Slug(), "")
	sys.Say(os.Stdout, sys.StepLine, "the task control surface of %s, on %s\n  MCP front for the lead tool: emu-taskctl %s",
		srv.Root(), sock, sock)
	return srv.Serve(ln)
}
