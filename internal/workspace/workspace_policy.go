package workspace

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// ProbeUnseeded is the status script's exit status for a workspace without a finished clone.
const ProbeUnseeded = 3

// ProbeUnexported is the macOS VM driver's status for a workspace whose clone a session left unexported: what it
// holds is unknown until emu import or the next emu run recovers it.
const ProbeUnexported = 4

// ProbeTampered is the status of a container whose probe output carried a report the driver did not print: a file in
// the workspace wrote to the container's stdout to forge one. It is set in memory only, never stored, and is negative
// so that no exit status and no forged header can carry it.
const ProbeTampered = -1

// probe is a status script's report on a seeded workspace.
type probe struct {
	tree       string   // tree of the uncommitted work as export would commit it; "" when the work tree matches HEAD
	worktrees  []string // the same for each linked worktree with uncommitted work
	candidates []string // commits none of the haves reach; the host may still hold some
	nested     int      // git repositories inside the work trees, which export does not take
}

var objectOrDash = regexp.MustCompile(`^(-|[0-9a-f]{40}|[0-9a-f]{64})$`)

func parseProbe(out string) (probe, error) {
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if !objectOrDash.MatchString(lines[0]) {
		return probe{}, sys.Errorf("unexpected status output: %q", lines[0])
	}
	var p probe
	if lines[0] != "-" {
		p.tree = lines[0]
	}
	for _, l := range lines[1:] {
		if !p.add(l) {
			return probe{}, sys.Errorf("unexpected status output: %q", l)
		}
	}
	return p, nil
}

// add takes one line after the report's first, and says whether it is one the status script prints.
func (p *probe) add(l string) bool {
	if count, ok := strings.CutPrefix(l, "nested "); ok {
		n, err := strconv.Atoi(count)
		if err != nil || n <= 0 || p.nested != 0 {
			return false
		}
		p.nested = n
		return true
	}
	tree, isTree := strings.CutPrefix(l, "worktree ")
	switch {
	case isTree && repo.ObjectID.MatchString(tree):
		p.worktrees = append(p.worktrees, tree)
	case !isTree && repo.ObjectID.MatchString(l):
		p.candidates = append(p.candidates, l)
	default:
		return false
	}
	return true
}

// dirty reports whether any uncommitted work the probe found is a tree the host does not hold on an imported WIP
// branch.
func (p probe) dirty(held map[string]bool) bool {
	if p.tree != "" && !held[p.tree] {
		return true
	}
	for _, t := range p.worktrees {
		if !held[t] {
			return true
		}
	}
	return false
}

// WorkState is what deleting a workspace would lose: commits the host repo lacks and uncommitted changes, in the main
// work tree or a linked worktree, it does not hold on an imported WIP branch, and git repositories nested in those
// trees, which no import brings back. unknown, when set, says why that could not be measured.
type WorkState struct {
	Commits int
	Dirty   bool
	Unknown string
	Nested  int
}

func (s WorkState) Clean() bool { return s.Unknown == "" && !s.Importable() && s.Nested == 0 }

// Importable says whether emu import has something to bring back.
func (s WorkState) Importable() bool { return s.Commits > 0 || s.Dirty }

func (s WorkState) String() string {
	if s.Unknown != "" {
		return "unknown (" + s.Unknown + ")"
	}
	var parts []string
	switch {
	case s.Commits == 1:
		parts = append(parts, "1 commit")
	case s.Commits > 1:
		parts = append(parts, fmt.Sprintf("%d commits", s.Commits))
	}
	if s.Dirty {
		parts = append(parts, "uncommitted changes")
	}
	switch {
	case s.Nested == 1:
		parts = append(parts, "1 nested git repository")
	case s.Nested > 1:
		parts = append(parts, fmt.Sprintf("%d nested git repositories", s.Nested))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

// ProbeOutcome decides from a status run's output and exit status.
func ProbeOutcome(out string, rc int, host HostView) WorkState {
	switch rc {
	case 0:
		p, err := parseProbe(out)
		if err != nil {
			return WorkState{Unknown: "unreadable status"}
		}
		s := WorkState{Dirty: p.dirty(host.wipTrees), Nested: p.nested}
		if len(p.candidates) > 0 {
			n, err := host.lacking(p.candidates)
			if err != nil {
				return WorkState{Unknown: "cannot read the repo's commits"}
			}
			s.Commits = n
		}
		return s
	case ProbeTampered:
		return WorkState{Unknown: "probe output was tampered with"}
	case ProbeUnseeded:
		return WorkState{}
	case ProbeUnexported:
		return WorkState{Unknown: "a session left its clone unexported; emu import recovers it"}
	}
	return WorkState{Unknown: fmt.Sprintf("status failed, exit status %d", rc)}
}

// Removable refuses to delete a workspace holding work the host lacks, or whose work cannot be measured, unless
// forced. forceCmd is the running command with --force, which the refusal names when the work cannot be measured or
// emu import can bring none of it back; other work is first sent to emu import.
func Removable(w Info, s WorkState, force bool, forceCmd string) error {
	switch {
	case force || s.Clean():
		return nil
	case s.Unknown != "":
		return sys.Refuse(fmt.Sprintf("cannot tell whether %s holds work emu import has not brought back (%s)\n  --force deletes it anyway", w, s.Unknown), forceCmd)
	case !s.Importable():
		return sys.Refuse(fmt.Sprintf("%s holds work emu import has not brought back (%s)\n  emu import cannot bring nested repositories back; --force deletes them", w, s), forceCmd)
	}
	return sys.Refuse(fmt.Sprintf("%s holds work emu import has not brought back (%s)\n  import it first, or --force deletes it", w, s), importCmd(w))
}

// importCmd brings w's work back: the repo it was seeded from when known, and the task or workspace name, without which
// an import takes the repo's own workspace.
func importCmd(w Info) string {
	cmd := strings.Join(append([]string{"emu import"}, w.Args()...), " ")
	if w.Repo != "" {
		cmd += " " + sys.ShellQuote(w.Repo)
	}
	return cmd
}

// gcPolicy selects workspaces matching every criterion it sets.
type gcPolicy struct {
	olderThan  sys.Age  // last used longer ago than this; 0: any
	largerThan sys.Size // bigger than this; 0: any
}

// Selects is conservative: a workspace whose date or size is unknown never matches a criterion on it, and a
// quarantined one never matches: it is kept for inspection.
func (p gcPolicy) Selects(w Info, now time.Time) bool {
	if w.Quarantined {
		return false
	}
	if p.olderThan > 0 && (w.LastUsed.IsZero() || now.Sub(w.LastUsed) <= time.Duration(p.olderThan)) {
		return false
	}
	if p.largerThan > 0 && (!w.Sized || w.Size <= p.largerThan) {
		return false
	}
	return true
}

type GCOptions struct {
	Policy gcPolicy
	Delete bool // otherwise only report
	Force  bool // with --delete, do not ask; gc never deletes unimported work, forced or not
	JSON   bool // --json: print a GCDoc instead of text
}

// ParseGC parses [--json] [--older-than AGE] [--larger-than SIZE] [--delete]; at least one criterion is required.
func ParseGC(args []string) (GCOptions, error) {
	args, asJSON := sys.TakeFlag(args, "--json")
	o := GCOptions{JSON: asJSON}
	for i := 0; i < len(args); i++ {
		a := args[i]
		var err error
		switch a {
		case "--delete":
			o.Delete = true
			continue
		case "--force":
			o.Force = true
			continue
		case "-h", "--help":
			return GCOptions{}, sys.UsageError{Help: true}
		case "--older-than", "--larger-than":
			if i+1 >= len(args) {
				return GCOptions{}, sys.UsageError{Msg: a + " needs a value"}
			}
			i++
			if a == "--older-than" {
				o.Policy.olderThan, err = sys.ParseAge(args[i])
			} else {
				o.Policy.largerThan, err = sys.ParseSize(args[i])
			}
		default:
			return GCOptions{}, sys.UsageError{Msg: "unknown argument: " + a}
		}
		if err != nil {
			return GCOptions{}, err
		}
	}
	if o.Policy == (gcPolicy{}) {
		return GCOptions{}, sys.UsageError{Msg: "gc needs --older-than or --larger-than"}
	}
	return o, nil
}

type RmOptions struct {
	Target string // repo path or workspace name
	Force  bool
	// Archive is the host directory emu rm --archive writes each workspace's branches into as a bundle before it
	// removes them; "" without --archive. It sets Force: the workspaces then go as with --force (D-320).
	Archive string

	Workspace repo.WorkspaceName // --workspace: this named workspace of the repo Target, a path
}

// ParseRm parses [--force] [--archive DIR] [--workspace NAME] [repo|workspace], flags in any position.
func ParseRm(args []string) (RmOptions, error) {
	args, name, err := repo.TakeWorkspace(args, nil)
	if err != nil {
		return RmOptions{}, err
	}
	o := RmOptions{Target: ".", Workspace: name}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--force":
			o.Force = true
		case a == "--archive":
			if i+1 >= len(args) || args[i+1] == "" {
				return RmOptions{}, sys.UsageError{Msg: "--archive needs a value"}
			}
			i++
			o.Archive, o.Force = args[i], true
		case sys.IsHelp(a):
			return RmOptions{}, sys.UsageError{Help: true}
		case strings.HasPrefix(a, "-"):
			return RmOptions{}, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) > 1 {
		return RmOptions{}, sys.UsageError{}
	}
	if len(pos) == 1 {
		o.Target = pos[0]
	}
	return o, nil
}

func ago(now, t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := max(now.Sub(t), 0)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", d/time.Minute)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", d/time.Hour)
	}
	return fmt.Sprintf("%dd ago", d/(24*time.Hour))
}

type ListRow struct {
	W  Info
	St WorkState
}

// RenderWorkspaces lays out ls's table. Writes into a strings.Builder cannot fail.
func RenderWorkspaces(rows []ListRow, now time.Time) string {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	// The NAME column, what --workspace takes, is there only when a workspace has one.
	named := slices.ContainsFunc(rows, func(r ListRow) bool { return r.W.Name != repo.WorkspaceName{} })
	header := "ROUTE\tWORKSPACE\tSIZE\tLAST USED\tUNIMPORTED\tREPO\tTASK"
	if named {
		header += "\tNAME"
	}
	_, _ = fmt.Fprintln(tw, header)
	for _, r := range rows {
		from := cmp.Or(r.W.Repo, "-")
		task := "-"
		if r.W.Task != "" {
			task = sys.SanitizeLine(r.W.Task) + " of " + r.W.Parent.String()
		}
		line := fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s\t%s", r.W.Kind, r.W.Slug, r.W.SizeText(), ago(now, r.W.LastUsed),
			r.St, sys.SanitizeLine(from), task)
		if named {
			line += "\t" + cmp.Or(r.W.Name.String(), "-")
		}
		_, _ = fmt.Fprintln(tw, line)
	}
	_ = tw.Flush()
	return b.String()
}

// OtherStorageText lists emu storage that belongs to no workspace, each backend with its own way to remove it; "" when
// there is none. volumes are the container route's; dirs are the macOS VM route's: stray session clones under vm_dir,
// provision and doctor scratch bundles (which `emu vm golden ls` lists with their state) and other entries the
// workspace store holds. No emu command removes those, so the text names them as directories to delete.
func OtherStorageText(volumes, dirs []string) string {
	var b strings.Builder
	list := func(title string, names []string) {
		if len(names) == 0 {
			return
		}
		b.WriteString(title + "\n")
		for _, n := range names {
			b.WriteString("  " + sys.SanitizeLine(n) + "\n")
		}
	}
	list("other emu volumes (no repo's workspace; remove with docker volume rm):", volumes)
	list("other macOS VM entries (no repo's workspace; delete once no emu VM is running):", dirs)
	return b.String()
}

// GCLine is gc's report on one selected workspace given collect's result; taken says it counts towards the space
// reclaimed.
func GCLine(w Info, kept string, err error, del bool, now time.Time) (line string, taken bool) {
	switch {
	case err != nil:
		return fmt.Sprintf("failed        %s: %v\n", w, err), false
	case kept != "":
		return fmt.Sprintf("keep          %s (%s): %s\n", w, w.SizeText(), kept), false
	case del:
		return fmt.Sprintf("removed       %s (%s, last used %s)\n", w, w.SizeText(), ago(now, w.LastUsed)), true
	}
	return fmt.Sprintf("would remove  %s (%s, last used %s)\n", w, w.SizeText(), ago(now, w.LastUsed)), true
}

// GCDoc is `emu gc --json`: every workspace the criteria selected and what became of it. Action is would_remove (gc
// only reports), removed, keep (Reason says why: in use, holds unimported work, quarantined or used since it was
// listed) or failed (Reason is the error). ReclaimedBytes adds the sizes of the would_remove or removed workspaces, and is a lower bound when ReclaimedExact is
// false (a size was not measured). Transcripts has one entry per repo with archived transcripts older than the
// policy's transcript_max_age. GoModCache is what --delete pruned from the Go module proxy's cache, null when
// nothing was. gc exits 1 when a workspace failed or the pruning did, whatever it printed.
type GCDoc struct {
	Delete         bool               `json:"delete"`
	Workspaces     []GCRowDoc         `json:"workspaces"`
	ReclaimedBytes int64              `json:"reclaimed_bytes"`
	ReclaimedExact bool               `json:"reclaimed_exact"`
	Transcripts    []GCTranscriptsDoc `json:"transcripts"`
	GoModCache     *GCPrunedDoc       `json:"go_mod_cache"`
}

// GCTranscriptsDoc is one repo's old transcripts. Action is would_prune (gc only reports), pruned, keep (Reason:
// quarantined) or failed (Reason is the error). Snapshots and Bytes are those whose files are past the limit, or with
// pruned those whose files were deleted.
type GCTranscriptsDoc struct {
	Workspace string `json:"workspace"`
	Repo      string `json:"repo"`
	Action    string `json:"action"`
	Reason    string `json:"reason"`
	Snapshots int    `json:"snapshots"`
	Bytes     int64  `json:"bytes"`
}

// GCRowDoc is one selected workspace. SizeBytes is null when it was not measured, LastUsed when unknown; Repo is ""
// when the source repo is unknown and is the session's text, as ls shows it.
type GCRowDoc struct {
	Route     string     `json:"route"`
	Workspace string     `json:"workspace"`
	Action    string     `json:"action"`
	Reason    string     `json:"reason"`
	SizeBytes *int64     `json:"size_bytes"`
	LastUsed  *time.Time `json:"last_used"`
	Repo      string     `json:"repo"`
	Untrusted bool       `json:"untrusted"` // Repo and Reason may carry text a session influenced
}

// GCPrunedDoc is what pruning the Go module cache removed.
type GCPrunedDoc struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// NewGCDoc is the document of a gc with nothing selected yet.
func NewGCDoc(del bool) GCDoc {
	return GCDoc{Delete: del, Workspaces: []GCRowDoc{}, Transcripts: []GCTranscriptsDoc{}, ReclaimedExact: true}
}

// Add records w's outcome as GCLine reports it, and adds its size to the reclaimed total when taken.
func (d *GCDoc) Add(w Info, kept string, err error, taken bool) {
	r := GCRowDoc{Route: string(w.Kind), Workspace: w.Slug.String(), Repo: sys.SanitizeLine(w.Repo), Untrusted: true}
	switch {
	case err != nil:
		r.Action, r.Reason = "failed", sys.SanitizeLine(err.Error())
	case kept != "":
		r.Action, r.Reason = "keep", sys.SanitizeLine(kept)
	case d.Delete:
		r.Action = "removed"
	default:
		r.Action = "would_remove"
	}
	if w.Sized {
		n := int64(w.Size)
		r.SizeBytes = &n
	}
	if !w.LastUsed.IsZero() {
		t := w.LastUsed
		r.LastUsed = &t
	}
	d.Workspaces = append(d.Workspaces, r)
	if taken {
		d.ReclaimedBytes += int64(w.Size)
		d.ReclaimedExact = d.ReclaimedExact && w.Sized
	}
}

func GCSummary(taken []Info, del bool) string {
	switch {
	case len(taken) == 0:
		return "nothing to remove\n"
	case del:
		return fmt.Sprintf("reclaimed %s\n", Reclaimed(taken))
	}
	return fmt.Sprintf("would reclaim %s; rerun with --delete to remove them\n", Reclaimed(taken))
}

// ProbeRun is what one job's script reported.
type ProbeRun struct {
	Out string
	RC  int
	Why string // set by the driver alone: why the work cannot be measured, "" when Out and RC say it
}
