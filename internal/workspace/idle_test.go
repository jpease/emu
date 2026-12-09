package workspace

import (
	"errors"
	"strings"
	"syscall"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
)

func TestProveIdle(t *testing.T) {
	slug := repo.SlugFor("/repos/a")
	lock := &Lock{slug: slug}
	tests := []struct {
		name string
		live []string
		want []string // sessions in the refusal; nil: idle
	}{
		{"no containers", nil, nil},
		{"empty list", []string{}, nil},
		{"one session", []string{"emu-claude-a-1"}, []string{"emu-claude-a-1"}},
		{"two sessions", []string{"emu-claude-a-1", "emu-codex-a-2"}, []string{"emu-claude-a-1", "emu-codex-a-2"}},
	}
	for _, tt := range tests {
		idle, err := ProveIdle(lock, tt.live)
		if tt.want == nil {
			if err != nil || idle.Slug != slug {
				t.Errorf("%s: got (%v, %v), want idle proof for %s", tt.name, idle, err, slug)
			}
			continue
		}
		var live LiveError
		if !errors.As(err, &live) || live.Slug != slug || strings.Join(live.Sessions, ",") != strings.Join(tt.want, ",") {
			t.Errorf("%s: got %v, want LiveError with %v", tt.name, err, tt.want)
		}
		if (idle != Idle{}) {
			t.Errorf("%s: refusal returned a proof", tt.name)
		}
	}
}

func TestLiveErrorMessage(t *testing.T) {
	slug := repo.SlugFor("/repos/a")
	if got := (LiveError{Slug: slug}).Error(); !strings.Contains(got, "in use by another") {
		t.Errorf("lock-only message: %q", got)
	}
	got := (LiveError{Slug: slug, Sessions: []string{"emu-claude-a-1", "emu-codex-a-2"}}).Error()
	for _, want := range []string{slug.String(), "emu-claude-a-1, emu-codex-a-2", "exit it first"} {
		if !strings.Contains(got, want) {
			t.Errorf("message %q lacks %q", got, want)
		}
	}
}

func TestLockOutcome(t *testing.T) {
	slug := repo.SlugFor("/repos/a")
	var live LiveError
	if err := lockOutcome(slug, syscall.EWOULDBLOCK); !errors.As(err, &live) {
		t.Errorf("EWOULDBLOCK: got %v, want LiveError", err)
	}
	if err := lockOutcome(slug, syscall.EACCES); errors.As(err, &live) || !errors.Is(err, syscall.EACCES) {
		t.Errorf("EACCES: got %v, want a wrapped non-LiveError", err)
	}
}

func TestLockWorkspace(t *testing.T) {
	c := &config.Config{TmpDir: t.TempDir()}
	a, b := repo.SlugFor("/repos/a"), repo.SlugFor("/repos/b")
	first, err := LockWorkspace(c, a)
	if err != nil {
		t.Fatal(err)
	}
	var live LiveError
	if _, err := LockWorkspace(c, a); !errors.As(err, &live) || live.Slug != a {
		t.Errorf("second lock on the same workspace: got %v, want LiveError", err)
	}
	other, err := LockWorkspace(c, b)
	if err != nil {
		t.Errorf("lock on another workspace: %v", err)
	} else {
		other.Release()
	}
	first.Release()
	again, err := LockWorkspace(c, a)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	again.Release()
}
