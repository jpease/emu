// Package workspace is what the host knows about each workspace: the per-repo lock and idleness, the
// records, unimported work, the gc policy and the ls rendering.
package workspace

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// Kind names a backend in ls output, messages and policy show.
type Kind string

const (
	KindContainer Kind = "container"
	KindMacOS     Kind = "macos"
	KindLinuxVM   Kind = "linux-vm" // the Linux route's sessions in Linux VMs (D-400)
)

// Linux reports whether k runs the container route's Linux image.
func (k Kind) Linux() bool { return k == KindContainer }

// VM reports whether k runs each session in a VM of its own, whose workspace lives in the VM driver's store between
// sessions: the macOS VM route and the Linux VM route.
func (k Kind) VM() bool { return k == KindMacOS || k == KindLinuxVM }

// WipBranch is the branch the export script (wsscript.ExportScript) commits uncommitted work to.
const WipBranch = "emu-wip-export"

// wsRecord is what the host remembers about a repo's workspaces, in <StateDir>/workspaces/<slug>.json: the repo
// they were seeded from (the slug only hashes its path), when a session or import last used them and how sessions
// used the HOME and each route's clone, and emu quarantine's mark.
type wsRecord struct {
	Repo       string          `json:"repo"`
	Roots      string          `json:"roots,omitempty"` // repo.RootCommits at seed time; "" for a record that predates identities
	LastUsed   time.Time       `json:"lastUsed"`
	Home       Use             `json:"home"`
	Clones     map[Kind]Use    `json:"clones,omitempty"`
	WorkSeeds  map[Kind]string `json:"workSeeds,omitempty"` // the temporary commit of uncommitted changes each route's clone was seeded with
	HostHeads  map[Kind]string `json:"hostHeads,omitempty"` // the host HEAD each route's clone was last seeded or synced at, where recorded
	Quarantine *Quarantine     `json:"quarantine,omitempty"`
}

func parseRecord(b []byte) (wsRecord, error) {
	var r wsRecord
	if err := json.Unmarshal(b, &r); err != nil || !filepath.IsAbs(r.Repo) || r.LastUsed.IsZero() {
		return wsRecord{}, sys.Errorf("bad workspace record")
	}
	return r, nil
}

// recordSlug is the slug a record file is named for.
func recordSlug(name string) (repo.Slug, bool) {
	base, ok := strings.CutSuffix(name, ".json")
	slug, err := repo.ParseSlug(base)
	return slug, ok && err == nil
}

// Info is one backend's sandbox state for a repo: the clone and its sessions' HOME.
type Info struct {
	Kind     Kind
	Slug     repo.Slug
	Size     sys.Size
	Sized    bool      // size was measured
	Repo     string    // the repo it was seeded from; "" when unknown
	LastUsed time.Time // last session or import; the creation time when none was recorded; zero when unknown
	// Quarantined: emu quarantine froze the repo's workspaces; gc passes them over.
	Quarantined bool
	// Task is the task's name when this is a task workspace (docs/design/host-tasks.md section 4.3), and Parent the
	// slug of the repo it belongs to; both are zero for a repo's own workspace.
	Task   string
	Parent repo.Slug
	// Name is the workspace's name when it is a named one (DECISIONS D-725); Parent is then set too.
	Name repo.WorkspaceName
	// HostHead is the host commit the clone was last seeded or synced at, as the record holds it; "" when not recorded.
	HostHead string
	// WorkSeed is the temporary commit of the owner's uncommitted changes the clone was seeded with (D-730); "" for none.
	WorkSeed string
}

func (w Info) String() string { return string(w.Kind) + " workspace " + w.Slug.String() }

// withRecord takes the recorded repo and host head over the backend's own (a volume label) and the later of the two dates.
func (w Info) withRecord(r wsRecord, ok bool) Info {
	if !ok {
		return w
	}
	w.Repo, w.Quarantined, w.HostHead, w.WorkSeed = r.Repo, r.Quarantine != nil, r.HostHeads[w.Kind], r.WorkSeeds[w.Kind]
	if r.LastUsed.After(w.LastUsed) {
		w.LastUsed = r.LastUsed
	}
	return w
}

// Refresh is w with what its record says now, for a decision made a while after w was listed. Its size is not measured
// again.
func Refresh(c *config.Config, w Info) Info { return w.withRecord(loadRecord(c, w.Slug)) }

func WithRecords(ws []Info, recs map[repo.Slug]wsRecord) []Info {
	out := make([]Info, len(ws))
	for i, w := range ws {
		r, ok := recs[w.Slug]
		out[i] = w.withRecord(r, ok)
	}
	return out
}

// WithOwners marks each of ws that is a task workspace with its task's name and repo, and each named workspace with its
// name and repo.
func WithOwners(ws []Info, tasks map[repo.Slug]Task) []Info {
	for i, w := range ws {
		if t, ok := tasks[w.Slug]; ok {
			ws[i].Task, ws[i].Parent = t.Name.String(), t.Parent
			continue
		}
		if w.Repo == "" {
			continue
		}
		parent := repo.SlugAt(w.Repo)
		if n, ok := repo.NameOfSlug(w.Slug, parent); ok {
			ws[i].Name, ws[i].Parent = n, parent
		}
	}
	return ws
}

// Args are the options that name w in a command on its repo; none for the repo's own workspace.
func (w Info) Args() []string {
	if w.Task != "" {
		return []string{"--task", w.Task}
	}
	return w.Name.Args()
}

func (w Info) SizeText() string {
	if !w.Sized {
		return "?"
	}
	return w.Size.Short()
}

// Reclaimed totals the sizes of deleted workspaces; an unmeasured one makes the total a lower bound.
func Reclaimed(ws []Info) string {
	var n sys.Size
	exact := true
	for _, w := range ws {
		n += w.Size
		exact = exact && w.Sized
	}
	if exact {
		return n.Short()
	}
	return "at least " + n.Short()
}

func SortWorkspaces(ws []Info) {
	sort.Slice(ws, func(i, j int) bool {
		if ws[i].Slug != ws[j].Slug {
			return ws[i].Slug.String() < ws[j].Slug.String()
		}
		return ws[i].Kind < ws[j].Kind
	})
}

// Inventory is every backend's workspaces with what the host recorded about each. complete is false when a
// backend could not be listed; notes say which.
type Inventory struct {
	WS        []Info
	Other     []string // container route: emu volumes that belong to no workspace
	OtherDirs []string // macOS VM route: paths under the workspace store and vm_dir that belong to no workspace
	Notes     []string
	Complete  bool
}

func (inv Inventory) Of(slug repo.Slug) []Info {
	var out []Info
	for _, w := range inv.WS {
		if w.Slug == slug {
			out = append(out, w)
		}
	}
	return out
}
