package docker

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/sys"
)

const (
	testAssets = "0123456789abcdef"
	testDigest = "sha256:" + "ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12"
)

// fakeRegistry stands in for the daemon and the registry: it records each docker call and answers image inspect with
// labels. A pull fails with pullErr.
func fakeRegistry(t *testing.T, labels string, pullErr error) *[][]string {
	t.Helper()
	var calls [][]string
	old := runDocker
	runDocker = func(_ context.Context, w io.Writer, args ...string) error {
		calls = append(calls, args)
		switch args[0] {
		case "pull":
			return pullErr
		case "image":
			_, err := io.WriteString(w, labels)
			return err
		}
		return nil
	}
	t.Cleanup(func() { runDocker = old })
	return &calls
}

func pinImage(t *testing.T, text string) {
	t.Helper()
	old := imagePin
	imagePin = text
	t.Cleanup(func() { imagePin = old })
}

// The embedded image.pin parses: a malformed line committed there would break every emu build.
func TestEmbeddedImagePinParses(t *testing.T) {
	if _, err := parsePin(shipped.ImagePin); err != nil {
		t.Fatal(err)
	}
}

func TestParsePin(t *testing.T) {
	line := testAssets + " ghcr.io/jpease/emu@" + testDigest
	helper := testAssets + " ghcr.io/jpease/emu-keyproxy@" + testDigest
	pins, err := parsePin("# comment\n\n" + line + "\n" + helper + "\n")
	want := []Published{{testAssets, "ghcr.io/jpease/emu", testDigest}, {testAssets, "ghcr.io/jpease/emu-keyproxy", testDigest}}
	if err != nil || !slices.Equal(pins, want) {
		t.Errorf("parsePin = %+v, %v; want %+v", pins, err, want)
	}
	if pins, err := parsePin("# only comments\n"); len(pins) != 0 || err != nil {
		t.Errorf("comments only: %v, %v; want no image and no error", pins, err)
	}
	for _, bad := range []string{
		line + "\n" + line, // two lines for one image
		line + "\n" + testAssets + " ghcr.io/mirror/emu@" + testDigest,
		testAssets + " ghcr.io/jpease/emu:latest", // a tag, not a digest
		testAssets + " ghcr.io/jpease/emu@sha256:abc",
		"ABCDEF " + "ghcr.io/jpease/emu@" + testDigest,
		testAssets + " -x@" + testDigest, // would reach docker as an option
		line + " extra",
	} {
		if _, err := parsePin(bad); err == nil {
			t.Errorf("parsePin(%q) accepted it", bad)
		}
	}
}

// Each helper image is pulled by the digest pinned on its own line, for the digest of its own inputs, and tagged as
// the local build tags it, so emu up finds it: no docker build. The session line and the other helpers' lines are
// not read for it.
func TestPullPublishedHelperPullsItsOwnPin(t *testing.T) {
	other := "ab34ab34ab34ab34ab34ab34ab34ab34ab34ab34ab34ab34ab34ab34ab34ab34"
	for _, h := range HelperImages {
		digest, err := h.Digest(shipped.Assets)
		if err != nil {
			t.Fatal(err)
		}
		image, err := h.Ref(shipped.Assets)
		if err != nil {
			t.Fatal(err)
		}
		pinImage(t, testAssets+" ghcr.io/jpease/emu@sha256:"+other+"\n"+
			digest+" ghcr.io/jpease/"+h.repo+"@"+testDigest+"\n"+
			"fedcba9876543210 ghcr.io/jpease/"+HelperImages[0].repo+"x@"+testDigest+"\n")
		calls := fakeRegistry(t, `{"emu":"1","emu.assets":"`+digest+`"}`, nil)
		pulled, err := PullPublished(context.Background(), image, h.repo, digest, "")
		if !pulled || err != nil {
			t.Fatalf("%s: PullPublished = %v, %v", h.repo, pulled, err)
		}
		ref := "ghcr.io/jpease/" + h.repo + "@" + testDigest
		want := [][]string{{"pull", ref}, {"image", "inspect", "--format", "{{json .Config.Labels}}", ref}, {"tag", ref, image}}
		if !slices.EqualFunc(*calls, want, slices.Equal) {
			t.Errorf("%s: docker calls = %q, want %q", h.repo, *calls, want)
		}
	}
}

// The session image's line is the one no helper owns, whatever its position, and a helper's line is never taken for it.
func TestPublishedForSessionIgnoresHelperLines(t *testing.T) {
	pinImage(t, testAssets+" ghcr.io/jpease/emu-mcpgw@"+testDigest+"\n"+testAssets+" ghcr.io/jpease/emu@"+testDigest+"\n")
	p, ok, err := publishedFor("", testAssets, "")
	if !ok || err != nil || p.Repo != "ghcr.io/jpease/emu" {
		t.Errorf("session: %+v, %v, %v", p, ok, err)
	}
	pinImage(t, testAssets+" ghcr.io/jpease/emu-mcpgw@"+testDigest+"\n")
	if _, ok, err := publishedFor("", testAssets, ""); ok || err != nil {
		t.Errorf("only a helper line pinned: session found: %v, %v", ok, err)
	}
	if _, ok, err := publishedFor("emu-keyproxy", testAssets, ""); ok || err != nil {
		t.Errorf("helper without a line: found: %v, %v", ok, err)
	}
}

// $EMU_REGISTRY names the session image's repository; a helper image is read from a repository of the same parent
// path under its own name, with its own pinned digest.
func TestPublishedForHelperRegistryOverride(t *testing.T) {
	pinImage(t, testAssets+" ghcr.io/jpease/emu-goproxy@"+testDigest)
	p, ok, err := publishedFor("emu-goproxy", testAssets, "registry.example:5000/mirror/emu")
	if !ok || err != nil || p.Ref() != "registry.example:5000/mirror/emu-goproxy@"+testDigest {
		t.Errorf("override: %+v, %v, %v", p, ok, err)
	}
	if _, _, err := publishedFor("emu-goproxy", testAssets, "-x"); err == nil {
		t.Error("an option-like registry was accepted")
	}
}

// A helper image pinned for other inputs than the binary's (its sources changed since the last release) is no pull:
// emu builds it here, as before.
func TestPullPublishedHelperWithoutAPinForTheseInputs(t *testing.T) {
	h := KeyForwarderImage
	for _, pin := range []string{"# none yet\n", "fedcba9876543210 ghcr.io/jpease/emu-keyproxy@" + testDigest} {
		pinImage(t, pin)
		calls := fakeRegistry(t, "", nil)
		digest, _ := h.Digest(shipped.Assets)
		if pulled, err := PullPublished(context.Background(), h.repo+":"+digest, h.repo, digest, ""); pulled || err != nil || len(*calls) != 0 {
			t.Errorf("pin %q: pulled %v, %v, calls %q; want nothing done", pin, pulled, err, *calls)
		}
	}
}

// A published helper image whose emu.assets label is not the digest of the binary's inputs is refused and never tagged.
func TestPullPublishedHelperRefusesAMismatchedImage(t *testing.T) {
	h := GatewayImage
	digest, _ := h.Digest(shipped.Assets)
	pinImage(t, digest+" ghcr.io/jpease/emu-mcpgw@"+testDigest)
	calls := fakeRegistry(t, `{"emu.assets":"fedcba9876543210"}`, nil)
	pulled, err := PullPublished(context.Background(), h.repo+":"+digest, h.repo, digest, "")
	var r sys.Refusal
	if !pulled || !errors.As(err, &r) || !strings.Contains(r.Try, "--local") {
		t.Errorf("%v, %v; want a refusal naming emu build base --local", pulled, err)
	}
	for _, c := range *calls {
		if c[0] == "tag" {
			t.Errorf("the refused image was tagged: %q", c)
		}
	}
}

// The release workflow labels and pins each image with PublishedAssets: the session image's is image/'s, a helper's is
// the tag digest emu build gives its local build, and an unknown name is an error.
func TestPublishedAssets(t *testing.T) {
	want, err := ImageAssets()
	if got, gerr := PublishedAssets(SessionImageName); gerr != nil || err != nil || got != want {
		t.Errorf("session: %q, %v; want %q", got, gerr, want)
	}
	for _, h := range HelperImages {
		ref, err := h.Ref(shipped.Assets)
		got, gerr := PublishedAssets(h.repo)
		if err != nil || gerr != nil || h.repo+":"+got != ref {
			t.Errorf("%s: %q, %v; want the tag of %s", h.repo, got, gerr, ref)
		}
	}
	if _, err := PublishedAssets("emu-other"); err == nil {
		t.Error("an unknown image name was accepted")
	}
}

// A fresh install with an image published for its assets pulls it by digest and tags it: no docker build.
func TestPullPublishedPullsByDigestAndTags(t *testing.T) {
	pinImage(t, testAssets+" ghcr.io/jpease/emu@"+testDigest)
	calls := fakeRegistry(t, `{"emu":"1","emu.assets":"`+testAssets+`"}`, nil)
	pulled, err := PullPublished(context.Background(), "emu:latest", "", testAssets, "")
	if !pulled || err != nil {
		t.Fatalf("PullPublished = %v, %v", pulled, err)
	}
	ref := "ghcr.io/jpease/emu@" + testDigest
	want := [][]string{{"pull", ref}, {"image", "inspect", "--format", "{{json .Config.Labels}}", ref}, {"tag", ref, "emu:latest"}}
	if !slices.EqualFunc(*calls, want, slices.Equal) {
		t.Errorf("docker calls = %q, want %q", *calls, want)
	}
}

// $EMU_REGISTRY replaces the pinned repository; the digest stays the pinned one. A value docker could read as an
// option, or one carrying its own digest, is refused before docker runs.
func TestPullPublishedRegistryOverride(t *testing.T) {
	pinImage(t, testAssets+" ghcr.io/jpease/emu@"+testDigest)
	calls := fakeRegistry(t, `{"emu.assets":"`+testAssets+`"}`, nil)
	if _, err := PullPublished(context.Background(), "emu:latest", "", testAssets, "registry.example:5000/mirror/emu"); err != nil {
		t.Fatal(err)
	}
	if got := (*calls)[0]; !slices.Equal(got, []string{"pull", "registry.example:5000/mirror/emu@" + testDigest}) {
		t.Errorf("pull = %q", got)
	}
	for _, bad := range []string{"-x", "ghcr.io/other@" + testDigest, "GHCR.io/x"} {
		*calls = nil
		if _, err := PullPublished(context.Background(), "emu:latest", "", testAssets, bad); err == nil || len(*calls) != 0 {
			t.Errorf("registry %q: %v, calls %q; want a refusal before docker", bad, err, *calls)
		}
	}
}

// No image pinned, or one pinned for other assets (image/ changed since the last release), is no pull: the caller
// builds the image here.
func TestPullPublishedWithoutAPinForTheseAssets(t *testing.T) {
	for _, pin := range []string{"# none yet\n", "fedcba9876543210 ghcr.io/jpease/emu@" + testDigest} {
		pinImage(t, pin)
		calls := fakeRegistry(t, "", nil)
		if pulled, err := PullPublished(context.Background(), "emu:latest", "", testAssets, ""); pulled || err != nil || len(*calls) != 0 {
			t.Errorf("pin %q: pulled %v, %v, calls %q; want nothing done", pin, pulled, err, *calls)
		}
	}
}

// The asset-digest check still holds for a pulled image: one whose emu.assets label is not the binary's (a wrong pin)
// or has none is refused and never tagged, so emu:latest stays what it was and sessions refuse it as before. A failed
// pull is refused too, naming the local build.
func TestPullPublishedRefusesAMismatchedImage(t *testing.T) {
	pinImage(t, testAssets+" ghcr.io/jpease/emu@"+testDigest)
	for _, labels := range []string{`{"emu.assets":"fedcba9876543210"}`, `{"emu":"1"}`, `null`} {
		calls := fakeRegistry(t, labels, nil)
		pulled, err := PullPublished(context.Background(), "emu:latest", "", testAssets, "")
		var r sys.Refusal
		if !pulled || !errors.As(err, &r) || !strings.Contains(r.Try, "--local") {
			t.Errorf("labels %s: %v, %v; want a refusal naming emu build base --local", labels, pulled, err)
		}
		for _, c := range *calls {
			if c[0] == "tag" {
				t.Errorf("labels %s: the refused image was tagged: %q", labels, c)
			}
		}
	}
	calls := fakeRegistry(t, "", errors.New("denied"))
	_, err := PullPublished(context.Background(), "emu:latest", "", testAssets, "")
	var r sys.Refusal
	if !errors.As(err, &r) || !strings.Contains(r.What, "docker login ghcr.io") || len(*calls) != 1 {
		t.Errorf("failed pull: %v, calls %q; want a refusal naming docker login and nothing after the pull", err, *calls)
	}
}
