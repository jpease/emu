package repo

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// A named workspace's slug has a slug's shape and gives its name back for its own repo alone. It is never the repo's own
// slug, nor read as a task's.
func TestNamedSlug(t *testing.T) {
	name, err := ParseWorkspaceName("two-b")
	if err != nil {
		t.Fatal(err)
	}
	task, _ := ParseTaskName("two-b")
	for _, path := range []string{"/r/app", "/r/my.app_x", "/r/..odd"} {
		parent := SlugFor(path)
		s := NamedSlug(parent, name)
		if _, err := ParseSlug(s.String()); err != nil || s == parent {
			t.Errorf("%s: slug %s, %v", path, s, err)
		}
		if got, ok := NameOfSlug(s, parent); !ok || got != name {
			t.Errorf("%s: name %q, %v", path, got, ok)
		}
		if NameIn(path, s) != name || NameIn(path, parent) != (WorkspaceName{}) || NameIn("/r/other", s) != (WorkspaceName{}) {
			t.Errorf("%s: NameIn does not tell the repo's named workspace from others", path)
		}
		taskSlug, _ := TaskSlug(parent, task, parent.String()[len(parent.String())-6:])
		if _, ok := NameOfSlug(taskSlug, parent); ok {
			t.Errorf("%s: task slug %s read as a named workspace", path, taskSlug)
		}
		if _, ok := TaskOfSlug(s.String(), parent); ok {
			t.Errorf("%s: named slug %s read as a task's", path, s)
		}
	}
	if got := NamedSlug(Slug{S: "app-1a2b3c"}, name).String(); got != "app_two-b-1a2b3c" {
		t.Errorf("slug %s", got)
	}
}

func TestTakeWorkspace(t *testing.T) {
	task, _ := ParseTaskName("fix")
	rest, name, err := TakeWorkspace([]string{"--json", "--workspace", "two", "/r"}, nil)
	if err != nil || name.String() != "two" || !slices.Equal(rest, []string{"--json", "/r"}) {
		t.Errorf("rest %q, name %q, %v", rest, name, err)
	}
	for _, tc := range []struct {
		args []string
		task *TaskName
		want string
	}{
		{[]string{"--workspace"}, nil, "needs a value"},
		{[]string{"--workspace", "a", "--workspace", "b"}, nil, "twice"},
		{[]string{"--workspace", "a"}, &task, "--task"},
		{[]string{"--workspace", "../x"}, nil, "workspace name"},
		{[]string{"--workspace", "a_b"}, nil, "workspace name"},
	} {
		var ue sys.UsageError
		if _, _, err := TakeWorkspace(tc.args, tc.task); !errors.As(err, &ue) || !strings.Contains(ue.Msg, tc.want) {
			t.Errorf("%q: %v, want a usage error with %q", tc.args, err, tc.want)
		}
	}
}
