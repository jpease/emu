package vm

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	shipped "github.com/jpease/emu"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
)

// A helper image stops the proxy VM only when image.pin pins none for this binary's sources and the image cache holds
// no local build of it: a pinned one is pulled at boot and a built one is loaded, and each missing one is named by its
// role and local tag, as the boot's refusal names it. An image cache that cannot be read is an error, never "missing".
func TestMissingProxyHelpers(t *testing.T) {
	mcpgw, err := dockerdriver.GatewayImage.Ref(shipped.Assets)
	if err != nil {
		t.Fatal(err)
	}
	keyproxy, err := dockerdriver.KeyForwarderImage.Ref(shipped.Assets)
	if err != nil {
		t.Fatal(err)
	}
	pinnedOnly := func(pinned ...*dockerdriver.HelperImage) func(*dockerdriver.HelperImage) (bool, error) {
		return func(h *dockerdriver.HelperImage) (bool, error) {
			for _, p := range pinned {
				if p == h {
					return true, nil
				}
			}
			return false, nil
		}
	}
	builtOnly := func(built ...string) func(string) error {
		return func(ref string) error {
			for _, b := range built {
				if b == ref {
					return nil
				}
			}
			return fs.ErrNotExist
		}
	}
	for _, tc := range []struct {
		name   string
		pinned func(*dockerdriver.HelperImage) (bool, error)
		local  func(string) error
		want   []string // the local tags reported missing
	}{
		{"all pinned", pinnedOnly(dockerdriver.GoProxyImage, dockerdriver.KeyForwarderImage, dockerdriver.GatewayImage), builtOnly(), nil},
		{"the unpinned ones built", pinnedOnly(dockerdriver.GoProxyImage), builtOnly(keyproxy, mcpgw), nil},
		{"an unpinned one not built", pinnedOnly(dockerdriver.GoProxyImage, dockerdriver.KeyForwarderImage), builtOnly(), []string{"mcpgw image", mcpgw}},
		{"two missing", pinnedOnly(dockerdriver.GoProxyImage), builtOnly(), []string{"keyproxy image", keyproxy, "mcpgw image", mcpgw}},
	} {
		got, err := missingProxyHelpers(tc.pinned, tc.local)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		joined := strings.Join(got, "\n")
		if (len(tc.want) == 0) != (len(got) == 0) {
			t.Errorf("%s: missing %q, want %q", tc.name, got, tc.want)
		}
		for _, w := range tc.want {
			if !strings.Contains(joined, w) {
				t.Errorf("%s: missing %q does not name %q", tc.name, got, w)
			}
		}
	}

	unreadable := errors.New("permission denied")
	if _, err := missingProxyHelpers(pinnedOnly(), func(string) error { return unreadable }); !errors.Is(err, unreadable) {
		t.Errorf("an unreadable image cache: %v, want its error", err)
	}
}
