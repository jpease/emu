package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func recordDir(c *config.Config) string { return filepath.Join(c.StateDir, "workspaces") }

func recordPath(c *config.Config, s repo.Slug) string {
	return filepath.Join(recordDir(c), s.String()+".json")
}

// writeRecord replaces slug's record whole (mode 0600), so a reader never sees half of it.
func writeRecord(c *config.Config, slug repo.Slug, r wsRecord) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(recordDir(c), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(recordDir(c), slug.String()+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	if err := errors.Join(werr, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	return os.Rename(f.Name(), recordPath(c, slug))
}

// loadRecord reads slug's record; an unreadable or malformed one counts as absent.
func loadRecord(c *config.Config, slug repo.Slug) (wsRecord, bool) {
	b, err := os.ReadFile(recordPath(c, slug))
	if err != nil {
		return wsRecord{}, false
	}
	r, err := parseRecord(b)
	return r, err == nil
}

// lockRecord takes slug's record lock, waiting for it. The lock file is never deleted: a waiter would then hold a lock
// on an unlinked file.
func lockRecord(c *config.Config, slug repo.Slug) (*os.File, error) {
	return lockFile(filepath.Join(recordDir(c), slug.String()+".lock"), true)
}

// updateRecord applies f to slug's record as it is now and writes the result when f says so, all under the record's
// lock, so no write is based on a record another command has changed since. f must not take the lock again.
func updateRecord(c *config.Config, slug repo.Slug, f func(r wsRecord, have bool) (next wsRecord, write bool, err error)) error {
	l, err := lockRecord(c, slug)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()
	next, write, err := f(loadRecord(c, slug))
	if err != nil || !write {
		return err
	}
	return writeRecord(c, slug, next)
}

// Admit is the check before emu run, emu import or emu sync uses slug's workspaces: the host's record of slug must
// name the repository now at root (same root commits), or the workspace was seeded from another repository that
// once sat at this path or collides with its slug, and Admit refuses. fresh (emu run --fresh) discards the clone
// and, for another repository's, the HOME too, so it is let through with the old record left in place: emu run
// finds it with OtherRepo and calls Replace once the discarding is done, so a declined or failed --fresh loses
// nothing. A record without an identity (made before they existed) adopts the current one, with a note. With
// note, Admit then records the use (a failure costs ls and gc only the date, so it is a warning); emu sync passes
// false and records nothing. The record's HOME use carries over: --fresh of the same repo keeps HOME.
// A quarantined workspace (emu quarantine) is refused before anything else. ctx is the trace parent of the git it
// runs.
func Admit(ctx context.Context, c *config.Config, slug repo.Slug, root repo.Path, fresh, note bool) error {
	// A quarantined repo is refused before git runs on it; admitted checks the mark again under the record's lock.
	early, _ := loadRecord(c, slug)
	if err := early.refuseQuarantined(slug); err != nil {
		return err
	}
	roots, err := repo.RootCommits(ctx, root.String())
	if err != nil {
		return err
	}
	var checked bool
	var refused error
	admit := func(r wsRecord, have bool) (wsRecord, bool, error) {
		checked = true
		var write bool
		r, write, refused = r.admitted(ctx, slug, have, root, roots, fresh, note)
		return r, write, refused
	}
	err = updateRecord(c, slug, admit)
	if !checked { // no lock, so nothing is written; the record is still checked
		_, _, _ = admit(loadRecord(c, slug))
	}
	if refused != nil {
		return refused
	}
	if err != nil {
		sys.Warn("cannot record workspace use: %v", err)
	}
	return nil
}

// admitted is Admit's check of r, slug's record as it is now, for the repository at root with the root commits roots:
// the refusal, or the record to keep and whether it needs writing.
func (r wsRecord) admitted(ctx context.Context, slug repo.Slug, have bool, root repo.Path, roots string, fresh, note bool) (wsRecord, bool, error) {
	if err := r.refuseQuarantined(slug); err != nil {
		return r, false, err
	}
	if have {
		adopt, err := repo.CheckIdentity(ctx, slug, r.Repo, r.Roots, root.String(), roots)
		switch {
		case err != nil && fresh:
			return r, false, nil
		case err != nil:
			return r, false, err
		case adopt:
			sys.Note("workspace %s now belongs to %s", slug, root)
		}
	}
	if !note && (!have || r.Roots == roots) {
		return r, false, nil
	}
	r.Repo, r.Roots, r.LastUsed = root.String(), roots, time.Now().UTC().Truncate(time.Second)
	return r, true, nil
}

// OtherRepo is the path slug's record names when that repository is not the one at root, "" when it is, when the
// record predates identities or when there is none. emu run --fresh asks it: the clone and HOME of another
// repository are discarded together, since the HOME holds that repository's logins, caches and tool config. Only the
// host's record is compared. Root commits are shared by forks, so a fork at the same path is the same repository
// here.
func OtherRepo(c *config.Config, slug repo.Slug, root repo.Path) (string, error) {
	prev, have := LoadRecords(c)[slug]
	if !have {
		return "", nil
	}
	roots, err := repo.RootCommits(context.Background(), root.String())
	if err != nil {
		return "", err
	}
	if _, err := repo.CheckIdentity(context.Background(), slug, prev.Repo, prev.Roots, root.String(), roots); err != nil {
		return prev.Repo, nil
	}
	return "", nil
}

// Replace starts slug's record over for the repository at root, after emu run --fresh discarded the clone and HOME
// of the one OtherRepo named: the new identity and date, and nothing of the old HOME (ResetHome's records); only a
// quarantine mark carries over. The record is written last, so a failure part way leaves OtherRepo still naming the
// old repository for the next try.
func Replace(c *config.Config, slug repo.Slug, root repo.Path) error {
	roots, err := repo.RootCommits(context.Background(), root.String())
	if err != nil {
		return err
	}
	if err := ResetHome(c, slug); err != nil {
		return err
	}
	now := time.Now().UTC().Truncate(time.Second)
	return updateRecord(c, slug, func(old wsRecord, _ bool) (wsRecord, bool, error) {
		return wsRecord{Repo: root.String(), Roots: roots, LastUsed: now, Quarantine: old.Quarantine}, true, nil
	})
}

// Quarantine is emu quarantine's mark on a repo's workspaces: emu run, emu import, emu sync, emu clean and scheduled
// runs refuse them, and emu gc passes them over, until emu quarantine --lift; emu rm --force discards them.
type Quarantine struct {
	Since time.Time `json:"since"`
}

// refuseQuarantined is the refusal of a command on a quarantined workspace; nil when r carries no mark. It names the
// session record, the review step, not the lift.
func (r wsRecord) refuseQuarantined(slug repo.Slug) error {
	if r.Quarantine == nil {
		return nil
	}
	return sys.Refuse(QuarantineReason(slug, *r.Quarantine), "emu log "+sys.ShellQuote(r.Repo))
}

// QuarantineReason says why a command refuses slug's workspace: the words a refusal and a schedule's skip line use.
func QuarantineReason(slug repo.Slug, q Quarantine) string {
	return fmt.Sprintf("workspace %s is quarantined since %s (emu quarantine): nothing runs in it, imports from it or syncs into it",
		slug, q.Since.Local().Format(time.RFC3339))
}

// RefuseQuarantined refuses when slug's workspace is quarantined: the check of commands that change a workspace
// without Admit (emu clean).
func RefuseQuarantined(c *config.Config, slug repo.Slug) error {
	return LoadRecords(c)[slug].refuseQuarantined(slug)
}

// Quarantined is slug's quarantine mark, if it has one.
func Quarantined(c *config.Config, slug repo.Slug) (Quarantine, bool) {
	r := LoadRecords(c)[slug]
	if r.Quarantine == nil {
		return Quarantine{}, false
	}
	return *r.Quarantine, true
}

// SetQuarantine marks slug's workspaces quarantined, keeping an earlier mark's date, and returns the mark. Like Admit
// it refuses a record that names another repository than the one at root, and makes a record when there is none, so
// a repo with no workspace yet cannot get one either. The record's date is not touched: quarantine is no use.
func SetQuarantine(c *config.Config, slug repo.Slug, root repo.Path) (Quarantine, error) {
	roots, err := repo.RootCommits(context.Background(), root.String())
	if err != nil {
		return Quarantine{}, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	var q Quarantine
	err = updateRecord(c, slug, func(r wsRecord, have bool) (wsRecord, bool, error) {
		if have {
			if _, err := repo.CheckIdentity(context.Background(), slug, r.Repo, r.Roots, root.String(), roots); err != nil {
				return r, false, err
			}
		} else {
			r = wsRecord{LastUsed: now}
		}
		r.Repo, r.Roots = root.String(), roots
		if r.Quarantine == nil {
			r.Quarantine = &Quarantine{Since: now}
		}
		q = *r.Quarantine
		return r, true, nil
	})
	return q, err
}

// LiftQuarantine removes slug's quarantine mark; a workspace without one is refused, naming emu ls.
func LiftQuarantine(c *config.Config, slug repo.Slug) error {
	return updateRecord(c, slug, func(r wsRecord, have bool) (wsRecord, bool, error) {
		if !have || r.Quarantine == nil {
			return r, false, sys.Refuse(fmt.Sprintf("workspace %s is not quarantined", slug), "emu ls")
		}
		r.Quarantine = nil
		return r, true, nil
	})
}

// Use is how sessions used a HOME or a clone since it was made: HOME until emu clean --home, a clone until emu run
// --fresh. Everything a tool loads from HOME, and the clone's git config, hooks and kept build output, may have been
// written by one of them.
type Use struct {
	Narrowest proxy.NetProfile `json:"narrowest,omitempty"` // the narrowest --net a session opened it with
	GitHub    bool             `json:"github,omitempty"`    // a session had staged GitHub text (--issue, --pr, --issues)
	Yolo      bool             `json:"yolo,omitempty"`      // a session ran with --yolo
}

// With is u after one more session on net, with or without staged GitHub text and --yolo.
func (u Use) With(net proxy.NetProfile, github, yolo bool) Use {
	if u.Narrowest == "" || net == proxy.NetLLM {
		u.Narrowest = net
	}
	u.GitHub = u.GitHub || github
	u.Yolo = u.Yolo || yolo
	return u
}

// WarnsFor reports whether opening the HOME or clone with net widens what an earlier session on untrusted input (an llm
// session or staged GitHub text) may have left there: any profile but llm does.
func (u Use) WarnsFor(net proxy.NetProfile) bool {
	return net != proxy.NetLLM && (u.Narrowest == proxy.NetLLM || u.GitHub)
}

// DropHomeCommand deletes slug's HOME, whether slug is a repo's own workspace, a named one or a task's.
func DropHomeCommand(c *config.Config, slug repo.Slug) string {
	if _, ok := TaskOf(c, slug); ok {
		return "emu clean --home " + slug.String()
	}
	return "emu clean --home" + NameOf(c, slug).Flag()
}

// DropCloneCommand gets slug's clone out of the way of a new one. emu run takes no task, so a task's workspace is
// removed, its HOME with it.
func DropCloneCommand(c *config.Config, slug repo.Slug) string {
	if _, ok := TaskOf(c, slug); ok {
		return "emu rm " + slug.String()
	}
	return "emu run --fresh" + NameOf(c, slug).Flag()
}

// TaintWarning is what emu run in the workspace slug prints when Use.WarnsFor holds for the HOME, the clone or both; ""
// for neither.
func TaintWarning(c *config.Config, slug repo.Slug, home, clone bool) string {
	if !home && !clone {
		return ""
	}
	const used = " used by a session on untrusted input\n"
	const kept = "  its git config, hooks and build output are still there\n"
	dropHome, dropClone := sys.TryLine(DropHomeCommand(c, slug)), sys.TryLine(DropCloneCommand(c, slug))
	switch {
	case !clone:
		return "this HOME was" + used + dropHome
	case !home:
		return "this workspace was" + used + kept + dropClone
	}
	if _, ok := TaskOf(c, slug); ok { // the one command drops both
		return "this workspace and its HOME were" + used + kept + dropClone
	}
	return "this workspace and its HOME were" + used + kept + dropHome + "\n" + dropClone
}

// NoteHomeUse adds a session on net to slug's record and returns the HOME's use before it. Without a record (Admit
// could not write one) it records nothing and returns the zero use.
func NoteHomeUse(c *config.Config, slug repo.Slug, net proxy.NetProfile, github, yolo bool) (Use, error) {
	var prev Use
	err := updateRecord(c, slug, func(r wsRecord, have bool) (wsRecord, bool, error) {
		if !have {
			return r, false, nil
		}
		prev = r.Home
		r.Home = prev.With(net, github, yolo)
		return r, r.Home != prev, nil
	})
	return prev, err
}

// NoteCloneUse is NoteHomeUse for slug's clone on route k. made says that this start made the clone, so nothing used it
// before.
func NoteCloneUse(c *config.Config, slug repo.Slug, k Kind, made bool, net proxy.NetProfile, github, yolo bool) (Use, error) {
	var prev Use
	err := updateRecord(c, slug, func(r wsRecord, have bool) (wsRecord, bool, error) {
		if !have {
			return r, false, nil
		}
		old := r.Clones[k]
		if !made {
			prev = old
		}
		next := prev.With(net, github, yolo)
		if next == old {
			return r, false, nil
		}
		clones := maps.Clone(r.Clones)
		if clones == nil {
			clones = map[Kind]Use{}
		}
		clones[k] = next
		r.Clones = clones
		return r, true, nil
	})
	return prev, err
}

// ResetHome forgets what the host keeps about slug's HOME once emu clean --home deleted it: the record's HOME use,
// the outbox's filed record (its drafts lived in that HOME) and the manifest of its tool config. The record's
// identity and date stay.
func ResetHome(c *config.Config, slug repo.Slug) error {
	errs := []error{updateRecord(c, slug, func(r wsRecord, have bool) (wsRecord, bool, error) {
		write := have && r.Home != (Use{})
		r.Home = Use{}
		return r, write, nil
	})}
	for _, p := range []string{OutboxRecordPath(c, slug), HomeManifestPath(c, slug)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// LoadRecords reads every record; unreadable or malformed ones count as absent.
func LoadRecords(c *config.Config) map[repo.Slug]wsRecord {
	recs := map[repo.Slug]wsRecord{}
	entries, err := os.ReadDir(recordDir(c))
	if err != nil {
		return recs
	}
	for _, e := range entries {
		slug, ok := recordSlug(e.Name())
		if !ok {
			continue
		}
		if r, ok := loadRecord(c, slug); ok {
			recs[slug] = r
		}
	}
	return recs
}

// OutboxRecordPath is the host's record of the drafts emu outbox --file sent for slug's repo.
func OutboxRecordPath(c *config.Config, s repo.Slug) string {
	return filepath.Join(c.StateDir, "outbox", s.String()+".json")
}

// ReviewedRecordPath is the host's record of the commit emu review --branch last showed for slug's repo.
func ReviewedRecordPath(c *config.Config, s repo.Slug) string {
	return filepath.Join(c.StateDir, "reviewed", s.String()+".json")
}

// PublishedRecordPath is where emu land --push records, per imported branch of slug, the commit it pushed and where
// (importer's published record): the branch state published comes from it (D-194).
func PublishedRecordPath(c *config.Config, s repo.Slug) string {
	return filepath.Join(c.StateDir, "published", s.String()+".json")
}

// LandedCachePath is the host's cache of the landed check of slug's imported branch tips (D-158).
func LandedCachePath(c *config.Config, s repo.Slug) string {
	if c.StateDir == "" {
		return "" // a bare config keeps no cache rather than one under the working directory
	}
	return filepath.Join(c.StateDir, "landed", s.String()+".json")
}

// ConflictsCachePath is the host's cache of the conflict check of the branches of slug's tasks (D-193).
func ConflictsCachePath(c *config.Config, s repo.Slug) string {
	if c.StateDir == "" {
		return "" // a bare config keeps no cache rather than one under the working directory
	}
	return filepath.Join(c.StateDir, "conflicts", s.String()+".json")
}

// PatchesCachePath is the host's cache of the patch ids of the branches of slug's tasks against the checked-out
// branch, which tell a superseded branch (D-301).
func PatchesCachePath(c *config.Config, s repo.Slug) string {
	if c.StateDir == "" {
		return "" // a bare config keeps no cache rather than one under the working directory
	}
	return filepath.Join(c.StateDir, "patches", s.String()+".json")
}

// PushedLandedCachePath is the host's cache of the landed check of the pushed branches of slug's tasks that the
// conflict check makes (#248).
func PushedLandedCachePath(c *config.Config, s repo.Slug) string {
	if c.StateDir == "" {
		return "" // a bare config keeps no cache rather than one under the working directory
	}
	return filepath.Join(c.StateDir, "pushed-landed", s.String()+".json")
}

// AnalysisCachePath is the host's cache of the review analysis of slug's imported branch tips.
func AnalysisCachePath(c *config.Config, s repo.Slug) string {
	if c.StateDir == "" {
		return "" // a bare config keeps no cache rather than one under the working directory
	}
	return filepath.Join(c.StateDir, "analysis", s.String()+".gob")
}

// HomeManifestPath is the host's manifest of the tool-config files in slug's HOME as the last session start found
// them (internal/homewatch).
func HomeManifestPath(c *config.Config, s repo.Slug) string {
	return filepath.Join(c.StateDir, "home-manifest", s.String()+".json")
}

// CloneManifestPath is the host's manifest of the git config and hooks in slug's clones as the last session start on
// each route found them (internal/homewatch).
func CloneManifestPath(c *config.Config, s repo.Slug) string {
	return filepath.Join(c.StateDir, "clone-manifest", s.String()+".json")
}

// ActivityPath is where the runner of the task whose workspace is s keeps the session's recent events while it runs
// (internal/task, DECISIONS D-564).
func ActivityPath(c *config.Config, s repo.Slug) string {
	return filepath.Join(c.StateDir, "activity", s.String()+".json")
}

// DropRecords deletes what the host keeps for a repo whose last workspace is gone: the last-use record, the
// outbox's filed record (drafts lived in the HOME that went with the workspace, so the record guards nothing and
// could refuse a new, identical draft), the reviewed-commit record, the HOME and clone manifests, the review analysis cache and
// the landed, conflict, patch-id and pushed-landed caches (derived data: the next review or check makes them again), the
// activity a killed task runner left, and the MCP queue and filed record (as for drafts). The verify
// record, the published record and the MCP audit log stay: the first two describe refs/agent/<slug>/* that survive rm,
// the other is kept for its retention. For a task workspace it deletes the task's record too, which frees
// the name, and keeps the reviewed-commit record while a commit in it is not landed (D-131): the task's refs survive,
// and the review is what a landing of them shows. A missing file is fine; any other failure warns.
func DropRecords(c *config.Config, s repo.Slug) {
	if err := removeRecord(c, s); err != nil && !errors.Is(err, os.ErrNotExist) {
		sys.Warn("%v", err)
	}
	drop := []string{OutboxRecordPath(c, s), HomeManifestPath(c, s), CloneManifestPath(c, s), AnalysisCachePath(c, s), LandedCachePath(c, s), ConflictsCachePath(c, s),
		PatchesCachePath(c, s), PushedLandedCachePath(c, s), ActivityPath(c, s)}
	t, isTask := TaskOf(c, s)
	if !isTask || reviewedLanded(c, t) {
		drop = append(drop, ReviewedRecordPath(c, s))
	}
	if isTask {
		drop = append(drop, taskPath(c, t.Parent, t.Name))
	}
	for _, p := range drop {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			sys.Warn("%v", err)
		}
	}
	if err := mcpstate.RemoveRepo(c.StateDir, s); err != nil {
		sys.Warn("%v", err)
	}
}

// removeRecord deletes slug's record under its lock, so no update under way writes it back. The lock file stays.
func removeRecord(c *config.Config, slug repo.Slug) error {
	l, err := lockRecord(c, slug)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()
	return os.Remove(recordPath(c, slug))
}

// CheckRecorded refuses, like Admit, when slug's record names another repository than the one at root. It records
// and adopts nothing: emu rm by path uses it, and emu rm by workspace name is the way past it.
func CheckRecorded(c *config.Config, slug repo.Slug, root repo.Path) error {
	prev, have := LoadRecords(c)[slug]
	if !have || prev.Roots == "" {
		return nil
	}
	roots, err := repo.RootCommits(context.Background(), root.String())
	if err != nil {
		return err
	}
	_, err = repo.CheckIdentity(context.Background(), slug, prev.Repo, prev.Roots, root.String(), roots)
	return err
}

// HostHead is the host commit slug's clone on route k was last seeded or synced at, as emu run (when it makes the
// clone) and emu sync recorded it. "" when none was recorded (no record, an older one, or a seed from --branch).
func HostHead(c *config.Config, slug repo.Slug, k Kind) string {
	r, _ := loadRecord(c, slug)
	return r.HostHeads[k]
}

// WorkSeed is the temporary commit of the owner's uncommitted changes that slug's clone on route k was seeded with
// (DECISIONS D-730); "" for a clone seeded from commits.
func WorkSeed(c *config.Config, slug repo.Slug, k Kind) string {
	r, _ := loadRecord(c, slug)
	return r.WorkSeeds[k]
}

// SetSeeded records what the seed of slug's clone on route k held: head, the host commit ("" for unknown), and
// workSeed, the temporary commit on it ("" for none). Without a record (Admit could not write one) it records nothing.
func SetSeeded(c *config.Config, slug repo.Slug, k Kind, head, workSeed string) error {
	return updateRecord(c, slug, func(r wsRecord, have bool) (wsRecord, bool, error) {
		if !have || r.HostHeads[k] == head && r.WorkSeeds[k] == workSeed {
			return r, false, nil
		}
		r.HostHeads, r.WorkSeeds = with(r.HostHeads, k, head), with(r.WorkSeeds, k, workSeed)
		return r, true, nil
	})
}

// SetHostHead records head as the host commit slug's clone on route k was synced at. Without a record it records
// nothing.
func SetHostHead(c *config.Config, slug repo.Slug, k Kind, head string) error {
	return updateRecord(c, slug, func(r wsRecord, have bool) (wsRecord, bool, error) {
		if !have || r.HostHeads[k] == head {
			return r, false, nil
		}
		r.HostHeads = with(r.HostHeads, k, head)
		return r, true, nil
	})
}

// with is a copy of m that has v for k, and no k for "".
func with(m map[Kind]string, k Kind, v string) map[Kind]string {
	m = maps.Clone(m)
	if v == "" {
		delete(m, k)
		return m
	}
	if m == nil {
		m = map[Kind]string{}
	}
	m[k] = v
	return m
}
