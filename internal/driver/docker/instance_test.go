package docker

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
)

// A named instance labels what it creates with its name and lists only what carries it; the default instance labels
// nothing new and drops what another instance labelled. Every listing reap, ls and the live counts use is narrowed.
func TestInstanceLabelsAndListings(t *testing.T) {
	slug := repo.SlugFor("/r/slug")
	t.Setenv("EMU_INSTANCE", "")
	listings := map[string][]string{"sessions": sessionListArgs(), "sidecars": memberListArgs(), "networks": networkListArgs()}
	for name, args := range listings {
		if j := strings.Join(args, " "); strings.Contains(j, "--filter label=emu.instance.name") || !strings.Contains(j, `{{if not (.Label "emu.instance.name")}}`) {
			t.Errorf("default instance: %s listing %q does not drop other instances' objects", name, args)
		}
	}
	for _, args := range [][]string{instanceLabelArgs(), volumeCreateArgs("v", repo.Path{Root: "/r/slug"}, slug)} {
		if strings.Contains(strings.Join(args, " "), "emu.instance.name") {
			t.Errorf("the default instance labels an object with a name: %q", args)
		}
	}
	if workspaceVolume(slug) != "emu-ws-"+slug.String() || homeVolume(slug) != "emu-home-"+slug.String() {
		t.Errorf("default instance volumes: %s %s", workspaceVolume(slug), homeVolume(slug))
	}

	t.Setenv("EMU_INSTANCE", "it")
	listings = map[string][]string{"sessions": sessionListArgs(), "sidecars": memberListArgs(), "networks": networkListArgs()}
	for name, args := range listings {
		if !slices.Contains(args, "label=emu.instance.name=it") {
			t.Errorf("named instance: %s listing %q is not filtered on its label", name, args)
		}
	}
	for what, args := range map[string][]string{
		"containers": instanceLabelArgs(),
		"volumes":    volumeCreateArgs("v", repo.Path{Root: "/r/slug"}, slug),
		"networks":   networkCreateArgs("n", netip.MustParsePrefix("172.31.64.16/28"), slug, Deadline{Unix: 1700000000}),
	} {
		if !slices.Contains(args, "emu.instance.name=it") {
			t.Errorf("named instance: %s created without its label: %q", what, args)
		}
	}
	if ws := workspaceVolume(slug); ws != "emu-it-ws-"+slug.String() {
		t.Errorf("named instance workspace volume %s", ws)
	}
	if s, ok := volumeSlug(homeVolume(slug)); !ok || s != slug {
		t.Errorf("volumeSlug(%s) = %v, %v", homeVolume(slug), s, ok)
	}
	if _, ok := volumeSlug("emu-home-" + slug.String()); ok {
		t.Error("a named instance reads the default instance's volume as its own")
	}
}

// A named instance's proxy rejoins live sessions under the names sessions use, and only its own shared containers
// count as already attached.
func TestReconnectPlanNamedInstance(t *testing.T) {
	t.Setenv("EMU_INSTANCE", "it")
	pools, err := proxy.ParsePools("172.31.64.0/18", "172.31.128.0/18", "172.31.192.0/18")
	if err != nil {
		t.Fatal(err)
	}
	live := Deadline{Unix: time.Now().Add(time.Hour).Unix()}
	ns := []sessionNetwork{
		{Name: "d-net", Deadline: live, Attached: []string{"d", "emu-proxy"}, Subnets: []netip.Prefix{pools.Dev.Slot(1)}},
		{Name: "d-keysnet", Deadline: live, Attached: []string{"d-keys", "emu-it-proxy"}},
	}
	var got []string
	for _, a := range reconnectPlan(ns, nil, pools.Dev, time.Now()) {
		got = append(got, strings.Join(a, " "))
	}
	want := []string{
		"network connect --alias emu-proxy d-net emu-it-proxy",
		"network connect --alias emu-goproxy d-net emu-it-goproxy",
	}
	if !slices.Equal(got, want) {
		t.Errorf("plan = %q\nwant   %q", got, want)
	}
}
