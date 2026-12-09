package repo

import (
	"testing"
)

func TestParseSlug(t *testing.T) {
	for _, p := range []string{"/a/my-project", "/a/.hidden", "/a/my repo", "/a/x.y_z"} {
		s := SlugFor(p)
		if got, err := ParseSlug(s.String()); err != nil || got != s {
			t.Errorf("parseSlug(%q) = %v, %v; want the slug back", s, got, err)
		}
	}
	for _, bad := range []string{"", "claude", "a/b-abc123", "x-ABC123", "-abc12", "x-abc1234", "a b-abc123"} {
		if _, err := ParseSlug(bad); err == nil {
			t.Errorf("parseSlug(%q) accepted", bad)
		}
	}
}
