package cli

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/repo"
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

Serve the task control surface of the repo until stopped (Ctrl-C, SIGTERM): emu's task verbs as typed MCP tools
for a lead agent, on the owner-only Unix socket $EMU_STATE/host/<slug>.sock. Run it outside the lead tool's sandbox,
as the owner; the lead tool starts the MCP front 'emu-taskctl SOCKET' as an MCP server, and its sandbox profile allows
that one socket. The front only forwards; every check runs here.

The tools are task_start, task_status, task_result, task_list, task_send,
task_cancel, task_review and task_land_request. Every task they touch is the repo's: no tool takes a repo, a path, a
network profile or a flag, and an argument a tool does not name is refused. A start runs as 'emu task start' does
(the repo's policy tool and caps, --net llm unless the owner's task_net says dev). task_review does not mark a branch
reviewed. task_land_request lands and pushes nothing: it records the request, prints it here and returns 'emu land
--task NAME --branch B REPO' ('emu land REPO' while two or more requests are open), which the owner runs and confirms,
and, when the repo's policy sets push_remote and push_repo, 'emu land --push --task NAME --branch B REPO' beside it.
emu host serve never pushes. Text the session wrote is returned only inside objects marked
"untrusted": true. Every call, a refused one too, is written to the session record (emu log REPO: "call ... via
control"), and one line per call is printed here.

  repo   the git repository (default: the one containing the current directory)

One server per repo; a second is refused while the first runs.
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
	review := func(t workspace.Task, b repo.BranchName, w io.Writer) error { return emu.TaskBranchReview(c, t, b, w) }
	srv, err := taskctl.New(c, h, review, o.RepoArg, os.Stdout)
	if err != nil {
		return err
	}
	ln, err := taskctl.Listen(c, srv.Slug())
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
	sock := taskctl.SocketPath(c, srv.Slug())
	fmt.Printf("emu host serve: the task control surface of %s, on %s\nMCP front for the lead tool: emu-taskctl %s\n",
		srv.Root(), sock, sock)
	return srv.Serve(ln)
}
