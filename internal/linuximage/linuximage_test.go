package linuximage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

const testAssets = "0123456789abcdef"

// fakeRegistry is a fake OCI registry over TLS for one repository: a token service, one manifest and its blobs. Every
// /v2/ request without the token is answered with a bearer challenge.
type fakeRegistry struct {
	srv      *httptest.Server
	name     string
	manifest []byte
	blobs    map[string][]byte
}

func newRegistry(t *testing.T, manifest []byte, blobs map[string][]byte) *fakeRegistry {
	t.Helper()
	r := &fakeRegistry{name: "owner/emu-linux", manifest: manifest, blobs: blobs}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *fakeRegistry) serve(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/token" {
		if req.URL.Query().Get("scope") != "repository:"+r.name+":pull" {
			http.Error(w, "bad scope", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "t0k"})
		return
	}
	if req.Header.Get("Authorization") != "Bearer t0k" {
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+r.srv.URL+`/token",service="test",scope="repository:`+r.name+`:pull"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	prefix := "/v2/" + r.name + "/"
	switch rest := strings.TrimPrefix(req.URL.Path, prefix); {
	case strings.HasPrefix(rest, "manifests/"):
		w.Header().Set("Content-Type", manifestMediaType)
		_, _ = w.Write(r.manifest)
	case strings.HasPrefix(rest, "blobs/"):
		b, ok := r.blobs[strings.TrimPrefix(rest, "blobs/")]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(b)
	default:
		http.NotFound(w, req)
	}
}

func (r *fakeRegistry) pin(digest string) Pin {
	return Pin{Assets: testAssets, Repo: strings.TrimPrefix(r.srv.URL, "https://") + "/" + r.name, Digest: digest}
}

func (r *fakeRegistry) client() Client { return Client{HTTP: r.srv.Client()} }

// artifact is the manifest the release workflow pushes for a disk: the artifact type, the assets annotation and one
// layer naming the disk's size and digest.
func artifact(t *testing.T, assets string, disk []byte) []byte {
	t.Helper()
	m := map[string]any{
		"schemaVersion": 2,
		"mediaType":     manifestMediaType,
		"artifactType":  ArtifactType,
		"config":        map[string]any{"mediaType": "application/vnd.oci.empty.v1+json", "digest": digestOf([]byte("{}")), "size": 2},
		"layers":        []map[string]any{{"mediaType": LayerMediaType, "digest": digestOf(disk), "size": len(disk)}},
		"annotations":   map[string]string{AssetsAnnotation: assets},
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func fetch(t *testing.T, r *fakeRegistry, p Pin) (Layer, string, error) {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "disk.tar.xz")
	l, err := r.client().Fetch(context.Background(), p, testAssets, dst)
	return l, dst, err
}

// noFile fails the test when a refused fetch left the disk, or its partial download, behind.
func noFile(t *testing.T, dst string) {
	t.Helper()
	for _, p := range []string{dst, dst + ".partial"} {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("a refused image left %s (%v)", p, err)
		}
	}
}

func TestFetchWritesThePinnedImage(t *testing.T) {
	disk := []byte("the disk")
	m := artifact(t, testAssets, disk)
	r := newRegistry(t, m, map[string][]byte{digestOf(disk): disk})
	l, dst, err := fetch(t, r, r.pin(digestOf(m)))
	if err != nil {
		t.Fatal(err)
	}
	if l.Digest != digestOf(disk) || l.Size != int64(len(disk)) {
		t.Errorf("layer = %+v", l)
	}
	if got, err := os.ReadFile(dst); err != nil || !bytes.Equal(got, disk) {
		t.Errorf("disk = %q, %v", got, err)
	}
}

func TestFetchRefusesATamperedLayer(t *testing.T) {
	disk := []byte("the disk")
	m := artifact(t, testAssets, disk)
	r := newRegistry(t, m, map[string][]byte{digestOf(disk): []byte("evil dsk")})
	_, dst, err := fetch(t, r, r.pin(digestOf(m)))
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("err = %v, want a refusal of the layer", err)
	}
	noFile(t, dst)
}

func TestFetchRefusesALongerLayer(t *testing.T) {
	disk := []byte("the disk")
	m := artifact(t, testAssets, disk)
	r := newRegistry(t, m, map[string][]byte{digestOf(disk): append(disk, " and more"...)})
	_, dst, err := fetch(t, r, r.pin(digestOf(m)))
	if err == nil {
		t.Fatal("a layer longer than its manifest says was accepted")
	}
	noFile(t, dst)
}

func TestFetchRefusesAManifestOtherThanThePinned(t *testing.T) {
	disk := []byte("the disk")
	pinned := artifact(t, testAssets, disk)
	served := artifact(t, testAssets, []byte("another disk"))
	r := newRegistry(t, served, map[string][]byte{digestOf([]byte("another disk")): []byte("another disk")})
	_, dst, err := fetch(t, r, r.pin(digestOf(pinned)))
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("err = %v, want a refusal of the manifest", err)
	}
	noFile(t, dst)
}

func TestFetchRefusesAnImageOfOtherAssets(t *testing.T) {
	disk := []byte("the disk")
	m := artifact(t, "fedcba9876543210", disk)
	r := newRegistry(t, m, map[string][]byte{digestOf(disk): disk})
	_, dst, err := fetch(t, r, r.pin(digestOf(m)))
	if err == nil || !strings.Contains(err.Error(), "other assets") {
		t.Fatalf("err = %v, want a refusal for other assets", err)
	}
	noFile(t, dst)
}

func TestPinnedNamesAnImageOnlyForItsAssets(t *testing.T) {
	text := "# comment\n\n" + testAssets + " ghcr.io/owner/emu-linux@sha256:" + strings.Repeat("a", 64) + "\n"
	p, ok, err := Pinned(text, testAssets)
	if err != nil || !ok || p.Ref() != "ghcr.io/owner/emu-linux@sha256:"+strings.Repeat("a", 64) {
		t.Errorf("Pinned(own assets) = %+v, %v, %v", p, ok, err)
	}
	if _, ok, err := Pinned(text, "fedcba9876543210"); ok || err != nil {
		t.Errorf("Pinned(other assets) = %v, %v; want not pinned", ok, err)
	}
	if _, ok, err := Pinned("# nothing published yet\n", testAssets); ok || err != nil {
		t.Errorf("Pinned(no line) = %v, %v; want not pinned", ok, err)
	}
	for _, bad := range []string{
		testAssets + " ghcr.io/owner/emu-linux:latest\n",
		testAssets + " ghcr.io/owner/emu-linux@sha256:abc\n",
		"0123 ghcr.io/owner/emu-linux@sha256:" + strings.Repeat("a", 64) + "\n",
		text + text,
	} {
		if _, _, err := Pinned(bad, testAssets); err == nil {
			t.Errorf("Pinned(%q) took a bad pin file", bad)
		}
	}
}

func TestAssetsChangeWithTheImageInputsOnly(t *testing.T) {
	fsys := fstest.MapFS{
		Dir + "/provision.sh": {Data: []byte("a")},
		Dir + "/files/etc/x":  {Data: []byte("b")},
		"vm/host/vm-pf":       {Data: []byte("c")},
	}
	base, err := Assets(fsys)
	if err != nil {
		t.Fatal(err)
	}
	fsys["vm/host/vm-pf"] = &fstest.MapFile{Data: []byte("changed")}
	if got, _ := Assets(fsys); got != base {
		t.Errorf("a file outside %s changed the image's assets", Dir)
	}
	fsys[Dir+"/files/etc/x"] = &fstest.MapFile{Data: []byte("changed")}
	if got, _ := Assets(fsys); got == base {
		t.Errorf("a changed image input left the image's assets as they were")
	}
}
