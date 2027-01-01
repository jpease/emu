package workspace

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// Task is one task workspace of a repo (docs/design/host-tasks.md section 4.3, D-134): an emu workspace of its own,
// keyed by the repo and the task's name, with its own clone, HOME, records and import refs, and no directory in the
// host repo. Every backend, lock and record keys it by Slug, as a repo's own workspace is keyed by the repo's slug.
type Task struct {
	Name    repo.TaskName
	Repo    string    // the host repo's root, as git reported it when the task was opened
	Parent  repo.Slug // the host repo's own slug
	Slug    repo.Slug // the task workspace: repo.TaskSlug(Parent, Name, a new suffix)
	Base    string    // the host branch the workspace is seeded from
	Created time.Time
	Status  TaskStatus
	// Tool is the agent tool the task's first session ran, which later sessions resume (emu task send, #271); "" before
	// that session starts. Session is that tool's conversation id, recorded as soon as its structured output gives it,
	// while the session still runs, and kept for the next resume; "" until a session printed one. It is the tool's text: check it before use
	// (tool.ParseSessionID). StaleNote is the SHA-256 (hex) of the handoff note that was in HOME when the latest resumed
	// session started: a note that still has that digest when the session ends is the earlier session's, not its own.
	Tool, Session, StaleNote string
	// Model is the model the task's first session ran on when a caller picked one (emu task start --model, D-154); ""
	// for the tool's default. Later sessions resume on the same model.
	Model string
	// Seed is the commit Base named on the host when the task's first session started, which seeds its workspace (a
	// resumed session keeps the clone); "" before then, and for a task started before emu recorded it. TrunkSeed is the
	// commit the repo's policy base (the trunk, seeded beside Base as refs/remotes/origin/<base>) named then; "" when the
	// policy sets no base, and for a task started before emu recorded it. A branch the task's import brings back at
	// either commit is a seed unchanged, not the task's work (D-193, D-220): AtSeed.
	Seed, TrunkSeed string
	// ResetBase is the host branch the latest emu task send --base reset the workspace's checked-out branch to, and
	// ResetSeed the commit it named then (#71, D-300); both "" for a task never reset. A branch at ResetSeed holds none
	// of the task's work either: AtSeed.
	ResetBase, ResetSeed string
	// CancelBy is which surface's emu task cancel last stopped the task, "" for none since the latest send. It lives
	// here, not in Status, so that it outlasts every later status, the owner's import included: OwnerCancelled.
	CancelBy Surface
	// Issues are the numbers of the repo's issues_repo issues the caller named at start (emu task start --issue,
	// task_start issues, D-522): never their text. Every session of the task stages them afresh as $EMU_CONTEXT/issue-N.md.
	Issues []int
	// Before is what the latest emu task send replaced in this record, kept until it is known whether that send ran a
	// session; nil before the first send and after an undelivered one.
	Before *BeforeSend
}

// BeforeSend is the StaleNote and CancelBy a task had before emu task send replaced them.
type BeforeSend struct {
	StaleNote string  `json:"stale_note,omitempty"`
	CancelBy  Surface `json:"cancel_by,omitempty"`
}

// BeginSend records that a send begins at now, with digest as the version of the note in HOME: a cancel that stopped
// the task is over. It reads the status the send finds, so it runs before the status changes. After a send that never
// ran a session, the note to withhold stays the one that send found.
func (t *Task) BeginSend(digest string, now time.Time) {
	before := &BeforeSend{StaleNote: t.StaleNote, CancelBy: t.CancelBy}
	if t.Before != nil && t.Status.CurrentAt(now).StartFailed {
		before.StaleNote = t.Before.StaleNote
	}
	t.Before = before
	t.StaleNote, t.CancelBy = digest, ""
}

// SendUndelivered puts back what BeginSend replaced, for a send whose text never reached a session. A cancel that
// arrived meanwhile is kept, and the owner's hold always wins. Without a BeforeSend it does nothing.
func (t *Task) SendUndelivered() {
	if t.Before == nil {
		return
	}
	t.StaleNote = t.Before.StaleNote
	if t.CancelBy == "" || t.Before.CancelBy == SurfaceTerminal {
		t.CancelBy = t.Before.CancelBy
	}
	t.Before = nil
}

// EarlierNote reports whether the handoff note with digest is one an earlier session wrote, as a reader takes the task
// at now. While the task is StartFailed the latest send ran no session, so only what was stale before it is.
func (t Task) EarlierNote(digest string, now time.Time) bool {
	stale := t.StaleNote
	if t.Before != nil && t.Status.CurrentAt(now).StartFailed {
		stale = t.Before.StaleNote
	}
	return stale != "" && stale == digest
}

// AtSeed reports whether commit is one the task's workspace was seeded with (Seed or TrunkSeed) or reset to
// (ResetSeed): a branch at it holds none of the task's work, whatever its name. A task with no recorded seed has none,
// and no commit is at it.
func (t Task) AtSeed(commit string) bool {
	return commit != "" && (commit == t.Seed || commit == t.TrunkSeed || commit == t.ResetSeed)
}

// NoteCancel sets CancelBy for a cancel from surface by (the zero value is the terminal). The owner's cancel stays the
// owner's when the control surface cancels too.
func (t *Task) NoteCancel(by Surface) {
	if by != SurfaceControl {
		t.CancelBy = SurfaceTerminal
	} else if t.CancelBy == "" {
		t.CancelBy = SurfaceControl
	}
}

// OwnerCancelled reports whether the owner's own cancel, at a terminal, stopped t and no send has resumed it since: the
// control surface must not resume it (D-563). A cancelled task whose record does not say who cancelled it (one from
// before emu recorded it) counts as the owner's.
func (t Task) OwnerCancelled() bool {
	return t.CancelBy != SurfaceControl && (t.CancelBy != "" || t.Status.Cancel)
}

// RefPrefix is where emu import writes the task's branches: refs/agent/<Slug>/. Two tasks, a task and its repo's own
// workspace, and a task and an earlier one of the same name never share it (docs/design/host-tasks.md section 4.3).
func (t Task) RefPrefix() string { return "refs/agent/" + t.Slug.String() + "/" }

// The task states of docs/design/host-tasks.md section 4.4.
const (
	TaskQueued   = "queued"   // the start found no room on the host; its runner waits for it (emu task start --wait, D-192)
	TaskRunning  = "running"  // the runner emu task start left behind holds the task
	TaskWaiting  = "waiting"  // the session ended its turn to ask a question and waits for the answer (emu task send, #271)
	TaskEnded    = "ended"    // the session ended without an import: a failure, cancel, or a runner that died
	TaskImported = "imported" // the session ended cleanly and its work was imported
	TaskRefused  = "refused"  // the session ended cleanly and the import refused; paused until the owner imports
)

// TaskStatus is where a task stands, kept in its record (docs/design/host-tasks.md section 4.6). Only emu writes it;
// Detail can quote an import refusal, which names paths the session wrote, so it is session text (rule R1).
type TaskStatus struct {
	State    string        `json:"state,omitempty"` // one of the Task* states; "" for a task never started
	Detail   string        `json:"detail,omitempty"`
	PID      int           `json:"pid,omitempty"` // the runner, while queued or running
	PIDStart sys.ProcStart `json:"pid_start,omitempty"`
	// Cancel is set while emu task cancel asks the runner to stop (it imports nothing), and stays set on the ended
	// status of a task a cancel ended. Task.CancelBy says who may resume it (D-563).
	Cancel bool `json:"cancel,omitempty"`
	// Exit is the tool's exit status once its session ran; nil while it runs and for a session that never started.
	Exit *int `json:"exit,omitempty"`
	// EndReason is why the backend ended the session (a driver.End* reason: oom, idle-timeout, ...); "" when the tool
	// exited on its own or the session never ran.
	EndReason string `json:"end_reason,omitempty"`
	// Cause is the model provider's error the session ended on, as the tool's structured output reported it
	// (tool.CauseRateLimit or tool.CauseProvider, D-281); "" for any other end. RetryAt is when that output said the
	// provider takes requests again; zero when it did not say. Both are read from session text.
	Cause   string    `json:"cause,omitempty"`
	RetryAt time.Time `json:"retry_at,omitzero"`
	Updated time.Time `json:"updated,omitzero"`
	// GuestOOM is the fact that a Linux VM session's guest kernel killed processes for memory, read from the session's
	// console at its teardown (D-521): "the guest kernel killed 1 process for memory (oxlint)". "" when none was seen,
	// for a session on another route and for a record from before it existed. It is set in the write that settles the
	// session, never after it. It is parsed from console output the guest writes, so the guest can spoof it: a hint
	// to a reader, not proof of a kill.
	GuestOOM string `json:"guest_oom,omitempty"`
	// Deadline is when the running session's own deadline (--timeout) ends it; zero until the runner has started the
	// session, and again once the state moves on.
	Deadline time.Time `json:"deadline,omitzero"`
	// StartFailed marks an ended task whose session never started for a reason of emu's or the machine's (a proxy that
	// did not come up, docker refusing the container, a runner that could not start or died while queued), not a
	// cancel: emu task start may start it again under its name, or send sends again to one with a conversation (D-231).
	// Its Exit, when set, is docker's 125 or 127, not the tool's, so it is never Resumable.
	StartFailed bool `json:"start_failed,omitempty"`
}

// runnerAlive reports whether the process at pid is the one started at start.
func runnerAlive(pid int, start sys.ProcStart) bool {
	now, ok, err := sys.StartOf(pid)
	return err == nil && ok && now == start
}

// Live reports whether s is queued or running and its runner still runs: the same pid with the same start time.
func (s TaskStatus) Live() bool {
	return (s.State == TaskQueued || s.State == TaskRunning) && s.PID > 0 && runnerAlive(s.PID, s.PIDStart)
}

// Resumable reports whether s, as a reader takes it, is a task that a cancel ended (D-563), whatever its exit status, or
// one whose session ran and exited non-zero by itself or by a limit of emu's (D-280), and not a session that never
// started (StartFailed, D-231): emu task send resumes its conversation on the same workspace, as it does a waiting
// task's, once the task has a conversation id. A task whose runner died without recording an end, with no cancel, has
// no exit status and is not resumable.
func (s TaskStatus) Resumable() bool {
	return s.State == TaskEnded && !s.StartFailed && (s.Cancel || s.Exit != nil && *s.Exit != 0)
}

// WaitingCap is how long a task waits for an answer: a waiting task whose last word is older than this reads as ended
// (docs/design/host-tasks.md sections 4.4 and 5.4). A waiting task holds no session, key or machine slot, since a
// resume starts a new session for each answer, so the cap bounds how long the question stays answerable, and it is
// shorter than a session's deadline.
const WaitingCap = time.Hour

// resumeGrace is how long a task that emu task send moved to running, or that emu task start queued, before its
// runner recorded itself, still counts as running or queued.
const resumeGrace = time.Minute

// Current is s as a reader should take it now (CurrentAt).
func (s TaskStatus) Current() TaskStatus { return s.CurrentAt(time.Now()) }

// CurrentAt is s as a reader should take it at now: a running or queued task whose runner is gone ended without
// recording why (a task a send just moved to running, or a start just queued, has no runner yet, which it gets a minute
// to record; a running task that recorded none by then ran no session and is StartFailed, unless cancelled), and a waiting task past WaitingCap ended without an answer.
func (s TaskStatus) CurrentAt(now time.Time) TaskStatus {
	switch {
	case (s.State == TaskRunning || s.State == TaskQueued) && s.PID == 0 && now.Sub(s.Updated) <= resumeGrace:
		// moved by a send or queued by a start; its runner has not recorded itself yet
	case s.State == TaskQueued && !s.Live():
		s.State, s.Detail, s.PID, s.PIDStart, s.StartFailed = TaskEnded, "the task's runner exited while it was queued; its session never started", 0, 0, true
	case s.State == TaskRunning && s.PID == 0:
		s.State, s.Detail, s.StartFailed = TaskEnded, "the session did not start: no runner was recorded for it", !s.Cancel
	case s.State == TaskRunning && !s.Live():
		s.State, s.Detail, s.PID, s.PIDStart = TaskEnded, "the task's runner exited without recording an end", 0, 0
	case s.State == TaskWaiting && now.Sub(s.Updated) > WaitingCap:
		s.State, s.Detail = TaskEnded, "no answer came within the waiting cap of "+WaitingCap.String()+"; the workspace is kept"
	}
	return s
}

// taskRecord is a Task as $EMU_STATE/tasks/<parent>/<name>.json holds it. Only emu writes it.
type taskRecord struct {
	Name    string      `json:"name"`
	Repo    string      `json:"repo"`
	Parent  string      `json:"parent"`
	Slug    string      `json:"slug"`
	Base    string      `json:"base"`
	Created time.Time   `json:"created"`
	Status  *TaskStatus `json:"status,omitempty"`
	// Tool, Session, StaleNote, Model, Seed, TrunkSeed, ResetBase, ResetSeed, Issues and CancelBy are Task's fields of the
	// same names.
	Tool      string  `json:"tool,omitempty"`
	Session   string  `json:"session,omitempty"`
	StaleNote string  `json:"stale_note,omitempty"`
	Model     string  `json:"model,omitempty"`
	Seed      string  `json:"seed,omitempty"`
	TrunkSeed string  `json:"trunk_seed,omitempty"`
	ResetBase string  `json:"reset_base,omitempty"`
	ResetSeed string  `json:"reset_seed,omitempty"`
	Issues    []int   `json:"issues,omitempty"`
	CancelBy  Surface `json:"cancel_by,omitempty"`
	// Before is Task's field of the same name.
	Before *BeforeSend `json:"before_send,omitempty"`
}

func tasksDir(c *config.Config) string { return filepath.Join(c.StateDir, "tasks") }

func taskPath(c *config.Config, parent repo.Slug, name repo.TaskName) string {
	return filepath.Join(tasksDir(c), parent.String(), name.String()+".json")
}

// parseTask reads a task record found at <parent>/<name>.json and refuses one that names another place, a slug that
// is not this task's, or a base that is not a branch name.
func parseTask(b []byte, parent repo.Slug, name repo.TaskName) (Task, error) {
	var r taskRecord
	bad := sys.Errorf("bad task record %s/%s", parent, name)
	if err := json.Unmarshal(b, &r); err != nil || r.Parent != parent.String() || r.Name != name.String() || !filepath.IsAbs(r.Repo) {
		return Task{}, bad
	}
	slug, err := repo.ParseSlug(r.Slug)
	if err != nil || !repo.IsTaskSlugOf(slug, parent, name) {
		return Task{}, bad
	}
	if !validRecordRefs(r) {
		return Task{}, bad
	}
	t := Task{Name: name, Repo: r.Repo, Parent: parent, Slug: slug, Base: r.Base, Created: r.Created, Tool: r.Tool, Session: r.Session,
		StaleNote: r.StaleNote, Model: r.Model, Seed: r.Seed, TrunkSeed: r.TrunkSeed, ResetBase: r.ResetBase, ResetSeed: r.ResetSeed,
		Issues: r.Issues, CancelBy: r.CancelBy, Before: r.Before}
	if r.Status != nil {
		switch r.Status.State {
		case "", TaskQueued, TaskRunning, TaskWaiting, TaskEnded, TaskImported, TaskRefused:
			t.Status = *r.Status
		default:
			return Task{}, bad
		}
	}
	return t, nil
}

// validRecordRefs is whether r's base is a branch name, its seeds are object ids, its reset base is empty or a branch
// name, and its issue numbers are positive, at most ghctx.MaxTaskIssues and distinct.
func validRecordRefs(r taskRecord) bool {
	if _, err := repo.ParseBranchName(r.Base); err != nil {
		return false
	}
	for _, s := range []string{r.Seed, r.TrunkSeed, r.ResetSeed} {
		if s != "" && !repo.ObjectID.MatchString(s) {
			return false
		}
	}
	if _, err := repo.ParseBranchName(r.ResetBase); r.ResetBase != "" && err != nil {
		return false
	}
	return !slices.ContainsFunc(r.Issues, func(n int) bool { return n <= 0 }) && ghctx.CheckTaskIssues(r.Issues) == nil
}

func writeTask(c *config.Config, t Task) error {
	rec := taskRecord{Name: t.Name.String(), Repo: t.Repo, Parent: t.Parent.String(), Slug: t.Slug.String(), Base: t.Base,
		Created: t.Created, Tool: t.Tool, Session: t.Session, StaleNote: t.StaleNote, Model: t.Model, Seed: t.Seed, TrunkSeed: t.TrunkSeed,
		ResetBase: t.ResetBase, ResetSeed: t.ResetSeed, Issues: t.Issues, CancelBy: t.CancelBy, Before: t.Before}
	if t.Status != (TaskStatus{}) {
		rec.Status = &t.Status
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	p := taskPath(c, t.Parent, t.Name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return config.WriteAtomic(p, b, 0o600)
}

// UpdateTaskStatus applies f to the status of task t as its record holds it now, under the repo's tasks lock, and
// writes it back with the time. It refuses when the record is gone or now names another workspace (the task was
// removed, and perhaps its name reused), so a runner never writes over a later task's status.
func UpdateTaskStatus(c *config.Config, t Task, f func(*TaskStatus)) (Task, error) {
	return updateTask(c, t, func(cur *Task) {
		f(&cur.Status)
		cur.Status.Updated = time.Now().UTC().Truncate(time.Second)
	})
}

// UpdateTask applies f to task t as its record holds it now, status and tool fields alike, under the repo's tasks
// lock, with the refusals of UpdateTaskStatus. It stamps nothing: f sets Status.Updated itself when it changes the
// state.
func UpdateTask(c *config.Config, t Task, f func(*Task)) (Task, error) {
	return updateTask(c, t, f)
}

func updateTask(c *config.Config, t Task, f func(*Task)) (Task, error) {
	l, err := lockTasks(c, t.Parent)
	if err != nil {
		return Task{}, err
	}
	defer l.release()
	cur, ok := FindTask(c, t.Parent, t.Name)
	if !ok || cur.Slug != t.Slug {
		return Task{}, sys.Errorf("task %s (workspace %s) no longer exists", t.Name, t.Slug)
	}
	f(&cur)
	return cur, writeTask(c, cur)
}

// TasksOf is every task of the repo whose slug is parent, by name. A malformed record counts as absent.
func TasksOf(c *config.Config, parent repo.Slug) []Task {
	entries, err := os.ReadDir(filepath.Join(tasksDir(c), parent.String()))
	if err != nil {
		return nil
	}
	var out []Task
	for _, e := range entries {
		base, ok := strings.CutSuffix(e.Name(), ".json")
		name, err := repo.ParseTaskName(base)
		if !ok || err != nil || !e.Type().IsRegular() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(tasksDir(c), parent.String(), e.Name()))
		if err != nil {
			continue
		}
		if t, err := parseTask(b, parent, name); err == nil {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name.String() < out[j].Name.String() })
	return out
}

// LoadTasks is every repo's tasks, keyed by the task workspace's slug.
func LoadTasks(c *config.Config) map[repo.Slug]Task {
	out := map[repo.Slug]Task{}
	entries, err := os.ReadDir(tasksDir(c))
	if err != nil {
		return out
	}
	for _, e := range entries {
		parent, err := repo.ParseSlug(e.Name())
		if err != nil || !e.IsDir() {
			continue
		}
		for _, t := range TasksOf(c, parent) {
			out[t.Slug] = t
		}
	}
	return out
}

// TaskOf is the task whose workspace slug is s, if s is one.
func TaskOf(c *config.Config, s repo.Slug) (Task, bool) {
	t, ok := LoadTasks(c)[s]
	return t, ok
}

// FindTask is the task named name of the repo whose slug is parent, if it has one.
func FindTask(c *config.Config, parent repo.Slug, name repo.TaskName) (Task, bool) {
	for _, t := range TasksOf(c, parent) {
		if t.Name == name {
			return t, true
		}
	}
	return Task{}, false
}

// tasksLock is held while a repo's set of tasks changes or is marked: opening a task, and quarantining the repo, so
// no task opens between the quarantine's mark and its list of the tasks to mark.
type tasksLock struct{ f *os.File }

func (l tasksLock) release() { _ = l.f.Close() }

// lockTasks takes parent's tasks lock, waiting for it: each holder does a few file reads and writes.
func lockTasks(c *config.Config, parent repo.Slug) (tasksLock, error) {
	p := filepath.Join(c.TmpDir, "locks", parent.String()+".tasks.lock")
	f, err := lockFile(p, true)
	if err != nil {
		return tasksLock{}, fmt.Errorf("cannot lock the tasks of %s: %w", parent, err)
	}
	return tasksLock{f: f}, nil
}

// lockFile opens path (making its directory) and takes an exclusive flock on it, waiting for it when wait is set, or
// failing with syscall.EWOULDBLOCK when it is not.
func lockFile(path string, wait bool) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// OpenTask returns the task named name of the repo at root, making it when there is none (docs/design/host-tasks.md
// sections 4.2 and 4.3). The name is the idempotency key: a task that exists is returned as it is, with made false,
// and base is not looked at. A new task gets a new workspace slug, so a new clone, a new empty HOME and a new ref
// namespace, even when an earlier task of that name was removed; it is seeded from base (nil: the branch HEAD is on),
// which must be a branch of the host repo, by the first session as emu run --branch seeds. OpenTask writes the task's
// records under $EMU_STATE and nothing in the host repo. A quarantined repo opens no task, and neither does a repo
// whose own workspace's record names another repository at root (refuseOtherRepo).
func OpenTask(c *config.Config, root repo.Path, name repo.TaskName, base *repo.BranchName) (t Task, made bool, err error) {
	return OpenTaskWithIssues(c, root, name, base, nil)
}

// OpenTaskWithIssues is OpenTask for a task that names issues (Task.Issues): a new task's record is written once,
// with them, so no failure between the record and its issues leaves a task that has none. A task that exists is
// returned as it is, its issues untouched.
func OpenTaskWithIssues(c *config.Config, root repo.Path, name repo.TaskName, base *repo.BranchName, issues []int) (t Task, made bool, err error) {
	parent, err := repo.SlugOf(root)
	if err != nil {
		return Task{}, false, err
	}
	l, err := lockTasks(c, parent)
	if err != nil {
		return Task{}, false, err
	}
	defer l.release()
	prev, have := LoadRecords(c)[parent]
	if err := prev.refuseQuarantined(parent); err != nil {
		return Task{}, false, err
	}
	if t, ok := FindTask(c, parent, name); ok {
		return t, false, nil
	}
	roots, err := repo.RootCommits(context.Background(), root.String())
	if err != nil {
		return Task{}, false, err
	}
	if have {
		if err := prev.refuseOtherRepo(parent, name, root, roots); err != nil {
			return Task{}, false, err
		}
	}
	src, err := repo.ResolveSeedSource(context.Background(), root.String(), base)
	if err != nil {
		return Task{}, false, err
	}
	if src.Branch() == "" {
		return Task{}, false, sys.Errorf("%s has a detached HEAD; name the branch task %s starts from", root, name)
	}
	if _, err := repo.ParseBranchName(src.Branch()); err != nil {
		return Task{}, false, err
	}
	slug, err := newTaskSlug(c, root, parent, name)
	if err != nil {
		return Task{}, false, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := writeRecord(c, slug, wsRecord{Repo: root.String(), Roots: roots, LastUsed: now}); err != nil {
		return Task{}, false, err
	}
	t = Task{Name: name, Repo: root.String(), Parent: parent, Slug: slug, Base: src.Branch(), Created: now, Issues: slices.Clone(issues)}
	if err := writeTask(c, t); err != nil {
		return Task{}, false, err
	}
	return t, true, nil
}

// refuseOtherRepo refuses to open task name when r, the record of the repo's own workspace parent, names another
// repository than the one at root, whose root commits are roots: a new clone at the path, or the same repo with its history
// rewritten since that workspace was seeded. The task would get a workspace of its own, but the repo's tasks are
// keyed under parent, and emu rm and emu quarantine of parent cover them, so the old repository's record goes first.
// The refusal says so and names emu rm of that workspace, the step that unblocks the start, and emu rm --archive,
// which saves the old workspaces' commits first (D-320); emu run --fresh, which Admit's refusal names, starts a
// session in the repo's own workspace that a task start does not ask for (D-250).
func (r wsRecord) refuseOtherRepo(parent repo.Slug, name repo.TaskName, root repo.Path, roots string) error {
	if _, err := repo.CheckIdentity(context.Background(), parent, r.Repo, r.Roots, root.String(), roots); err == nil {
		return nil
	}
	return sys.Refuse(fmt.Sprintf("task %s was not started: the repo's workspace %s is for a different repository\n"+
		"  seeded from %s; emu rm deletes it and the repo's tasks\n  emu rm --archive DIR %s saves their commits first",
		name, parent, r.Repo, parent), "emu rm "+parent.String())
}

// newTaskSlug draws a task workspace slug that nothing on the host has used: no record, no outbox, reviewed or HOME
// manifest file, no other task, and no ref under refs/agent/<slug>/ in the host repo.
func newTaskSlug(c *config.Config, root repo.Path, parent repo.Slug, name repo.TaskName) (repo.Slug, error) {
	taken := LoadTasks(c)
	for range 16 {
		var b [repo.TaskSuffixLen / 2]byte
		if _, err := rand.Read(b[:]); err != nil {
			return repo.Slug{}, err
		}
		slug, err := repo.TaskSlug(parent, name, hex.EncodeToString(b[:]))
		if err != nil {
			return repo.Slug{}, err
		}
		if _, used := taken[slug]; used || slugUsed(c, slug) {
			continue
		}
		refs, err := repo.Git(context.Background(), root.String(), "for-each-ref", "--count=1", "--format=%(refname)", "refs/agent/"+slug.String()+"/")
		if err != nil {
			return repo.Slug{}, sys.Errorf("cannot list the refs of %s", root)
		}
		if strings.TrimSpace(refs) == "" {
			return slug, nil
		}
	}
	return repo.Slug{}, sys.Errorf("cannot find an unused workspace name for task %s", name)
}

// slugUsed reports whether the host keeps any record for slug.
func slugUsed(c *config.Config, slug repo.Slug) bool {
	for _, p := range []string{recordPath(c, slug), OutboxRecordPath(c, slug), ReviewedRecordPath(c, slug), PublishedRecordPath(c, slug),
		HomeManifestPath(c, slug), CloneManifestPath(c, slug)} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// QuarantineRepo is emu quarantine's mark on the repo at root (slug parent) and on every task workspace
// (docs/design/host-tasks.md section 4.3) and named workspace it has. It holds the repo's tasks lock, so a task OpenTask opens is either marked
// here or refused by the repo's mark. It returns the repo's mark and the tasks it covered; a task it could not mark
// is in the error, after the others are marked.
func QuarantineRepo(c *config.Config, parent repo.Slug, root repo.Path) (Quarantine, []Task, error) {
	l, err := lockTasks(c, parent)
	if err != nil {
		return Quarantine{}, nil, err
	}
	defer l.release()
	q, err := SetQuarantine(c, parent, root)
	if err != nil {
		return Quarantine{}, nil, err
	}
	tasks := TasksOf(c, parent)
	var errs []error
	for _, t := range tasks {
		if _, err := SetQuarantine(c, t.Slug, root); err != nil {
			errs = append(errs, sys.Errorf("cannot quarantine task %s (workspace %s): %v", t.Name, t.Slug, err))
		}
	}
	for _, s := range NamedSlugs(c, parent) {
		if _, err := SetQuarantine(c, s, root); err != nil {
			errs = append(errs, sys.Errorf("cannot quarantine workspace %s: %v", s, err))
		}
	}
	return q, tasks, errors.Join(errs...)
}

// RemoveUnquarantined runs destroy on w unless w is quarantined, and with drop then drops its records. It holds the
// tasks lock of w's repo, under which QuarantineRepo marks, so no mark is set between the check and the deletion.
func RemoveUnquarantined(c *config.Config, w Info, destroy func() error, drop bool) (quarantined bool, err error) {
	parent := cmp.Or(w.Parent, w.Slug)
	l, err := lockTasks(c, parent)
	if err != nil {
		return false, err
	}
	defer l.release()
	if _, q := Quarantined(c, w.Slug); q {
		return true, nil
	}
	if err := destroy(); err != nil {
		return false, err
	}
	if drop {
		DropRecords(c, w.Slug)
	}
	return false, nil
}

// AnyQuarantined reports whether a workspace whose slug covers accepts is quarantined.
func AnyQuarantined(c *config.Config, covers func(repo.Slug) bool) bool {
	for slug, r := range LoadRecords(c) {
		if r.Quarantine != nil && covers(slug) {
			return true
		}
	}
	return false
}

// UnlessQuarantined runs f unless AnyQuarantined. It holds the tasks lock of the repo parent, under which
// QuarantineRepo marks, so no mark is set between the check and what f does.
func UnlessQuarantined(c *config.Config, parent repo.Slug, covers func(repo.Slug) bool, f func() error) (quarantined bool, err error) {
	l, err := lockTasks(c, parent)
	if err != nil {
		return false, err
	}
	defer l.release()
	if AnyQuarantined(c, covers) {
		return true, nil
	}
	return false, f()
}

// LiftRepoQuarantine removes the marks QuarantineRepo set: the repo's, refused as LiftQuarantine refuses when there is
// none, then each task workspace's and named workspace's.
func LiftRepoQuarantine(c *config.Config, parent repo.Slug) error {
	l, err := lockTasks(c, parent)
	if err != nil {
		return err
	}
	defer l.release()
	if err := LiftQuarantine(c, parent); err != nil {
		return err
	}
	var errs []error
	for _, t := range TasksOf(c, parent) {
		if _, ok := Quarantined(c, t.Slug); ok {
			errs = append(errs, LiftQuarantine(c, t.Slug))
		}
	}
	for _, s := range NamedSlugs(c, parent) {
		if _, ok := Quarantined(c, s); ok {
			errs = append(errs, LiftQuarantine(c, s))
		}
	}
	return errors.Join(errs...)
}

// TaskBackend is what CleanTasks needs from the backends; emu passes its drivers.
type TaskBackend interface {
	// Live names what still uses slug's workspaces beyond their lock (running sessions), on every backend.
	Live(slug repo.Slug) ([]string, error)
	// Work is what removing t's workspaces would lose, over every backend that holds one.
	Work(t Task) WorkState
	// Destroy removes the clone and HOME of idle's workspaces on every backend.
	Destroy(idle Idle) error
}

// TaskCleanup is CleanTasks' outcome for one task: removed, kept with the reason, or failed.
type TaskCleanup struct {
	Task Task
	Kept string // why the workspace stays; "" when it was removed or Err is set
	Err  error
}

// Removed reports whether the task's workspace and records are gone.
func (r TaskCleanup) Removed() bool { return r.Kept == "" && r.Err == nil }

// CleanTasks removes each task workspace of the repo whose slug is parent that is idle and holds no work the host
// lacks, as gc removes a workspace (D-065, D-131): its clone, its HOME and its records, which frees the name. One
// in use, quarantined, or holding unimported work or work that cannot be measured stays. force removes a workspace
// holding work: it is the owner's flag, which no task verb passes (docs/design/host-tasks.md rule R8).
func CleanTasks(c *config.Config, parent repo.Slug, b TaskBackend, force bool) []TaskCleanup {
	tasks := TasksOf(c, parent)
	out := make([]TaskCleanup, len(tasks))
	for i, t := range tasks {
		out[i] = cleanTask(c, t, b, force)
	}
	return out
}

// TaskRemoval is the removal of every task workspace of one repo, planned: each is proved idle and, unless archived,
// holding no unimported work, and held (its workspace lock, and the repo's tasks lock) until Remove or Release.
type TaskRemoval struct {
	c     *config.Config
	b     TaskBackend
	tasks []Task
	locks []*Lock
	idles []Idle
	tl    tasksLock
}

// PlanTaskRemoval is the first half of emu rm of the repo whose slug is parent (D-156): it removes nothing, and
// refuses, naming every task in the way, when any task is running or in use, or holds work emu import has not brought
// back or that cannot be measured. A quarantine mark does not stop it: the mark goes with the workspace. The refusal
// is the same with --force: --force of the repo does not discard a task's work (D-065, D-131). With archive (emu rm
// --archive, which saves every planned task's branches before Remove, D-320) the work is not measured and does not
// refuse. The caller must Release the plan or Remove it.
func PlanTaskRemoval(c *config.Config, parent repo.Slug, b TaskBackend, archive bool) (*TaskRemoval, error) {
	p, kept, err := planTasks(c, parent, b, nil, archive)
	if err != nil {
		return nil, err
	}
	if len(kept) > 0 {
		p.Release()
		return nil, keptRefusal(kept, "emu rm --force does not discard a task's work")
	}
	return p, nil
}

// TaskKept is a task a removal plan leaves alone: why (it is running, in use, or holds unimported work), with the
// command that helps.
type TaskKept struct {
	Task     Task
	Why, Try string
}

// PlanTasksRemoval plans, as PlanTaskRemoval does without archive, the removal of the tasks named names of the repo
// whose slug is parent, as their records stand once the repo's tasks lock is held (emu task forget, #98): each is
// proved idle and holding no unimported work, and held until Remove or Release. A task in the way is returned in kept
// instead of refusing the plan; a name with no task left is kept too. The caller must Release the plan or Remove it.
func PlanTasksRemoval(c *config.Config, parent repo.Slug, b TaskBackend, names []repo.TaskName) (*TaskRemoval, []TaskKept, error) {
	return planTasks(c, parent, b, names, false)
}

// planTasks is the plan of PlanTaskRemoval (names nil: every task) and PlanTasksRemoval, with the tasks in the way
// in kept.
func planTasks(c *config.Config, parent repo.Slug, b TaskBackend, names []repo.TaskName, archive bool) (*TaskRemoval, []TaskKept, error) {
	tl, err := lockTasks(c, parent)
	if err != nil {
		return nil, nil, err
	}
	p := &TaskRemoval{c: c, b: b, tl: tl}
	ts := TasksOf(c, parent)
	var kept []TaskKept
	for _, n := range names {
		if !slices.ContainsFunc(ts, func(t Task) bool { return t.Name == n }) {
			kept = append(kept, TaskKept{Task: Task{Name: n, Parent: parent}, Why: "no longer exists"})
		}
	}
	for _, t := range ts {
		if names != nil && !slices.Contains(names, t.Name) {
			continue
		}
		lock, idle, why, try, err := planTask(c, t, b, archive)
		if err != nil {
			p.Release()
			return nil, nil, err
		}
		if why != "" {
			kept = append(kept, TaskKept{Task: t, Why: why, Try: try})
			continue
		}
		p.tasks, p.locks, p.idles = append(p.tasks, t), append(p.locks, lock), append(p.idles, idle)
	}
	return p, kept, nil
}

// keptRefusal refuses a removal for the tasks in kept, naming each with why and the first command given; after says
// what else holds.
func keptRefusal(kept []TaskKept, after string) error {
	what := make([]string, len(kept))
	try := ""
	for i, k := range kept {
		what[i] = fmt.Sprintf("task %s (workspace %s) %s", k.Task.Name, k.Task.Slug, k.Why)
		if try == "" {
			try = k.Try
		}
	}
	return sys.Refuse(strings.Join(what, "\n")+"\nnothing was removed; "+after, try)
}

// planTask proves t removable and holds its workspace lock, or says why not (why, with the command that helps). With
// archive, t's work is not measured.
func planTask(c *config.Config, t Task, b TaskBackend, archive bool) (lock *Lock, idle Idle, why, try string, err error) {
	cancel := "emu task cancel " + t.Name.String() + " " + sys.ShellQuote(t.Repo)
	if t.Status.Live() {
		return nil, Idle{}, "is " + t.Status.State, cancel, nil
	}
	lock, err = LockWorkspace(c, t.Slug)
	var live LiveError
	if errors.As(err, &live) {
		return nil, Idle{}, "is in use", cancel, nil
	}
	if err != nil {
		return nil, Idle{}, "", "", err
	}
	running, err := b.Live(t.Slug)
	if err != nil {
		lock.Release()
		return nil, Idle{}, "", "", err
	}
	if idle, err = ProveIdle(lock, running); err != nil {
		lock.Release()
		return nil, Idle{}, "is in use", cancel, nil
	}
	if archive {
		return lock, idle, "", "", nil
	}
	if st := b.Work(t); !st.Clean() {
		lock.Release()
		why, try = unimportedTask(c, t, st)
		return nil, Idle{}, why, try, nil
	}
	return lock, idle, "", "", nil
}

// unimportedTask is planTask's refusal of t holding work st: emu import --task brings it back, unless t's record names
// another repository than the one at t.Repo (a new clone at the path, or history rewritten since), which that import
// refuses; emu rm --archive then saves it before the removal (D-320). Neither saves a nested repository, so a task
// holding nothing else is sent to --force.
func unimportedTask(c *config.Config, t Task, st WorkState) (why, try string) {
	why = "holds unimported work: " + st.String()
	switch {
	case st.Unknown != "":
		why = "holds work that cannot be measured: " + st.Unknown
	case !st.Importable():
		return why + "\n  emu import cannot bring nested repositories back; --force deletes them", "emu rm --force " + t.Slug.String()
	}
	if other, err := OtherRepo(c, t.Slug, repo.Path{Root: t.Repo}); err == nil && other != "" {
		return why + "\n  seeded from " + other + ", a different repository than the one there now\n" +
				"  emu import --task cannot bring it back; emu rm --archive DIR saves it first",
			"emu rm --archive '<dir>' " + t.Parent.String()
	}
	return why, "emu import --task " + t.Name.String() + " " + sys.ShellQuote(t.Repo)
}

// Tasks is the tasks Remove will remove.
func (p *TaskRemoval) Tasks() []Task { return p.tasks }

// Idles is the proof, for each of Tasks in order, that its workspace is idle and held.
func (p *TaskRemoval) Idles() []Idle { return p.idles }

// Release gives up the locks without removing anything.
func (p *TaskRemoval) Release() {
	for _, l := range p.locks {
		l.Release()
	}
	p.locks = nil
	p.tl.release()
}

// Retain leaves in the plan only the tasks keep reports true of, releasing the workspace locks of the others; the
// repo's tasks lock stays held.
func (p *TaskRemoval) Retain(keep func(Task) bool) {
	n := 0
	for i, t := range p.tasks {
		if !keep(t) {
			p.locks[i].Release()
			continue
		}
		p.tasks[n], p.locks[n], p.idles[n] = t, p.locks[i], p.idles[i]
		n++
	}
	p.tasks, p.locks, p.idles = p.tasks[:n], p.locks[:n], p.idles[:n]
}

// Remove destroys each planned task's workspaces and drops its records, its quarantine mark with them, and releases
// the locks. A task whose workspaces could not be destroyed keeps its records; the others are removed.
func (p *TaskRemoval) Remove() []TaskCleanup { return p.RemoveEach(nil) }

// RemoveEach is Remove with before run for each task first, its locks and the repo's tasks lock still held: a task
// before fails for keeps its workspace and records, with that error in its TaskCleanup.
func (p *TaskRemoval) RemoveEach(before func(Task) error) []TaskCleanup {
	defer p.Release()
	out := make([]TaskCleanup, len(p.tasks))
	for i, t := range p.tasks {
		out[i] = TaskCleanup{Task: t}
		if before != nil {
			if err := before(t); err != nil {
				out[i].Err = err
				continue
			}
		}
		if err := p.b.Destroy(p.idles[i]); err != nil {
			out[i].Err = err
			continue
		}
		DropRecords(p.c, t.Slug)
	}
	return out
}

func cleanTask(c *config.Config, t Task, b TaskBackend, force bool) TaskCleanup {
	r := TaskCleanup{Task: t}
	// A task emu task start just left to its runner, or queued, holds no workspace lock until its session starts.
	if t.Status.Live() {
		r.Kept = t.Status.State
		return r
	}
	lock, err := LockWorkspace(c, t.Slug)
	var live LiveError
	switch {
	case errors.As(err, &live):
		r.Kept = "in use"
		return r
	case err != nil:
		r.Err = err
		return r
	}
	defer lock.Release()
	if _, q := Quarantined(c, t.Slug); q {
		r.Kept = "quarantined"
		return r
	}
	running, err := b.Live(t.Slug)
	if err != nil {
		r.Err = err
		return r
	}
	idle, err := ProveIdle(lock, running)
	if err != nil {
		r.Kept = "in use"
		return r
	}
	if st := b.Work(t); !force && !st.Clean() {
		r.Kept = "unimported work: " + st.String()
		return r
	}
	// The tasks lock keeps OpenTask from returning the task while its workspace and records go.
	l, err := lockTasks(c, t.Parent)
	if err != nil {
		r.Err = err
		return r
	}
	defer l.release()
	if err := b.Destroy(idle); err != nil {
		r.Err = err
		return r
	}
	DropRecords(c, t.Slug)
	return r
}

// reviewedLanded reports whether every commit emu review --branch recorded for t's branches (importer's
// reviewedRecord) is landed: an ancestor of the host repo's HEAD (docs/design/host-tasks.md section 4.5). No record
// is true; a record or repo that cannot be read is false, so the record is kept.
func reviewedLanded(c *config.Config, t Task) bool {
	b, err := os.ReadFile(ReviewedRecordPath(c, t.Slug))
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	var r struct {
		Branches map[string]struct {
			SHA string `json:"sha"`
		} `json:"branches"`
	}
	if err != nil || json.Unmarshal(b, &r) != nil {
		return false
	}
	for _, e := range r.Branches {
		if !repo.ObjectID.MatchString(e.SHA) {
			return false
		}
		if _, err := repo.Git(context.Background(), t.Repo, "merge-base", "--is-ancestor", e.SHA, "HEAD"); err != nil {
			return false
		}
	}
	return true
}
