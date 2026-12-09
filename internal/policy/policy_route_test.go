package policy

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

func TestRouteKey(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/a\"]\nroute = \"macos\"\n[repo.\"/b\"]\nroute = \"container\"\n[repo.\"/c\"]\ntool = \"codex\"\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		root   string
		want   repo.Route
		pinned bool
	}{{"/a/", repo.RouteApple, true}, {"/b", repo.RouteLinux, true}, {"/c", repo.RouteLinux, false}, {"/zzz", repo.RouteLinux, false}} {
		if got, ok := p.RepoRoute(tc.root); got != tc.want || ok != tc.pinned {
			t.Errorf("RepoRoute(%s) = %v, %v; want %v, %v", tc.root, got, ok, tc.want, tc.pinned)
		}
	}
}

func TestRouteKeyRejectsOtherValues(t *testing.T) {
	_, err := ParsePolicy("p.toml", "[repo.\"/a\"]\nroute = \"linux\"\n")
	if err == nil || !strings.Contains(err.Error(), `"container" or "macos"`) || !strings.Contains(err.Error(), "route") {
		t.Errorf("err = %v, want one naming route and both allowed values", err)
	}
}

func TestRouteKeyIsRepoOnly(t *testing.T) {
	_, err := ParsePolicy("p.toml", "route = \"macos\"\n")
	if err == nil || !strings.Contains(err.Error(), "route: only allowed inside a [repo") {
		t.Errorf("err = %v, want the top-level refusal", err)
	}
}

func TestRouteSetting(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/a\"]\nroute = \"container\"\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		root   string
		forced bool
		want   Effective
	}{
		{"/a", false, Effective{"route", "container", FromRepo}},
		{"/a", true, Effective{"route", "container", FromFlag}},
		{"/b", false, Effective{"route", "container", FromDefault}},
	} {
		if got := p.RouteSetting(tc.root, workspace.KindContainer, tc.forced); got != tc.want {
			t.Errorf("RouteSetting(%s, %v) = %+v, want %+v", tc.root, tc.forced, got, tc.want)
		}
	}
}
