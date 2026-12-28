package emu

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

func decodeList(t *testing.T, d ListDoc) ListDoc {
	t.Helper()
	var b bytes.Buffer
	if err := sys.WriteJSON(&b, d); err != nil {
		t.Fatal(err)
	}
	var got ListDoc
	dec := json.NewDecoder(&b)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return got
}

func TestListDocEmptyHasEmptyArrays(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	if err := sys.WriteJSON(&b, buildListDoc(workspace.Inventory{Complete: true}, nil, nil, nil, nil)); err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"workspaces", "images", "other_volumes", "containers", "sessions", "notes"} {
		if string(raw[k]) != "[]" {
			t.Errorf("%s = %s, want []", k, raw[k])
		}
	}
	if string(raw["complete"]) != "true" {
		t.Errorf("complete = %s", raw["complete"])
	}
}

func TestListDocWorkspaces(t *testing.T) {
	t.Parallel()
	used := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	inv := workspace.Inventory{
		WS: []workspace.Info{
			{Kind: "macos", Slug: repo.Slug{S: "app-1"}, Size: 2048, Sized: true, Repo: "/r/app", LastUsed: used},
			{Kind: "docker", Slug: repo.Slug{S: "old-2"}},
		},
		Other: []string{"emu-stray"},
		Notes: []string{"macOS VM: vm_dir unreadable"},
	}
	states := []workspace.WorkState{{Commits: 2, Dirty: true}, {Unknown: "docker is down"}}
	images := []imageRow{{"app-1", "emu-web:latest", "built"}}
	got := decodeList(t, buildListDoc(inv, states, images, []ContainerDoc{{"emu-proxy", "Up 2 hours"}}, nil))

	a, b := got.Workspaces[0], got.Workspaces[1]
	if a.Route != "macos" || a.Workspace != "app-1" || a.SizeBytes == nil || *a.SizeBytes != 2048 || a.Repo != "/r/app" ||
		a.LastUsed == nil || !a.LastUsed.Equal(used) || a.Unimported != (UnimportedDoc{2, true, "", 0}) {
		t.Errorf("first workspace = %+v", a)
	}
	if b.SizeBytes != nil || b.LastUsed != nil || b.Repo != "" || b.Unimported.Unknown != "docker is down" {
		t.Errorf("second workspace (unmeasured, unknown) = %+v", b)
	}
	if got.Images[0] != (ImageDoc{"app-1", "emu-web:latest", "built"}) || got.OtherVolumes[0] != "emu-stray" ||
		got.Containers[0] != (ContainerDoc{"emu-proxy", "Up 2 hours"}) || got.Complete || got.Notes[0] != "macOS VM: vm_dir unreadable" {
		t.Errorf("doc = %+v", got)
	}
}

// A named workspace shows what --workspace takes and the repo it belongs to, and its next steps carry the flag.
func TestListDocNamesTheWorkspace(t *testing.T) {
	t.Parallel()
	own := repo.SlugFor("/r/app")
	ws := workspace.WithOwners([]workspace.Info{{Slug: own, Repo: "/r/app"}, {Slug: repo.NamedSlug(own, wsName(t, "two")), Repo: "/r/app"}}, nil)
	got := decodeList(t, buildListDoc(workspace.Inventory{WS: ws}, make([]workspace.WorkState, 2), nil, nil, nil)).Workspaces
	if got[0].WorkspaceName != "" || got[0].Parent != "" || got[1].WorkspaceName != "two" || got[1].Parent != own.String() || got[1].Task != "" {
		t.Errorf("workspaces %+v", got)
	}
	if a := got[1].AllowedActions; len(a) != 1 || a[0].Command != "emu review --workspace two /r/app" {
		t.Errorf("actions %+v", a)
	}
}

func TestParseContainers(t *testing.T) {
	t.Parallel()
	got := parseContainers("emu-proxy\tUp 2 hours\nemu-x\tExited (0) 1 minute ago\n")
	if len(got) != 2 || got[1] != (ContainerDoc{"emu-x", "Exited (0) 1 minute ago"}) {
		t.Errorf("got %+v", got)
	}
	if got := parseContainers(""); got == nil || len(got) != 0 {
		t.Errorf("empty = %#v", got)
	}
}

// assertSafeActions fails when an action is not a stable snake_case name with an emu command, or carries an override
// flag: allowed_actions never hands a lead agent the way past a security gate.
func assertSafeActions(t *testing.T, acts []sys.Action) {
	t.Helper()
	for _, a := range acts {
		if a.Action == "" || strings.Trim(a.Action, "abcdefghijklmnopqrstuvwxyz_") != "" || !strings.HasPrefix(a.Command, "emu ") {
			t.Errorf("action %+v is not a snake_case name with an emu command", a)
		}
		for _, bad := range []string{"--accept-risky", "--yes", "--force", "--allow", "--accept-secret", "--no-input"} {
			if strings.Contains(a.Command, bad) {
				t.Errorf("action %+v carries %s", a, bad)
			}
		}
	}
}

func TestWorkspaceActions(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		repo  string
		task  string
		state workspace.WorkState
		want  []string
	}{
		{"unknown repo", "", "", workspace.WorkState{Commits: 3}, nil},
		{"task workspace", "/r/app", "fix", workspace.WorkState{Commits: 1}, []string{"import:emu import --task fix /r/app", "review:emu review --task fix /r/app"}},
		{"clean", "/r/app", "", workspace.WorkState{}, []string{"review:emu review /r/app"}},
		{"commits", "/r/app", "", workspace.WorkState{Commits: 2}, []string{"import:emu import /r/app", "review:emu review /r/app"}},
		{"dirty", "/r/app", "", workspace.WorkState{Dirty: true}, []string{"import:emu import /r/app", "review:emu review /r/app"}},
		{"unmeasured", "/r/app", "", workspace.WorkState{Unknown: "docker is down"}, []string{"import:emu import /r/app", "review:emu review /r/app"}},
		{"nested repository only", "/r/app", "", workspace.WorkState{Nested: 1}, []string{"review:emu review /r/app"}},
		{"spaced path", "/r/my app", "", workspace.WorkState{Commits: 1}, []string{"import:emu import '/r/my app'", "review:emu review '/r/my app'"}},
	} {
		acts := workspaceActions(workspace.Info{Repo: tt.repo, Task: tt.task}, tt.state)
		if acts == nil {
			t.Fatalf("%s: nil actions, want an empty list", tt.name)
		}
		var got []string
		for _, a := range acts {
			got = append(got, a.Action+":"+a.Command)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: actions = %q, want %q", tt.name, got, tt.want)
		}
		assertSafeActions(t, acts)
		for _, a := range acts {
			if want := a.Action == "import"; a.OwnerStep != want {
				t.Errorf("%s: %s owner_step = %v, want %v (no tool runs import; task_review runs review)", tt.name, a.Action, a.OwnerStep, want)
			}
		}
	}
}

func TestListDocTaskWorkspace(t *testing.T) {
	t.Parallel()
	inv := workspace.Inventory{WS: []workspace.Info{
		{Kind: "docker", Slug: repo.Slug{S: "app-1-t-fix-abc123"}, Repo: "/r/app", Task: "fix", Parent: repo.Slug{S: "app-1"}},
		{Kind: "docker", Slug: repo.Slug{S: "app-1"}, Repo: "/r/app"},
	}}
	got := decodeList(t, buildListDoc(inv, make([]workspace.WorkState, 2), nil, nil, nil))
	if w := got.Workspaces[0]; w.Task != "fix" || w.Parent != "app-1" {
		t.Errorf("task workspace = %+v", w)
	}
	if w := got.Workspaces[1]; w.Task != "" || w.Parent != "" || w.Branches == nil {
		t.Errorf("own workspace = %+v", w)
	}
}

// ls lists a flagged branch with its base's result beside the flag, and --json carries verify_base.
func TestBranchesTextShowsFlagBase(t *testing.T) {
	t.Parallel()
	ws := []workspace.Info{{Slug: repo.Slug{S: "app-1"}}}
	bs := [][]importer.BranchStatus{{{Branch: "feat", State: importer.StateImported, Verify: importer.VerifyFlagged, VerifyBase: "failed"}}}
	if got, want := branchesText(ws, bs), "  app-1  feat  imported  verify flagged (base fails too)\n"; !strings.HasSuffix(got, want) {
		t.Errorf("branchesText = %q, want it to end %q", got, want)
	}
	b, err := json.Marshal(bs[0][0])
	if err != nil || !strings.Contains(string(b), `"verify_base":"failed"`) {
		t.Errorf("json = %s, %v", b, err)
	}
}
