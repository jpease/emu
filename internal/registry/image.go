package registry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The manifest media types a pull takes: an image index or manifest, in the OCI or the Docker form.
const (
	OCIIndex       = "application/vnd.oci.image.index.v1+json"
	OCIManifest    = "application/vnd.oci.image.manifest.v1+json"
	DockerList     = "application/vnd.docker.distribution.manifest.list.v2+json"
	DockerManifest = "application/vnd.docker.distribution.manifest.v2+json"
)

// manifestAccept is the Accept header of every manifest request.
var manifestAccept = strings.Join([]string{OCIIndex, OCIManifest, DockerList, DockerManifest}, ", ")

// layerTypes are the layer media types a pull takes: tar layers, uncompressed or compressed as `docker load` reads
// them. Foreign (non-distributable) layers and anything else are refused.
var layerTypes = []string{
	"application/vnd.oci.image.layer.v1.tar",
	"application/vnd.oci.image.layer.v1.tar+gzip",
	"application/vnd.oci.image.layer.v1.tar+zstd",
	"application/vnd.docker.image.rootfs.diff.tar.gzip",
}

// Bounds of a pull: a manifest (the distribution specification's limit a registry must accept), an image config, one
// layer, and an image's layer count.
const (
	maxManifest = 4 << 20
	maxConfig   = 8 << 20
	maxLayer    = 16 << 30
	maxLayers   = 512
)

// The platform every image is pulled for: the Linux guests' (D-390).
const (
	OS   = "linux"
	Arch = "arm64"
)

var (
	digestShape = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// refShape is [host/]path[:tag]@sha256:<hex>: lower-case path components, as image.pin and compose.yaml write them.
	// Each component starts with a letter or digit, so none is empty, "." or "..".
	refShape = regexp.MustCompile(`^([a-z0-9][a-z0-9.-]*(:[0-9]+)?/)?[a-z0-9][a-z0-9._-]*(/[a-z0-9][a-z0-9._-]*)*(:[A-Za-z0-9_][A-Za-z0-9._-]{0,127})?@sha256:[0-9a-f]{64}$`)
)

// Ref is an image by digest: the registry host, the repository and the digest of an index or a manifest.
type Ref struct {
	Host   string // as written; "docker.io" for a reference without a host
	Name   string // the repository; a Docker Hub name without a slash is under library/
	Digest string
}

// ParseRef reads [host/]name[:tag]@sha256:<hex>. The digest is required: a tag alone names nothing fixed, and a tag
// beside the digest is ignored. A first component with a dot or a port, or localhost, is the registry's host;
// without one the image is on Docker Hub.
func ParseRef(s string) (Ref, error) {
	if !refShape.MatchString(s) {
		return Ref{}, fmt.Errorf("%q is not an image reference by digest ([host/]name[:tag]@sha256:<64 hex>)", s)
	}
	name, digest, _ := strings.Cut(s, "@")
	r := Ref{Host: "docker.io", Digest: digest}
	if first, rest, ok := strings.Cut(name, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		r.Host, name = first, rest
	}
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name = name[:i]
	}
	if r.Host == "docker.io" && !strings.Contains(name, "/") {
		name = "library/" + name
	}
	r.Name = name
	return r, nil
}

// String is the reference by digest, host included.
func (r Ref) String() string { return r.Host + "/" + r.Name + "@" + r.Digest }

// apiBase is the repository's base URL in the registry API; Docker Hub's API is at registry-1.docker.io.
func (r Ref) apiBase() string {
	host := r.Host
	if host == "docker.io" {
		host = "registry-1.docker.io"
	}
	return "https://" + host + "/v2/" + r.Name
}

// Descriptor names a blob: its media type, digest and size.
type Descriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
}

// Image is one pulled image for OS/Arch, every blob of it in the store's cache.
type Image struct {
	Ref      Ref        // what was pulled: the pinned index or manifest
	Manifest Descriptor // the platform's manifest
	Config   Descriptor
	Layers   []Descriptor
	// DiffIDs are the digests of the uncompressed layers, in order, from the config: what `docker load` checks each
	// layer against and what the loaded image's RootFS lists.
	DiffIDs []string
	Labels  map[string]string // the config's labels
	// Entrypoint, User and Env are the config's, which emu build checks an image extension's against its base's.
	Entrypoint []string
	User       string
	Env        []string
}

// ID is the image's config digest: the image ID Docker's own image store gives it on the host.
func (im Image) ID() string { return im.Config.Digest }

// Store pulls images into a cache directory of blobs named by digest (blobs/sha256/<hex>), each written only once its
// bytes match its digest and size. Pulling an image whose blobs are all there sends no request.
type Store struct {
	Dir    string
	Client Client
}

func (s Store) blobPath(digest string) string {
	return filepath.Join(s.Dir, "blobs", "sha256", strings.TrimPrefix(digest, "sha256:"))
}

// manifestDoc is the part of an index or a manifest a pull reads.
type manifestDoc struct {
	SchemaVersion int          `json:"schemaVersion"`
	MediaType     string       `json:"mediaType"`
	Config        Descriptor   `json:"config"`
	Layers        []Descriptor `json:"layers"`
	Manifests     []indexEntry `json:"manifests"`
}

// indexEntry is one manifest an index lists, with its platform.
type indexEntry struct {
	Descriptor
	Platform *struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
		Variant      string `json:"variant"`
	} `json:"platform"`
}

// forPlatform reports whether e is an image manifest for OS/Arch (variant v8 or none); an attestation manifest names
// another platform.
func (e indexEntry) forPlatform() bool {
	p := e.Platform
	return p != nil && p.OS == OS && p.Architecture == Arch && (p.Variant == "" || p.Variant == "v8") &&
		(e.MediaType == OCIManifest || e.MediaType == DockerManifest)
}

// configDoc is the part of an image config a pull reads.
type configDoc struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	Config       struct {
		Labels     map[string]string `json:"Labels"`
		Entrypoint []string          `json:"Entrypoint"`
		User       string            `json:"User"`
		Env        []string          `json:"Env"`
	} `json:"config"`
	RootFS struct {
		Type    string   `json:"type"`
		DiffIDs []string `json:"diff_ids"`
	} `json:"rootfs"`
}

// Pull makes the cache hold the image r names for OS/Arch and returns it. When r names an index, its one manifest for
// the platform is taken (variant v8 or none). Every manifest, the config and each layer must match the digest that
// names it; the config must be for the platform and list one uncompressed digest per layer. Blobs already in the cache
// are not fetched again, and their times are set to now (Prune keeps what was used lately).
func (s Store) Pull(ctx context.Context, r Ref) (Image, error) {
	ss := s.Client.Session()
	im := Image{Ref: r}
	m, err := s.platformManifest(ctx, ss, &im)
	if err != nil {
		return im, err
	}
	im.Config, im.Layers = m.Config, m.Layers
	if err := s.blob(ctx, ss, r, im.Config, maxConfig); err != nil {
		return im, err
	}
	if err := s.readConfig(&im); err != nil {
		return im, err
	}
	for _, l := range im.Layers {
		if err := s.blob(ctx, ss, r, l, maxLayer); err != nil {
			return im, err
		}
	}
	return im, nil
}

// platformManifest is the image manifest of im.Ref for OS/Arch, checked (checkManifest), with its descriptor in
// im.Manifest: im.Ref's own manifest, or the one its index names for the platform.
func (s Store) platformManifest(ctx context.Context, ss *Session, im *Image) (manifestDoc, error) {
	r := im.Ref
	var m manifestDoc
	b, err := s.manifest(ctx, ss, r, r.Digest)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("the manifest of %s: %w", r, err)
	}
	im.Manifest = Descriptor{MediaType: m.MediaType, Digest: r.Digest, Size: int64(len(b))}
	if len(m.Manifests) > 0 {
		i := slices.IndexFunc(m.Manifests, indexEntry.forPlatform)
		if i < 0 {
			return m, fmt.Errorf("%s holds no %s/%s image", r, OS, Arch)
		}
		im.Manifest = m.Manifests[i].Descriptor
		if b, err = s.manifest(ctx, ss, r, im.Manifest.Digest); err != nil {
			return m, err
		}
		m = manifestDoc{}
		if err := json.Unmarshal(b, &m); err != nil {
			return m, fmt.Errorf("the %s/%s manifest of %s: %w", OS, Arch, r, err)
		}
		if int64(len(b)) != im.Manifest.Size {
			return m, fmt.Errorf("the %s/%s manifest of %s is %d bytes, not the %d its index names", OS, Arch, r, len(b), im.Manifest.Size)
		}
	}
	if im.Manifest.MediaType == "" {
		im.Manifest.MediaType = OCIManifest
	}
	return m, checkManifest(m, r)
}

// readConfig reads im's config from the cache into im.DiffIDs and im.Labels, refusing a config for another platform
// than OS/Arch or one that does not list one uncompressed digest per layer of im.Layers.
func (s Store) readConfig(im *Image) error {
	r := im.Ref
	cb, err := os.ReadFile(s.blobPath(im.Config.Digest))
	if err != nil {
		return err
	}
	var c configDoc
	if err := json.Unmarshal(cb, &c); err != nil {
		return fmt.Errorf("the config of %s: %w", r, err)
	}
	switch {
	case c.OS != OS || c.Architecture != Arch:
		return fmt.Errorf("%s is for %s/%s; the Linux guests run %s/%s", r, c.OS, c.Architecture, OS, Arch)
	case c.RootFS.Type != "layers" || len(c.RootFS.DiffIDs) != len(im.Layers):
		return fmt.Errorf("the config of %s lists %d layers of type %q for the manifest's %d", r, len(c.RootFS.DiffIDs), c.RootFS.Type, len(im.Layers))
	}
	for _, d := range c.RootFS.DiffIDs {
		if !digestShape.MatchString(d) {
			return fmt.Errorf("the config of %s names the layer digest %.80q", r, d)
		}
	}
	im.DiffIDs, im.Labels = c.RootFS.DiffIDs, c.Config.Labels
	im.Entrypoint, im.User, im.Env = c.Config.Entrypoint, c.Config.User, c.Config.Env
	return nil
}

// Cached is Pull from the cache alone: the image r names when the cache holds every blob of it, else an error. It
// sends no request.
func (s Store) Cached(r Ref) (Image, error) {
	s.Client = Client{HTTP: &http.Client{Transport: offline{}}}
	return s.Pull(context.Background(), r)
}

// offline is a transport that sends nothing: Cached's.
type offline struct{}

func (offline) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("not in the image cache")
}

// checkManifest refuses a manifest that is not an image's for `docker load`: schema 2, a config by digest, and at most
// maxLayers layers of layerTypes, each named by digest with a size.
func checkManifest(m manifestDoc, r Ref) error {
	if m.SchemaVersion != 2 || !digestShape.MatchString(m.Config.Digest) || m.Config.Size <= 0 || len(m.Layers) == 0 || len(m.Layers) > maxLayers {
		return fmt.Errorf("%s is not an image manifest (schema %d, config %.80q, %d layers)", r, m.SchemaVersion, m.Config.Digest, len(m.Layers))
	}
	for _, l := range m.Layers {
		if !slices.Contains(layerTypes, l.MediaType) || !digestShape.MatchString(l.Digest) || l.Size <= 0 || l.Size > maxLayer {
			return fmt.Errorf("%s: a layer of type %q, digest %.80q and size %d", r, l.MediaType, l.Digest, l.Size)
		}
	}
	return nil
}

// manifest is the manifest or index digest names in r's repository: from the cache, or fetched, checked against its
// digest and cached.
func (s Store) manifest(ctx context.Context, ss *Session, r Ref, digest string) ([]byte, error) {
	if !digestShape.MatchString(digest) {
		return nil, fmt.Errorf("%s: the manifest digest %.80q", r, digest)
	}
	p := s.blobPath(digest)
	if b, err := os.ReadFile(p); err == nil && digestOf(b) == digest {
		touch(p)
		return b, nil
	}
	body, err := ss.Get(ctx, r.apiBase()+"/manifests/"+digest, manifestAccept)
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(body, maxManifest+1))
	_ = body.Close()
	switch {
	case err != nil:
		return nil, fmt.Errorf("reading the manifest %s of %s: %w", digest, r, err)
	case len(b) > maxManifest:
		return nil, fmt.Errorf("the manifest %s of %s is over %d bytes", digest, r, maxManifest)
	case digestOf(b) != digest:
		return nil, fmt.Errorf("the registry sent a manifest for %s@%s whose digest is %s: refused", r.Name, digest, digestOf(b))
	}
	return b, s.save(bytes.NewReader(b), Descriptor{Digest: digest, Size: int64(len(b))})
}

// blob makes the cache hold d of r's repository, at most limit bytes: from the cache, or fetched and checked. A cached
// blob of at most maxConfig bytes (a config, a small layer) is hashed again, as its content is read from the cache
// next; a larger one is taken by its size and hashed when an archive reads it (WriteArchive). A cached blob that does
// not match is fetched again.
func (s Store) blob(ctx context.Context, ss *Session, r Ref, d Descriptor, limit int64) error {
	if !digestShape.MatchString(d.Digest) || d.Size <= 0 || d.Size > limit {
		return fmt.Errorf("%s: a blob of digest %.80q and size %d", r, d.Digest, d.Size)
	}
	p := s.blobPath(d.Digest)
	if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Size() == d.Size {
		if d.Size > maxConfig {
			touch(p)
			return nil
		}
		if b, err := os.ReadFile(p); err == nil && digestOf(b) == d.Digest {
			touch(p)
			return nil
		}
	}
	body, err := ss.Get(ctx, r.apiBase()+"/blobs/"+d.Digest, "")
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	if err := s.save(body, d); err != nil {
		return fmt.Errorf("%s: %w", r, err)
	}
	return nil
}

// save writes d's bytes from src into the cache through a temporary file of this process, renamed into place only once
// its size and digest match d.
func (s Store) save(src io.Reader, d Descriptor) error {
	p := s.blobPath(d.Digest)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".partial-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(src, d.Size+1))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	got := "sha256:" + hex.EncodeToString(h.Sum(nil))
	switch {
	case err != nil:
	case n != d.Size:
		err = fmt.Errorf("the blob %s is %d bytes, not the %d its manifest names: refused", d.Digest, n, d.Size)
	case got != d.Digest:
		err = fmt.Errorf("the blob named %s has digest %s: refused", d.Digest, got)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, p)
}

// touch sets p's times to now; a failure only makes Prune see the blob as older.
func touch(p string) {
	now := time.Now()
	_ = os.Chtimes(p, now, now)
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Prune removes from the cache every blob none of keep uses that was neither written nor used for age, and every
// temporary file older than age (a pull that was killed). It reports how many bytes it freed. A blob another process
// is pulling or loading right now is newer than age, so it stays.
func (s Store) Prune(keep []Image, age time.Duration) (int64, error) {
	used := map[string]bool{}
	for _, im := range keep {
		used[im.Ref.Digest], used[im.Manifest.Digest], used[im.Config.Digest] = true, true, true
		for _, l := range im.Layers {
			used[l.Digest] = true
		}
	}
	dir := filepath.Join(s.Dir, "blobs", "sha256")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	cutoff := time.Now().Add(-age)
	var freed int64
	var errs []error
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || used["sha256:"+e.Name()] || info.ModTime().After(cutoff) {
			continue
		}
		// Another process may have pulled or loaded the blob since the listing: its time says so.
		p := filepath.Join(dir, e.Name())
		if now, err := os.Stat(p); err != nil || now.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		freed += info.Size()
	}
	return freed, errors.Join(errs...)
}
