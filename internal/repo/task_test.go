package repo

import (
	"os/exec"
	"strings"
	"testing"
)

// A task name is a short lowercase slug, so it is one safe component of a path, a volume name and a ref; anything
// else is refused before it reaches any of them.
func TestParseTaskName(t *testing.T) {
	for _, ok := range []string{"a", "fix-login", "a1-b2-c3", "2fa", strings.Repeat("x", MaxTaskName)} {
		if n, err := ParseTaskName(ok); err != nil || n.String() != ok {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Fix", "-a", "a-", "a--b", "a_b", "a.b", "..", "../x", "a/b", "a b", "a\nb", "a.lock",
		"é", strings.Repeat("x", MaxTaskName+1)} {
		if _, err := ParseTaskName(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// A task workspace's slug is a slug ParseSlug accepts, a valid ref component, and recognizably its own task's: it
// is neither the repo's slug nor a prefix of another task's.
func TestTaskSlug(t *testing.T) {
	parent := SlugFor("/r/my.app")
	name, _ := ParseTaskName("fix-login")
	other, _ := ParseTaskName("fix")
	s, err := TaskSlug(parent, name, "0a1b2c")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseSlug(s.String()); err != nil || s == parent || !strings.HasPrefix(s.String(), parent.String()+".") {
		t.Errorf("slug %s: %v", s, err)
	}
	if out, err := exec.Command("git", "check-ref-format", "refs/agent/"+s.String()+"/feat").CombinedOutput(); err != nil {
		t.Errorf("refs/agent/%s/feat is not a valid ref: %s", s, out)
	}
	if !IsTaskSlugOf(s, parent, name) || IsTaskSlugOf(s, parent, other) || IsTaskSlugOf(s, SlugFor("/r/other"), name) ||
		IsTaskSlugOf(parent, parent, name) {
		t.Error("IsTaskSlugOf does not tell the task's slug from others")
	}
	for _, bad := range []string{"", "0a1b2", "0A1B2C", "0a1b2c3", "zzzzzz"} {
		if _, err := TaskSlug(parent, name, bad); err == nil {
			t.Errorf("suffix %q accepted", bad)
		}
	}
	if _, err := TaskSlug(parent, TaskName{}, "0a1b2c"); err == nil {
		t.Error("the zero name accepted")
	}
}
