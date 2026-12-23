package docker

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
)

// purgeDocker answers the listings instanceObjects makes from rows keyed by the docker subcommand; the images' rows
// are keyed by their filter's kind too.
func purgeDocker(rows map[string][]string) dockerOutput {
	return func(args ...string) ([]byte, error) {
		key := args[0]
		if i := slices.Index(args, "--filter"); i >= 0 {
			kind, _, _ := strings.Cut(args[i+1], "=")
			key += " " + kind
		}
		return []byte(strings.Join(rows[key], "\n") + "\n"), nil
	}
}

func objectNames(os []InstanceObject) []string {
	names := make([]string, len(os))
	for i, o := range os {
		names[i] = string(o.Kind) + " " + o.Name
	}
	return names
}

// Only the instance's own objects are listed: w11 never lists w110's, the default instance's or a stranger's, whatever
// their names share. Compose's objects have no emu label, and a container inherits its image's.
func TestInstanceObjectsListsOnlyItsOwn(t *testing.T) {
	slug := repo.SlugFor("/r/a").String()
	got, err := instanceObjects("w11", purgeDocker(map[string][]string{
		"ps": {
			"c1\temu-w11-proxy\trunning\t\temu-w11",
			"c2\temu-w110-proxy\trunning\t\temu-w110",
			"c3\temu-w110-goproxy\trunning\tw11\temu-w110", // its image was built by w11
			"c4\temu-claude-a-1\texited\tw11\t",
			"c5\temu-claude-a-2\texited\tw110\t",
			"c6\temu-w11-mine\trunning\t\t", // named so by a person
			"c7\temu-proxy\trunning\t\temu",
		},
		"network": {
			"n1\temu-w11-egress\t\temu-w11",
			"n2\temu-w110-egress\t\temu-w110",
			"n3\temu-claude-a-1-net\tw11\t",
			"n4\tbridge\t\t",
		},
		"volume": {
			"emu-w11-ws-" + slug + "\tw11\t\t/r/a",
			"emu-w110-ws-" + slug + "\tw110\t\t/r/a",
			"emu-w11-proxy-log\t\temu-w11\t",
			"emu-w110-proxy-log\t\temu-w110\t",
			"emu-w11-runner-work\t\t\t", // not emu's
			"emu-ws-" + slug + "\t\t\t/r/a",
		},
		"image reference": {"i1\temu-w11.emu\tlatest\t<none>", "i2\temu-w11.emu-goproxy\tabc\t<none>"},
		"image label":     {"i2\temu-w11.emu-goproxy\tabc\t<none>", "i3\t<none>\t<none>\t<none>"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"container emu-w11-proxy", "container emu-claude-a-1", "network emu-w11-egress", "network emu-claude-a-1-net",
		"volume emu-w11-ws-" + slug, "volume emu-w11-proxy-log",
		"image emu-w11.emu:latest", "image emu-w11.emu-goproxy:abc", "image untagged i3",
	}
	if names := objectNames(got); !slices.Equal(names, want) {
		t.Errorf("listed %q\nwant %q", names, want)
	}
}

// An instance may be called what a default object's name goes on with: emu-ws-<slug> and emu-proxy-log are the default
// instance's, not those of the instances ws and proxy.
func TestInstanceObjectsLeavesDefaultNames(t *testing.T) {
	docker := purgeDocker(map[string][]string{
		"ps":      {"c1\temu-ws-1\texited\t\t"},
		"network": {"n1\temu-goproxy-net\t\temu"},
		"volume":  {"emu-ws-ws-a-0a1b2c\t\t\t/r/ws-a", "emu-proxy-log\t\temu\t"},
	})
	for _, name := range []string{"ws", "proxy", "goproxy"} {
		if got, err := instanceObjects(name, docker); err != nil || len(got) != 0 {
			t.Errorf("%s lists %q, %v; want nothing", name, objectNames(got), err)
		}
	}
	if _, err := instanceObjects("", docker); err == nil {
		t.Error("the default instance's objects were listed")
	}
}

// A container of the instance that has not ended is live, but for the proxy stack's, which purge stops.
func TestInstanceObjectsLiveContainers(t *testing.T) {
	got, err := instanceObjects("w11", purgeDocker(map[string][]string{"ps": {
		"c1\temu-w11-proxy\trunning\t\temu-w11", "c2\trun\trunning\tw11\t", "c3\tnew\tcreated\tw11\t", "c4\told\texited\tw11\t",
	}}))
	if err != nil {
		t.Fatal(err)
	}
	var live []string
	for _, o := range got {
		if o.Live {
			live = append(live, o.Name)
		}
	}
	if want := []string{"run", "new"}; !slices.Equal(live, want) {
		t.Errorf("live %q, want %q", live, want)
	}
}

// An image with the instance's label under another instance's name, and a volume with the label and no name of the
// instance's, are marked as not the instance's to remove.
func TestInstanceObjectsMarksForeignNames(t *testing.T) {
	got, err := instanceObjects("w11", purgeDocker(map[string][]string{
		"volume":      {"emu-ws-a-0a1b2c\tw11\t\t/r/a"},
		"image label": {"i1\temu-w110.emu\tlatest\t<none>", "i1\temu\tlatest\t<none>", "i1\texample.com/mine\tv1\t<none>"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	foreign := map[string]bool{}
	for _, o := range got {
		foreign[o.Name] = o.Foreign != ""
	}
	want := map[string]bool{"emu-ws-a-0a1b2c": true, "emu-w110.emu:latest": true, "emu:latest": true, "example.com/mine:v1": false}
	for name, f := range want {
		if got, ok := foreign[name]; !ok || got != f {
			t.Errorf("%s: listed %v, foreign %v; want foreign %v", name, ok, got, f)
		}
	}
}

// A volume is a workspace or a HOME by its name; one whose slug emu cannot read keeps the mark with no slug.
func TestPurgeVolumeKinds(t *testing.T) {
	slug := repo.SlugFor("/r/a")
	for _, tc := range []struct {
		volume          string
		workspace, home bool
		slug            repo.Slug
	}{
		{"emu-w11-ws-" + slug.String(), true, false, slug},
		{"emu-w11-home-" + slug.String(), false, true, slug},
		{"emu-w11-ws-odd", true, false, repo.Slug{}},
		{"emu-w11-proxy-log", false, false, repo.Slug{}},
	} {
		o := purgeVolume("w11", tc.volume, "/r/a")
		if o.Workspace != tc.workspace || o.Home != tc.home || o.Slug != tc.slug || o.Foreign != "" {
			t.Errorf("%s: %+v", tc.volume, o)
		}
	}
}

// A listing that fails, or a line that cannot be read, stops the purge: the object may be a live session.
func TestInstanceObjectsUnreadableListing(t *testing.T) {
	if _, err := instanceObjects("w11", purgeDocker(map[string][]string{"ps": {"c1\temu-x"}})); err == nil {
		t.Error("a short line was skipped")
	}
	down := func(...string) ([]byte, error) { return nil, errors.New("down") }
	if _, err := instanceObjects("w11", down); err == nil {
		t.Error("a failed listing passed for an empty one")
	}
}

// Only the proxy stack's containers are forced; an image goes by its name, so its other names stay.
func TestRemoveArgs(t *testing.T) {
	for _, tc := range []struct {
		o    InstanceObject
		want string
	}{
		{InstanceObject{Kind: ObjectContainer, ref: "c1", stack: true}, "container rm --force --volumes c1"},
		{InstanceObject{Kind: ObjectContainer, ref: "c2"}, "container rm c2"},
		{InstanceObject{Kind: ObjectImage, Name: "emu-w11.emu:latest", ref: "emu-w11.emu:latest"}, "image rm emu-w11.emu:latest"},
	} {
		if got := strings.Join(removeArgs(tc.o), " "); got != tc.want {
			t.Errorf("removeArgs = %q, want %q", got, tc.want)
		}
	}
}
