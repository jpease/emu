package emu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/importer"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// QuarantineOptions is the parsed emu quarantine command line.
type QuarantineOptions struct {
	RepoArg string
	Lift    bool // --lift: remove the mark
}

// holderWait bounds how long emu quarantine waits for a signalled emu command to let go of the workspace: a macOS VM
// session exports its clone as it ends.
const holderWait = 2 * time.Minute

// Quarantine freezes a repo's workspaces after a suspected compromise: it marks them, its task and named workspaces'
// included, quarantined first, so nothing new starts and no new task opens, then stops the emu command holding each workspace
// (a session's emu run, an import) and any session container left running, and deletes nothing. With Lift it
// removes the marks, which needs a person at a terminal.
func Quarantine(c *config.Config, o QuarantineOptions) error {
	root, err := repopkg.ResolveRepo(context.Background(), o.RepoArg)
	if err != nil {
		return err
	}
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		return err
	}
	if o.Lift {
		return liftQuarantine(c, sys.StdConsole(), root, slug)
	}
	q, tasks, err := quarantine(c, root, slug, stopRepo)
	if q.Since.IsZero() {
		return err
	}
	printQuarantined(os.Stdout, c, root, slug, tasks, q)
	return err
}

// quarantine marks the repo at root (slug) and every task workspace (docs/design/host-tasks.md section 4.3) and
// named workspace of it, records the quarantine, then stops what uses each of those workspaces with stop. A zero mark means nothing was
// marked; otherwise the error holds every task that could not be marked and everything that could not be stopped.
func quarantine(c *config.Config, root repopkg.Path, slug repopkg.Slug, stop func(*config.Config, repopkg.Slug) error) (workspace.Quarantine, []workspace.Task, error) {
	q, tasks, markErr := workspace.QuarantineRepo(c, slug, root)
	if q.Since.IsZero() {
		return q, nil, markErr
	}
	workspace.NoteSession(c, workspace.SessionEvent{Event: workspace.EventQuarantine, Repo: root.String(), Slug: slug.String()})
	errs := []error{markErr, stop(c, slug)}
	for _, t := range tasks {
		errs = append(errs, stop(c, t.Slug))
	}
	for _, s := range workspace.NamedSlugs(c, slug) {
		errs = append(errs, stop(c, s))
	}
	return q, tasks, errors.Join(errs...)
}

// liftQuarantine removes the marks of slug and its task and named workspaces once a person at con's terminal agrees. A program
// driving emu (a lead agent) may quarantine, never lift: the refusal names the session record, not the lift.
func liftQuarantine(c *config.Config, con sys.Console, root repopkg.Path, slug repopkg.Slug) error {
	if _, ok := workspace.Quarantined(c, slug); !ok {
		return workspace.LiftQuarantine(c, slug) // its refusal
	}
	review := "emu log " + sys.ShellQuote(root.String())
	if err := con.OverrideAttended("emu quarantine --lift", "no policy allows it unattended", review); err != nil {
		return err
	}
	ok, err := con.Ask(fmt.Sprintf("Lift the quarantine of %s? Runs, imports and schedules use it again.", root))
	if err != nil {
		return err
	}
	if !ok {
		return sys.Errorf("nothing changed; %s stays quarantined", root)
	}
	if err := workspace.LiftRepoQuarantine(c, slug); err != nil {
		return err
	}
	workspace.NoteSession(c, workspace.SessionEvent{Event: workspace.EventLift, Repo: root.String(), Slug: slug.String()})
	fmt.Printf("lifted the quarantine of %s\n", root)
	return nil
}

// stopRepo stops what uses slug's workspaces: the emu command holding its lock gets SIGTERM (emu run stops its
// session as on a logout) and is waited for; session containers still running are stopped; a macOS VM still running
// is reported. Everything it could not stop is in the error.
func stopRepo(c *config.Config, slug repopkg.Slug) error {
	var errs []error
	if pid, err := workspace.LockHolder(c, slug); err != nil {
		errs = append(errs, err)
	} else if pid > 0 {
		errs = append(errs, stopHolder(c, slug, pid))
	}
	// A host with no container route (D-512) has no session containers: the lock's holder was every session.
	if Drivers(c).Container != nil {
		errs = append(errs, stopContainers(slug))
	}
	errs = append(errs, liveVMs(c, slug)...)
	return errors.Join(errs...)
}

// stopContainers stops slug's session containers still running.
func stopContainers(slug repopkg.Slug) error {
	if err := docker.NeedDocker(context.Background()); err != nil {
		sys.Note("no container session to stop: Docker is not reachable (%v)", err)
		return nil
	}
	stopped, err := dockerdriver.StopSessions(slug)
	if len(stopped) > 0 {
		sys.Info("stopped the session container(s) %s", strings.Join(stopped, ", "))
	}
	if err != nil {
		return sys.Errorf("cannot stop the container sessions of %s: %v", slug, err)
	}
	return nil
}

// liveVMs are the refusals for slug's VMs of either OS still running: stopRepo cannot stop them, emu reap and their
// deadline do.
func liveVMs(c *config.Config, slug repopkg.Slug) []error {
	var errs []error
	for _, d := range vmDrivers(c) {
		if live, err := d.Live(context.Background(), slug); err != nil {
			errs = append(errs, err)
		} else if len(live) > 0 {
			errs = append(errs, sys.Errorf("%s is still running for %s; its emu run is gone\n  emu reap and its deadline end it\n%s", strings.Join(live, ", "), slug, sys.TryLine("emu reap")))
		}
	}
	return errs
}

// vmDrivers are the registry's VM backends, the macOS VM's and the Linux VM's.
func vmDrivers(c *config.Config) []driver.Driver {
	var out []driver.Driver
	for _, d := range Drivers(c).All() {
		if d.Kind().VM() {
			out = append(out, d)
		}
	}
	return out
}

// vmStores are the lines naming the store of each VM backend that holds slug's workspace, none when no VM route ran it.
func vmStores(c *config.Config, slug repopkg.Slug) string {
	var b strings.Builder
	for _, d := range vmDrivers(c) {
		s, ok := d.(interface{ StorePath(repopkg.Slug) string })
		if !ok {
			continue
		}
		path := s.StorePath(slug)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		route := "macOS VM route"
		if d.Kind() == workspace.KindLinuxVM {
			route = "Linux VM route"
		}
		_, _ = fmt.Fprintf(&b, "  %s: %s holds repo.tar and home.tar\n    list with tar -tvf, extract only into a scratch directory, run nothing from them\n", route, path)
	}
	return b.String()
}

// stopHolder sends SIGTERM to pid, the holder of slug's lock, and waits up to holderWait for the lock to come free.
func stopHolder(c *config.Config, slug repopkg.Slug, pid int) error {
	sys.Info("stopping emu (pid %d), which is using workspace %s", pid, slug)
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return sys.Errorf("cannot signal pid %d: %v", pid, err)
	}
	for deadline := time.Now().Add(holderWait); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		if p, err := workspace.LockHolder(c, slug); err == nil && p != pid {
			return nil
		}
	}
	return sys.Errorf("emu (pid %d) still holds workspace %s after %s\n%s", pid, slug, holderWait, sys.TryLine("kill "+strconv.Itoa(pid)))
}

// printQuarantined says what the quarantine holds, how to inspect the workspaces without running them, and how to
// lift or discard it.
func printQuarantined(w io.Writer, c *config.Config, root repopkg.Path, slug repopkg.Slug, tasks []workspace.Task, q workspace.Quarantine) {
	r := sys.ShellQuote(root.String())
	container := "" // a host with no container route (D-512) has no container workspace to inspect
	if Drivers(c).Container != nil {
		if inspect, err := dockerdriver.InspectCommand(c, slug); err != nil {
			container = "  container route: " + err.Error() + "\n"
		} else {
			container = "  container route (read-only, no network): " + inspect +
				"\n    the clone is /inspect/work/repo, the HOME /inspect/home\n"
		}
	}
	_, _ = fmt.Fprintf(w, `quarantined %s (workspace %s) since %s. Nothing was deleted.
Nothing runs, imports or syncs in it until it is lifted; emu gc keeps it.

Inspect without running anything from it:
%s%s  the session record: emu log %s

Lift it: emu quarantine --lift %s (needs a terminal)
Discard it: emu rm --force %s
`, root, slug, q.Since.Local().Format(time.RFC3339), container, vmStores(c, slug), r, r, r)
	if named := workspace.NamedSlugs(c, slug); len(named) > 0 {
		_, _ = fmt.Fprintf(w, "\nIts named workspaces are quarantined too, and --lift lifts them with it.\nInspect one as above, with its name in place of %s:\n", slug)
		for _, s := range named {
			_, _ = fmt.Fprintf(w, "  %s\n    Discard it: emu rm --force %s\n", s, s)
		}
	}
	if len(tasks) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "\nIts task workspaces are quarantined too, and no new task starts.\nInspect one as above, with its name in place of %s.\nDiscarding the repo discards them, unless one runs or holds unimported work:\n", slug)
	for _, t := range tasks {
		_, _ = fmt.Fprintf(w, "  %s  %s\n    Discard it: emu rm --force %s\n", t.Name, t.Slug, t.Slug)
	}
}

// Log prints the session record of the repo at repoArg, oldest first: one line per event, or with asJSON the events
// as a JSON array. The repo's task and named workspaces are part of it.
func Log(c *config.Config, repoArg string, asJSON bool) error {
	root, err := repopkg.ResolveRepo(context.Background(), repoArg)
	if err != nil {
		return err
	}
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		return err
	}
	evs, err := workspace.ReadRepoSessions(c, slug)
	if err != nil {
		return err
	}
	return printLog(os.Stdout, evs, asJSON)
}

func printLog(w io.Writer, evs []workspace.SessionEvent, asJSON bool) error {
	if asJSON {
		if evs == nil {
			evs = []workspace.SessionEvent{}
		}
		return sys.WriteJSON(w, evs)
	}
	for _, e := range evs {
		if _, err := fmt.Fprintln(w, LogLine(e)); err != nil {
			return err
		}
	}
	return nil
}

// LogLine is one event of the session record as emu log prints it. Names an agent chose are sanitized.
func LogLine(e workspace.SessionEvent) string {
	f := []string{e.Time.Local().Format(time.RFC3339), fmt.Sprintf("%-10s", e.Event)}
	add := func(s ...string) { f = append(f, s...) }
	if e.Session != "" {
		add(sys.SanitizeLine(e.Session))
	}
	if e.Task != "" && e.Event != workspace.EventTask {
		add("task " + e.Task)
	}
	if e.WorkspaceName != "" {
		add("workspace " + e.WorkspaceName)
	}
	switch e.Event {
	case workspace.EventTask:
		add(taskSummary(e))
	case workspace.EventStart:
		add(startFields(e)...)
	case workspace.EventEnd:
		if e.Exit != nil {
			add("exit " + strconv.Itoa(*e.Exit))
		}
		add(e.Reason)
	case workspace.EventImport:
		add(importSummary(e))
	case workspace.EventOutbox:
		for _, d := range e.Filed {
			add(sys.SanitizeLine(d.File) + " -> " + sys.SanitizeLine(d.Issue))
		}
	}
	if e.Error != "" {
		add("failed: " + sys.SanitizeLine(e.Error))
	}
	return strings.Join(slicesCompact(f), " ")
}

// startFields is a session start's tool, route and the flags that mattered.
func startFields(e workspace.SessionEvent) []string {
	f := []string{e.Tool, e.Route, "--net " + e.Net}
	if e.Yolo {
		f = append(f, "--yolo")
	}
	for _, n := range e.Issues {
		f = append(f, "--issue "+strconv.Itoa(n))
	}
	for _, n := range e.PRs {
		f = append(f, "--pr "+strconv.Itoa(n))
	}
	if e.IssueList {
		f = append(f, "--issues")
	}
	for _, p := range e.Publish {
		f = append(f, "--publish "+strconv.Itoa(p))
	}
	if e.Addr != "" { // a Linux VM has no address
		f = append(f, "addr "+e.Addr)
	}
	return append(f, "image "+e.Image)
}

// namedFields are what a task action or call named: a branch and its commit, and an outbox_draft's draft and its
// SHA-256, each hash cut to 12 characters.
func namedFields(e workspace.SessionEvent) []string {
	var f []string
	if e.Branch != "" {
		f = append(f, "branch "+sys.SanitizeLine(e.Branch))
	}
	if e.Commit != "" {
		f = append(f, e.Commit[:min(12, len(e.Commit))])
	}
	if e.Draft != "" {
		f = append(f, "draft "+sys.SanitizeLine(e.Draft), e.DraftSHA256[:min(12, len(e.DraftSHA256))])
	}
	return f
}

// taskSummary is a task action: what, which task, who called, and the action's own fields. A send shows the text's
// length and SHA-256, never the text; a control-surface call shows the tool and, for a land request, the branch and
// tip it named.
func taskSummary(e workspace.SessionEvent) string {
	f := []string{e.Action}
	if e.Call != "" {
		f = append(f, sys.SanitizeLine(e.Call))
	}
	if e.Task != "" {
		f = append(f, sys.SanitizeLine(e.Task))
	}
	f = append(f, "via "+string(e.Surface))
	if e.Tool != "" {
		f = append(f, e.Tool)
	}
	if e.Yolo {
		f = append(f, "--yolo")
	}
	for _, n := range e.Issues {
		f = append(f, "--issue "+strconv.Itoa(n))
	}
	f = append(f, namedFields(e)...)
	if e.Action == workspace.ActionLand {
		f = append(f, e.Mode, "confirmed "+sys.SanitizeLine(e.Confirmed))
		if e.PushRepo != "" {
			f = append(f, "to "+sys.SanitizeLine(e.PushRepo)+" "+sys.SanitizeLine(strings.TrimPrefix(e.RemoteRef, "refs/heads/")))
		}
		if len(e.Series) > 0 {
			s := make([]string, len(e.Series))
			for i, c := range e.Series {
				s[i] = sys.SanitizeLine(c[:min(12, len(c))])
			}
			f = append(f, "series "+strings.Join(s, ","))
		}
	}
	if e.SendBytes != nil {
		f = append(f, strconv.Itoa(*e.SendBytes)+" bytes", "sha256 "+e.SendSHA256)
	}
	if e.Base != "" {
		f = append(f, "--base "+sys.SanitizeLine(e.Base))
	}
	if e.Dropped {
		f = append(f, "refs deleted")
	}
	return strings.Join(f, " ")
}

// importSummary is an import's outcome and its branches: commit, the paths host policy accepted, the blocking paths,
// and the secret scan.
func importSummary(e workspace.SessionEvent) string {
	what := "refused"
	if e.Imported {
		what = "imported"
	}
	if flags := (importer.Overrides{Risky: e.AcceptRisky, Secrets: e.AcceptSecrets}).Flags(); flags != "" {
		what += " with " + flags
	}
	parts := []string{what}
	for _, b := range e.Branches {
		s := sys.SanitizeLine(b.Branch) + " " + b.Commit[:min(12, len(b.Commit))] + " secrets " + importer.SecretsLabel(b.SecretScan, b.SecretsAcknowledged)
		s += pathList(" accepted ", b.Accepted, b.AcceptedMore) + pathList(" blocking ", b.Blocked, b.BlockedMore)
		parts = append(parts, s)
	}
	return strings.Join(parts, "; ")
}

// pathList is label, the paths the record holds and how many it left out; "" when there were none.
func pathList(label string, paths []string, more int) string {
	switch {
	case more == 0 && len(paths) == 0:
		return ""
	case more == 0:
		return label + sanitizeJoin(paths)
	case len(paths) == 0:
		return fmt.Sprintf("%s%d more", label, more)
	}
	return fmt.Sprintf("%s%s and %d more", label, sanitizeJoin(paths), more)
}

func sanitizeJoin(ss []string) string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = sys.SanitizeLine(s)
	}
	return strings.Join(out, ",")
}

// slicesCompact drops empty fields.
func slicesCompact(f []string) []string {
	out := f[:0]
	for _, s := range f {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
