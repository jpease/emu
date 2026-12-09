package docker

import (
	"testing"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

func TestParseDockerSize(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want sys.Size
		ok   bool
	}{
		{"0B", 0, true},
		{"3.368kB", 3368, true},
		{"1.5MB", 1_500_000, true},
		{"2GB", 2_000_000_000, true},
		{"N/A", 0, false},
		{"1GiB", 0, false},
		{"", 0, false},
	} {
		got, err := parseDockerSize(tc.in)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("parseDockerSize(%q) = %v, %v; want %v ok=%v", tc.in, got, err, tc.want, tc.ok)
		}
	}
}

func TestParseVolumeSizes(t *testing.T) {
	got, err := parseVolumeSizes([]byte(`[{"Name":"a","Size":"1kB","Links":"0"},{"Name":"b","Size":"N/A"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["a"] != 1000 {
		t.Errorf("parseVolumeSizes = %v, want only a=1000", got)
	}
	if _, err := parseVolumeSizes([]byte("garbage")); err == nil {
		t.Error("garbage accepted")
	}
}

func TestContainerWorkspaces(t *testing.T) {
	a, b := repo.SlugFor("/r/a"), repo.SlugFor("/r/b")
	vols := []volumeInfo{
		{Name: homeVolume(a), CreatedAt: "2026-01-03T00:00:00Z", Labels: map[string]string{"emu.repo": "/home-label"}},
		{Name: workspaceVolume(a), CreatedAt: "2026-01-01T00:00:00Z", Labels: map[string]string{"emu.repo": "/r/a"}},
		{Name: homeVolume(b), CreatedAt: "bad date"},
		{Name: "emu-home-notaslug"},
	}
	sizes := map[string]sys.Size{homeVolume(a): 2, workspaceVolume(a): 3}
	ws, other := containerWorkspaces(vols, sizes)
	want := []workspace.Info{
		{Kind: workspace.KindContainer, Slug: a, Size: 5, Sized: true, Repo: "/r/a", LastUsed: time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)},
		{Kind: workspace.KindContainer, Slug: b},
	}
	if len(ws) != len(want) {
		t.Fatalf("workspaces = %+v, want %+v", ws, want)
	}
	for i := range want {
		if ws[i] != want[i] {
			t.Errorf("workspace %d = %+v, want %+v", i, ws[i], want[i])
		}
	}
	if len(other) != 1 || other[0] != "emu-home-notaslug" {
		t.Errorf("other = %v", other)
	}
}
