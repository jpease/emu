package docker

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/sys"
)

// helperTimeout is the wall clock one helper container gets. Helpers run git and tar on a workspace whose config the
// session wrote, so a helper that does not return (a clean filter that never exits) is stopped from the host.
// 10 minutes is a proposal: it was not measured on a large repo's seed or export. A var so the integration test can
// shorten it.
var helperTimeout = 10 * time.Minute

// helperGrace is how long past helperTimeout the helper's reap label lets the host stop it first.
const helperGrace = time.Minute

// helperCPUs and helperPids bound a helper as a session is bounded; its memory is the session default. An engine with
// fewer CPUs lowers helperCPUs (fitHelperCPUs).
const (
	helperCPUs = 2
	helperPids = "512"
)

// Stdout limits per helper. The size and the manifests of HOME and the clone are small by construction; the probe's
// report is a few lines per workspace. All are proposals, not measured.
const (
	buildSizeLimit   = 64
	homeSeedLimit    = sys.MiB
	manifestLimit    = 4 * sys.MiB
	probeOutputLimit = 32 * sys.MiB
	outboxLimit      = 2 * ghctx.MaxDrafts * ghctx.MaxDraftBytes
	handoffLimit     = ghctx.MaxHandoffBytes + 1
)

var helperSeq atomic.Uint64

// helperName is a container name no other helper of this process, or of another emu process, has.
func helperName() string {
	return fmt.Sprintf("emu-helper-%d-%d", os.Getpid(), helperSeq.Add(1))
}

// helperLimitArgs are the session's resource limits, the name and the reap labels. The helper carries no slug label:
// emu import reads that label as "a session runs on this workspace" (idle.go).
func helperLimitArgs(name string, now time.Time) []string {
	mem := containerMem.Docker()
	a := []string{"--name", name, "--init", "--memory", mem, "--memory-swap", mem, "--cpus", strconv.Itoa(helperCPUs), "--pids-limit", helperPids,
		"--label", "emu=1", "--label", deadlineLabel + "=" + deadlineAfter(now, sys.Timeout(helperTimeout+helperGrace)).String()}
	return append(a, instanceLabelArgs()...)
}

// fitHelperCPUs lowers the --cpus of a helper's args to the engine's CPU count, above which Docker refuses to run it.
// A count that cannot be read leaves args alone, and docker run reports its own error. ctx is the trace parent of the
// docker info.
func fitHelperCPUs(ctx context.Context, args []string) {
	cores, err := dockercli.EngineCPUs(ctx)
	if i := slices.Index(args, "--cpus"); err == nil && i >= 0 && cores < helperCPUs {
		args[i+1] = strconv.Itoa(cores)
	}
}

// helperNameOf returns the --name of args built by helperArgs.
func helperNameOf(args []string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--name" {
			return args[i+1]
		}
	}
	return ""
}

// helper is one helper container's docker client with the host-side time limit on it.
type helper struct {
	Cmd      *exec.Cmd
	ctx      context.Context
	name     string
	timer    *time.Timer
	done     chan struct{}
	timedOut atomic.Bool
	errw     *sys.LineSanitizer
}

// newHelper prepares the docker client for args (from helperArgs, fitted to the engine's CPUs), with stderr on the owner's terminal through
// sys.Sanitize, and, once started, stops the container when helperTimeout passes. A helper whose emu is gone is stopped by emu reap through the deadline label.
// It runs in the policy's container runtime, and not at all when the policy cannot be read.
func newHelper(ctx context.Context, c *config.Config, args []string) *helper {
	rt, err := containerRuntime(c)
	h := newHelperIn(ctx, rt, args)
	if err != nil {
		sys.Say(os.Stderr, sys.ErrorLine, "%v", err)
		h.Cmd.Err = err
	}
	return h
}

// newHelperIn is newHelper in the runtime rt, "" for Docker's default.
func newHelperIn(ctx context.Context, rt string, args []string) *helper {
	args = inRuntime(rt, args)
	fitHelperCPUs(ctx, args)
	h := &helper{Cmd: reapable(dockercli.DockerContext(ctx, args...)), ctx: ctx, name: helperNameOf(args), done: make(chan struct{}),
		errw: &sys.LineSanitizer{W: os.Stderr}}
	h.Cmd.Stderr = h.errw
	return h
}

func (h *helper) arm() {
	h.timer = time.AfterFunc(helperTimeout, func() {
		h.timedOut.Store(true)
		_ = stopContainer(h.name)
	})
	// Cancelling ctx (Ctrl-C) kills the docker client, not the container: stop it too, best effort.
	go func() {
		select {
		case <-h.ctx.Done():
			_ = stopContainer(h.name)
		case <-h.done:
		}
	}()
}

func (h *helper) disarm() {
	h.timer.Stop()
	close(h.done)
}

// Run runs the helper to its end, traced under its ctx.
func (h *helper) Run() error {
	h.arm()
	defer h.disarm()
	err := sys.RunCmd(h.ctx, h.Cmd)
	h.errw.Flush()
	return err
}

// errOutputCap is Output's error for a helper that wrote more than its limit.
var errOutputCap = sys.Errorf("helper output over its limit")

// Output runs the helper and returns its stdout, traced under its ctx. Stdout is held up to limit bytes: a helper
// that writes more is stopped and Output returns errOutputCap, so the session's data cannot fill the host's memory.
func (h *helper) Output(limit sys.Size) ([]byte, error) {
	out := &sys.CapBuffer{Left: int(limit), OnOver: func() { go func() { _ = stopContainer(h.name) }() }}
	h.Cmd.Stdout = out
	err := h.Run()
	if out.Over {
		return nil, errOutputCap
	}
	return out.Bytes(), err
}

// TimedOut reports whether the host stopped the helper at its time limit.
func (h *helper) TimedOut() bool { return h.timedOut.Load() }

// Fail is the error for what (for example "clean") failing with err: a stop at the time limit is named, so the
// owner is not left with a bare exit status.
func (h *helper) Fail(what string) error {
	if h.TimedOut() {
		return sys.Errorf("%s failed: its helper container did not finish in %s and was stopped", what, helperTimeout)
	}
	return sys.Errorf("%s failed", what)
}

// runHelper runs args as a helper with its sanitized stderr on the terminal and returns the failure as Fail words it.
func runHelper(ctx context.Context, c *config.Config, what string, args []string) error {
	h := newHelper(ctx, c, args)
	if h.Run() != nil {
		return h.Fail(what)
	}
	return nil
}
