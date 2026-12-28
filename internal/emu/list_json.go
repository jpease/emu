package emu

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// ListDoc is `emu ls --json`. Complete is false when a backend could not be listed; Notes say which.
type ListDoc struct {
	Workspaces   []WorkspaceDoc `json:"workspaces"`
	Images       []ImageDoc     `json:"images"`        // the image extension of each container workspace whose repo's policy names one
	OtherVolumes []string       `json:"other_volumes"` // emu volumes (container route) and paths (macOS VM route) that belong to no workspace
	Containers   []ContainerDoc `json:"containers"`    // running emu containers; empty when Docker is not running
	Sessions     []SessionDoc   `json:"sessions"`      // live sessions that are no container: the macOS VMs
	Capacity     *CapacityDoc   `json:"capacity"`      // the use of each limit now; null when the policy cannot be read
	Complete     bool           `json:"complete"`
	Notes        []string       `json:"notes"`
}

// WorkspaceDoc is one workspace. SizeBytes is null when it was not measured, LastUsed when unknown, Repo is ""
// when the source repo is unknown.
type WorkspaceDoc struct {
	Route      string        `json:"route"`
	Workspace  string        `json:"workspace"`
	SizeBytes  *int64        `json:"size_bytes"`
	LastUsed   *time.Time    `json:"last_used"`
	Unimported UnimportedDoc `json:"unimported"`
	Repo       string        `json:"repo"`
	// Task is the task's name and Parent the slug of the repo it belongs to when the workspace is a task's
	// (docs/design/host-tasks.md section 4.3); both are "" for a repo's own workspace.
	Task   string `json:"task"`
	Parent string `json:"parent"`
	// Branches is where each branch imported from the workspace stands (importer.BranchStates); [] when none is
	// imported or the repo is unknown or unreadable.
	Branches []importer.BranchStatus `json:"branches"`
	// AllowedActions are the commands next valid for the workspace's repo, derived from Unimported: import when the
	// workspace holds work (or its state is unknown), review always; empty when Repo is unknown.
	AllowedActions []sys.Action `json:"allowed_actions"`
}

// UnimportedDoc is the work deleting the workspace would lose. Unknown, when not empty, says why it could not be
// measured; Commits, Dirty and Nested are then 0, false and 0. Nested counts the git repositories inside the
// workspace, which emu import cannot bring back.
type UnimportedDoc struct {
	Commits int    `json:"commits"`
	Dirty   bool   `json:"dirty"`
	Unknown string `json:"unknown"`
	Nested  int    `json:"nested"`
}

// ImageDoc is the image a container workspace's sessions run and whether it is built.
type ImageDoc struct {
	Workspace string `json:"workspace"`
	Image     string `json:"image"`
	State     string `json:"state"`
}

// ContainerDoc is one running emu container.
type ContainerDoc struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// SessionDoc is one live session that is not a container: a macOS VM, named after its clone.
type SessionDoc struct {
	Route     string `json:"route"`
	Workspace string `json:"workspace"`
	Name      string `json:"name"`
}

// vmSessions is liveSessions for each VM backend of reg.
func vmSessions(ctx context.Context, reg driver.Registry, ws []workspace.Info) ([]SessionDoc, []string) {
	out := []SessionDoc{}
	var notes []string
	for _, d := range reg.All() {
		if d == nil || !d.Kind().VM() {
			continue
		}
		s, n := liveSessions(ctx, d, ws)
		out, notes = append(out, s...), append(notes, n...)
	}
	return out, notes
}

// liveSessions asks d, a VM backend, what still runs on each of its workspaces in ws (Driver.Live: for the VM
// driver, the clones whose emu-vm holds the bundle lock). A workspace it cannot answer for becomes a note.
func liveSessions(ctx context.Context, d driver.Driver, ws []workspace.Info) ([]SessionDoc, []string) {
	out := []SessionDoc{}
	var notes []string
	for _, w := range ws {
		if w.Kind != d.Kind() {
			continue
		}
		names, err := d.Live(ctx, w.Slug)
		if err != nil {
			notes = append(notes, fmt.Sprintf("live sessions of the %s not listed: %v", w, err))
			continue
		}
		for _, n := range names {
			out = append(out, SessionDoc{Route: string(w.Kind), Workspace: w.Slug.String(), Name: n})
		}
	}
	return out, notes
}

// buildListDoc assembles ls's document from the inventory and what was measured about it; states parallels inv.WS.
func buildListDoc(inv workspace.Inventory, states []workspace.WorkState, images []imageRow, containers []ContainerDoc, sessions []SessionDoc) ListDoc {
	d := ListDoc{
		Workspaces:   make([]WorkspaceDoc, len(inv.WS)),
		Images:       make([]ImageDoc, len(images)),
		OtherVolumes: append(append([]string{}, inv.Other...), inv.OtherDirs...),
		Containers:   append([]ContainerDoc{}, containers...),
		Sessions:     append([]SessionDoc{}, sessions...),
		Complete:     inv.Complete,
		Notes:        append([]string{}, inv.Notes...),
	}
	for i, w := range inv.WS {
		wd := WorkspaceDoc{Route: string(w.Kind), Workspace: w.Slug.String(), Repo: w.Repo, Task: w.Task, Parent: w.Parent.String(),
			Branches:   []importer.BranchStatus{},
			Unimported: UnimportedDoc{states[i].Commits, states[i].Dirty, states[i].Unknown, states[i].Nested}}
		wd.AllowedActions = workspaceActions(w.Repo, w.Task, states[i])
		if w.Sized {
			n := int64(w.Size)
			wd.SizeBytes = &n
		}
		if !w.LastUsed.IsZero() {
			t := w.LastUsed
			wd.LastUsed = &t
		}
		d.Workspaces[i] = wd
	}
	for i, r := range images {
		d.Images[i] = ImageDoc{r.slug, r.tag, r.state}
	}
	return d
}

// workspaceActions is what a lead agent may run next for the workspace of repo: bring its work back when it holds
// work emu import can bring back or that cannot be measured (the command a refusal of rm or --fresh names), and read
// what was imported. Never an override. A workspace whose repo is unknown has none: no command can name it. A task's
// workspace (task is its name) is addressed with --task, as the repo's own would be without.
func workspaceActions(repo, task string, s workspace.WorkState) []sys.Action {
	acts := []sys.Action{}
	if repo == "" {
		return acts
	}
	var opt []string
	if task != "" {
		opt = []string{"--task", task}
	}
	cmd := func(verb string) []string { return append(append([]string{"emu", verb}, opt...), repo) }
	if s.Importable() || s.Unknown != "" {
		acts = append(acts, sys.NewOwnerAction("import", cmd("import")...))
	}
	return append(acts, sys.NewAction("review", cmd("review")...))
}

// parseContainers parses `docker ps --format {{.Names}}\t{{.Status}}`.
func parseContainers(out string) []ContainerDoc {
	cs := []ContainerDoc{}
	for _, l := range strings.Split(out, "\n") {
		if name, status, ok := strings.Cut(l, "\t"); ok {
			cs = append(cs, ContainerDoc{name, status})
		}
	}
	return cs
}

// runningContainers are this emu instance's running containers (label emu=1); none when docker cannot list them.
func runningContainers() []ContainerDoc {
	out, _ := docker.Docker(append([]string{"ps", "--filter", "label=emu=1"}, instance.List("{{.Names}}\t{{.Status}}")...)...).Output()
	return parseContainers(string(out))
}

// listJSON is emu ls --json.
func listJSON(c *config.Config, inv workspace.Inventory) error {
	var states []workspace.WorkState
	var images []imageRow
	if len(inv.WS) > 0 {
		states = workStates(context.Background(), c, inv.WS, nil)
		images = imageRows(c, inv.WS)
	}
	var containers []ContainerDoc
	if Drivers(c).Container != nil && docker.NeedDocker(context.Background()) == nil {
		containers = runningContainers()
	}
	sessions, notes := vmSessions(context.Background(), Drivers(c), inv.WS)
	inv.Notes = append(inv.Notes, notes...)
	branches, bnotes := workspaceBranches(c, inv.WS)
	inv.Notes = append(inv.Notes, bnotes...)
	capacity, cnotes := listCapacity(c)
	inv.Notes = append(inv.Notes, cnotes...)
	doc := buildListDoc(inv, states, images, containers, sessions)
	doc.Capacity = capacity
	for i, bs := range branches {
		if bs != nil {
			doc.Workspaces[i].Branches = bs
		}
	}
	return sys.WriteJSON(os.Stdout, doc)
}

// listCapacity is Capacity under the global policy, nil when that cannot be read.
func listCapacity(c *config.Config) (*CapacityDoc, []string) {
	p, err := policy.Load(c)
	if err != nil {
		return nil, []string{fmt.Sprintf("capacity not read: %v", err)}
	}
	d, notes := Capacity(c, p, "")
	return &d, notes
}

// workspaceBranches is where each branch imported from each workspace of ws stands, parallel to ws: nil for a
// workspace with no known repo, whose repo is gone, or that has no imported branch. One that cannot be read is a note.
func workspaceBranches(c *config.Config, ws []workspace.Info) ([][]importer.BranchStatus, []string) {
	out := make([][]importer.BranchStatus, len(ws))
	var notes []string
	p, err := policy.Load(c)
	if err != nil {
		return out, nil // workStates already reported it
	}
	tasks := workspace.LoadTasks(c)
	for i, w := range ws {
		if w.Repo == "" {
			continue
		}
		if _, err := os.Stat(w.Repo); err != nil {
			continue
		}
		var task *repopkg.TaskName
		if t, ok := tasks[w.Slug]; ok {
			task = &t.Name
		}
		bs, err := importer.BranchStates(w.Repo, w.Slug, task, verificationOf(c, p, w.Repo, w.Slug))
		if err != nil {
			notes = append(notes, fmt.Sprintf("branch states of the %s not read: %v", w, err))
			continue
		}
		if len(bs) > 0 {
			out[i] = bs
		}
	}
	return out, notes
}

// branchesText is ls's list of where each imported branch stands; "" when there is none.
func branchesText(ws []workspace.Info, branches [][]importer.BranchStatus) string {
	var b strings.Builder
	for i, bs := range branches {
		for _, s := range bs {
			if b.Len() == 0 {
				b.WriteString("branches (where each imported branch stands; emu review --branch shows one):\n")
			}
			fmt.Fprintf(&b, "  %s  %s  %s  verify %s\n", ws[i].Slug, sys.SanitizeLine(s.Branch), s.State, importer.VerifyLabel(s.Verify, s.VerifyBase))
		}
	}
	return b.String()
}
