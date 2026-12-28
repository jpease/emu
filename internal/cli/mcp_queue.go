package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http/httptrace"
	"os"
	"slices"
	"sync/atomic"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

const (
	mcpQueueUsage = `usage: emu mcp queue [REPO] [--workspace NAME | --task NAME] [--json]

List the write calls sessions on REPO queued for you to confirm: ID, server, tool, age and status. Nothing runs until
emu mcp file.

  REPO         the git repository (default: the one containing the current directory)
  --workspace NAME  the calls of the workspace emu run --workspace NAME made
  --task NAME  the calls of the repo's task NAME instead of the repo's own
  --json       print the calls as a JSON array, arguments included as the stored text

Docs: {docs}/reference/mcp-servers.md#remote-servers-through-the-mcp-gateway
`
	mcpShowUsage = `usage: emu mcp show ID [REPO] [--workspace NAME | --task NAME]

Print one queued call with its arguments exactly as stored, the bytes emu mcp file sends.

  ID           the queued call, as emu mcp queue lists it
  REPO         the git repository (default: the one containing the current directory)
  --workspace NAME  a call of the workspace emu run --workspace NAME made
  --task NAME  a call of the repo's task NAME instead of the repo's own

Docs: {docs}/reference/mcp-servers.md#remote-servers-through-the-mcp-gateway
`
	mcpFileUsage = `usage: emu mcp file [REPO] [ID...] [--workspace NAME | --task NAME] [--yes]

Run queued calls of REPO on the host with the stored login, after asking about each at a terminal. Without a
terminal, or with --no-input, it refuses unless every server involved sets unattended_writes = true (then only
with --yes). It refuses a quarantined repo.

  REPO         the git repository (default: the one containing the current directory)
  ID           the queued calls to run (default: every queued call); a declined call runs only when named at a terminal
  --workspace NAME  the calls of the workspace emu run --workspace NAME made
  --task NAME  the calls of the repo's task NAME instead of the repo's own
  --yes        answer yes for queued calls; skips declined calls and any call that changed or may already have run

Docs: {docs}/reference/mcp-servers.md#remote-servers-through-the-mcp-gateway
`
	mcpDropUsage = `usage: emu mcp drop ID [REPO] [--workspace NAME | --task NAME]

Delete one queued call without running it. A call sent without an outcome may have run, so it is dropped only after
a yes at a terminal.

  ID           the queued call, as emu mcp queue lists it
  REPO         the git repository (default: the one containing the current directory)
  --workspace NAME  a call of the workspace emu run --workspace NAME made
  --task NAME  a call of the repo's task NAME instead of the repo's own

Docs: {docs}/reference/mcp-servers.md#remote-servers-through-the-mcp-gateway
`
)

// mcpRepo is the workspace a queue command names, the repo's own, a named one or one of its tasks': the
// repo's work tree (what messages call it), the workspace's slug and its state paths.
type mcpRepo struct {
	mcpOf
	root                   string
	slug                   repo.Slug
	marks                  []repo.Slug // the workspaces whose quarantine refuses emu mcp file (D-340)
	queue, filed, auditDir string
}

// mcpOf is the workspace an MCP queue command names: a task's, a named one, or the repo's own.
type mcpOf struct {
	task *repo.TaskName
	name repo.WorkspaceName
}

// takeOf removes --task NAME or --workspace NAME from args: a queue command then acts on that workspace.
func takeOf(args []string) ([]string, mcpOf, error) {
	var rest []string
	var of mcpOf
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] != "--task":
			rest = append(rest, args[i])
			continue
		case of.task != nil:
			return nil, mcpOf{}, sys.UsageError{Msg: "--task given twice"}
		case i+1 >= len(args):
			return nil, mcpOf{}, sys.UsageError{Msg: "--task needs a value"}
		}
		i++
		n, err := repo.ParseTaskName(args[i])
		if err != nil {
			return nil, mcpOf{}, sys.UsageError{Msg: err.Error()}
		}
		of.task = &n
	}
	var err error
	rest, of.name, err = repo.TakeWorkspace(rest, of.task)
	return rest, of, err
}

func mcpRepoOf(c *config.Config, arg string, of mcpOf) (mcpRepo, error) {
	noteOwn(c, arg, of.name, of.task)
	root, err := repo.ResolveRepo(context.Background(), arg)
	if err != nil {
		return mcpRepo{}, err
	}
	var slug repo.Slug
	var marks []repo.Slug
	if of.task == nil {
		slug, marks, err = slugAndMarks(c, root, of.name)
	} else {
		var t workspace.Task
		t, root, err = emu.FindTask(c, root, *of.task)
		slug, marks = t.Slug, []repo.Slug{t.Parent, t.Slug}
	}
	if err != nil {
		return mcpRepo{}, err
	}
	return mcpRepo{root: root.String(), mcpOf: of, slug: slug, marks: marks, queue: mcpstate.QueueDir(c.StateDir, slug),
		filed: mcpstate.FiledPath(c.StateDir, slug), auditDir: mcpstate.AuditDir(c.StateDir, slug)}, nil
}

// owner names whose queue this is: the repo, its named workspace or its task.
func (r mcpRepo) owner() string {
	if r.task == nil {
		return ownerOf(r.name, r.root)
	}
	return "task " + r.task.String() + " of " + r.root
}

// command is the emu mcp command line verb args for this queue: --task NAME for a task's, --workspace NAME for
// a named workspace's, and then the repo.
func (r mcpRepo) command(verb string, args ...string) string {
	words := append([]string{"emu", "mcp", verb}, args...)
	if r.task != nil {
		words = append(words, "--task", r.task.String())
	}
	words = append(words, r.name.Args()...)
	words = append(words, r.root)
	return sys.NewAction("", words...).Command
}

// audit appends one entry for a queued call the owner acted on; a failure is a warning.
func (r mcpRepo) audit(now time.Time, qc mcpstate.QueuedCall, class mcpgw.Class, outcome string) {
	a := mcpstate.OpenAudit(r.auditDir, mcpgw.MaxEventBytes, func() time.Time { return now })
	sum, _ := mcpstate.ArgsChecksum(qc.Args)
	ev := mcpgw.Event{Event: "audit", Session: "host", Server: qc.Server, Method: "tools/call", Tool: qc.Tool,
		Class: class, Outcome: outcome, ArgsSHA: sum, QueueID: qc.ID}
	if _, err := a.Append(ev); err != nil {
		sys.Warn("could not write the MCP audit log: %v", err)
	}
}

type mcpQueueCommand struct {
	repo string
	mcpOf
	json bool
}

func parseMCPQueue(args []string) (Command, error) {
	args, of, err := takeOf(args)
	if err != nil {
		return nil, err
	}
	rest, asJSON := sys.TakeFlag(args, "--json")
	pos, err := operands(rest, 1)
	if err != nil {
		return nil, err
	}
	o := mcpQueueCommand{mcpOf: of, json: asJSON}
	if len(pos) == 1 {
		o.repo = pos[0]
	}
	return o, nil
}

func (o mcpQueueCommand) Exec(c *config.Config) error {
	r, err := mcpRepoOf(c, o.repo, o.mcpOf)
	if err != nil {
		return err
	}
	calls, err := mcpstate.ListQueued(r.queue)
	if err != nil {
		return err
	}
	if o.json {
		if calls == nil {
			calls = []mcpstate.QueuedCall{}
		}
		return sys.WriteJSON(os.Stdout, calls)
	}
	if len(calls) == 0 {
		sys.Note("no queued MCP calls for %s", r.owner())
		return nil
	}
	return writeMCPQueue(os.Stdout, calls, time.Now())
}

// writeMCPQueue prints one line per call: ID, server, tool, age and status.
func writeMCPQueue(w io.Writer, calls []mcpstate.QueuedCall, now time.Time) error {
	for _, qc := range calls {
		line := fmt.Sprintf("%s  %-16s %-32s %-8s %s", qc.ID, qc.Server, qc.Tool, queueAge(now.Sub(qc.Time)), queueState(qc))
		if _, err := fmt.Fprintln(w, sys.SanitizeLine(line)); err != nil {
			return err
		}
	}
	return nil
}

// queueState is qc's status, with what the last run left: a request that went out without an outcome (the call may
// have run), or a failure before it went out.
func queueState(qc mcpstate.QueuedCall) string {
	switch {
	case !qc.Sent.IsZero():
		return qc.Status + ", sent without an outcome"
	case qc.Error != "":
		return qc.Status + ", last attempt failed"
	}
	return qc.Status
}

// queueAge is d in whole days, else hours, else minutes.
func queueAge(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	return fmt.Sprintf("%dm", max(d, 0)/time.Minute)
}

type mcpShowCommand struct {
	id, repo string
	mcpOf
}

func parseMCPShow(args []string) (Command, error) {
	args, of, err := takeOf(args)
	if err != nil {
		return nil, err
	}
	pos, err := operands(args, 2)
	if err != nil {
		return nil, err
	}
	if len(pos) == 0 {
		return nil, sys.UsageError{Msg: "emu mcp show needs a queued call ID"}
	}
	o := mcpShowCommand{id: pos[0], mcpOf: of}
	if len(pos) == 2 {
		o.repo = pos[1]
	}
	return o, nil
}

func (o mcpShowCommand) Exec(c *config.Config) error {
	r, err := mcpRepoOf(c, o.repo, o.mcpOf)
	if err != nil {
		return err
	}
	qc, err := loadQueuedCall(r, o.id)
	if err != nil {
		return err
	}
	showQueuedCall(os.Stdout, qc)
	return nil
}

// loadQueuedCall reads id from r's queue, refusing an ID the queue does not hold with the command that lists it.
func loadQueuedCall(r mcpRepo, id string) (mcpstate.QueuedCall, error) {
	qc, err := mcpstate.LoadQueued(r.queue, id)
	if errors.Is(err, os.ErrNotExist) {
		return qc, sys.Refuse(fmt.Sprintf("%s has no queued MCP call %s", r.owner(), id), r.command("queue"))
	}
	return qc, err
}

// showQueuedCall prints qc with its arguments as stored, only control characters made visible.
func showQueuedCall(w io.Writer, qc mcpstate.QueuedCall) {
	_, _ = fmt.Fprintf(w, "%s\n", sys.SanitizeLine(fmt.Sprintf("%s: %s on %s, %s, queued %s by %s",
		qc.ID, qc.Tool, qc.Server, qc.Status, qc.Time.Format(time.RFC3339), qc.Session)))
	if !qc.Sent.IsZero() {
		_, _ = fmt.Fprintf(w, "sent %s with no outcome recorded; the call may have run\n", qc.Sent.Format(time.RFC3339))
	}
	if qc.Error != "" {
		_, _ = fmt.Fprintf(w, "last attempt failed: %s\n", sys.Sanitize(qc.Error))
	}
	_, _ = fmt.Fprintf(w, "definition shown to the session: sha256 %s\n", sys.SanitizeLine(orNone(qc.DefHash)))
	_, _ = fmt.Fprintf(w, "arguments:\n%s\n", sys.Sanitize(qc.Args))
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

type mcpDropCommand struct {
	id, repo string
	mcpOf
}

func parseMCPDrop(args []string) (Command, error) {
	args, of, err := takeOf(args)
	if err != nil {
		return nil, err
	}
	pos, err := operands(args, 2)
	if err != nil {
		return nil, err
	}
	if len(pos) == 0 {
		return nil, sys.UsageError{Msg: "emu mcp drop needs a queued call ID"}
	}
	o := mcpDropCommand{id: pos[0], mcpOf: of}
	if len(pos) == 2 {
		o.repo = pos[1]
	}
	return o, nil
}

func (o mcpDropCommand) Exec(c *config.Config) error {
	r, err := mcpRepoOf(c, o.repo, o.mcpOf)
	if err != nil {
		return err
	}
	return dropQueued(r, o.id, sys.StdConsole(), mcpLocker(c, os.Stderr))
}

// mcpLocker is the lock emu mcp file and emu mcp drop take: config.Config.LockFile, with a notice on stderr when
// another of them holds it.
func mcpLocker(c *config.Config, w io.Writer) func(string) (func(), error) {
	return func(name string) (func(), error) {
		return lockVisibly(c, name, "emu mcp file or drop", w)
	}
}

// dropQueued deletes call id of r's queue under the repo's run lock, the lock emu mcp file holds while it runs a call,
// so a drop cannot race a run that is sending it. A call that was sent without an outcome may have run: it is
// dropped only when a person at a terminal confirms, as the same call is filed again only at one.
func dropQueued(r mcpRepo, id string, con sys.Console, lock func(string) (func(), error)) error {
	unlock, err := lock(mcpstate.RunLock(r.slug))
	if err != nil {
		return err
	}
	defer unlock()
	qc, err := loadQueuedCall(r, id)
	if err != nil {
		return err
	}
	if !qc.Sent.IsZero() {
		_, _ = fmt.Fprintf(con.Out, "%s was sent %s with no outcome: the server may have acted on it\n"+
			"  dropping it forgets that\n", id, qc.Sent.Format(time.RFC3339))
		ok, err := con.Confirm(false, fmt.Sprintf("Drop %s anyway?", id), "dropping a call that was sent",
			sys.Rerun())
		if err != nil {
			return err
		}
		if !ok {
			sys.Info("kept %s", id)
			return nil
		}
	}
	if err := mcpstate.DropQueued(r.queue, id); err != nil {
		return err
	}
	r.audit(time.Now(), qc, "", "dropped")
	sys.Info("dropped %s (%s on %s)", id, sys.SanitizeLine(qc.Tool), qc.Server)
	return nil
}

type mcpFileCommand struct {
	repo string
	mcpOf
	ids []string
	yes bool
}

func parseMCPFile(args []string) (Command, error) {
	args, of, err := takeOf(args)
	if err != nil {
		return nil, err
	}
	rest, yes := sys.TakeFlag(args, "--yes")
	pos, err := operands(rest, len(rest))
	if err != nil {
		return nil, err
	}
	o := mcpFileCommand{mcpOf: of, yes: yes}
	if len(pos) > 0 && mcpstate.CheckID(pos[0]) != nil {
		o.repo, pos = pos[0], pos[1:]
	}
	for _, id := range pos {
		if err := mcpstate.CheckID(id); err != nil {
			return nil, sys.UsageError{Msg: err.Error()}
		}
	}
	o.ids = pos
	return o, nil
}

func (o mcpFileCommand) Exec(c *config.Config) error {
	r, err := mcpRepoOf(c, o.repo, o.mcpOf)
	if err != nil {
		return err
	}
	// Here and not in mcpRepoOf: reading and dropping a suspect call is part of the investigation.
	if err := refuseQuarantinedAny(c, r.marks); err != nil {
		return err
	}
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	f := &mcpFiler{repo: r, servers: p.MCPServers, con: sys.StdConsole(), out: os.Stdout, now: time.Now, lock: mcpLocker(c, os.Stderr),
		connect: func(ctx context.Context, s policy.MCPServer, fn func(*mcpgw.Client) error) error {
			return withMCPClient(ctx, c, s, fn)
		}}
	return f.file(o.ids, o.yes)
}

// mcpFiler files the queued calls of one repo (design 8.3).
type mcpFiler struct {
	repo    mcpRepo
	servers map[string]policy.MCPServer
	con     sys.Console
	out     io.Writer
	now     func() time.Time
	// connect runs fn with a client connected to s with a fresh token: withMCPClient, or a test's fake server.
	connect func(ctx context.Context, s policy.MCPServer, fn func(*mcpgw.Client) error) error
	// lock takes the named exclusive lock, waiting for it, and returns its release: config.Config.LockFile, or a test's.
	lock func(name string) (func(), error)
}

// maxResult is how much of a call's result emu prints and records.
const maxResult = 8 << 10

func (f *mcpFiler) file(ids []string, yes bool) error {
	calls, err := mcpstate.ListQueued(f.repo.queue)
	if err != nil {
		return err
	}
	sel, err := f.selectCalls(calls, ids, yes)
	if err != nil {
		return err
	}
	if len(sel) == 0 {
		sys.Note("no queued MCP calls to file for %s", f.repo.owner())
		return nil
	}
	if yes {
		if err := f.con.Override("emu mcp file --yes", f.unattended(sel), f.repo.command("queue")); err != nil {
			return err
		}
	} else if err := f.con.Gate("emu mcp file confirms every call", f.repo.command("queue")); err != nil {
		return err
	}
	filed, err := mcpstate.LoadFiled(f.repo.filed)
	if err != nil {
		return err
	}
	var notFiled []string
	for _, qc := range sel {
		ok, err := f.fileOne(qc, yes, filed)
		if err != nil {
			return err
		}
		if !ok {
			notFiled = append(notFiled, qc.ID)
		}
		if filed, err = mcpstate.LoadFiled(f.repo.filed); err != nil {
			return err
		}
	}
	if len(notFiled) > 0 {
		return sys.Errorf("%d queued MCP call(s) not filed (see above)%s", len(notFiled), f.stillQueued(notFiled))
	}
	return nil
}

// stillQueued says which of ids remain in the queue, for the end of the command: a call that failed on its way out
// stays, while one the server answered with an error, or another process took, is gone. "" when none remain.
func (f *mcpFiler) stillQueued(ids []string) string {
	calls, err := mcpstate.ListQueued(f.repo.queue)
	if err != nil {
		return ""
	}
	n := 0
	for _, qc := range calls {
		if slices.Contains(ids, qc.ID) {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("; %d of them still queued\n%s", n, sys.TryLine(f.repo.command("queue")))
}

// selectCalls picks the calls to file: the named ones, which must all be queued in this repo, or every queued call.
// --yes leaves out declined calls, named or not.
func (f *mcpFiler) selectCalls(calls []mcpstate.QueuedCall, ids []string, yes bool) ([]mcpstate.QueuedCall, error) {
	var out []mcpstate.QueuedCall
	for _, id := range ids {
		i := slices.IndexFunc(calls, func(qc mcpstate.QueuedCall) bool { return qc.ID == id })
		if i < 0 {
			return nil, sys.Refuse(fmt.Sprintf("%s has no queued MCP call %s", f.repo.owner(), id), f.repo.command("queue"))
		}
		if !slices.ContainsFunc(out, func(qc mcpstate.QueuedCall) bool { return qc.ID == id }) {
			out = append(out, calls[i])
		}
	}
	if len(ids) == 0 {
		out = slices.Clone(calls)
	}
	return slices.DeleteFunc(out, func(qc mcpstate.QueuedCall) bool {
		skip := qc.Status == mcpstate.StatusDeclined && (yes || len(ids) == 0)
		if skip {
			_, _ = fmt.Fprintf(f.out, "%-9s %s  declined earlier; file it by naming its ID at a terminal\n", "skipped", qc.ID)
		}
		return skip
	}), nil
}

// unattended reports whether every server of calls sets unattended_writes.
func (f *mcpFiler) unattended(calls []mcpstate.QueuedCall) bool {
	for _, qc := range calls {
		if s, ok := f.servers[qc.Server]; !ok || !s.UnattendedWrites {
			return false
		}
	}
	return true
}

// skip reports a call left in the queue and why.
func (f *mcpFiler) skip(qc mcpstate.QueuedCall, why string) (bool, error) {
	_, _ = fmt.Fprintf(f.out, "%-9s %s  %s\n", "skipped", qc.ID, sys.SanitizeLine(why))
	return false, nil
}

// fileOne shows qc with its server's current definition of the tool, asks (unless yes), and runs it. It reports
// whether the call was filed or declined; a skipped one stays queued and reports false.
func (f *mcpFiler) fileOne(qc mcpstate.QueuedCall, yes bool, filed []mcpstate.FiledCall) (bool, error) {
	s, ok := f.servers[qc.Server]
	if !ok {
		return f.skip(qc, "policy.toml no longer has [mcp_server."+qc.Server+"]")
	}
	class := s.Gateway.Class(qc.Tool)
	prior := slices.IndexFunc(filed, func(fc mcpstate.FiledCall) bool { return fc.ID == qc.ID })
	if why := refusal(qc, class, yes, prior >= 0); why != "" {
		return f.skip(qc, why)
	}
	def, hash, err := f.definition(s, qc.Tool)
	if err != nil {
		return f.skip(qc, err.Error())
	}
	changed := hash != qc.DefHash
	if yes && changed {
		return f.skip(qc, "tool definition changed since queued; file it at a terminal without --yes")
	}
	w := f.con.Out
	_, _ = fmt.Fprintf(w, "\n%s: %s on %s (%s), policy class %s\n", qc.ID, sys.SanitizeLine(qc.Tool), qc.Server, s.Gateway.URL, class)
	_, _ = fmt.Fprintf(w, "arguments:\n%s\n", sys.Sanitize(qc.Args))
	_, _ = fmt.Fprintf(w, "current definition (sha256 %s):\n%s\n", hash, sys.Sanitize(def))
	if changed {
		sys.Say(w, sys.NoteLine, "the session was shown another definition (sha256 %s)", orNone(qc.DefHash))
	}
	if prior >= 0 {
		sys.Say(w, sys.NoteLine, "an identical call was already filed %s", filed[prior].Time.Format(time.RFC3339))
	}
	if !qc.Sent.IsZero() {
		sys.Say(w, sys.NoteLine, "this call may already have run: sent %s, no outcome recorded", qc.Sent.Format(time.RFC3339))
	}
	if qc.Error != "" {
		sys.Say(w, sys.NoteLine, "the last attempt failed: %s", sys.Sanitize(qc.Error))
	}
	if !yes {
		run, err := f.con.Ask(fmt.Sprintf("Run %s on %s (%s)?", sys.SanitizeLine(qc.Tool), qc.Server, s.Gateway.URL))
		if err != nil {
			return false, err
		}
		if !run {
			return f.decline(qc, class)
		}
	}
	return f.run(s, qc, class)
}

// refusal is why qc cannot be filed before its definition is fetched, or "": a tool policy hides now, arguments that
// no longer decode, and for --yes a tool no longer listed as write, a call already filed, or one sent without an
// outcome.
func refusal(qc mcpstate.QueuedCall, class mcpgw.Class, yes, filedBefore bool) string {
	if _, err := mcpstate.ArgsChecksum(qc.Args); err != nil {
		return "its stored arguments do not decode: " + err.Error()
	}
	switch {
	case class == mcpgw.ClassHidden:
		return "policy no longer lists " + qc.Tool + " in read, auto or write"
	case yes && class != mcpgw.ClassWrite:
		return "policy now lists " + qc.Tool + " under " + string(class) + ", not write; file it at a terminal without --yes"
	case yes && filedBefore:
		return "an identical call was already filed; file it again at a terminal without --yes"
	case yes && !qc.Sent.IsZero():
		return "sent " + qc.Sent.Format(time.RFC3339) +
			" with no outcome, so it may have run; file it at a terminal without --yes"
	}
	return ""
}

// definition fetches the server's current definition of tool, cleaned as a session would see it, and its hash.
func (f *mcpFiler) definition(s policy.MCPServer, tool string) (string, string, error) {
	var def *mcpgw.Object
	err := f.connect(context.Background(), s, func(cl *mcpgw.Client) error {
		tools, err := cl.ListTools(context.Background())
		if err != nil {
			return err
		}
		for _, t := range tools {
			if toolName(t) == tool {
				if def, err = mcpgw.CleanTool(t); err != nil {
					return fmt.Errorf("its tool %s cannot be shown: %v", tool, err)
				}
			}
		}
		return nil
	})
	switch {
	case err != nil:
		return "", "", fmt.Errorf("%s: %v", s.Gateway.Name, err)
	case def == nil:
		return "", "", fmt.Errorf("%s no longer offers the tool %s", s.Gateway.Name, tool)
	}
	return string(mcpgw.Encode(def)), mcpgw.DefinitionHash(def), nil
}

// leftTheQueue is why a call the owner answered about is no longer there to run or decline.
const leftTheQueue = "it left the queue while you were asked (filed or dropped elsewhere)"

// decline records the owner's no under the run lock, so it cannot overwrite what a run of the same call writes.
func (f *mcpFiler) decline(qc mcpstate.QueuedCall, class mcpgw.Class) (bool, error) {
	unlock, err := f.lock(mcpstate.RunLock(f.repo.slug))
	if err != nil {
		return false, err
	}
	defer unlock()
	switch err := mcpstate.Decline(f.repo.queue, qc.ID); {
	case errors.Is(err, fs.ErrNotExist):
		return f.skip(qc, leftTheQueue)
	case err != nil:
		return false, err
	}
	f.repo.audit(f.now(), qc, class, "declined")
	_, _ = fmt.Fprintf(f.out, "%-9s %s\n", "declined", qc.ID)
	return true, nil
}

// run sends qc's stored arguments unchanged and prints the result. It holds the repo's run lock, so one emu mcp file
// at a time runs a call, and marks qc sent before the request leaves. An answer, a result with isError or without,
// replaces the queue file with a filed record; a failure leaves qc queued with the error recorded.
func (f *mcpFiler) run(s policy.MCPServer, qc mcpstate.QueuedCall, class mcpgw.Class) (bool, error) {
	unlock, err := f.lock(mcpstate.RunLock(f.repo.slug))
	if err != nil {
		return false, err
	}
	defer unlock()
	// The owner answered about qc as it was listed; a call another process has filed, dropped, declined or sent since
	// is not the one they were shown.
	cur, err := mcpstate.LoadQueued(f.repo.queue, qc.ID)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return f.skip(qc, leftTheQueue)
	case err != nil:
		return false, err
	case cur.Status != qc.Status || !cur.Sent.Equal(qc.Sent):
		filed, err := f.skip(qc, "it was declined or sent while you were asked; check it before filing again")
		_, _ = fmt.Fprintln(f.out, sys.TryLine(f.repo.command("show", qc.ID)))
		return filed, err
	}
	_, _ = fmt.Fprintf(f.out, "%-9s %s  %s on %s\n", "running", qc.ID, sys.SanitizeLine(qc.Tool), qc.Server)
	var (
		res     *mcpgw.Object
		wrote   atomic.Bool // the request's headers went out on the last attempt, and the server did not refuse its token
		sentAt  time.Time
		markErr error
	)
	err = f.connect(context.Background(), s, func(cl *mcpgw.Client) (err error) {
		sentAt = f.now().UTC()
		if markErr = mcpstate.MarkSent(f.repo.queue, qc.ID, sentAt); markErr != nil {
			return markErr
		}
		wrote.Store(false)
		ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{WroteHeaders: func() { wrote.Store(true) }})
		res, err = cl.CallTool(ctx, qc.Tool, []byte(qc.Args))
		if errors.Is(err, mcpgw.ErrUnauthorized) {
			wrote.Store(false) // refused before it could run; withMCPClient refreshes the token and tries once more
		}
		return err
	})
	switch {
	case errors.Is(markErr, fs.ErrNotExist):
		return f.skip(qc, leftTheQueue)
	case markErr != nil:
		return false, markErr
	case err != nil:
		return false, f.keep(qc, cur, class, err, sentAt, wrote.Load())
	}
	return f.fileAnswer(qc, res, class)
}

// fileAnswer prints the server's answer res, records it as filed and drops qc from the queue. It reports whether the
// call succeeded (no isError).
func (f *mcpFiler) fileAnswer(qc mcpstate.QueuedCall, res *mcpgw.Object, class mcpgw.Class) (bool, error) {
	ok := true
	if v, _ := res.Get("isError"); v == true {
		ok = false
	}
	text := clip(string(mcpgw.Encode(res)))
	outcome := "filed"
	if !ok {
		outcome = "failed"
	}
	_, _ = fmt.Fprintf(f.out, "%-9s %s\n%s\n", outcome, qc.ID, text)
	sum, _ := mcpstate.ArgsChecksum(qc.Args)
	if err := f.appendFiled(mcpstate.FiledCall{ID: qc.ID, ArgsSHA: sum, Server: qc.Server, Tool: qc.Tool, Time: f.now().UTC(),
		OK: ok, Result: text}); err != nil {
		return false, err
	}
	f.repo.audit(f.now(), qc, class, outcome)
	if err := mcpstate.DropQueued(f.repo.queue, qc.ID); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return ok, nil
}

// keep leaves qc queued after a run that got no answer, with the error recorded. When the request went out (sent) the
// call may have run, so it stays marked sent: the next emu mcp file says so, and --yes will not run it. Otherwise the
// mark goes back to what it was before this attempt, cur's.
func (f *mcpFiler) keep(qc, cur mcpstate.QueuedCall, class mcpgw.Class, cause error, sentAt time.Time, sent bool) error {
	text := clip(cause.Error())
	mark, what := cur.Sent, "its request never went out"
	if sent {
		mark, what = sentAt, "no answer, so it may have run; it stays marked sent"
	}
	_, _ = fmt.Fprintf(f.out, "%-9s %s  %s; it stays queued\n%s\n", "failed", qc.ID, what, text)
	if err := mcpstate.RecordFailure(f.repo.queue, qc.ID, text, mark); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f.repo.audit(f.now(), qc, class, "failed")
	return nil
}

// appendFiled records c in the filed record under the lock emu run also takes to mark results staged, so neither
// loses the other's change.
func (f *mcpFiler) appendFiled(c mcpstate.FiledCall) error {
	unlock, err := f.lock(mcpstate.FiledLock(f.repo.slug))
	if err != nil {
		return err
	}
	defer unlock()
	return mcpstate.AppendFiled(f.repo.filed, c)
}

// clip is text sanitized and cut at maxResult: the form emu prints and records.
func clip(text string) string {
	text = sys.Sanitize(text)
	if len(text) > maxResult {
		text = text[:maxResult] + "\n[cut at 8 KiB]"
	}
	return text
}
