// Package linuximage names, pins and fetches emu's Linux guest image (docs/design-vm-driver.md 10, DECISIONS D-390).
// The image is built from vm/host/guest/linux, whose content digest is its asset digest, and the release workflow
// publishes it as an OCI artifact: one manifest whose LayerMediaType layer is the compressed disk and whose
// AssetsAnnotation names the assets it was built from. linux-image.pin names the published artifact for one asset
// digest, by manifest digest, the way image.pin names the container images (D-162, D-163). A binary whose own asset
// digest differs from the pinned one has no published image: its sources changed since the release.
package linuximage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jpease/emu/internal/config"
)

const (
	// Dir holds the image's build inputs among the shipped assets: build.sh, provision.sh, guest.sh, image.env and
	// files/. Their digest is the image's asset digest.
	Dir = "vm/host/guest/linux"
	// Name is the image's name for ci/image-assets and the last component of its repository.
	Name = "emu-linux"
	// ArtifactType is the artifact type of the published manifest.
	ArtifactType = "application/vnd.emu.linux-image.v1"
	// LayerMediaType is the media type of its one layer: a tar holding disk.raw (sparse), compressed with xz.
	LayerMediaType = "application/vnd.emu.linux-disk.tar+xz"
	// AssetsAnnotation is the manifest annotation naming the asset digest the image was built from.
	AssetsAnnotation = "dev.emu.assets"
	// MaxLayer bounds the compressed disk a fetch accepts.
	MaxLayer = 4 << 30

	manifestMediaType = "application/vnd.oci.image.manifest.v1+json"
	maxManifest       = 1 << 20
)

// Assets is the asset digest of the image's build inputs among assets (the binary's shipped.Assets, or a checkout).
func Assets(assets fs.FS) (string, error) {
	sub, err := fs.Sub(assets, Dir)
	if err != nil {
		return "", err
	}
	return config.AssetDigest(sub)
}

// Pin is one published image: the asset digest it was built from and its repository and manifest digest.
type Pin struct {
	Assets string // 16 hex digits
	Repo   string // e.g. ghcr.io/OWNER/emu-linux
	Digest string // sha256:<64 hex>, the manifest's digest
}

// Ref is the artifact's reference by digest.
func (p Pin) Ref() string { return p.Repo + "@" + p.Digest }

var (
	pinAssets = regexp.MustCompile(`^[0-9a-f]{16}$`)
	pinDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// pinRepo is host[:port]/path, lower case, without tag or digest.
	pinRepo = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*(:[0-9]+)?/[a-z0-9][a-z0-9._/-]*$`)
)

// ParsePin reads linux-image.pin: comment and blank lines, and at most one `<assets> <repository>@sha256:<digest>`
// line. ok is false when the file pins nothing.
func ParsePin(text string) (p Pin, ok bool, err error) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if ok {
			return Pin{}, false, errors.New("linux-image.pin: more than one image line")
		}
		f := strings.Fields(line)
		bad := fmt.Errorf("linux-image.pin: %q is not <assets> <repository>@sha256:<digest>", line)
		if len(f) != 2 {
			return Pin{}, false, bad
		}
		repo, digest, _ := strings.Cut(f[1], "@")
		p = Pin{Assets: f[0], Repo: repo, Digest: digest}
		if !pinAssets.MatchString(p.Assets) || !pinRepo.MatchString(p.Repo) || !pinDigest.MatchString(p.Digest) {
			return Pin{}, false, bad
		}
		ok = true
	}
	return p, ok, nil
}

// Pinned is the image text pins for the asset digest assets. ok is false when text pins none, or one built from other
// assets: then no published image matches this binary.
func Pinned(text, assets string) (Pin, bool, error) {
	p, ok, err := ParsePin(text)
	if err != nil || !ok || p.Assets != assets {
		return Pin{}, false, err
	}
	return p, true, nil
}

// Layer is the verified disk layer of a fetched image.
type Layer struct {
	Digest string // sha256:<64 hex>
	Size   int64
}

// Client fetches images from an OCI registry over https. A registry that answers 401 is asked for a bearer token at
// the realm its challenge names, anonymously unless Username is set.
type Client struct {
	HTTP               *http.Client
	Username, Password string
}

type descriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
}

type manifest struct {
	SchemaVersion int               `json:"schemaVersion"`
	MediaType     string            `json:"mediaType"`
	ArtifactType  string            `json:"artifactType"`
	Layers        []descriptor      `json:"layers"`
	Annotations   map[string]string `json:"annotations"`
}

// Fetch downloads the image p names to dst and returns its layer, refusing it unless:
//   - the manifest's sha256 is p.Digest;
//   - it is an OCI manifest of ArtifactType whose AssetsAnnotation is want, the binary's asset digest for the image;
//   - it has one layer, of LayerMediaType, at most MaxLayer bytes;
//   - the bytes received are that layer's size and sha256.
//
// dst is written through dst.partial and renamed only once everything checks, so a refused image leaves no dst.
func (c Client) Fetch(ctx context.Context, p Pin, want, dst string) (Layer, error) {
	host, name, ok := strings.Cut(p.Repo, "/")
	if !ok {
		return Layer{}, fmt.Errorf("%s is not host/name", p.Repo)
	}
	base := "https://" + host + "/v2/" + name
	s := &session{c: c}
	body, err := s.get(ctx, base+"/manifests/"+p.Digest, manifestMediaType)
	if err != nil {
		return Layer{}, err
	}
	b, err := io.ReadAll(io.LimitReader(body, maxManifest+1))
	_ = body.Close()
	if err != nil {
		return Layer{}, fmt.Errorf("reading the manifest of %s: %w", p.Ref(), err)
	}
	l, err := checkManifest(b, p, want)
	if err != nil {
		return Layer{}, err
	}
	body, err = s.get(ctx, base+"/blobs/"+l.Digest, "")
	if err != nil {
		return Layer{}, err
	}
	defer func() { _ = body.Close() }()
	return l, save(body, l, dst)
}

// checkManifest is Fetch's check of the manifest bytes b.
func checkManifest(b []byte, p Pin, want string) (Layer, error) {
	if len(b) > maxManifest {
		return Layer{}, fmt.Errorf("the manifest of %s is over %d bytes", p.Ref(), maxManifest)
	}
	if got := digestOf(b); got != p.Digest {
		return Layer{}, fmt.Errorf("the registry sent a manifest for %s whose digest is %s: refused", p.Ref(), got)
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return Layer{}, fmt.Errorf("the manifest of %s: %w", p.Ref(), err)
	}
	if m.SchemaVersion != 2 || m.MediaType != manifestMediaType || m.ArtifactType != ArtifactType {
		return Layer{}, fmt.Errorf("%s is not an emu Linux image (media type %q, artifact type %q)", p.Ref(), m.MediaType, m.ArtifactType)
	}
	if have := m.Annotations[AssetsAnnotation]; have != want {
		return Layer{}, fmt.Errorf("%s was built from other assets than this emu binary's (image %q, binary %q): refused", p.Ref(), have, want)
	}
	if len(m.Layers) != 1 || m.Layers[0].MediaType != LayerMediaType {
		return Layer{}, fmt.Errorf("%s does not hold exactly one %s layer", p.Ref(), LayerMediaType)
	}
	d := m.Layers[0]
	if !pinDigest.MatchString(d.Digest) || d.Size <= 0 || d.Size > MaxLayer {
		return Layer{}, fmt.Errorf("%s: its layer has digest %q and size %d", p.Ref(), d.Digest, d.Size)
	}
	return Layer{Digest: d.Digest, Size: d.Size}, nil
}

// save writes the layer from r to dst through dst.partial, checking its size and digest before the rename.
func save(r io.Reader, l Layer, dst string) error {
	tmp := dst + ".partial"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, l.Size+1))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	got := "sha256:" + hex.EncodeToString(h.Sum(nil))
	switch {
	case err != nil:
	case n != l.Size:
		err = fmt.Errorf("the image's layer is %d bytes, not the %d its manifest names: refused", n, l.Size)
	case got != l.Digest:
		err = fmt.Errorf("the image's layer has digest %s, not the %s its manifest names: refused", got, l.Digest)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, filepath.Clean(dst))
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// session is one Fetch's requests: the bearer token the first 401 led to is kept for the rest.
type session struct {
	c     Client
	token string
}

func (s *session) client() *http.Client {
	hc := http.DefaultClient
	if s.c.HTTP != nil {
		hc = s.c.HTTP
	}
	// Redirects (a blob served from a CDN) stay on https; Go drops the Authorization header on another host.
	c := *hc
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("refusing a redirect to %s", req.URL.Redacted())
		}
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return &c
}

// get GETs u and returns the body of a 200 answer, answering one 401 challenge with a bearer token.
func (s *session) get(ctx context.Context, u, accept string) (io.ReadCloser, error) {
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if s.token != "" {
			req.Header.Set("Authorization", "Bearer "+s.token)
		}
		resp, err := s.client().Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusOK {
			return resp.Body, nil
		}
		challenge := resp.Header.Get("Www-Authenticate")
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || try > 0 {
			return nil, fmt.Errorf("GET %s: %s", u, resp.Status)
		}
		if s.token, err = s.fetchToken(ctx, challenge); err != nil {
			return nil, fmt.Errorf("GET %s: %w", u, err)
		}
	}
}

// fetchToken answers a `Bearer realm=...,service=...,scope=...` challenge with the token its realm gives.
func (s *session) fetchToken(ctx context.Context, challenge string) (string, error) {
	params, err := bearerParams(challenge)
	if err != nil {
		return "", err
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" || realm.Host == "" {
		return "", fmt.Errorf("the registry's token realm %q is not an https URL", params["realm"])
	}
	q := realm.Query()
	for _, k := range []string{"service", "scope"} {
		if v := params[k]; v != "" {
			q.Set(k, v)
		}
	}
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", err
	}
	if s.c.Username != "" {
		req.SetBasicAuth(s.c.Username, s.c.Password)
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the registry's token service answered %s (a private package needs credentials)", resp.Status)
	}
	var t struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&t); err != nil {
		return "", fmt.Errorf("the registry's token: %w", err)
	}
	if t.Token == "" {
		t.Token = t.AccessToken
	}
	if t.Token == "" {
		return "", errors.New("the registry's token service sent no token")
	}
	return t.Token, nil
}

// bearerParams parses a Bearer challenge's comma-separated key="value" parameters.
func bearerParams(challenge string) (map[string]string, error) {
	scheme, rest, _ := strings.Cut(strings.TrimSpace(challenge), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return nil, fmt.Errorf("the registry asks for %q authentication, not a bearer token", scheme)
	}
	// mime's parameter syntax is the challenge's, once the commas between parameters are semicolons.
	_, params, err := mime.ParseMediaType("x/x; " + splitParams(rest))
	if err != nil {
		return nil, fmt.Errorf("the registry's challenge %q: %w", challenge, err)
	}
	return params, nil
}

// splitParams replaces the commas between a challenge's parameters, outside quotes, with semicolons.
func splitParams(s string) string {
	b := []byte(s)
	quoted := false
	for i, c := range b {
		switch {
		case c == '"':
			quoted = !quoted
		case c == ',' && !quoted:
			b[i] = ';'
		}
	}
	return string(b)
}
