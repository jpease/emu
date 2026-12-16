package registry

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeRegistry is an OCI registry over TLS for one repository: a token service, manifests and blobs by digest. Every
// /v2/ request without the token is answered with a bearer challenge; requests counts the /v2/ requests answered.
type fakeRegistry struct {
	srv      *httptest.Server
	name     string
	blobs    map[string][]byte // manifests and blobs by digest
	requests int
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	t.Helper()
	r := &fakeRegistry{name: "owner/emu", blobs: map[string][]byte{}}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *fakeRegistry) serve(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/token" {
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "t0k"})
		return
	}
	if req.Header.Get("Authorization") != "Bearer t0k" {
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+r.srv.URL+`/token",service="test",scope="repository:`+r.name+`:pull"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	r.requests++
	rest, ok := strings.CutPrefix(req.URL.Path, "/v2/"+r.name+"/")
	if !ok {
		http.NotFound(w, req)
		return
	}
	_, digest, _ := strings.Cut(rest, "/")
	b, ok := r.blobs[digest]
	if !ok {
		http.NotFound(w, req)
		return
	}
	_, _ = w.Write(b)
}

// add serves b under its digest and returns its descriptor of media type mt.
func (r *fakeRegistry) add(mt string, b []byte) Descriptor {
	d := Descriptor{MediaType: mt, Digest: digestOf(b), Size: int64(len(b))}
	r.blobs[d.Digest] = b
	return d
}

func (r *fakeRegistry) ref(d Descriptor) Ref {
	ref, err := ParseRef(strings.TrimPrefix(r.srv.URL, "https://") + "/" + r.name + ":v1@" + d.Digest)
	if err != nil {
		panic(err)
	}
	return ref
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const gzipLayer = "application/vnd.oci.image.layer.v1.tar+gzip"

// image serves an image for arch with two layers and returns its manifest's descriptor.
func (r *fakeRegistry) image(t *testing.T, arch string) Descriptor {
	t.Helper()
	l1, l2 := r.add(gzipLayer, []byte("layer one "+arch)), r.add(gzipLayer, []byte("layer two "+arch))
	cfg := r.add("application/vnd.oci.image.config.v1+json", mustJSON(t, map[string]any{
		"os": "linux", "architecture": arch, "config": map[string]any{"Labels": map[string]string{"emu.assets": "0123456789abcdef"}},
		"rootfs": map[string]any{"type": "layers", "diff_ids": []string{digestOf([]byte("one")), digestOf([]byte("two"))}}}))
	return r.add(OCIManifest, mustJSON(t, map[string]any{"schemaVersion": 2, "mediaType": OCIManifest, "config": cfg, "layers": []Descriptor{l1, l2}}))
}

// index serves an index of an amd64 and an arm64 image and a build attestation, and returns it with the arm64 manifest.
func (r *fakeRegistry) index(t *testing.T) (index, arm Descriptor) {
	t.Helper()
	amd, arm := r.image(t, "amd64"), r.image(t, "arm64")
	att := r.add(OCIManifest, []byte(`{"schemaVersion":2}`))
	entry := func(d Descriptor, os, arch string) map[string]any {
		return map[string]any{"mediaType": d.MediaType, "digest": d.Digest, "size": d.Size, "platform": map[string]string{"os": os, "architecture": arch}}
	}
	return r.add(OCIIndex, mustJSON(t, map[string]any{"schemaVersion": 2, "mediaType": OCIIndex,
		"manifests": []any{entry(amd, "linux", "amd64"), entry(att, "unknown", "unknown"), entry(arm, "linux", "arm64")}})), arm
}

func (r *fakeRegistry) store(t *testing.T) Store {
	return Store{Dir: t.TempDir(), Client: Client{HTTP: r.srv.Client()}}
}

// A pinned index gives its linux/arm64 image with every blob checked into the cache, and a second pull of it sends
// no request: a proxy VM's boot pulls its images every time, and must not need the registry once it has them.
func TestPullTakesTheArmImageAndCachesIt(t *testing.T) {
	r := newFakeRegistry(t)
	idx, arm := r.index(t)
	s := r.store(t)
	im, err := s.Pull(context.Background(), r.ref(idx))
	if err != nil {
		t.Fatal(err)
	}
	if im.Manifest.Digest != arm.Digest || len(im.Layers) != 2 || len(im.DiffIDs) != 2 || im.Labels["emu.assets"] != "0123456789abcdef" {
		t.Fatalf("pulled %+v, want the arm64 manifest %s with two layers and its labels", im, arm.Digest)
	}
	for _, d := range append([]Descriptor{im.Config}, im.Layers...) {
		if b, err := os.ReadFile(s.blobPath(d.Digest)); err != nil || digestOf(b) != d.Digest {
			t.Errorf("cache holds %s: %v", d.Digest, err)
		}
	}
	r.requests = 0
	again, err := s.Pull(context.Background(), r.ref(idx))
	if err != nil || r.requests != 0 || again.ID() != im.ID() {
		t.Errorf("second pull: %v, %d requests, ID %s (want %s)", err, r.requests, again.ID(), im.ID())
	}
	if c, err := s.Cached(r.ref(idx)); err != nil || c.ID() != im.ID() {
		t.Errorf("Cached after the pull: %v, ID %s", err, c.ID())
	}
	if _, err := s.Cached(r.ref(r.image(t, "amd64"))); err == nil || r.requests != 0 {
		t.Errorf("Cached of an image never pulled: %v, %d requests", err, r.requests)
	}
}

// A blob whose bytes are not its digest's is refused and never cached, nor is a layer whose size is not the
// manifest's; an index with no linux/arm64 image and an arm64 manifest whose config is for another platform are
// refused.
func TestPullRefusesWhatTheDigestsDoNotName(t *testing.T) {
	r := newFakeRegistry(t)
	idx, arm := r.index(t)
	var m manifestDoc
	if err := json.Unmarshal(r.blobs[arm.Digest], &m); err != nil {
		t.Fatal(err)
	}
	layer := m.Layers[1].Digest
	good := r.blobs[layer]
	r.blobs[layer] = []byte("layer TWO arm64")
	s := r.store(t)
	if _, err := s.Pull(context.Background(), r.ref(idx)); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("tampered layer: %v", err)
	}
	if _, err := os.Stat(s.blobPath(layer)); !os.IsNotExist(err) {
		t.Errorf("the tampered layer is in the cache: %v", err)
	}
	r.blobs[layer] = append(slices.Clone(good), 'x')
	if _, err := s.Pull(context.Background(), r.ref(idx)); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("longer layer: %v", err)
	}
	r.blobs[layer] = good

	amdOnly := r.add(OCIIndex, mustJSON(t, map[string]any{"schemaVersion": 2, "mediaType": OCIIndex, "manifests": []any{
		map[string]any{"mediaType": OCIManifest, "digest": arm.Digest, "size": arm.Size, "platform": map[string]string{"os": "linux", "architecture": "amd64"}}}}))
	if _, err := s.Pull(context.Background(), r.ref(amdOnly)); err == nil || !strings.Contains(err.Error(), "no linux/arm64 image") {
		t.Errorf("index without arm64: %v", err)
	}
	if _, err := s.Pull(context.Background(), r.ref(r.image(t, "amd64"))); err == nil || !strings.Contains(err.Error(), "is for linux/amd64") {
		t.Errorf("amd64 manifest pulled by digest: %v", err)
	}
}

// A cached config whose bytes changed (same size) is not trusted: Cached refuses it, and a pull fetches it again and
// reads the registry's, so a damaged cache never gives an image other labels or layers.
func TestPullFetchesACorruptedCachedConfigAgain(t *testing.T) {
	r := newFakeRegistry(t)
	idx, _ := r.index(t)
	s := r.store(t)
	im, err := s.Pull(context.Background(), r.ref(idx))
	if err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(s.blobPath(im.Config.Digest))
	if err != nil {
		t.Fatal(err)
	}
	bad := bytes.Replace(good, []byte("0123456789abcdef"), []byte("fedcba9876543210"), 1)
	if err := os.WriteFile(s.blobPath(im.Config.Digest), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cached(r.ref(idx)); err == nil {
		t.Error("Cached took a config whose digest changed")
	}
	r.requests = 0
	again, err := s.Pull(context.Background(), r.ref(idx))
	if err != nil || again.Labels["emu.assets"] != "0123456789abcdef" || r.requests != 1 {
		t.Errorf("pull over a changed config: %v, labels %v, %d requests (want the config fetched again)", err, again.Labels, r.requests)
	}
	if b, _ := os.ReadFile(s.blobPath(im.Config.Digest)); !bytes.Equal(b, good) {
		t.Error("the cache still holds the changed config")
	}
}

// image.pin and compose.yaml name images by digest, with or without a host and a tag; a Docker Hub name without a
// slash is under library/. A reference without a digest names nothing fixed and is refused.
func TestParseRef(t *testing.T) {
	const d = "sha256:d9c34c5ab74c6dd41cf1070d9b4221aac072e67e983527ca2d41512958f77506"
	for _, tc := range []struct{ in, want, api string }{
		{"ubuntu/squid:6.6-24.04_edge@" + d, "docker.io/ubuntu/squid@" + d, "https://registry-1.docker.io/v2/ubuntu/squid"},
		{"debian@" + d, "docker.io/library/debian@" + d, "https://registry-1.docker.io/v2/library/debian"},
		{"ghcr.io/owner/emu-keyproxy@" + d, "ghcr.io/owner/emu-keyproxy@" + d, "https://ghcr.io/v2/owner/emu-keyproxy"},
		{"localhost:5000/a/b:t@" + d, "localhost:5000/a/b@" + d, "https://localhost:5000/v2/a/b"},
	} {
		r, err := ParseRef(tc.in)
		if err != nil || r.String() != tc.want || r.apiBase() != tc.api {
			t.Errorf("%s: %v, %v, %s; want %s at %s", tc.in, r, err, r.apiBase(), tc.want, tc.api)
		}
	}
	for _, bad := range []string{"ubuntu/squid:6.6", "ghcr.io/o/emu@sha256:abc", "-x@" + d, "UPPER/case@" + d,
		"ghcr.io/o/../emu@" + d, "ghcr.io/./emu@" + d, "ghcr.io/o//emu@" + d, "ghcr.io/o/emu/@" + d, "ghcr.io/o/..@" + d} {
		if _, err := ParseRef(bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

// readArchive is the files of a tar by name.
func readArchive(t *testing.T, b []byte) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	tr := tar.NewReader(bytes.NewReader(b))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if out[h.Name], err = io.ReadAll(tr); err != nil {
			t.Fatal(err)
		}
	}
}

// The archive is what docker load needs from either image store: manifest.json with the tag, config and layers (Docker's
// own store), index.json naming the manifest with the tag's full name (containerd's), and each blob once. A cached
// blob that changed since its pull fails the archive and leaves the cache.
func TestWriteArchive(t *testing.T) {
	r := newFakeRegistry(t)
	idx, _ := r.index(t)
	s := r.store(t)
	im, err := s.Pull(context.Background(), r.ref(idx))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := s.WriteArchive(&buf, []Tagged{{im, "emu:latest"}, {im, "emu-proxyvm/squid:loaded"}}); err != nil {
		t.Fatal(err)
	}
	files := readArchive(t, buf.Bytes())
	var docker []struct {
		Config           string
		RepoTags, Layers []string
	}
	if err := json.Unmarshal(files["manifest.json"], &docker); err != nil || len(docker) != 2 {
		t.Fatalf("manifest.json %s: %v", files["manifest.json"], err)
	}
	if d := docker[0]; d.Config != blobName(im.Config.Digest) || !slices.Equal(d.RepoTags, []string{"emu:latest"}) || len(d.Layers) != 2 || d.Layers[1] != blobName(im.Layers[1].Digest) {
		t.Errorf("manifest.json entry %+v", d)
	}
	var index struct {
		Manifests []struct {
			Digest      string
			Annotations map[string]string
		}
	}
	if err := json.Unmarshal(files["index.json"], &index); err != nil || len(index.Manifests) != 2 {
		t.Fatalf("index.json %s: %v", files["index.json"], err)
	}
	if m := index.Manifests[1]; m.Digest != im.Manifest.Digest || m.Annotations["io.containerd.image.name"] != "docker.io/emu-proxyvm/squid:loaded" ||
		m.Annotations["org.opencontainers.image.ref.name"] != "loaded" {
		t.Errorf("index.json entry %+v", m)
	}
	for _, d := range append([]Descriptor{im.Manifest, im.Config}, im.Layers...) {
		if digestOf(files[blobName(d.Digest)]) != d.Digest {
			t.Errorf("archive's %s does not hold its blob", d.Digest)
		}
	}
	if _, ok := files["oci-layout"]; !ok || len(files) != 3+2+2 {
		t.Errorf("archive holds %d files", len(files))
	}

	if err := os.WriteFile(s.blobPath(im.Layers[0].Digest), []byte("layer 0ne arm64"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteArchive(io.Discard, []Tagged{{im, "emu:latest"}}); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("changed blob: %v", err)
	}
	if _, err := os.Stat(s.blobPath(im.Layers[0].Digest)); !os.IsNotExist(err) {
		t.Errorf("the changed blob stayed in the cache: %v", err)
	}
}

// Prune removes the blobs no kept image uses once they are older than the age given, and a killed pull's temporary
// file; a blob used or written lately stays, so a pull in another process keeps what it fetched.
func TestPrune(t *testing.T) {
	r := newFakeRegistry(t)
	idx, _ := r.index(t)
	s := r.store(t)
	im, err := s.Pull(context.Background(), r.ref(idx))
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	dir := filepath.Dir(s.blobPath(im.ID()))
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		_ = os.Chtimes(filepath.Join(dir, e.Name()), old, old)
	}
	stale, fresh := s.blobPath(digestOf([]byte("stale"))), s.blobPath(digestOf([]byte("fresh")))
	for _, p := range []string{stale, fresh, filepath.Join(dir, ".partial-1")} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if p != fresh {
			_ = os.Chtimes(p, old, old)
		}
	}
	if freed, err := s.Prune([]Image{im}, 24*time.Hour); err != nil || freed != 2 {
		t.Fatalf("freed %d: %v", freed, err)
	}
	for _, d := range append([]Descriptor{im.Manifest, im.Config}, im.Layers...) {
		if _, err := os.Stat(s.blobPath(d.Digest)); err != nil {
			t.Errorf("kept image's %s: %v", d.Digest, err)
		}
	}
	if _, err := os.Stat(s.blobPath(im.Ref.Digest)); err != nil {
		t.Errorf("kept image's index: %v", err)
	}
	for _, p := range []string{stale, filepath.Join(dir, ".partial-1")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s stayed: %v", p, err)
		}
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("a blob written lately: %v", err)
	}
}
