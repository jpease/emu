package docker

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// fakeInventoryDocker answers the three docker calls containerInventory makes for the slugs' volumes and logs each.
func fakeInventoryDocker(slugs []repo.Slug, log *[]string) dockerOutput {
	return func(args ...string) ([]byte, error) {
		*log = append(*log, strings.Join(args[:2], " "))
		var inspect, df []string
		var names []string
		for _, s := range slugs {
			names = append(names, workspaceVolume(s), homeVolume(s))
			inspect = append(inspect, `{"Name":"`+workspaceVolume(s)+`","Labels":{"emu.repo":"/r/`+s.String()+`"}}`, `{"Name":"`+homeVolume(s)+`"}`)
			df = append(df, `{"Name":"`+workspaceVolume(s)+`","Size":"2MB"}`, `{"Name":"`+homeVolume(s)+`","Size":"1MB"}`)
		}
		switch args[0] + " " + args[1] {
		case "volume ls":
			return []byte(strings.Join(names, "\n")), nil
		case "volume inspect":
			return []byte("[" + strings.Join(inspect, ",") + "]"), nil
		case "system df":
			return []byte("[" + strings.Join(df, ",") + "]"), nil
		}
		return nil, sys.Errorf("unexpected docker call %v", args)
	}
}

// Without needSizes an inventory of N workspaces runs no `docker system df`; with it, exactly one however many
// workspaces there are. The workspaces are the same either way except for their sizes.
func TestContainerInventoryRunsDfOnlyForSizes(t *testing.T) {
	var slugs []repo.Slug
	for _, p := range []string{"/r/a", "/r/b", "/r/c", "/r/d"} {
		slugs = append(slugs, repo.SlugFor(p))
	}
	var log []string
	plain, _, err := containerInventory(fakeInventoryDocker(slugs, &log), false)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(log, ","); got != "volume ls,volume inspect" {
		t.Errorf("without sizes docker ran %q, want volume ls and volume inspect only", got)
	}
	log = nil
	sized, _, err := containerInventory(fakeInventoryDocker(slugs, &log), true)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(log, ","); got != "volume ls,volume inspect,system df" {
		t.Errorf("with sizes docker ran %q, want one system df after volume ls and volume inspect", got)
	}
	if len(plain) != len(slugs) || len(sized) != len(slugs) {
		t.Fatalf("listed %d and %d workspaces, want %d", len(plain), len(sized), len(slugs))
	}
	for i, w := range plain {
		if w.Sized || w.SizeText() != "?" {
			t.Errorf("%s without sizes: Sized=%v, text %q, want unmeasured", w, w.Sized, w.SizeText())
		}
		s := sized[i]
		if !s.Sized || s.Size != 3_000_000 {
			t.Errorf("%s with sizes: Sized=%v Size=%d, want measured 3000000", s, s.Sized, s.Size)
		}
		if s.Slug != w.Slug || s.Repo != w.Repo || !s.LastUsed.Equal(w.LastUsed) {
			t.Errorf("%s differs beyond size: %+v vs %+v", s, s, w)
		}
	}
}
