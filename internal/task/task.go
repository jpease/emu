// Package task is `emu task start`, `ls`, `status`, `result`, `send`, `cancel` and `forget` (docs/design/host-tasks.md
// sections 4.4, 4.7, 5.1 to 5.5): a task session started for a lead agent that returns at once, runs on without its
// caller, and imports itself when it ends cleanly, as a schedule tick does. start takes a slot of the machine cap and
// what the session needs of the host (emu.Admit, D-127, D-651), opens the task's workspace (workspace.OpenTask) and
// leaves the rest to a runner: emu itself, started detached as emu watch is (sys.Detached), holding the machine slot it
// was handed until it exits. Without room, start --wait records the task queued instead and starts a runner that holds
// nothing until there is (D-192). The runner runs the session in-process (emu.RunTask) and then the import
// (emu.ImportTask), as a tick runs emu run and then emu import (D-137). Every state is written by emu into the task's
// record under $EMU_STATE/tasks/ (workspace.UpdateTaskStatus); status and result read it back, with the branches
// imported from the task's workspace and what its agent left in HOME (result.go). A session that ends its turn with
// questions in its handoff note leaves the task waiting, holding nothing; send answers it by resuming the tool's
// conversation in a new session, started by a new runner (send.go). send continues a task whose session exited non-zero
// the same way, on the same workspace (D-280).
package task

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/schedule"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// Host is everything start, the runner and cancel reach outside the process. StdHost is the real one; tests replace
// the session, the import and the scan with fakes.
type Host struct {
	C      *config.Config
	Out    io.Writer
	Exe    string // the emu binary start leaves running as the runner
	LogDir string // where each task's runner log goes
	Policy func() (*policy.Policy, error)
	Scan   func(text string) importer.TextScan
	Dirty  func(root string) bool // the host tree has uncommitted changes
	Spawn  func(d sys.Detached) (int, error)
	// Session runs the task's session under ctx, the session's context: the exit status and the backend's end reason.
	Session func(ctx context.Context, t workspace.Task, o *driver.RunOptions) (int, string, error)
	Import  func(t workspace.Task) error
	// Reset resets the checked-out branch of task t's workspace to host branch base, before a resumed session (emu task
	// send --base, D-300), and returns the commit base named.
	Reset func(t workspace.Task, base repo.BranchName) (string, error)
	Sleep func(time.Duration)
	// Room is what a session of a task of the repo at root takes of the host for holder, besides a slot of the machine
	// cap (emu.TaskRoom); nil takes nothing more.
	Room func(root repo.Path, holder string) (driver.Room, error)
	// Notify shows a desktop notification (schedule.Notify), for task_notify (notify.go).
	Notify func(title, body string) error
	// notifyRoot is the repo whose policy a runner's notifications follow; unset outside Runner, which notifies nothing.
	notifyRoot string
	// verifyRetries is how many sessions this runner resumed on a failed verify (verifyretry.go).
	verifyRetries int
	// What status and result read about a task: the state of each branch imported from its workspace, the import
	// report of each, the outbox's draft count and the raw handoff note (at most ghctx.MaxHandoffBytes+1 bytes).
	Branches func(t workspace.Task, reads *importer.Reads) ([]importer.BranchStatus, error)
	Report   func(t workspace.Task) (importer.ReviewDoc, error)
	Drafts   func(t workspace.Task) (int, error)
	Handoff  func(t workspace.Task) ([]byte, error)
	// Backend is what emu task forget removes the workspaces of the tasks of the repo at root with (#98).
	Backend func(root repo.Path) workspace.TaskBackend
	// CheckIssues refuses, before a runner exists, issues a task names (D-522): no issues_repo in p for root, or a
	// public tracker the task's network profile and policy do not allow.
	CheckIssues func(p *policy.Policy, root string, o *driver.RunOptions) error
	// CheckRun refuses, before a runner exists, a session of options o of the repo at root that its route could not
	// work with: a codex task that cannot ask for approval in a Linux session (emu.CheckCodexTask, D-805); nil checks
	// nothing.
	CheckRun func(root repo.Path, o *driver.RunOptions) error
	// Relay runs f with what emu itself prints meanwhile copied to w (relayStdio), so that the runner's log bounds it
	// as it does the session's output.
	Relay func(w io.Writer, f func()) error
	// SessionImages refuses, before a runner exists, a host whose sessions cannot start for want of an image: on
	// macOS a proxy VM helper image neither pinned nor built (vm.CheckProxyHelpers, #212).
	SessionImages func() error
	// RouteDefaults is the defaults of the route a session of the repo at root runs on (its memory cap when the
	// policy sets none), for what task_info reports; nil reports the policy's values alone.
	RouteDefaults func(root repo.Path) driver.Defaults
	// Capacity is the use of each limit now, with the min_free of the repo at root (emu.Capacity), for what task_info
	// reports. It takes no slot.
	Capacity func(p *policy.Policy, root repo.Path) emu.CapacityTotals
	// ReadIssue is issue n of the issues_repo in p for root, as the lead agent's issue_read returns it
	// (emu.LeadIssue, D-558): refused unless an owner, member or collaborator wrote every part of it.
	ReadIssue func(p *policy.Policy, root string, n int) (string, error)
}

// StdHost is this process's host.
func StdHost(c *config.Config) (Host, error) {
	exe, err := os.Executable()
	if err != nil {
		return Host{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Host{}, err
	}
	return Host{
		C: c, Out: os.Stdout, Exe: exe, LogDir: sys.LogDir(home),
		Policy: func() (*policy.Policy, error) { return policy.Load(c) },
		Scan:   importer.ScanText,
		Dirty:  func(root string) bool { return repo.HasUncommitted(context.Background(), root) },
		Spawn:  sys.Detached.Start,
		Session: func(ctx context.Context, t workspace.Task, o *driver.RunOptions) (int, string, error) {
			return emu.RunTask(ctx, c, t, o)
		},
		Import: func(t workspace.Task) error { return emu.ImportTask(c, t) },
		Reset:  func(t workspace.Task, base repo.BranchName) (string, error) { return emu.ResetTask(c, t, base) },
		Sleep:  time.Sleep,
		Room:   func(root repo.Path, holder string) (driver.Room, error) { return emu.TaskRoom(c, root, holder) },
		Notify: schedule.Notify,
		Relay:  relayStdio,
		Branches: func(t workspace.Task, reads *importer.Reads) ([]importer.BranchStatus, error) {
			return emu.TaskBranches(c, t, reads)
		},
		Report:  func(t workspace.Task) (importer.ReviewDoc, error) { return emu.TaskReport(c, t) },
		Drafts:  func(t workspace.Task) (int, error) { return emu.TaskDrafts(c, t) },
		Handoff: func(t workspace.Task) ([]byte, error) { return emu.TaskHandoff(c, t) },
		Backend: func(root repo.Path) workspace.TaskBackend { return emu.TaskBackend(c, root) },
		CheckIssues: func(p *policy.Policy, root string, o *driver.RunOptions) error {
			return emu.CheckTaskIssues(context.Background(), c, p, root, o, ghctx.HostGH{Dir: os.TempDir(), Host: p.GHHost})
		},
		CheckRun: func(root repo.Path, o *driver.RunOptions) error {
			return emu.CheckCodexTask(context.Background(), c, root, o)
		},
		SessionImages: func() error { return vm.CheckProxyHelpers(c) },
		ReadIssue: func(p *policy.Policy, root string, n int) (string, error) {
			return emu.LeadIssue(context.Background(), c, p, root, n, ghctx.HostGH{Dir: os.TempDir(), Host: p.GHHost})
		},
		RouteDefaults: func(root repo.Path) driver.Defaults {
			if d, err := emu.Drivers(c).For(context.Background(), root, false); err == nil {
				return d.Defaults()
			}
			return driver.Defaults{}
		},
		Capacity: func(p *policy.Policy, root repo.Path) emu.CapacityTotals {
			d, _ := emu.Capacity(c, p, root.String())
			return d.CapacityTotals
		},
	}, nil
}

// StartOptions is a parsed emu task start: the task's name, the host repo, the base branch (nil: the branch HEAD is
// on), the prompt, optionally a tool and a model, which must be on the repo's task_tools (D-154), and whether a host
// without room queues the start (Wait, D-192), and optionally numbers of the policy's issues_repo issues its sessions
// stage as $EMU_CONTEXT/issue-N.md (D-522). It has no other field, so nothing else can be asked for.
type StartOptions struct {
	Name     repo.TaskName
	RepoArg  string
	Base     *repo.BranchName
	Prompt   string
	Tool     tool.Tool         // "": the repo's policy tool
	LeadTool tool.Tool         // the lead's tool, run when neither Tool nor the policy names one; "" outside emu lead
	Model    string            // "": the tool's default model
	Issues   []int             // issues_repo issue numbers every session of the task stages; at most ghctx.MaxTaskIssues, each once
	Wait     bool              // a host without room queues the task instead of refusing the start
	Surface  workspace.Surface // what called, for the session record; the zero value is the terminal
}

// Start starts task o.Name of the repo and returns once its runner is started, printing the task's name and state. It
// refuses, starting nothing, a prompt that is not one argument a tool can take or in which gitleaks finds a secret, a
// repo whose policy names no task tool, a tool or model its task_tools does not list, and a host without room for it
// (emu.Admit). With o.Wait such a host queues the task instead: it is recorded queued, and its runner, holding nothing,
// tries the same admission until there is room (D-192, D-651). A name the repo already has returns that task as it
// stands and starts nothing, unless its first session never started for a reason of emu's or the machine's: then it
// starts again (restart, D-231). Started from a linked worktree with no [repo] table of its own, the task is the main
// checkout's, and starts from the worktree's branch; a quarantined worktree starts none (D-240).
func Start(h Host, o StartOptions) error {
	r, err := h.locate(o.RepoArg)
	if err != nil {
		return err
	}
	if err := h.refuseQuarantinedHere(r); err != nil {
		return err
	}
	opts, err := h.checkStart(o, r)
	if err != nil {
		return err
	}
	if t, ok := workspace.FindTask(h.C, r.parent, o.Name); ok {
		return h.restart(t, r, o, opts)
	}
	base, err := startBase(o, r.here, r.root)
	if err != nil {
		return err
	}
	adm, busy, err := h.startSlot(o, r)
	if err != nil {
		return err
	}
	defer adm.Release()
	// One write makes the record with its issues: a second write that failed would leave a task nothing runs.
	t, made, err := workspace.OpenTaskWithIssues(h.C, r.root, o.Name, base, o.Issues)
	if err != nil {
		return err
	}
	if !made {
		h.reportExisting(t, o.Surface)
		return nil
	}
	workspace.NoteTaskStart(h.C, workspace.TaskAction{Root: r.root, Task: t, Surface: o.Surface}, string(opts.Tool), o.Model, opts.Yolo, o.Issues)
	return h.launch(t, r.here, r.root, o, adm, busy)
}

// retry is how a task that ended is tried again under its name: retryStart starts again a task whose session never
// started and that has no conversation yet, retrySend sends again to one whose resumed session never started (both
// D-231), and retryResume continues the conversation of one that was cancelled (D-563) or whose session ran and exited
// non-zero (D-280).
type retry int

const (
	retryNone retry = iota
	retryStart
	retrySend
	retryResume
)

// retryOf is how task t is tried again at now, the one gate start (restart) and send (checkSendable) take an ended task
// through. A task that ended with TaskStatus.StartFailed (its runner recorded a start that failed, or its queued runner
// died) is started again when it has no conversation and sent text when it has one, and a task that start opened and
// never left a runner for (no state past startingGrace) is started again. A task that was cancelled or whose session ran
// and exited non-zero (TaskStatus.Resumable) is sent text when it has a conversation id. Any other task is not
// tried again under its name. StartFailed and Resumable exclude each other, so a task takes one way at most.
func retryOf(t workspace.Task, now time.Time) retry {
	if t.Status.State == "" {
		if now.Sub(t.Created) > startingGrace {
			return retryStart
		}
		return retryNone
	}
	switch s := t.Status.CurrentAt(now); {
	case s.State != workspace.TaskEnded:
		return retryNone
	case s.StartFailed && t.Session != "":
		return retrySend
	case s.StartFailed:
		return retryStart
	case s.Resumable() && t.Session != "":
		return retryResume
	}
	return retryNone
}

// restart starts task t, which a start of its name found, again when its session never started (retryOf: retryStart):
// on its own workspace and base, with this start's prompt, tool and model, through the admission of a new start (a
// host without room refuses it, or with o.Wait queues it). The task moves to running or queued under the repo's tasks
// lock, so of two starts at once only one starts it. Any other task is reported as it stands and nothing starts
// (reportExisting); a --base other than the task's is refused.
func (h Host) restart(t workspace.Task, r located, o StartOptions, opts *driver.RunOptions) error {
	if retryOf(t, time.Now()) != retryStart {
		h.reportExisting(t, o.Surface)
		return nil
	}
	if o.Base != nil && o.Base.String() != t.Base {
		return sys.RefuseNoTry(fmt.Sprintf("task %s starts again from branch %s; nothing started\n  for another base, use another task name", t.Name, t.Base))
	}
	adm, busy, err := h.startSlot(o, r)
	if err != nil {
		return err
	}
	defer adm.Release()
	moved := false
	t, err = workspace.UpdateTask(h.C, t, func(cur *workspace.Task) {
		now := time.Now()
		if retryOf(*cur, now) != retryStart {
			return
		}
		s := workspace.TaskStatus{State: workspace.TaskRunning, Detail: "starting again: the last start's session never started", Updated: now.UTC().Truncate(time.Second)}
		if busy != nil {
			s.State, s.Detail = workspace.TaskQueued, queuedDetail(*busy)
		}
		cur.Status, cur.Issues, moved = s, slices.Clone(o.Issues), true
	})
	if err != nil {
		return err
	}
	if !moved {
		h.reportExisting(t, o.Surface)
		return nil
	}
	_, _ = fmt.Fprintf(h.Out, "task %s: its last session never started; starting it again\n", t.Name)
	workspace.NoteTaskStart(h.C, workspace.TaskAction{Root: r.root, Task: t, Surface: o.Surface}, string(opts.Tool), o.Model, opts.Yolo, o.Issues)
	return h.launch(t, r.here, r.root, o, adm, busy)
}

// located is where a task command runs: the work tree its repo argument names (here), the repo whose tasks that work
// tree names (root, Policy.TaskRepo: here, or its main checkout when here is a linked worktree with no [repo] table
// of its own, D-240), root's slug, and the policy that decided.
type located struct {
	here, root repo.Path
	parent     repo.Slug
	policy     *policy.Policy
}

// locate resolves the repo argument to where the task command runs.
func (h Host) locate(repoArg string) (located, error) {
	ctx := context.Background()
	here, err := repo.ResolveRepo(ctx, repoArg)
	if err != nil {
		return located{}, err
	}
	p, err := h.Policy()
	if err != nil {
		return located{}, err
	}
	root := p.TaskRepo(ctx, here)
	parent, err := repo.SlugOf(root)
	return located{here: here, root: root, parent: parent, policy: p}, err
}

// refuseQuarantinedHere refuses a start or a send run in a quarantined linked worktree whose tasks are its main
// checkout's: the main checkout's mark is checked where the task opens and its session runs, the worktree's only
// here (D-240).
func (h Host) refuseQuarantinedHere(r located) error {
	if r.here == r.root {
		return nil
	}
	slug, err := repo.SlugOf(r.here)
	if err != nil {
		return err
	}
	return workspace.RefuseQuarantined(h.C, slug)
}

// checkStart refuses what start must not begin: options the policy for the work tree the start ran in cannot give
// (the same table as the task's repo, Policy.TaskRepo), a session that could not work on its route (CheckRun), a host
// missing an image its session needs (SessionImages) and a prompt the scan flags. It returns the task's run options.
func (h Host) checkStart(o StartOptions, r located) (*driver.RunOptions, error) {
	if err := ghctx.CheckTaskIssues(o.Issues); err != nil {
		return nil, err
	}
	opts, err := emu.TaskOptions(r.policy, r.here.String(), o.Prompt, o.Tool, o.LeadTool, o.Model, o.Issues)
	if err != nil {
		return nil, err
	}
	if err := h.checkRun(r.root, opts); err != nil {
		return nil, err
	}
	if len(o.Issues) > 0 {
		if err := h.CheckIssues(r.policy, r.here.String(), opts); err != nil {
			return nil, err
		}
	}
	if err := h.SessionImages(); err != nil {
		return nil, err
	}
	return opts, h.scanPrompt(o.Prompt)
}

// checkRun is CheckRun, when the host has one.
func (h Host) checkRun(root repo.Path, o *driver.RunOptions) error {
	if h.CheckRun == nil {
		return nil
	}
	return h.CheckRun(root, o)
}

// startBase is the branch a new task starts from: o.Base, else the branch HEAD is on in the work tree the start ran
// in. That is root's own HEAD (nil: workspace.OpenTask reads it) unless here is a linked worktree of root, whose
// branch, a branch of root's too, is then named (D-240).
func startBase(o StartOptions, here, root repo.Path) (*repo.BranchName, error) {
	if o.Base != nil || here == root {
		return o.Base, nil
	}
	src, err := repo.ResolveSeedSource(context.Background(), here.String(), nil)
	if err != nil {
		return nil, err
	}
	if src.Branch() == "" {
		return nil, sys.Errorf("%s has a detached HEAD; name the branch task %s starts from", here, o.Name)
	}
	b, err := repo.ParseBranchName(src.Branch())
	return &b, err
}

// startSlot takes what the new task's runner will hold (emu.Admit). A host without room refuses the start, or with
// o.Wait queues it: busy is the refusal and nothing is held. A session that can never start is refused either way. The
// refusal's command names r.here, the work tree the start ran in: its branch is the new task's default base
// (startBase).
func (h Host) startSlot(o StartOptions, r located) (emu.Admission, *emu.NoRoom, error) {
	adm, err := h.admit(r.root, "task "+o.Name.String(), r.policy)
	busy := emu.NoRoom{}
	switch {
	case errors.As(err, &busy) && o.Wait:
		return emu.Admission{}, &busy, nil
	case errors.As(err, &busy):
		return emu.Admission{}, nil, sys.Refuse(busy.Error()+"; not started\n  emu task start --wait queues it", startTry(o, r.here))
	}
	return adm, nil, err
}

// admit is emu.Admit for a runner of a task of the repo at root: without waiting, all it needs of the host or
// emu.NoRoom.
func (h Host) admit(root repo.Path, holder string, p *policy.Policy) (emu.Admission, error) {
	room, err := h.room(root, holder)
	if err != nil {
		return emu.Admission{}, err
	}
	return emu.Admit(h.C.HostStateDir, p, holder, room)
}

// room is h.Room, nil without one.
func (h Host) room(root repo.Path, holder string) (driver.Room, error) {
	if h.Room == nil {
		return nil, nil
	}
	return h.Room(root, holder)
}

// taskHolder is what the runner of task t writes into the slots it holds.
func taskHolder(t workspace.Task) string { return t.Slug.String() + " task " + t.Name.String() }

// launch starts task t's runner on start options o, notes what the start should know (noteStart), and reports the
// task. With busy nil it hands the runner adm; otherwise the host has no room, and it records the task queued first (a
// restart has already) and starts a runner that waits (D-192).
func (h Host) launch(t workspace.Task, here, root repo.Path, o StartOptions, adm emu.Admission, busy *emu.NoRoom) error {
	ro := RunnerOptions{Prompt: o.Prompt, Tool: o.Tool, LeadTool: o.LeadTool, Model: o.Model}
	var extra []*os.File
	if busy == nil {
		if err := adm.Label(taskHolder(t)); err != nil {
			return err
		}
		extra = handDown(adm, &ro)
	} else {
		ro.Wait = true
		if _, err := workspace.UpdateTaskStatus(h.C, t, func(s *workspace.TaskStatus) {
			if s.State == "" {
				*s = workspace.TaskStatus{State: workspace.TaskQueued, Detail: queuedDetail(*busy)}
			}
		}); err != nil {
			return err
		}
	}
	h.noteStart(t, here, root)
	h.rotateLog(t)
	pid, err := h.Spawn(sys.Detached{Exe: h.Exe, Args: RunnerArgs(t, ro), Log: h.logPath(t), LogStdout: true, Extra: extra})
	if err != nil {
		h.settle(t, "cannot start the task's runner: "+err.Error(), true)
		return fmt.Errorf("cannot start the runner of task %s: %w", t.Name, err)
	}
	if t, err = workspace.UpdateTaskStatus(h.C, t, func(s *workspace.TaskStatus) { recordRunner(s, pid) }); err != nil {
		return err
	}
	h.report(t)
	if busy != nil && t.Status.State == workspace.TaskQueued {
		_, _ = fmt.Fprintf(h.Out, "%s; task %s is queued\n  to take it off the queue:\n%s\n",
			busy.Error(), t.Name, sys.TryLine("emu task cancel "+t.Name.String()+" "+sys.ShellQuote(root.String())))
	}
	return nil
}

// recordRunner records the runner launch started at pid in s, unless the runner recorded itself, or even its end,
// already: a task not yet started becomes running, and a queued or restarted one without a runner gets this one.
func recordRunner(s *workspace.TaskStatus, pid int) {
	start, ok, err := sys.StartOf(pid)
	switch {
	case err != nil || !ok:
	case s.State == "":
		*s = workspace.TaskStatus{State: workspace.TaskRunning, PID: pid, PIDStart: start}
	case (s.State == workspace.TaskQueued || s.State == workspace.TaskRunning) && s.PID == 0:
		s.PID, s.PIDStart = pid, start
	}
}

// noteStart says that task t is root's when here, the work tree the start ran in, is a linked worktree of root
// (D-240), and that here has changes the session will not see.
func (h Host) noteStart(t workspace.Task, here, root repo.Path) {
	if here != root {
		sys.Say(h.Out, sys.NoteLine, "task %s is recorded under %s, the main checkout of %s\n  it starts from branch %s",
			t.Name, root, here, t.Base)
	}
	if h.Dirty(here.String()) {
		sys.Say(h.Out, sys.NoteLine, "task %s does not see the uncommitted changes in %s\n  it starts from branch %s",
			t.Name, here, t.Base)
	}
}

// queuedDetail is the detail of a task queued on busy.
func queuedDetail(busy emu.NoRoom) string {
	return "queued: " + busy.Brief + "; the session starts when there is room"
}

// issueArgs is --issue N for each of ns: a start that repeats another's request has to name them again.
func issueArgs(ns []int) []string {
	args := make([]string, 0, 2*len(ns))
	for _, n := range ns {
		args = append(args, "--issue", strconv.Itoa(n))
	}
	return args
}

// startTry is the command that starts the task again.
func startTry(o StartOptions, root repo.Path) string {
	words := []string{"emu", "task", "start", o.Name.String()}
	if o.Base != nil {
		words = append(words, "--base", o.Base.String())
	}
	if o.Tool != "" {
		words = append(words, "--tool", string(o.Tool))
	}
	if o.Model != "" {
		words = append(words, "--model", o.Model)
	}
	words = append(words, issueArgs(o.Issues)...)
	words = append(words, "--prompt", "'<prompt>'", sys.ShellQuote(root.String()))
	return strings.Join(words, " ")
}

// scanPrompt refuses a prompt in which gitleaks finds a secret, or that it could not scan: the prompt is read by an
// untrusted session (rule R10, D-135), as text sent later with emu task send is. Without gitleaks the start goes on,
// saying so, as emu outbox does.
func (h Host) scanPrompt(prompt string) error { return h.scanText("prompt", "started", prompt) }

// scanText is the scan of text the session will read (what: "prompt" or "text"; nothing: what did not happen when it
// refuses, "started" or "sent").
func (h Host) scanText(what, nothing, text string) error {
	res := h.Scan(text)
	switch {
	case res.Skipped:
		sys.Say(h.Out, sys.NoteLine, "the %s was not scanned for secrets: gitleaks is not installed", what)
		return nil
	case res.Failure != "":
		return sys.RefuseNoTry("cannot scan the " + what + " for secrets (" + sys.SanitizeLine(res.Failure) + "); nothing " + nothing)
	case len(res.Findings) > 0:
		where := make([]string, len(res.Findings))
		for i, f := range res.Findings {
			where[i] = fmt.Sprintf("%s at line %d", sys.SanitizeLine(f.Rule), f.Line)
		}
		return sys.RefuseNoTry("gitleaks found a secret in the " + what + "; nothing " + nothing +
			"\n  " + strings.Join(where, ", ") + "\n  the task's untrusted session would read it")
	}
	return nil
}

// report prints the task's name and state as a reader should take it.
func (h Host) report(t workspace.Task) {
	_, _ = fmt.Fprintf(h.Out, "task %s: %s\n", t.Name, stateWord(t.Status.Current()))
}

// reportExisting is what start prints for a name the repo already has: the task as it stands, and that no session was
// started, with what to do instead. A start does not retry a task, except one whose session never started (restart):
// a new attempt takes a new name, or a send to a task retryOf lets send take. A caller on the control surface is not
// told to send to a task the owner cancelled (D-563).
func (h Host) reportExisting(t workspace.Task, surface workspace.Surface) {
	h.report(t)
	now := time.Now()
	cur := t.Status.CurrentAt(now)
	again := retryOf(t, now)
	var next string
	switch {
	case cur.State == workspace.TaskRunning || cur.State == "":
		next = "it is still running; wait for it"
	case cur.State == workspace.TaskQueued:
		next = "it is queued; wait for it"
	case surface == workspace.SurfaceControl && t.OwnerCancelled():
		next = "the owner cancelled it at a terminal, so only the owner continues it\n  ask before you start another task for its work"
	case cur.State == workspace.TaskWaiting:
		next = "it waits for an answer: send it text"
	case cur.State == workspace.TaskImported:
		next = "its work is imported: send a follow-up, or use another name for new work"
	case again == retrySend:
		next = "its last resumed session never started: send the text again"
	case again == retryResume && cur.Cancel:
		next = "it was cancelled: send it text to continue, or use another name"
	case again == retryResume:
		next = fmt.Sprintf("its session exited %d: send it text to continue, or use another name", *cur.Exit)
	default:
		next = "to try again, use another name"
	}
	_, _ = fmt.Fprintf(h.Out, "task %s already exists (%s): no new session was started\n  the prompt was not used; %s\n", t.Name, stateWord(cur), next)
}

func stateWord(s workspace.TaskStatus) string {
	if s.State == "" {
		return "not started"
	}
	return s.State
}

// settle records that task t ended with detail, unless its record already says it did. startFailed marks an end before
// the session started that a start or send may try again (TaskStatus.StartFailed, D-231); a cancel's mark stays and
// wins over it, so a cancelled task is never started again.
func (h Host) settle(t workspace.Task, detail string, startFailed bool) {
	ended := false
	cur, err := workspace.UpdateTaskStatus(h.C, t, func(s *workspace.TaskStatus) {
		if s.State == "" || s.State == workspace.TaskRunning || s.State == workspace.TaskQueued {
			*s = workspace.TaskStatus{State: workspace.TaskEnded, Detail: detail, Cancel: s.Cancel, StartFailed: startFailed && !s.Cancel}
			ended = true
		}
	})
	if err != nil {
		sys.Say(h.Out, sys.WarnLine, "cannot record the end of task %s: %v", t.Name, err)
		return
	}
	if ended {
		h.notify(t, cur.Status)
	}
}

// logPath is the runner's log: its own lines and the session's output, by the task's workspace slug, beside the
// schedule and watch logs.
func (h Host) logPath(t workspace.Task) string {
	return filepath.Join(h.LogDir, "emu-task-"+t.Slug.String()+".log")
}

// rotateLog rotates task t's log as a schedule tick rotates its own, before a new runner appends to it. A log that
// cannot be rotated stops nothing.
func (h Host) rotateLog(t workspace.Task) {
	if _, err := schedule.RotateLog(h.logPath(t)); err != nil {
		h.log(t, "cannot rotate the log: "+err.Error())
	}
}

// slotFD is the descriptor the runner finds its machine slot on, and sessionFD the one of the slot for its first
// session: the first and second of exec.Cmd.ExtraFiles.
const (
	slotFD    = 3
	sessionFD = 4
)

// RunnerArgs is the runner's command line: `emu --no-input task runner --slot-fd 3 [--session-fd 4] [--lead-tool T]
// [--tool T] [--model M] NAME REPO PROMPT`, with o.Wait (a queued start, D-192) `--wait` in place of the descriptors,
// or with o.Resume (text sent with emu task send) `emu --no-input task runner --slot-fd 3 [--session-fd 4] --resume
// [--base BRANCH] NAME REPO TEXT`. Only o.Prompt (the start prompt or the text), o.SessionFD, o.Wait, o.Resume, o.Base,
// o.LeadTool, o.Tool and o.Model are read; a resumed session takes its tool and model from the task's record.
func RunnerArgs(t workspace.Task, o RunnerOptions) []string {
	a := []string{"--no-input", "task", "runner", "--slot-fd", strconv.Itoa(slotFD)}
	if o.SessionFD > 0 {
		a = append(a, "--session-fd", strconv.Itoa(o.SessionFD))
	}
	if o.Wait {
		a = []string{"--no-input", "task", "runner", "--wait"}
	}
	if o.LeadTool != "" {
		a = append(a, "--lead-tool", string(o.LeadTool))
	}
	if o.Tool != "" {
		a = append(a, "--tool", string(o.Tool))
	}
	if o.Model != "" {
		a = append(a, "--model", o.Model)
	}
	if o.Resume {
		a = append(a, "--resume")
		if o.Base != nil {
			a = append(a, "--base", o.Base.Name)
		}
	}
	return append(a, t.Name.String(), t.Repo, o.Prompt)
}

// RunnerOptions is a parsed emu task runner.
type RunnerOptions struct {
	SlotFD int // 0: take what the task needs
	// SessionFD is the slot that start or send took for the runner's first session, handed down beside SlotFD; 0: none.
	SessionFD int
	Wait      bool // the task is queued: wait for room on the host instead of refusing (D-192)
	Resume    bool
	Base      *repo.BranchName // with Resume: the host branch the workspace is reset to first (emu task send --base, D-300)
	Name      repo.TaskName
	RepoArg   string
	Prompt    string    // the start prompt, or with Resume the text sent
	Tool      tool.Tool // a start's choice from the owner's task_tools ("": the policy tool); never with Resume
	Model     string    // likewise ("": the tool's default model)
	LeadTool  tool.Tool // StartOptions.LeadTool; never with Resume
}

// ParseRunner parses `emu task runner [--slot-fd N [--session-fd M] | --wait] [--lead-tool T] [--tool T] [--model M]
// [--resume [--base BRANCH]] NAME REPO PROMPT`.
func ParseRunner(args []string) (RunnerOptions, error) {
	o, args, err := parseRunnerOptions(args)
	if err != nil {
		return o, err
	}
	if len(args) != 3 {
		return o, sys.UsageError{}
	}
	name, err := repo.ParseTaskName(args[0])
	if err != nil {
		return o, sys.UsageError{Msg: err.Error()}
	}
	o.Name, o.RepoArg, o.Prompt = name, args[1], args[2]
	return o, nil
}

// parseRunnerOptions reads the runner's leading options, in the order RunnerArgs writes them, and returns the rest.
func parseRunnerOptions(args []string) (o RunnerOptions, rest []string, err error) {
	if o, args, err = parseRunnerSlot(args); err != nil {
		return o, nil, err
	}
	if o.LeadTool, args, err = parseRunnerTool("--lead-tool", args); err != nil {
		return o, nil, err
	}
	if o.Tool, args, err = parseRunnerTool("--tool", args); err != nil {
		return o, nil, err
	}
	if len(args) >= 2 && args[0] == "--model" {
		if o.Model, err = tool.ParseModel(args[1]); err != nil {
			return o, nil, err
		}
		args = args[2:]
	}
	if len(args) > 0 && args[0] == "--resume" {
		if o.LeadTool != "" || o.Tool != "" || o.Model != "" || o.Wait {
			return o, nil, sys.UsageError{Msg: "--resume takes its tool and model from the task's record and a slot from the send"}
		}
		o.Resume = true
		return parseRunnerBase(o, args[1:])
	}
	return o, args, nil
}

// parseRunnerTool reads a leading `flag T` and returns the rest; "" when args does not start with flag.
func parseRunnerTool(flag string, args []string) (tool.Tool, []string, error) {
	if len(args) < 2 || args[0] != flag {
		return "", args, nil
	}
	t, err := tool.ParseTool(args[1])
	return t, args[2:], err
}

// parseRunnerBase reads a resuming runner's optional `--base BRANCH` into o and returns the rest.
func parseRunnerBase(o RunnerOptions, args []string) (RunnerOptions, []string, error) {
	if len(args) < 2 || args[0] != "--base" {
		return o, args, nil
	}
	b, err := repo.ParseBranchName(args[1])
	if err != nil {
		return o, nil, sys.UsageError{Msg: err.Error()}
	}
	o.Base = &b
	return o, args[2:], nil
}

// parseRunnerSlot reads where the runner's slots come from: `--slot-fd N [--session-fd M]` (handed down), `--wait` (a
// queued task waits for them) or neither (it takes them). It returns the rest.
func parseRunnerSlot(args []string) (o RunnerOptions, rest []string, err error) {
	switch {
	case len(args) >= 2 && args[0] == "--slot-fd":
		n, err := strconv.Atoi(args[1])
		if err != nil || n < slotFD {
			return o, nil, sys.UsageError{Msg: "--slot-fd needs a descriptor number of at least 3"}
		}
		o, rest = RunnerOptions{SlotFD: n}, args[2:]
		if len(rest) >= 2 && rest[0] == "--session-fd" {
			if o.SessionFD, err = strconv.Atoi(rest[1]); err != nil || o.SessionFD <= n {
				return o, nil, sys.UsageError{Msg: "--session-fd needs a descriptor number above --slot-fd's"}
			}
			rest = rest[2:]
		}
		return o, rest, nil
	case len(args) > 0 && args[0] == "--wait":
		return RunnerOptions{Wait: true}, args[1:], nil
	}
	return o, args, nil
}

// Runner is the task's runner: it holds a machine slot and its first session's (those start handed down; with o.Wait
// ones it waits for, the task being queued; else ones it takes), records itself as the task's runner, runs the session,
// and then, as a schedule tick does, imports a clean run's work with no override (rule R8). A refused import leaves the
// task refused, paused until the owner's emu import --task succeeds; a session that failed, or that emu task cancel
// stopped, leaves it ended and imports nothing. The workspace stays in every case. A queued task that cancel took off
// the queue returns before it takes a slot. An import whose verify fails is followed by a session resumed on the
// failure, on the same slot, up to the repo's task_verify_retries (verifyRetry, D-624).
func Runner(h Host, o RunnerOptions) error {
	r, t, err := h.findTaskIn(o.RepoArg, o.Name)
	if err != nil {
		return err
	}
	root, p := r.root, r.policy
	h.notifyRoot = root.String()
	var adm emu.Admission
	if o.Wait {
		var queued bool
		if adm, p, queued, err = h.waitSlot(p, root, t); err != nil || !queued {
			return err
		}
	} else if adm, err = h.runnerSlot(o, p, root, t); err != nil {
		return err
	}
	defer adm.Release()
	if t, err = h.claim(t); err != nil {
		return err
	}
	if t.Status.Cancel {
		h.record(t, workspace.TaskStatus{State: workspace.TaskEnded, Detail: "cancelled (emu task cancel) before its session started", Cancel: true})
		return nil
	}
	h.log(t, "running the session")
	ctx := context.Background()
	opts, err := h.sessionOptions(ctx, p, root, t, o)
	if err != nil {
		h.record(t, workspace.TaskStatus{State: workspace.TaskEnded, Detail: "the session did not start: " + err.Error(), StartFailed: true})
		return err
	}
	if err := h.resetFor(t, o); err != nil {
		return err
	}
	opts.Held = adm.Session
	for {
		next, err := h.runAndImport(ctx, t, root, opts)
		if next == nil {
			return err
		}
		h.verifyRetries++
		t, opts = next.task, next.opts
		// A cancel that signalled this process while runAndImport still ignored the signal left only its mark.
		if cur, ok := workspace.FindTask(h.C, t.Parent, t.Name); ok && cur.Slug == t.Slug && cur.Status.Cancel {
			h.record(t, workspace.TaskStatus{State: workspace.TaskEnded, Detail: cancelledDetail, Cancel: true})
			return nil
		}
	}
}

// runAndImport runs task t's session on opts and settles the task, importing a clean run (afterSession), or returns the
// session to run next.
func (h Host) runAndImport(ctx context.Context, t workspace.Task, root repo.Path, opts *driver.RunOptions) (*resumption, error) {
	// The log sits on the host volume, so it gets one bounded copy of all the session and the import print, as a
	// schedule tick's does. The runner's own lines go to h.Out beside it, from this goroutine and the capture's.
	h.Out = &lockedWriter{w: h.Out}
	logged := schedule.NewSessionWriter(h.Out)
	capture := tool.NewCapture(opts.Tool, logged)
	opts.Stdout = capture
	// The id is recorded while the session runs, so a session that is stopped has it too.
	kept := false
	capture.OnID = func(id string) { kept = h.keepConversation(t, opts.Tool, id) }
	if _, err := workspace.UpdateTaskStatus(h.C, t, func(s *workspace.TaskStatus) {
		s.Deadline = time.Now().UTC().Add(time.Duration(opts.Timeout)).Truncate(time.Second)
	}); err != nil {
		h.log(t, "could not record the session's deadline: "+err.Error())
	}
	stopActivity := h.followActivity(t, capture)
	var rc int
	var reason string
	var err error
	if relayErr := h.relay(logged, func() { rc, reason, err = h.Session(ctx, t, opts) }); relayErr != nil {
		err = relayErr
	}
	opts.Held.Release() // a session that never took it; the import's verify run needs a slot of its own
	// The session is over: a cancel from here on leaves the runner to its import. Before the import has its objects the
	// cancel still ends the runner, with nothing imported; after that it only cuts the import's verify run short.
	ignored := make(chan os.Signal, 1)
	signal.Notify(ignored, syscall.SIGTERM, syscall.SIGHUP)
	if err := stopActivity(); err != nil {
		h.log(t, "could not keep the session's recent activity for emu task status: "+err.Error())
	}
	if id := capture.ID(); !kept {
		h.keepConversation(t, opts.Tool, id)
	}
	imported := h.Import
	h.Import = func(t workspace.Task) (err error) {
		if relayErr := h.relay(logged, func() { err = imported(t) }); relayErr != nil {
			return relayErr
		}
		return err
	}
	next, err := h.afterSession(t, root, opts, rc, reason, capture.Failure(), err)
	if next != nil {
		signal.Stop(ignored) // a cancel ends the next session as it ends the first
	}
	return next, err
}

// relay is h.Relay into logged, which it then flushes.
func (h Host) relay(logged *schedule.SessionWriter, f func()) error {
	defer logged.Flush()
	return h.Relay(logged, f)
}

// relayWait is how long relayStdio waits, once f returned, for a process f left holding the pipe.
const relayWait = 5 * time.Second

// relayStdio runs f with os.Stdout and os.Stderr replaced by a pipe copied to w, so that what this process prints, and
// what a child given either of them writes, reaches w. Only a runner, a process of its own, may use it: both are the
// whole process's.
func relayStdio(w io.Writer, f func()) error {
	r, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = r.Close() }()
		_, _ = io.Copy(w, r)
	}()
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = pw, pw
	defer func() {
		os.Stdout, os.Stderr = stdout, stderr
		_ = pw.Close()
		select {
		case <-done:
		case <-time.After(relayWait):
		}
	}()
	f()
	return nil
}

// lockedWriter is a log more than one goroutine writes lines to.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// sessionOptions are the options of the session the runner runs under ctx: the start prompt on the policy's tool, or
// with o.Resume the sent text on the tool the task's first session ran, resuming the conversation id its record holds.
// A first session records its tool in the task's record, which a resume reads, and the seeds: the commits the task's
// base branch and its trunk name now, which the session's workspace is seeded from moments later (D-193, D-220), the
// trunk as refs/remotes/origin/<trunk>. The trunk is the policy's base, else the branch origin/HEAD names
// (opts.Trunk, D-330); a repo with neither has none. A commit made on either branch in between seeds the workspace
// instead; the record then names an older commit of the branch, and a branch at that commit carries none of the
// task's work either.
func (h Host) sessionOptions(ctx context.Context, p *policy.Policy, root repo.Path, t workspace.Task, o RunnerOptions) (*driver.RunOptions, error) {
	if o.Resume {
		return emu.ResumeOptions(p, root.String(), tool.Tool(t.Tool), t.Model, t.Session, o.Prompt, t.Issues)
	}
	opts, err := emu.TaskOptions(p, root.String(), o.Prompt, o.Tool, o.LeadTool, o.Model, t.Issues)
	if err != nil {
		return nil, err
	}
	trunkBranch := p.Repo(root.String()).Base
	if trunkBranch == nil {
		opts.Trunk = repo.DefaultTrunk(ctx, root.String())
		trunkBranch = opts.Trunk
	}
	seed, trunk := branchCommit(root, t.Base), ""
	if trunkBranch != nil {
		trunk = branchCommit(root, trunkBranch.String())
	}
	if _, err := workspace.UpdateTask(h.C, t, func(cur *workspace.Task) {
		cur.Tool, cur.Model, cur.Seed, cur.TrunkSeed = string(opts.Tool), o.Model, seed, trunk
	}); err != nil {
		return nil, err
	}
	return opts, nil
}

// resetFor resets the checked-out branch of task t's workspace to host branch o.Base (h.Reset) before the session a
// send with --base resumes (nothing without one), and records the branch and the commit it named in the task's record
// (ResetBase, ResetSeed), so that a branch still at that commit reads as unchanged (D-300). A reset that fails leaves
// the task imported: only an imported task is reset (checkBase), and its imported commits are as they were.
func (h Host) resetFor(t workspace.Task, o RunnerOptions) error {
	if !o.Resume || o.Base == nil {
		return nil
	}
	base := o.Base.Name
	h.log(t, "resetting the workspace's checked-out branch to host branch "+base)
	commit, err := h.Reset(t, *o.Base)
	if err == nil {
		_, err = workspace.UpdateTask(h.C, t, func(cur *workspace.Task) { cur.ResetBase, cur.ResetSeed = base, commit })
	}
	if err != nil {
		err = fmt.Errorf("cannot reset the workspace to host branch %s: %w", base, err)
		h.undelivered(t, "the text sent was not delivered: "+err.Error())
	}
	return err
}

// undelivered leaves task t imported, with what the send replaced put back (SendUndelivered), in one write, and tells
// the owner the text was not delivered, unless the task was cancelled.
func (h Host) undelivered(t workspace.Task, detail string) {
	h.log(t, workspace.TaskImported+": "+detail)
	cancelled := false
	recorded, err := workspace.UpdateTask(h.C, t, func(cur *workspace.Task) {
		cancelled = cur.Status.Cancel
		cur.SendUndelivered()
		cur.Status = workspace.TaskStatus{State: workspace.TaskImported, Detail: detail, Updated: time.Now().UTC().Truncate(time.Second)}
	})
	if err != nil {
		h.log(t, "cannot record the end: "+err.Error())
		return
	}
	if !cancelled {
		h.notifyText(recorded, "the text sent was not delivered; the task is still imported")
	}
}

// branchCommit is the commit host branch names in the repo at root; "" when it names none.
func branchCommit(root repo.Path, branch string) string {
	out, _ := repo.Git(context.Background(), root.String(), "rev-parse", "--verify", "-q", "refs/heads/"+branch+"^{commit}")
	if out = strings.TrimSpace(out); repo.ObjectID.MatchString(out) {
		return out
	}
	return ""
}

// keepConversation records the conversation id the session's output carried (id, "" for none, as tool.Capture
// reads it) in the task's record, with the tool, for the next resume, and reports whether it did. A failure to record
// is logged and ends nothing: a task without an id only cannot be sent text.
func (h Host) keepConversation(t workspace.Task, tl tool.Tool, id string) bool {
	if id == "" || !tool.CanResume(tl) {
		return false
	}
	if _, err := workspace.UpdateTask(h.C, t, func(cur *workspace.Task) { cur.Tool, cur.Session = string(tl), id }); err != nil {
		h.log(t, "cannot record the session's conversation id: "+err.Error())
		return false
	}
	return true
}

// runnerSlot is what the runner holds: what start or send handed down at o.SlotFD and o.SessionFD, or what it takes
// itself.
func (h Host) runnerSlot(o RunnerOptions, p *policy.Policy, root repo.Path, t workspace.Task) (emu.Admission, error) {
	if o.SlotFD == 0 {
		adm, err := h.admit(root, taskHolder(t), p)
		if busy := (emu.NoRoom{}); errors.As(err, &busy) {
			return emu.Admission{}, sys.RefuseNoTry(busy.Error())
		}
		return adm, err
	}
	// Neither may reach the session's processes, which would hold it past the runner.
	var adm emu.Admission
	if o.SessionFD > 0 {
		adm.Session = slotfile.FromFD(o.SessionFD)
	}
	f := os.NewFile(uintptr(o.SlotFD), "machine-slot")
	if f == nil {
		return emu.Admission{}, sys.Errorf("no descriptor %d to take the machine slot from", o.SlotFD)
	}
	syscall.CloseOnExec(o.SlotFD)
	var err error
	if adm.Machine, err = machinecap.Adopt(h.C.HostStateDir, f); err != nil {
		adm.Release()
		return emu.Admission{}, err
	}
	if err := adm.Label(taskHolder(t)); err != nil {
		adm.Release()
		return emu.Admission{}, err
	}
	return adm, nil
}

// handDown is adm's files for a runner started with o (exec.Cmd.ExtraFiles), and sets o.SessionFD when it has one for
// the session.
func handDown(adm emu.Admission, o *RunnerOptions) []*os.File {
	extra := []*os.File{adm.Machine.File()}
	if f := adm.Session.File(); f != nil {
		o.SessionFD = sessionFD
		extra = append(extra, f)
	}
	return extra
}

// queuePoll is how often a queued task's runner tries to start. Each wait adds up to half as long again at random, so
// queued runners do not look in step.
const queuePoll = 2 * time.Second

// waitSlot is what a queued task's runner waits for (D-192, D-651). It records itself as the queued task's runner, then
// tries emu.Admit, the one check of every start and tick, every queuePoll until there is room. It holds nothing between
// two tries, so a queue never passes a limit. Each try reads the policy again, so a raised machine_cap or vm_mem
// applies; a policy that cannot be read keeps the last one read. It returns queued false, holding nothing, once the
// task is no longer queued (emu task cancel ended it, or it was removed) or another live runner waits for it; p is the
// policy of the last look.
func (h Host) waitSlot(p *policy.Policy, root repo.Path, t workspace.Task) (_ emu.Admission, _ *policy.Policy, queued bool, err error) {
	none := emu.Admission{}
	if queued, err = h.claimQueue(t); err != nil || !queued {
		return none, p, false, err
	}
	h.log(t, "queued: waiting for room on the host")
	failed := func(err error) (emu.Admission, *policy.Policy, bool, error) {
		h.settle(t, "the queued task cannot start: "+err.Error(), true)
		return none, p, false, err
	}
	var room driver.Room
	for looked := false; ; looked = true {
		cur, ok := workspace.FindTask(h.C, t.Parent, t.Name)
		if !ok || cur.Slug != t.Slug || cur.Status.State != workspace.TaskQueued {
			h.log(t, "left the queue before there was room (cancelled or removed); nothing started")
			return none, p, false, nil
		}
		latest, perr := h.Policy()
		if perr == nil {
			p = latest
		}
		if perr == nil || !looked {
			if room, err = h.room(root, taskHolder(t)); err != nil {
				return failed(err)
			}
		}
		adm, err := emu.Admit(h.C.HostStateDir, p, taskHolder(t), room)
		if err == nil {
			h.log(t, "the host has room")
			return adm, p, true, nil
		}
		if !errors.As(err, &emu.NoRoom{}) {
			return failed(err)
		}
		h.Sleep(queuePoll + rand.N(queuePoll/2))
	}
}

// claimQueue records this process as queued task t's runner. It returns false for a task that is no longer queued, or
// that another live runner already waits for.
func (h Host) claimQueue(t workspace.Task) (bool, error) {
	self := os.Getpid()
	start, ok, err := sys.StartOf(self)
	if err != nil || !ok {
		return false, fmt.Errorf("cannot read the runner's start time: %v", err)
	}
	claimed := false
	if _, err := workspace.UpdateTaskStatus(h.C, t, func(s *workspace.TaskStatus) {
		if s.State == workspace.TaskQueued && (s.PID == 0 || s.PID == self || !s.Live()) {
			s.PID, s.PIDStart = self, start
			claimed = true
		}
	}); err != nil {
		return false, err
	}
	if !claimed {
		h.log(t, "the task is no longer queued for this runner; nothing started")
	}
	return claimed, nil
}

// claim records this process as the task's runner. A task that ended, or that another live runner holds or waits for,
// is not started again.
func (h Host) claim(t workspace.Task) (workspace.Task, error) {
	self := os.Getpid()
	start, ok, err := sys.StartOf(self)
	if err != nil || !ok {
		return t, fmt.Errorf("cannot read the runner's start time: %v", err)
	}
	claimed := false
	t, err = workspace.UpdateTaskStatus(h.C, t, func(s *workspace.TaskStatus) {
		if s.State == "" || ((s.State == workspace.TaskRunning || s.State == workspace.TaskQueued) && (s.PID == self || !s.Live())) {
			*s = workspace.TaskStatus{State: workspace.TaskRunning, PID: self, PIDStart: start, Cancel: s.Cancel}
			claimed = true
		}
	})
	if err == nil && !claimed {
		err = sys.Errorf("task %s is %s; a runner does not start it again", t.Name, stateWord(t.Status.Current()))
	}
	return t, err
}

// afterSession settles the task once its session, run on opts, returned rc and the backend's end reason (err: it
// never ran); failure is the provider's error the tool's output ended on. A session that never started (err, or
// driver.SessionStartFailed) is marked so that the task can be tried again under its name (TaskStatus.StartFailed,
// D-231) and records no cause; one that ran and exited non-zero records the provider's cause, and send may continue it
// (TaskStatus.Resumable, D-280, D-281). A cancel's end keeps its mark, whatever the exit status, and send may continue
// it too (D-563). An imported task whose verify failed may instead go on: the resumption is its next session, and the
// task is then running, not settled.
func (h Host) afterSession(t workspace.Task, root repo.Path, opts *driver.RunOptions, rc int, reason string, failure tool.Failure, err error) (*resumption, error) {
	return h.settleSession(t, root, opts, rc, reason, failure, err)
}

// settleSession is afterSession's recording of the task's end.
// The guest's memory kill (opts.GuestOOM) goes in the same write as the settled state, so a reader never sees the
// task ended without it.
func (h Host) settleSession(t workspace.Task, root repo.Path, opts *driver.RunOptions, rc int, reason string, failure tool.Failure, err error) (*resumption, error) {
	oom := ""
	if opts != nil {
		oom = opts.GuestOOM
	}
	record := func(s workspace.TaskStatus) {
		s.GuestOOM = oom
		h.record(t, s)
	}
	cur, ok := workspace.FindTask(h.C, t.Parent, t.Name)
	switch {
	case !ok || cur.Slug != t.Slug:
		return nil, sys.Errorf("task %s (workspace %s) was removed while it ran", t.Name, t.Slug)
	case cur.Status.Cancel:
		record(workspace.TaskStatus{State: workspace.TaskEnded, Detail: cancelledDetail, Exit: exitOf(rc, err), Cancel: true})
		return nil, nil
	case err != nil:
		record(workspace.TaskStatus{State: workspace.TaskEnded, Detail: "the session did not start: " + err.Error(), StartFailed: true})
		return nil, err
	case driver.SessionStartFailed(rc):
		record(workspace.TaskStatus{State: workspace.TaskEnded, Detail: fmt.Sprintf("the session did not start (exit status %d)", rc), Exit: &rc, StartFailed: true})
		return nil, sys.ExitError{Code: rc}
	case rc != 0:
		end := workspace.TaskStatus{State: workspace.TaskEnded, Exit: &rc, EndReason: reason}
		if reason == "" { // a limit of emu's that ended the session is its cause, whatever the tool printed last
			end.Cause, end.RetryAt = failure.Cause, failure.RetryAt
		}
		end.Detail = exitedDetail(rc, reason, opts, end)
		record(end)
		return nil, sys.ExitError{Code: rc}
	}
	return h.settleClean(t, cur, root, rc, oom, record)
}

// settleClean settles task t, read as cur, after a session that exited 0 and was not cancelled then: it waits for an
// answer or is imported. Reading the handoff note takes long enough for a cancel to arrive, so the mark is read again
// after it; one that lands later still is record's to keep. After an import whose verify failed it returns the session
// to run next instead, when there is one (verifyRetry).
func (h Host) settleClean(t, cur workspace.Task, root repo.Path, rc int, oom string, record func(workspace.TaskStatus)) (*resumption, error) {
	waits := h.waits(cur)
	if after, ok := workspace.FindTask(h.C, t.Parent, t.Name); ok && after.Slug == t.Slug && after.Status.Cancel {
		record(workspace.TaskStatus{State: workspace.TaskEnded, Detail: cancelledDetail, Exit: &rc, Cancel: true})
		return nil, nil
	}
	if waits {
		h.wait(cur, rc, oom)
		return nil, nil
	}
	h.log(t, "the session exited 0; importing")
	if err := h.Import(t); err != nil {
		record(workspace.TaskStatus{State: workspace.TaskRefused, Detail: err.Error(), Exit: &rc})
		h.log(t, "the task is paused until the owner imports it")
		_, _ = fmt.Fprintln(h.Out, sys.TryLine(sys.SanitizeLine("emu import --task "+t.Name.String()+" "+sys.ShellQuote(root.String()))))
		return nil, err
	}
	if after, ok := workspace.FindTask(h.C, t.Parent, t.Name); ok && after.Slug == t.Slug {
		if next := h.verifyRetry(after, root); next != nil {
			return next, nil
		}
	}
	record(workspace.TaskStatus{State: workspace.TaskImported, Exit: &rc})
	return nil, nil
}

// waits reports whether the session that just exited 0 ended its turn to ask: its handoff note, the session's own and
// not an earlier one's (the digest recorded when a resume began, D-152), has a questions section, and the task's
// conversation can be resumed to take the answer. The note is the session's text and so is not trusted to hold the
// task for long: a waiting task reads as ended at workspace.WaitingCap (D-151). A task that cannot be answered is not held; it
// is imported as before, and the log says why.
func (h Host) waits(t workspace.Task) bool {
	raw, err := h.Handoff(t)
	switch {
	case err != nil:
		h.log(t, "cannot read the handoff note, so the task is not held for questions: "+err.Error())
		return false
	case t.EarlierNote(ghctx.NoteDigest(raw), time.Now()), !ghctx.HasQuestions(raw):
		return false
	case !tool.CanResume(tool.Tool(t.Tool)) || t.Session == "":
		h.log(t, "the handoff note asks questions, but the task's conversation cannot be resumed (tool "+t.Tool+
			", conversation id recorded: "+strconv.FormatBool(t.Session != "")+"); importing instead")
		return false
	}
	return true
}

// wait records that task t's session ended its turn with questions: it holds no runner, no session and no machine
// slot, and the work is not imported until the session's end settles it, by emu task send, the waiting cap or the
// owner's emu import --task.
func (h Host) wait(t workspace.Task, rc int, guestOOM string) {
	h.record(t, workspace.TaskStatus{State: workspace.TaskWaiting, Detail: "the agent's handoff note asks questions: emu task result shows them, emu task send answers", Exit: &rc, GuestOOM: guestOOM})
}

// exitedDetail is the detail of a task whose session exited rc, naming the reason the backend ended it (a driver.End*
// string) and the limit that applied, so the caller can tell a kill from a failure of the tool, or else the provider's
// error the tool ended on (end's Cause and RetryAt, D-281). Every reason and cause is one of emu's own words, never the
// session's text.
func exitedDetail(rc int, reason string, o *driver.RunOptions, end workspace.TaskStatus) string {
	why := ""
	switch reason {
	case "":
		why = causeWhy(end.Cause, end.RetryAt)
		reason = end.Cause
	case driver.EndDeadline:
		why = "the session reached its time limit of " + o.Timeout.String() + " (timeout)"
	case driver.EndIdle:
		why = "the tool wrote nothing for " + o.IdleTimeout.String() + " (idle_timeout)"
	case driver.EndDiskFloor:
		why = "free disk space fell below " + o.MinFree.String() + " (min_free)"
	case driver.EndOOM:
		switch {
		case o.OOMCap != nil && o.OOMCap.Default:
			why = "the default memory cap of " + o.OOMCap.Size.String() + " (mem)"
		case o.OOMCap != nil:
			why = "the memory cap of " + o.OOMCap.Size.String() + " (mem)"
		case o.Mem != nil: // a backend that did not name its cap
			why = "the memory cap of " + o.Mem.String() + " (mem)"
		default:
			why = "the memory cap (mem)"
		}
	case driver.EndSignal:
		why = "emu was told to stop (SIGTERM or SIGHUP)"
	case driver.EndEgressLost:
		why = "the macOS VM's network route went away"
	case driver.EndVMExited:
		why = "the macOS VM ended during the session"
	default:
		why = "ended by emu"
	}
	if why == "" {
		return fmt.Sprintf("the session exited %d; nothing imported", rc)
	}
	return fmt.Sprintf("the session exited %d (%s: %s); nothing imported", rc, reason, why)
}

// causeWhy says what a provider error cause means, with the retry time when the tool's output gave one; "" for no
// cause.
func causeWhy(cause string, retryAt time.Time) string {
	var why string
	switch cause {
	case tool.CauseRateLimit:
		why = "the model provider refused requests for its rate or usage limit"
	case tool.CauseProvider:
		why = "the model provider failed or was overloaded"
	default:
		return ""
	}
	if !retryAt.IsZero() {
		why += ", retry after " + retryAt.UTC().Format(time.RFC3339)
	}
	return why
}

// exitOf is the exit status of a session that ran, nil for one that never did (err).
func exitOf(rc int, err error) *int {
	if err != nil {
		return nil
	}
	return &rc
}

// cancelledDetail is the detail of a task emu task cancel ended.
const cancelledDetail = "cancelled (emu task cancel)"

// record writes s as the task's status, replacing what it held, logs the state and detail written, and notifies the
// owner (notify). A cancel the record already held keeps the task from notifying, turns a waiting status into an ended
// one, and keeps an ended task cancelled, never StartFailed, when the cancel came after the caller read the record. An
// imported or refused status stands: the import's refs may be written.
func (h Host) record(t workspace.Task, s workspace.TaskStatus) {
	cancelled := false
	recorded, err := workspace.UpdateTaskStatus(h.C, t, func(cur *workspace.TaskStatus) {
		cancelled = cur.Cancel
		if cancelled && s.State == workspace.TaskWaiting {
			s.State, s.Detail = workspace.TaskEnded, cancelledDetail
		}
		if cancelled && s.State == workspace.TaskEnded {
			s.Cancel, s.StartFailed = true, false
		}
		*cur = s
	})
	h.log(t, strings.TrimSpace(s.State+": "+s.Detail))
	if err != nil {
		h.log(t, "cannot record the end: "+err.Error())
		return
	}
	s = recorded.Status
	s.Cancel = s.Cancel || cancelled
	h.notify(t, s)
}

// log prints one timestamped runner line on the runner's log.
func (h Host) log(t workspace.Task, msg string) {
	_, _ = fmt.Fprintf(h.Out, "%s emu task %s: %s\n", time.Now().UTC().Format(time.RFC3339), t.Name, sys.SanitizeLine(msg))
}

// cancelWait is how long cancel waits for the runner to stop its session: docker stop's grace, the session record and
// the workspace's release.
const cancelWait = 90 * time.Second

// CancelOptions is a parsed emu task cancel.
type CancelOptions struct {
	Name    repo.TaskName
	RepoArg string
	Surface workspace.Surface // what called, for the session record; the zero value is the terminal
}

// cancelTask applies f to the status of task t under the repo's tasks lock and, when f reports that it cancelled the
// task, records which surface's cancel it was (Task.NoteCancel, D-563) and the time.
func (h Host) cancelTask(t workspace.Task, by workspace.Surface, f func(*workspace.TaskStatus) bool) (workspace.Task, error) {
	return workspace.UpdateTask(h.C, t, func(cur *workspace.Task) {
		if f(&cur.Status) {
			cur.NoteCancel(by)
			cur.Status.Updated = time.Now().UTC().Truncate(time.Second)
		}
	})
}

// Cancel stops task o.Name's session and keeps its workspace, which stays importable with emu import --task. It asks
// the runner to stop (SIGTERM, which emu run turns into the session's end) after marking the task cancelled, so the
// runner imports nothing, and waits for it to exit. A queued task is taken off the queue (cancelQueued), and a waiting
// one, or one that is starting or running with no runner recorded yet, is ended at once (cancelUnheld). Any other task
// is left as it is, but the owner's cancel of one the lead agent cancelled makes that cancel the owner's, so that the
// lead cannot continue it (D-563).
func Cancel(h Host, o CancelOptions) error {
	root, t, err := h.findTask(o.RepoArg, o.Name)
	if err != nil {
		return err
	}
	parent := t.Parent
	importTry := "emu import --task " + t.Name.String() + " " + sys.ShellQuote(root.String())
	now := time.Now()
	switch state := t.Status.CurrentAt(now).State; {
	case state == workspace.TaskQueued:
		return h.cancelQueued(t, o, root)
	case state == workspace.TaskWaiting || unrecorded(t, now):
		return h.cancelUnheld(t, o, root, importTry)
	}
	if !t.Status.Live() {
		if t.Status.State == workspace.TaskRunning || t.Status.State == workspace.TaskQueued {
			h.settle(t, t.Status.Current().Detail, t.Status.Current().StartFailed)
		}
		t, _ = workspace.FindTask(h.C, parent, o.Name)
		return h.cancelStopped(t, o, root)
	}
	run := t.Status
	if t, err = h.cancelTask(t, o.Surface, func(s *workspace.TaskStatus) bool { s.Cancel, s.StartFailed = true, false; return true }); err != nil {
		return err
	}
	workspace.NoteTaskCancel(h.C, workspace.TaskAction{Root: root, Task: t, Surface: o.Surface})
	if err := syscall.Kill(run.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("cannot signal the runner of task %s (pid %d): %w", t.Name, run.PID, err)
	}
	for waited := time.Duration(0); run.Live() && waited < cancelWait; waited += 250 * time.Millisecond {
		h.Sleep(250 * time.Millisecond)
	}
	if run.Live() {
		return sys.Refuse(fmt.Sprintf("the runner of task %s (pid %d) is still stopping its session after %s", t.Name, run.PID, cancelWait),
			"emu task cancel "+t.Name.String()+" "+sys.ShellQuote(root.String()))
	}
	// A runner stopped before its session began dies of the signal without recording why.
	h.settle(t, cancelledDetail, false)
	t, _ = workspace.FindTask(h.C, parent, o.Name)
	_, _ = fmt.Fprintf(h.Out, "task %s: %s; its workspace is kept\n%s\n", t.Name, stateWord(t.Status.Current()), sys.TryLine(importTry))
	return nil
}

// unrecorded reports whether task t, at now, is starting or running with no runner recorded that a cancel could signal:
// a start opened it and has not recorded its runner (past startingGrace it left none, retryOf), or a send or a restart
// moved it to running and has not.
func unrecorded(t workspace.Task, now time.Time) bool {
	switch t.Status.CurrentAt(now).State {
	case "":
		return retryOf(t, now) != retryStart
	case workspace.TaskRunning:
		return t.Status.PID == 0
	}
	return false
}

// cancelStopped reports that task t has nothing to stop. The owner's cancel of a task the lead agent cancelled is
// recorded all the same: the cancel is then the owner's, and the lead cannot continue the task (D-563).
func (h Host) cancelStopped(t workspace.Task, o CancelOptions, root repo.Path) error {
	held := ""
	if o.Surface != workspace.SurfaceControl && t.Status.Cancel && !t.OwnerCancelled() {
		var err error
		if t, err = h.cancelTask(t, o.Surface, func(s *workspace.TaskStatus) bool { return s.Cancel }); err != nil {
			return err
		}
		if t.OwnerCancelled() {
			workspace.NoteTaskCancel(h.C, workspace.TaskAction{Root: root, Task: t, Surface: o.Surface})
			held = "; the lead agent had cancelled it, and now only you can continue it"
		}
	}
	_, _ = fmt.Fprintf(h.Out, "task %s: %s; nothing to stop%s\n", t.Name, stateWord(t.Status.Current()), held)
	return nil
}

// cancelQueued takes queued task t off the queue (D-192). It records the task ended under the repo's tasks lock, so its
// runner, which holds no slot while queued, can no longer claim it, then stops that runner with SIGTERM and waits for
// it to exit. Nothing ran, so no slot is freed and there is no work to import. A task whose runner took a slot in the
// meantime is running, and is cancelled as a running task is.
func (h Host) cancelQueued(t workspace.Task, o CancelOptions, root repo.Path) error {
	var run workspace.TaskStatus
	moved := false
	if _, err := h.cancelTask(t, o.Surface, func(s *workspace.TaskStatus) bool {
		if s.State == workspace.TaskQueued {
			run, moved = *s, true
			*s = workspace.TaskStatus{State: workspace.TaskEnded, Detail: "cancelled (emu task cancel) while queued; its session never started", Cancel: true}
		}
		return moved
	}); err != nil {
		return err
	}
	if !moved {
		return Cancel(h, o)
	}
	workspace.NoteTaskCancel(h.C, workspace.TaskAction{Root: root, Task: t, Surface: o.Surface})
	// A runner that start has not recorded yet (no pid) finds the task ended at its first look and exits.
	if run.Live() {
		if err := syscall.Kill(run.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("cannot signal the queued runner of task %s (pid %d): %w", t.Name, run.PID, err)
		}
		for waited := time.Duration(0); run.Live() && waited < cancelWait; waited += 250 * time.Millisecond {
			h.Sleep(250 * time.Millisecond)
		}
		if run.Live() {
			return sys.Refuse(fmt.Sprintf("the queued runner of task %s (pid %d) has not exited after %s; the task is ended and will not start", t.Name, run.PID, cancelWait),
				"emu task status "+t.Name.String()+" "+sys.ShellQuote(root.String()))
		}
	}
	_, _ = fmt.Fprintf(h.Out, "task %s: ended; taken off the queue, so nothing ran\n", t.Name)
	return nil
}

// cancelUnheld ends task t, which has no runner to signal, and keeps its workspace: a waiting one, which holds no
// session, or one that is starting or running with no runner recorded yet, which that runner then does not claim
// (claim). A task that moved on in the meantime is cancelled as it then stands.
func (h Host) cancelUnheld(t workspace.Task, o CancelOptions, root repo.Path, importTry string) error {
	moved := false
	if _, err := h.cancelTask(t, o.Surface, func(s *workspace.TaskStatus) bool {
		why := ""
		switch {
		case s.State == workspace.TaskWaiting:
			why = "while waiting for an answer"
		case s.State == "" || s.State == workspace.TaskRunning && s.PID == 0:
			why = "before its session started"
		default:
			return false
		}
		*s = workspace.TaskStatus{State: workspace.TaskEnded, Detail: "cancelled (emu task cancel) " + why, Exit: s.Exit, Cancel: true}
		moved = true
		return true
	}); err != nil {
		return err
	}
	if !moved {
		return Cancel(h, o)
	}
	workspace.NoteTaskCancel(h.C, workspace.TaskAction{Root: root, Task: t, Surface: o.Surface})
	_, _ = fmt.Fprintf(h.Out, "task %s: ended; its workspace is kept\n%s\n", t.Name, sys.TryLine(importTry))
	return nil
}
