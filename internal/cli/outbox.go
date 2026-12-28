package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

const outboxUsage = `usage: emu outbox [--workspace NAME | --task NAME | --lead] [--json | --show NAME | --file [--yes (--sum NAME=SHA256 ... | --reviewed DIGEST)] [--accept-secret NAME ...]] [repo]

Lists, shows or sends the issue drafts a session's agent wrote to ~/emu-outbox/NAME.md in its HOME. --file sends
them with the host's gh to the repo's issues_repo, asking for each; nothing from a draft runs.

  repo         the git repository (default: the one containing the current directory)
  --workspace NAME  the drafts of the workspace emu run --workspace NAME made, instead of the repo's own
  --task NAME  the drafts the agent of the repo's task NAME wrote, in that task's own HOME (see emu task start),
               instead of the repo's own
  --lead       the drafts the repo's lead agent wrote with its outbox_draft tool (see emu lead), kept on the host,
               instead of the repo's own
  --json       list the drafts as a JSON array, one object per route
  --show NAME  print one draft as it would be sent, with the tracker's visibility and the secret scan's result
  --file       send the ready drafts to the repo's issues_repo with the host's gh, asking for each
  --yes        with --file: send without asking, only the drafts you name with --sum NAME=SHA256 (repeatable) or all
               the ready ones if --reviewed DIGEST is the digest the list printed last. A security override: it
               needs a terminal unless the repo's unattended_overrides in policy.toml names outbox
  --sum, --reviewed  see --yes
  --accept-secret NAME  with --file: send draft NAME although the secret scan flagged it (repeatable; needs a
               terminal)

Docs: {docs}/reference/github-outbox.md#listing-drafts-emu-outbox
`

type outboxCommand struct {
	repo, show      string
	task            *repo.TaskName // --task: the task whose HOME holds the drafts; nil for the repo's own
	name            repo.WorkspaceName
	lead            bool // --lead: the lead agent's drafts (D-559)
	file, yes, json bool
	sums            map[string]string // --sum NAME=SHA256
	digest          string            // --reviewed
	accept          map[string]bool   // --accept-secret NAME
}

func (o outboxCommand) reviewed() reviewedSet { return reviewedSet{sums: o.sums, digest: o.digest} }

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// setValue records the value of --show, --task, --sum (NAME=SHA256, repeatable) or --reviewed.
func (o *outboxCommand) setValue(flag, v string) error {
	switch flag {
	case "--show":
		o.show = v
	case "--task":
		if o.task != nil {
			return sys.UsageError{Msg: "--task given twice"}
		}
		n, err := repo.ParseTaskName(v)
		if err != nil {
			return sys.UsageError{Msg: err.Error()}
		}
		o.task = &n
	case "--accept-secret":
		if ghctx.CheckName(v) != nil {
			return sys.UsageError{Msg: "--accept-secret takes a draft file name, as emu outbox prints it"}
		}
		if o.accept == nil {
			o.accept = map[string]bool{}
		}
		o.accept[v] = true
	case "--reviewed":
		if !sha256Hex.MatchString(v) {
			return sys.UsageError{Msg: "--reviewed takes the 64-digit digest emu outbox prints on its last line"}
		}
		o.digest = v
	default:
		name, sum, ok := strings.Cut(v, "=")
		if !ok || ghctx.CheckName(name) != nil || !sha256Hex.MatchString(sum) {
			return sys.UsageError{Msg: "--sum takes NAME=SHA256 (64 lower-case hex digits), as emu outbox prints it"}
		}
		if o.sums == nil {
			o.sums = map[string]string{}
		}
		o.sums[name] = sum
	}
	return nil
}

func parseOutboxCommand(args []string) (Command, error) {
	var o outboxCommand
	var pos []string
	args, name, err := repo.TakeWorkspace(args, nil)
	if err != nil {
		return nil, err
	}
	o.name = name
	val := func(i *int, flag string) (string, error) {
		if *i+1 >= len(args) {
			return "", sys.UsageError{Msg: flag + " needs a value"}
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--show" || a == "--task" || a == "--sum" || a == "--reviewed" || a == "--accept-secret":
			v, err := val(&i, a)
			if err == nil {
				err = o.setValue(a, v)
			}
			if err != nil {
				return nil, err
			}
		case o.setSwitch(a):
		case sys.IsHelp(a):
			return nil, sys.UsageError{Help: true}
		case strings.HasPrefix(a, "-"):
			return nil, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	o.repo = first(pos)
	return o, o.check(pos)
}

// setSwitch records a flag that takes no value (--file, --lead, --yes, --json) and reports whether a was one.
func (o *outboxCommand) setSwitch(a string) bool {
	p := map[string]*bool{"--file": &o.file, "--lead": &o.lead, "--yes": &o.yes, "--json": &o.json}[a]
	if p != nil {
		*p = true
	}
	return p != nil
}

func (o outboxCommand) check(pos []string) error {
	switch {
	case len(pos) > 1:
		return sys.UsageError{Msg: "unexpected argument: " + pos[1]}
	case o.lead && o.task != nil:
		return sys.UsageError{Msg: "--lead and --task do not go together"}
	case o.name != (repo.WorkspaceName{}) && (o.lead || o.task != nil):
		return sys.UsageError{Msg: "--workspace does not go with --lead or --task"}
	}
	return o.checkFile()
}

// checkFile refuses the flags that apply only to --file, --file --yes or listing when given without them.
func (o outboxCommand) checkFile() error {
	switch {
	case o.yes && !o.file:
		return sys.UsageError{Msg: "--yes applies only to --file"}
	case (len(o.sums) > 0 || o.digest != "") && !o.yes:
		return sys.UsageError{Msg: "--sum and --reviewed apply only to --file --yes"}
	case len(o.accept) > 0 && !o.file:
		return sys.UsageError{Msg: "--accept-secret applies only to --file"}
	case o.file && o.show != "":
		return sys.UsageError{Msg: "--show and --file do not go together"}
	case o.json && (o.file || o.show != ""):
		return sys.UsageError{Msg: "--json applies only to listing the drafts"}
	}
	return nil
}

// outbox is one workspace's drafts, the repo's own or one of its tasks', as read from its HOME, with the host's filed
// record.
type outbox struct {
	root       repo.Path
	task       *repo.TaskName // the task whose HOME holds the drafts; nil for the repo's own
	name       repo.WorkspaceName
	lead       bool       // the lead agent's outbox (D-559), kept under $EMU_STATE rather than in a HOME
	target     ghctx.Repo // the repo's issues_repo; zero when unset
	policyFile string     // the policy file the target was read from, for the refusal that names it
	drafts     []ghctx.Draft
	refused    []ghctx.Refused
	skipped    int
	record     string
	filed      ghctx.Filed
	route      string // which route's HOME the drafts came from; "" when the repo has state on one route only
	dir        string // where the agent wrote the drafts, as that route's guest sees it
	// unattended: the repo's unattended_overrides names outbox, so --file --yes needs no terminal.
	unattended bool
	live       []string                      // running container sessions of the repo, when its route is the container
	gh         ghctx.Runner                  // nil: the host's gh
	host       string                        // the policy's gh_host; "" is github.com
	scan       func(string) ghctx.ScanResult // nil: the importer's gitleaks scan
	accept     map[string]bool               // --accept-secret: drafts to send although the secret scan flagged them
	// assessed is set by assess for --show and --json: the target's visibility and each draft's secret scan.
	assessed bool
	vis      string
	scans    map[string]draftScan // by draft file name
	// note, when set, writes what --file sent to the session record (never a draft's text).
	note func(filed []workspace.FiledDraft, err error)
	// lock, when set, takes the exclusive lock every --file of this repo holds while it asks and sends, and returns its
	// release. All routes of a repo share one filed record, so one lock covers them.
	lock func() (func(), error)
	// quarantined is emu quarantine's refusal of the repo, or for a task's outbox of the repo or the task's workspace
	// (D-340), nil when neither is quarantined: the drafts came from the suspect session, so --file refuses; listing
	// and --show stay allowed.
	quarantined error
}

func (o outboxCommand) Exec(c *config.Config) error {
	var obs []outbox
	var err error
	if o.lead {
		obs, err = loadLeadOutbox(c, cmp.Or(o.repo, "."))
	} else {
		noteOwn(c, cmp.Or(o.repo, "."), o.name, o.task)
		noteLeadDrafts(c, cmp.Or(o.repo, "."), o.task, os.Stderr)
		obs, err = loadOutboxes(c, cmp.Or(o.repo, "."), o.name, o.task)
	}
	if err != nil {
		return err
	}
	switch {
	case o.show != "":
		for i := range obs {
			obs[i] = obs[i].assess(context.Background())
		}
		return showOutboxes(os.Stdout, obs, o.show)
	case o.file:
		return fileOutboxes(obs, func(ob outbox) error {
			return ob.withAccept(o.accept).file(o.yes, o.reviewed(), sys.StdConsole())
		})
	}
	if o.json {
		docs := make([]outboxDoc, len(obs))
		for i, ob := range obs {
			docs[i] = ob.assess(context.Background()).doc()
		}
		return sys.WriteJSON(os.Stdout, docs)
	}
	for _, ob := range obs {
		ob.list(os.Stdout)
	}
	return nil
}

// notSentError is a route that was worked through but left drafts unsent.
type notSentError struct{ error }

// fileOutboxes files each route's outbox in turn. Drafts left unsent on one do not keep the next from being tried;
// any other error stops at once.
func fileOutboxes(obs []outbox, file func(outbox) error) error {
	var unsent []error
	for _, ob := range obs {
		err := file(ob)
		var left notSentError
		switch {
		case errors.As(err, &left):
			unsent = append(unsent, err)
		case err != nil:
			return errors.Join(append(unsent, err)...)
		}
	}
	return errors.Join(unsent...)
}

// errNoDraft is outbox.show's error for a name its route neither holds nor refuses.
var errNoDraft = errors.New("no draft")

// showOutboxes prints draft name from every route that holds it, each labelled when there is more than one route.
// When none does, a route's refusal of it is returned in preference to errNoDraft.
func showOutboxes(w io.Writer, obs []outbox, name string) error {
	var err error
	found := false
	for _, ob := range obs {
		switch e := ob.show(w, name); {
		case e == nil:
			found = true
		case err == nil || !errors.Is(e, errNoDraft):
			err = e
		}
	}
	if found {
		return nil
	}
	return err
}

// vmOutboxDir is the same directory in the macOS VM guest, whose agent's home is /Users/agent. The Linux VM guest's
// agent's home is /home/agent, as in a container.
const vmOutboxDir = "/Users/agent/emu-outbox"

// routeName labels a backend's drafts.
func routeName(d driver.Driver) string {
	switch d.Kind() {
	case workspace.KindMacOS:
		return "macOS VM"
	case workspace.KindLinuxVM:
		return "Linux VM"
	}
	return "docker"
}

// homeReader reaches the HOME of a workspace, the repo's own or a task's: the backends that hold it (emu.HomeRoutes)
// and the raw outbox of one (emu.ReadOutbox), as emu task result counts a task's drafts (emu.TaskDrafts). hostHome is
// the host's; a test supplies its own.
type homeReader struct {
	routes func(ctx context.Context, root repo.Path, slug repo.Slug) ([]driver.Driver, error)
	read   func(ctx context.Context, d driver.Driver, slug repo.Slug) ([]byte, int, error)
}

func hostHome(c *config.Config) homeReader {
	return homeReader{
		routes: func(ctx context.Context, root repo.Path, slug repo.Slug) ([]driver.Driver, error) {
			return emu.HomeRoutes(ctx, emu.Drivers(c), root, slug)
		},
		read: func(ctx context.Context, d driver.Driver, slug repo.Slug) ([]byte, int, error) {
			return emu.ReadOutbox(ctx, c, d, slug)
		},
	}
}

// loadOutboxes reads the outbox of the workspace name of the repo at arg, or with task that of its task (D-310), from
// every route that holds the workspace.
func loadOutboxes(c *config.Config, arg string, name repo.WorkspaceName, task *repo.TaskName) ([]outbox, error) {
	return hostHome(c).load(c, arg, name, task)
}

// load is loadOutboxes through h. A task's drafts are read from its own workspace's HOME, with its own filed record
// and lock; the issues_repo and unattended_overrides are those of the repo it belongs to, and its drafts are
// quarantined when the repo or the task's own workspace is (D-340).
func (h homeReader) load(c *config.Config, arg string, name repo.WorkspaceName, task *repo.TaskName) ([]outbox, error) {
	ctx := context.Background()
	root, err := repo.ResolveRepo(ctx, arg)
	if err != nil {
		return nil, err
	}
	var slug repo.Slug
	var marks []repo.Slug // the workspaces whose quarantine refuses --file
	if task == nil {
		slug, marks, err = slugAndMarks(c, root, name)
	} else {
		var t workspace.Task
		t, root, err = emu.FindTask(c, root, *task)
		slug, marks = t.Slug, []repo.Slug{t.Parent, t.Slug}
	}
	if err != nil {
		return nil, err
	}
	quarantined := refuseQuarantinedAny(c, marks)
	p, err := policy.Load(c)
	if err != nil {
		return nil, err
	}
	routes, err := h.routes(ctx, root, slug)
	if err != nil {
		return nil, err
	}
	var obs []outbox
	for _, d := range routes {
		raw, skipped, err := h.read(ctx, d, slug)
		if err != nil {
			return nil, err
		}
		ob := outbox{root: root, task: task, name: name, target: p.Repo(root.String()).IssuesRepo, policyFile: p.PolicyPath(), skipped: skipped, record: workspace.OutboxRecordPath(c, slug), dir: ghctx.OutboxDir,
			quarantined: quarantined,
			unattended:  p.Unattended(root.String(), policy.OverrideOutbox), host: p.GHHost,
			note: func(filed []workspace.FiledDraft, err error) {
				e := workspace.SessionEvent{Event: workspace.EventOutbox, Repo: root.String(), Slug: slug.String(), Filed: filed}
				if err != nil {
					e.Error = err.Error()
				}
				workspace.NoteSession(c, e)
			},
			lock: func() (func(), error) { return lockVisibly(c, "outbox-"+slug.String(), "emu outbox --file", os.Stderr) }}
		if d.Kind() == workspace.KindMacOS {
			ob.dir = vmOutboxDir
		}
		if len(routes) > 1 {
			ob.route = routeName(d)
		}
		if ob.drafts, ob.refused, err = ghctx.ReadDrafts(raw); err != nil {
			return nil, err
		}
		if !d.Kind().VM() {
			ob.live, _ = d.Live(ctx, slug) // best effort: only the one-line note in --file depends on it
		}
		if ob.filed, err = ghctx.LoadFiled(ob.record); err != nil {
			return nil, err
		}
		obs = append(obs, ob)
	}
	return obs, nil
}

// slugAndMarks is the slug of the workspace name of the repo at root, and the workspaces whose quarantine refuses to
// file what its sessions left: itself and the repo's own.
func slugAndMarks(c *config.Config, root repo.Path, name repo.WorkspaceName) (repo.Slug, []repo.Slug, error) {
	own, err := workspace.SlugOf(c, root, repo.WorkspaceName{})
	if err != nil || name == (repo.WorkspaceName{}) {
		return own, []repo.Slug{own}, err
	}
	slug, err := workspace.SlugOf(c, root, name)
	return slug, []repo.Slug{own, slug}, err
}

// ownerOf names the workspace name of the repo at root in a line: the repo for its own.
func ownerOf(name repo.WorkspaceName, root string) string {
	if name == (repo.WorkspaceName{}) {
		return root
	}
	return "workspace " + name.String() + " of " + root
}

// leadRoot is the repo whose lead agent's outbox arg names: the repo at arg, or its main checkout when arg is a
// linked worktree with no [repo] table of its own, as the control surface binds it (Policy.TaskRepo, D-240); its slug;
// the slugs whose quarantine refuses --file (the repo's and arg's own); and the policy.
func leadRoot(c *config.Config, arg string) (repo.Path, repo.Slug, []repo.Slug, *policy.Policy, error) {
	ctx := context.Background()
	dir, err := repo.ResolveRepo(ctx, arg)
	if err != nil {
		return repo.Path{}, repo.Slug{}, nil, nil, err
	}
	p, err := policy.Load(c)
	if err != nil {
		return repo.Path{}, repo.Slug{}, nil, nil, err
	}
	root := p.TaskRepo(ctx, dir)
	slug, err := repo.SlugOf(root)
	if err != nil {
		return repo.Path{}, repo.Slug{}, nil, nil, err
	}
	own, err := repo.SlugOf(dir)
	if err != nil {
		return repo.Path{}, repo.Slug{}, nil, nil, err
	}
	return root, slug, []repo.Slug{slug, own}, p, nil
}

// loadLeadOutbox reads the lead agent's outbox of the repo at arg (D-559): the drafts outbox_draft wrote under
// $EMU_STATE, with their own filed record and lock. The issues_repo, unattended_overrides and quarantine are the
// repo's, as for its own outbox.
func loadLeadOutbox(c *config.Config, arg string) ([]outbox, error) {
	root, slug, marks, p, err := leadRoot(c, arg)
	if err != nil {
		return nil, err
	}
	raw, skipped, err := workspace.ReadLeadOutbox(c, slug)
	if err != nil {
		return nil, err
	}
	ob := outbox{root: root, lead: true, target: p.Repo(root.String()).IssuesRepo, policyFile: p.PolicyPath(), skipped: skipped,
		record: workspace.LeadOutboxRecordPath(c, slug), dir: workspace.LeadOutboxDir(c, slug),
		quarantined: refuseQuarantinedAny(c, marks),
		unattended:  p.Unattended(root.String(), policy.OverrideOutbox), host: p.GHHost,
		note: func(filed []workspace.FiledDraft, err error) {
			e := workspace.SessionEvent{Event: workspace.EventOutbox, Repo: root.String(), Slug: slug.String(), Filed: filed}
			if err != nil {
				e.Error = err.Error()
			}
			workspace.NoteSession(c, e)
		},
		lock: func() (func(), error) {
			return lockVisibly(c, "outbox-lead-"+slug.String(), "emu outbox --lead --file", os.Stderr)
		}}
	if ob.drafts, ob.refused, err = ghctx.ReadDrafts(raw); err != nil {
		return nil, err
	}
	if ob.filed, err = ghctx.LoadFiled(ob.record); err != nil {
		return nil, err
	}
	return []outbox{ob}, nil
}

// noteLeadDrafts says on w, before the repo's own outbox is read (which can fail for a repo that never ran a session
// of its own), that the repo's lead agent left drafts not filed yet, and the command that lists them. Nothing for a
// task's outbox, or when there are none or the repo cannot be resolved.
func noteLeadDrafts(c *config.Config, arg string, task *repo.TaskName, w io.Writer) {
	if task != nil {
		return
	}
	root, slug, _, _, err := leadRoot(c, arg)
	if err != nil {
		return
	}
	names, err := workspace.LeadDrafts(c, slug)
	if err != nil {
		return
	}
	if n, err := workspace.PendingLeadDrafts(c, slug, names); err == nil && n > 0 {
		sys.Say(w, sys.NoteLine, "the lead agent left %d draft(s) for %s\n%s", n, root,
			sys.TryLine(sys.NewAction("", "emu", "outbox", "--lead", root.String()).Command))
	}
}

// refuseQuarantinedAny is the quarantine refusal of the first of slugs that is quarantined, nil when none is.
func refuseQuarantinedAny(c *config.Config, slugs []repo.Slug) error {
	for _, s := range slugs {
		if err := workspace.RefuseQuarantined(c, s); err != nil {
			return err
		}
	}
	return nil
}

// owner names whose drafts these are: the repo, or its task.
func (ob outbox) owner() string {
	if ob.lead {
		return "the lead agent of " + ob.root.String()
	}
	if ob.task == nil {
		return ownerOf(ob.name, ob.root.String())
	}
	return "task " + ob.task.String() + " of " + ob.root.String()
}

// command is the emu outbox command line with args for this outbox: --task NAME for a task's, --workspace
// NAME for a named workspace's, then the repo.
func (ob outbox) command(name string, args ...string) sys.Action {
	words := append(append([]string{"emu", "outbox"}, args...), ob.name.Args()...)
	if ob.task != nil {
		words = append(words, "--task", ob.task.String())
	}
	if ob.lead {
		words = append(words, "--lead")
	}
	return sys.NewAction(name, append(words, ob.root.String())...)
}

// targetName is the issues_repo for display.
func (ob outbox) targetName() string {
	if ob.target.IsZero() {
		return "(issues_repo unset: emu outbox --file refuses)"
	}
	return ob.target.String()
}

func (ob outbox) list(w io.Writer) {
	via := ""
	if ob.route != "" {
		via = ", " + ob.route + " route"
	}
	_, _ = fmt.Fprintf(w, "# outbox of %s (%s%s), issues_repo %s\n", ob.owner(), ob.dir, via, ob.targetName())
	if len(ob.drafts)+len(ob.refused) == 0 {
		_, _ = fmt.Fprintln(w, "no drafts")
	}
	for _, d := range ob.drafts {
		status, detail := ghctx.Status(d, ob.target, ob.filed)
		sum := ""
		if status == "ready" {
			sum = "  sha256:" + d.Sum
		}
		_, _ = fmt.Fprintf(w, "%-8s %-28s %-12s %s  %s%s\n", status, d.File, d.Op, d.Subject(), detail, sum)
	}
	for _, r := range ob.refused {
		_, _ = fmt.Fprintf(w, "%-8s %-28s %s\n", "refused", r.Name, r.Reason)
	}
	if ob.skipped > 0 {
		sys.Say(w, sys.NoteLine, "%d other *.md entries left out (not regular files, over %d bytes, or past the first %d)",
			ob.skipped, ghctx.MaxDraftBytes, ghctx.MaxDrafts)
	}
	if ready := ob.ready(); len(ready) > 0 {
		_, _ = fmt.Fprintf(w, "reviewed: %s\n", ghctx.ReviewDigest(ready))
	}
}

// draftScan is one draft's secret scan as --show and --json report it.
type draftScan struct{ state, why string }

// assess is ob with what --show and --json report beyond the listing, the same checks --file runs before it asks:
// the target's visibility as gh reports it (one call, none without an issues_repo) and a secret scan of each draft.
func (ob outbox) assess(ctx context.Context) outbox {
	scan := ob.scan
	if scan == nil {
		scan = scanDraft
	}
	if !ob.target.IsZero() {
		ob.vis = ghctx.RepoVisibility(ctx, ob.runner(), ob.target)
	}
	ob.scans = make(map[string]draftScan, len(ob.drafts))
	for _, d := range ob.drafts {
		state, why := ghctx.AssessScan(scan, d)
		ob.scans[d.File] = draftScan{state, why}
	}
	ob.assessed = true
	return ob
}

func (ob outbox) show(w io.Writer, name string) error {
	if err := ghctx.CheckName(name); err != nil {
		return err
	}
	for _, d := range ob.drafts {
		if d.File == name {
			if ob.route != "" {
				_, _ = fmt.Fprintf(w, "# %s route\n", ob.route)
			}
			target := ob.targetName()
			if ob.assessed && !ob.target.IsZero() {
				target = ghctx.TargetLabel(ob.target, ob.vis)
			}
			ghctx.ShowDraft(w, d, target, nil)
			status, detail := ghctx.Status(d, ob.target, ob.filed)
			_, _ = fmt.Fprintf(w, "status: %s %s\n", status, detail)
			if s, ok := ob.scans[d.File]; ok {
				_, _ = fmt.Fprintf(w, "secrets: %s\n", scanLine(s))
			}
			_, _ = fmt.Fprintf(w, "sha256: %s\n", d.Sum)
			return nil
		}
	}
	for _, r := range ob.refused {
		if r.Name == fmt.Sprintf("%q", name) {
			return sys.Errorf("draft %s is refused: %s", name, r.Reason)
		}
	}
	return sys.Errorf("%w %s in the outbox", errNoDraft, name)
}

// scanLine words a draft's scan for --show: what --file would do about it.
func scanLine(s draftScan) string {
	switch s.state {
	case ghctx.ScanClean:
		return "none found"
	case ghctx.ScanSkipped:
		return s.why
	}
	return s.state + ": " + s.why + "; --file refuses this draft"
}

// review is the command that shows what filing would send: the first draft not yet filed, else the listing.
func (ob outbox) review() string {
	for _, d := range ob.drafts {
		if ob.filed[d.Sum] == "" {
			return ob.command("", "--show", d.File).Command
		}
	}
	return ob.command("").Command
}

// reviewedSet is what the owner read before --file --yes: sums are NAME to SHA-256 pairs (--sum), digest is the
// one digest over the whole ready set (--reviewed). Neither set means nothing was read.
type reviewedSet struct {
	sums   map[string]string
	digest string
}

func (r reviewedSet) empty() bool { return len(r.sums) == 0 && r.digest == "" }

// allows reports whether the owner reviewed d: its name and sum are in sums, or digest is that of every ready draft.
func (r reviewedSet) allows(d ghctx.Draft, readyDigest string) bool {
	if r.digest != "" && r.digest == readyDigest {
		return true
	}
	sum, ok := r.sums[d.File]
	return ok && sum == d.Sum
}

// ready is the drafts --file would offer: those whose status is ready.
func (ob outbox) ready() []ghctx.Draft {
	var out []ghctx.Draft
	for _, d := range ob.drafts {
		if status, _ := ghctx.Status(d, ob.target, ob.filed); status == "ready" {
			out = append(out, d)
		}
	}
	return out
}

// reviewedOnly splits the drafts into those to offer and the names of ready drafts rv does not cover.
func (ob outbox) reviewedOnly(rv reviewedSet) (keep []ghctx.Draft, changed []string) {
	digest := ghctx.ReviewDigest(ob.ready())
	for _, d := range ob.drafts {
		if status, _ := ghctx.Status(d, ob.target, ob.filed); status == "ready" && !rv.allows(d, digest) {
			changed = append(changed, d.File)
			continue
		}
		keep = append(keep, d)
	}
	return keep, changed
}

// file sends the ready drafts. --yes is a security override (con.Override); without it each draft is asked about,
// which needs a terminal. Either refusal names the command that shows the drafts, never the override. With --yes
// only the drafts rv names, by checksum, are sent: one that is missing from rv or differs is skipped as changed
// since review. Drafts it was asked to send and did not are a notSentError, returned after the rest were sent.
func (ob outbox) file(yes bool, rv reviewedSet, con sys.Console) error {
	if err := ob.refuseFiling(); err != nil {
		return err
	}
	unlock, err := ob.lockAndLoad()
	if err != nil {
		return err
	}
	defer unlock()
	if err := ob.confirmFiling(yes, rv, con); err != nil {
		return err
	}
	if err := ob.checkAccept(con); err != nil {
		return err
	}
	if len(ob.live) > 0 {
		sys.Note("a session of %s is running; the drafts may still change", ob.owner())
	}
	if con.CanAsk() {
		// One reader for every question, so a buffered answer is never lost between them.
		con.In = bufio.NewReader(con.In)
	}
	drafts, changed := ob.drafts, []string(nil)
	if yes {
		drafts, changed = ob.reviewedOnly(rv)
	}
	scan := ob.scan
	if scan == nil {
		scan = scanDraft
	}
	asked := ob.asked(rv) // before File, which adds to ob.filed and so changes the statuses
	vis := ghctx.RepoVisibility(context.Background(), ob.runner(), ob.target)
	f := ghctx.Filer{GH: ob.runner(), Repo: ob.target, Host: ob.host, Log: os.Stderr,
		Confirm: confirmer(yes, con, ob.target, vis), Interrupted: interrupted(con, ob.target),
		Scan: scan, AcceptSecret: ob.accept,
		Save: func(fd ghctx.Filed) error { return fd.Save(ob.record) }}
	out, err := f.File(context.Background(), drafts, ob.filed)
	ob.noteFiled(drafts, out, err)
	for _, x := range out {
		fmt.Printf("%-9s %-28s %s\n", x.Status, x.File, x.Detail)
	}
	for _, n := range changed {
		fmt.Printf("%-9s %-28s %s\n", "skipped", n, "changed since review")
	}
	for _, r := range ob.refused {
		fmt.Printf("%-9s %-28s %s\n", "refused", r.Name, r.Reason)
	}
	if err != nil {
		return err
	}
	return ob.notSent(out, changed, asked)
}

// asked is the drafts, by file name, this run was asked to send: those ready now, and those rv names with their
// current checksum. A refusal of any other draft, as of one for another repository, is no failure.
func (ob outbox) asked(rv reviewedSet) map[string]bool {
	asked := map[string]bool{}
	for _, d := range ob.drafts {
		if status, _ := ghctx.Status(d, ob.target, ob.filed); status == "ready" || rv.sums[d.File] == d.Sum {
			asked[d.File] = true
		}
	}
	return asked
}

// notSent is the error for what a filing left unsent: held drafts, refused ones among asked, and those changed since
// review; nil when there are none.
func (ob outbox) notSent(out []ghctx.Outcome, changed []string, asked map[string]bool) error {
	errs := []error{ob.heldError(out)}
	refused := 0
	for _, x := range out {
		if x.Status == "refused" && asked[x.File] {
			refused++
		}
	}
	if refused > 0 {
		errs = append(errs, sys.Errorf("%d draft(s) not sent: refused (the reasons are above)", refused))
	}
	if len(changed) > 0 {
		errs = append(errs, sys.Errorf("%d draft(s) not sent: changed since review; read them again\n%s\n%s", len(changed),
			sys.TryLine(ob.command("").Command), sys.TryLine(ob.command("", "--show", "NAME").Command)))
	}
	if err := errors.Join(errs...); err != nil {
		return notSentError{err}
	}
	return nil
}

// lockAndLoad takes the lock and reads the record again under it. Another --file may have filed drafts since this
// command read the record, and it may file them while this one waits at a prompt, so the lock is held from here to
// the end; the refusals that name the draft to read, and the review digest, come from that record.
func (ob *outbox) lockAndLoad() (func(), error) {
	unlock := func() {}
	if ob.lock != nil {
		var err error
		if unlock, err = ob.lock(); err != nil {
			return nil, err
		}
	}
	var err error
	if ob.filed, err = ghctx.LoadFiled(ob.record); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// heldError is the error for drafts file held back because an earlier send of them was interrupted, nil with none.
func (ob outbox) heldError(out []ghctx.Outcome) error {
	held := 0
	for _, x := range out {
		if x.Status == "held" {
			held++
		}
	}
	if held == 0 {
		return nil
	}
	return sys.Errorf("%d draft(s) not sent: an earlier send may have reached GitHub\n  check what each held line says, then answer at a terminal\n%s", held, sys.TryLine(ob.command("", "--file").Command))
}

// confirmFiling asks for the owner's go-ahead: --yes needs the unattended override and reviewed drafts, otherwise the
// console gate asks.
func (ob outbox) confirmFiling(yes bool, rv reviewedSet, con sys.Console) error {
	if yes {
		if err := con.Override("emu outbox --file --yes", ob.unattended, ob.review()); err != nil {
			return err
		}
		if rv.empty() {
			return sys.Refuse("emu outbox --file --yes sends only drafts you have read\n"+
				"  pass --sum NAME=SHA256 for each, or --reviewed DIGEST", ob.review())
		}
	} else if err := con.Gate("emu outbox --file confirms every draft", ob.review()); err != nil {
		return err
	}
	return nil
}

// refuseFiling refuses --file before anything is asked: the repo is quarantined (its drafts came from the suspect
// session), or it names no issues_repo.
func (ob outbox) refuseFiling() error {
	if ob.quarantined != nil {
		return ob.quarantined
	}
	if ob.target.IsZero() {
		file := cmp.Or(ob.policyFile, policy.PolicyFile)
		return sys.Refuse(fmt.Sprintf("no issues_repo for %s, so nothing was filed\n  %s", ob.root, policy.IssuesRepoFix(file, ob.root.Root)),
			policy.EditPolicyTry(file))
	}
	return nil
}

// noteFiled writes the drafts out says were sent to the session record: name, checksum and issue, never the text.
// A filing that sent nothing writes nothing unless it failed.
func (ob outbox) noteFiled(drafts []ghctx.Draft, out []ghctx.Outcome, err error) {
	if ob.note == nil {
		return
	}
	sums := map[string]string{}
	for _, d := range drafts {
		sums[d.File] = d.Sum
	}
	var filed []workspace.FiledDraft
	for _, x := range out {
		if x.Status == "filed" {
			filed = append(filed, workspace.FiledDraft{File: x.File, Sha256: sums[x.File], Issue: x.Detail, Untrusted: true})
		}
	}
	if len(filed) > 0 || err != nil {
		ob.note(filed, err)
	}
}

// checkAccept refuses --accept-secret without a person at a terminal; policy's unattended_overrides does not cover it.
func (ob outbox) checkAccept(con sys.Console) error {
	if len(ob.accept) > 0 && (!con.CanAsk() || !con.OutTTY) {
		return sys.Refuse("emu outbox --file --accept-secret needs a person at a terminal\n"+
			"  check what the secret scan flagged", ob.review())
	}
	return nil
}

// withAccept is ob with the drafts the owner accepted despite the secret scan.
func (ob outbox) withAccept(accept map[string]bool) outbox {
	ob.accept = accept
	return ob
}

// scanDraft is the importer's gitleaks scan, in the shape the filer takes.
func scanDraft(text string) ghctx.ScanResult {
	t := importer.ScanText(text)
	res := ghctx.ScanResult{Skipped: t.Skipped, Failure: t.Failure}
	for _, f := range t.Findings {
		res.Findings = append(res.Findings, ghctx.ScanFinding{Rule: f.Rule, Line: f.Line})
	}
	return res
}

// confirmer asks on the terminal before each draft is sent. With --yes it only shows the draft. file has already
// refused when asking is impossible, so a confirmer that cannot ask declines every draft rather than guess.
func confirmer(yes bool, con sys.Console, target ghctx.Repo, vis string) func(ghctx.Draft, *ghctx.Issue) (bool, error) {
	w := con.Out
	if yes {
		return func(d ghctx.Draft, cur *ghctx.Issue) (bool, error) {
			ghctx.ShowDraft(w, d, ghctx.TargetLabel(target, vis), cur)
			return true, nil
		}
	}
	if !con.CanAsk() {
		return func(ghctx.Draft, *ghctx.Issue) (bool, error) { return false, nil }
	}
	r := bufio.NewReader(con.In)
	return func(d ghctx.Draft, cur *ghctx.Issue) (bool, error) {
		_, _ = io.WriteString(w, "\n")
		if con.OutTTY && showPaged(w, d, cur, target, vis) {
			return ask(r, w, d, cur, target, vis)
		}
		return askFile(r, w, d, cur, target, vis)
	}
}

// interrupted asks what to do about a draft whose earlier send was interrupted: it may already be an issue, so the
// answer is explicit and the default sends nothing. Without a terminal it is nil: such a draft is held, whatever
// --yes says.
func interrupted(con sys.Console, target ghctx.Repo) func(ghctx.Draft, string) (ghctx.Resolution, error) {
	if !con.CanAsk() {
		return nil
	}
	r := bufio.NewReader(con.In)
	return func(d ghctx.Draft, since string) (ghctx.Resolution, error) {
		did, look := d.MayHaveDone(target)
		sys.Say(con.Out, sys.WarnLine, "an earlier send of %s was interrupted (%s) and may have %s.\n  Check %s before answering.",
			sys.SanitizeLine(d.File), since, did, look)
		_, _ = io.WriteString(con.Out, "Send again, mark as filed (it is there; not sent), or skip? [s]end again / [m]ark filed / [N]o skip: ")
		line, err := r.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return ghctx.Hold, err
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "s", "send":
			return ghctx.SendAgain, nil
		case "m", "mark":
			return ghctx.MarkFiled, nil
		}
		return ghctx.Skip, nil
	}
}

// lockVisibly takes the named lock that every run of one filing command of a repo holds (what names that command, as
// "emu outbox --file"). When another holds it (often waiting at its prompt) it says so on w before waiting, so the
// wait is not silent.
func lockVisibly(c *config.Config, name, what string, w io.Writer) (func(), error) {
	unlock, err := c.TryLockFile(name)
	if !errors.Is(err, config.ErrLockBusy) {
		return unlock, err
	}
	sys.Say(w, sys.NoteLine, "another %s of this repo is running; waiting for it to finish", what)
	return c.LockFile(name)
}

// showPaged pages the preview of d through the pager when it is taller than the terminal (with the question under
// it) and reports whether it did; false means the caller prints it. A pager that fails leaves the draft unshown, so
// the caller prints it instead.
func showPaged(w io.Writer, d ghctx.Draft, cur *ghctx.Issue, target ghctx.Repo, vis string) bool {
	rows := sys.TermRows(os.Stdout)
	if rows == 0 {
		return false
	}
	var b strings.Builder
	ghctx.ShowDraft(&b, d, ghctx.TargetLabel(target, vis), cur)
	if strings.Count(b.String(), "\n")+1 < rows {
		return false
	}
	if err := importer.Page(".", b.String()); err != nil {
		sys.Say(w, sys.WarnLine, "pager failed: %v", err)
		return false
	}
	return true
}

// askFile shows d with its target issue as gh reports it now (cur, nil for a new issue) and reads the answer; only
// y or yes sends it, and end of input declines.
func askFile(r *bufio.Reader, w io.Writer, d ghctx.Draft, cur *ghctx.Issue, target ghctx.Repo, vis string) (bool, error) {
	ghctx.ShowDraft(w, d, ghctx.TargetLabel(target, vis), cur)
	return ask(r, w, d, cur, target, vis)
}

// question is what the owner is asked about d, so the answer does not rest on a preview that scrolled away: the issue
// (or the tracker of a new one) with its title, then the file, the op and the body's line count. The title is on a line
// of its own and quoted: it can be the session's text.
func question(d ghctx.Draft, cur *ghctx.Issue, target ghctx.Repo, vis string) string {
	head, title := fmt.Sprintf("# Issue\n%s#%d\n", target, d.Issue), ""
	switch {
	case d.Op == ghctx.Create:
		head, title = fmt.Sprintf("# New issue\n%s\n", target), d.Title
	case cur != nil:
		title = cur.Title
	}
	if title = sys.SanitizeLine(title); title != "" {
		head += strconv.Quote(title) + "\n"
	}
	act := draftAct(d)
	if d.Body != "" || d.Op == ghctx.Create {
		act += fmt.Sprintf(" (%d lines)", d.Lines())
	}
	if vis == "PUBLIC" {
		act += " in PUBLIC " + target.String()
	}
	return fmt.Sprintf("\n%s\nFile %s %s? [y/N] ", head, d.File, sys.SanitizeLine(act))
}

// draftAct is what filing d does to the issue named above the question.
func draftAct(d ghctx.Draft) string {
	switch d.Op {
	case ghctx.Comment:
		return "as a comment"
	case ghctx.AddLabel:
		return "adding label(s) " + strings.Join(d.Labels, ", ")
	case ghctx.RemoveLabel:
		return "removing label(s) " + strings.Join(d.Labels, ", ")
	case ghctx.Close:
		if d.Body != "" {
			return "closing the issue with a comment"
		}
		return "closing the issue"
	}
	return "as a new issue"
}

// ask prints the question for d and reads the answer.
func ask(r *bufio.Reader, w io.Writer, d ghctx.Draft, cur *ghctx.Issue, target ghctx.Repo, vis string) (bool, error) {
	_, _ = io.WriteString(w, question(d, cur, target, vis))
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes", nil
}

// runner is the gh that sends: the host's, unless a test supplied one.
func (ob outbox) runner() ghctx.Runner {
	if ob.gh != nil {
		return ob.gh
	}
	return ghctx.HostGH{Dir: os.TempDir(), Host: ob.host}
}
