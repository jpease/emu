// Package transcripts is the host's archive of what each session's agent CLI recorded of its conversation (DECISIONS
// D-562): at a session's end emu copies the transcript files out of the session's HOME into $EMU_STATE/transcripts,
// which no session reaches. HOME persists and every later session can write it, so the copy is what an owner can trust
// to be as the session left it. The entries are the session's data: they are checked by name and type, written to
// files emu names below a directory of their own, and never run.
package transcripts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// root is one HOME-relative file or directory a CLI keeps transcripts in.
type root struct{ tool, path string }

var roots = []root{
	{"claude", ".claude/projects"}, {"claude", ".claude/history.jsonl"},
	{"codex", ".codex/sessions"}, {"codex", ".codex/archived_sessions"}, {"codex", ".codex/history.jsonl"},
	{"gemini", geminiRoot},
	{"omp", ".omp/agent/sessions"},
}

// geminiRoot also holds downloads and caches: only <project>/chats/ and <project>/logs.json below it are transcripts.
const geminiRoot = ".gemini/tmp"

// Paths are the HOME-relative files and directories the transcripts lie in or are, for wsscript.TranscriptsScript.
func Paths() []string {
	out := make([]string, len(roots))
	for i, r := range roots {
		out[i] = r.path
	}
	return out
}

// toolOf is the CLI whose transcript the clean HOME-relative path rel is, "" for any other file. It ignores case: the
// macOS guest's file system does, so a directory made as .Claude is the one claude writes to.
func toolOf(rel string) string {
	rel = strings.ToLower(rel)
	for _, r := range roots {
		below, ok := strings.CutPrefix(rel, r.path+"/")
		if !ok && rel != r.path {
			continue
		}
		if r.path == geminiRoot {
			_, in, _ := strings.Cut(below, "/")
			if in != "logs.json" && !strings.HasPrefix(in, "chats/") {
				continue
			}
		}
		return r.tool
	}
	return ""
}

// holdsTranscripts reports whether rel is a directory above, or at, a place transcripts are kept in: a link there
// hides all of them.
func holdsTranscripts(rel string) bool {
	rel = strings.ToLower(rel)
	return slices.ContainsFunc(roots, func(r root) bool { return rel == r.path || strings.HasPrefix(r.path, rel+"/") })
}

// Limits bound one snapshot and one repo's archive. A file is counted with the directories made for it.
type Limits struct {
	Snapshot sys.Size
	Entries  int
	Repo     sys.Size
	RepoAll  int // entries over all of a repo's snapshots
}

// The owner's limits (D-562): a snapshot over its own is cut and says so; an archive at its limit takes no new
// snapshot and keeps the old ones.
const (
	MaxSnapshot        = 256 * sys.MiB
	MaxSnapshotEntries = 10_000
	MaxRepo            = 2 * sys.GiB
	MaxRepoEntries     = 100_000
)

// LimitsFor are the limits on a state volume with free bytes left: a snapshot also takes at most half of what is free
// above emu's floor, as an import does.
func LimitsFor(free sys.Size) Limits {
	return Limits{Snapshot: min(MaxSnapshot, sys.ImportBudget(free, free, sys.DefaultMinFree)), Entries: MaxSnapshotEntries,
		Repo: MaxRepo, RepoAll: MaxRepoEntries}
}

// Source is the session a snapshot is of.
type Source struct {
	Session string         `json:"session"`   // the backend's session id, as in the session record
	Slug    string         `json:"workspace"` // the workspace whose HOME it ran on: the repo's own or a task's
	Route   workspace.Kind `json:"route"`
	Repo    string         `json:"repo,omitempty"`
}

// SourceOf is the source of session in slug's workspace on route, with the repo the host's record names.
func SourceOf(c *config.Config, session string, slug repo.Slug, route workspace.Kind) Source {
	return Source{Session: session, Slug: slug.String(), Route: route, Repo: workspace.LoadRecords(c)[slug].Repo}
}

// File is one transcript a snapshot holds, at home/<Path> in its directory. Path is the session's name for it.
type File struct {
	Path   string `json:"path"`
	Tool   string `json:"tool"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// LeftOut is one entry that is, or stands where, a transcript and was not copied.
type LeftOut struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// maxLeftOut bounds the left-out entries a snapshot names; LeftOutCount counts them all.
const maxLeftOut = 100

// Snapshot is one session's transcripts in the archive: its manifest.json. Files whose content an earlier snapshot
// holds under the same path are counted in Unchanged and not stored again. A pruned one (Prune) no longer holds its
// files: Files then says what it held.
type Snapshot struct {
	Source
	Taken        time.Time  `json:"taken"`
	Files        []File     `json:"files"`
	Unchanged    int        `json:"unchanged"`
	LeftOut      []LeftOut  `json:"left_out,omitempty"`
	LeftOutCount int        `json:"left_out_count,omitempty"`
	Stopped      string     `json:"stopped,omitempty"` // why the copy ended early; the files before that point are held
	Untrusted    bool       `json:"untrusted"`         // always true: the paths and the files are the session's
	Pruned       *time.Time `json:"pruned,omitempty"`  // when Prune deleted the files; nil while they are held
	Dir          string     `json:"dir,omitempty"`     // the snapshot's directory; set when read, never stored
}

// Size is the bytes of the transcripts s lists.
func (s Snapshot) Size() sys.Size {
	var n sys.Size
	for _, f := range s.Files {
		n += sys.Size(f.Size)
	}
	return n
}

const (
	manifestFile = "manifest.json"
	homeDir      = "home" // the copied files, at their HOME-relative paths
	stagePrefix  = ".staging-"
)

func base(c *config.Config) string { return filepath.Join(c.StateDir, "transcripts") }

// Dir is where the snapshots of owner's repo are.
func Dir(c *config.Config, owner repo.Slug) string { return filepath.Join(base(c), owner.String()) }

// OwnerOf is the slug of the repo whose archive takes the snapshots of slug's workspace: a task's and a named
// workspace's go to their repo's.
func OwnerOf(c *config.Config, slug repo.Slug) repo.Slug {
	if t, ok := workspace.TaskOf(c, slug); ok {
		return t.Parent
	}
	parent := repo.SlugAt(workspace.LoadRecords(c)[slug].Repo)
	if _, ok := repo.NameOfSlug(slug, parent); ok {
		return parent
	}
	return slug
}

// Owners lists the repos that have an archive.
func Owners(c *config.Config) ([]repo.Slug, error) {
	ents, err := os.ReadDir(base(c))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []repo.Slug
	for _, e := range ents {
		if s, err := repo.ParseSlug(e.Name()); err == nil && e.IsDir() {
			out = append(out, s)
		}
	}
	return out, nil
}

// List is the snapshots of owner's repo, oldest first; none when it has no archive. A manifest that cannot be read is
// an error, with the snapshots that could be.
func List(c *config.Config, owner repo.Slug) ([]Snapshot, error) {
	dir := Dir(c, owner)
	ents, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Snapshot
	var errs []error
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		d := filepath.Join(dir, e.Name())
		s, err := readManifest(d)
		if err != nil {
			errs = append(errs, fmt.Errorf("cannot read the snapshot %s: %w", d, err))
			continue
		}
		out = append(out, s)
	}
	return out, errors.Join(errs...)
}

func readManifest(dir string) (Snapshot, error) {
	var s Snapshot
	b, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(b, &s)
	s.Dir = dir
	return s, err
}

// Usage is what an archive takes on disk.
type Usage struct {
	Snapshots, Entries int
	Size               sys.Size
}

func (u Usage) String() string {
	noun := "snapshots"
	if u.Snapshots == 1 {
		noun = "snapshot"
	}
	return fmt.Sprintf("%d %s, %s", u.Snapshots, noun, u.Size.Short())
}

// UsageOf measures the archive of owner's repo; zero when it has none.
func UsageOf(c *config.Config, owner repo.Slug) (Usage, error) {
	var u Usage
	dir := Dir(c, owner)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		u.Entries++
		if filepath.Dir(p) == dir && !strings.HasPrefix(d.Name(), ".") {
			u.Snapshots++
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		u.Size += sys.Size(fi.Size())
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return u, nil
	}
	return u, err
}

func lock(c *config.Config, owner repo.Slug) (func(), error) {
	return c.LockFile("transcripts-" + owner.String())
}

// Remove deletes the archive of owner's repo and returns what it held.
func Remove(c *config.Config, owner repo.Slug) (Usage, error) {
	unlock, err := lock(c, owner)
	if err != nil {
		return Usage{}, err
	}
	defer unlock()
	u, err := UsageOf(c, owner)
	if err != nil {
		return u, err
	}
	return u, os.RemoveAll(Dir(c, owner))
}

// FullError is Save's refusal of a snapshot the repo's archive has no room for.
type FullError struct {
	Owner repo.Slug
	Used  Usage
	Limit sys.Size
}

func (e FullError) Error() string {
	return fmt.Sprintf("the transcript archive of %s is full (%s; limit %s); old ones are kept\n"+
		"  these transcripts are only in the session's HOME, which later sessions can change\n"+
		"  this deletes the archived snapshots:\n%s",
		e.Owner, e.Used, e.Limit, sys.TryLine("emu transcripts rm "+e.Owner.String()))
}

// Report says on w what the owner must know of a Save: what was left out, or why nothing was archived. A copy with
// nothing amiss prints nothing.
func Report(w io.Writer, s Snapshot, err error) {
	if err != nil {
		sys.Say(w, sys.WarnLine, "transcripts not archived: %s", sys.Sanitize(err.Error()))
		return
	}
	if s.Stopped != "" {
		sys.Say(w, sys.WarnLine, "the transcript copy ended early (%s); %d files are in %s", sys.SanitizeLine(s.Stopped), len(s.Files), s.Dir)
	}
	if s.LeftOutCount > 0 {
		first := s.LeftOut[0]
		sys.Say(w, sys.WarnLine, "%d transcript entries were not archived, the first %s (%s)\n  %s names them", s.LeftOutCount,
			sys.SanitizeLine(first.Path), first.Reason, filepath.Join(s.Dir, manifestFile))
	}
}
