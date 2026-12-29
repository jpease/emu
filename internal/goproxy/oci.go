package goproxy

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The read-only image route (DECISIONS D-430 to D-432; docs/design/docker-tests.md section 6): a listener of its own,
// on ImagePort, whose root is the registry API's /v2/, so a Docker daemon can name it as its registry mirror (a
// mirror is a scheme, host and port; it takes no path). It serves GET and HEAD of /v2/, /v2/NAME/manifests/REF,
// /v2/NAME/blobs/DIGEST and /v2/NAME/referrers/DIGEST from the public registries of Config.Images, anonymously, and
// nothing else: no push, no catalog, no tag list, no login. A client names the registry in the ns query, as containerd
// does for a mirror (D-746). Manifests and blobs named by digest are cached once their bytes match the digest; a tag
// passes through uncached, its manifest checked against its digest before it is served. A list of referrers passes
// through uncached too.

// ImagePort is the image route's TCP port in the proxy's container: the port after the last listener that emu publishes
// on the host (D-400), so a host port derived from the port base, as for Port, would not collide with them.
const ImagePort = 3248

// Docker Hub's hosts (D-430): its API, its token service, and where its API redirects blob downloads. Squid's
// goproxy listener allows them; no session's listener allows any of them, so nothing reaches the registry but this
// read-only route.
const (
	ImageHost           = "registry-1.docker.io"
	ImageTokenHost      = "auth.docker.io"
	ImageCDNHost        = "production.cloudflare.docker.com"
	ImageCloudFrontHost = "production.cloudfront.docker.com"
	ImageR2Host         = "docker-images-prod.6aa30f8b08e16409b46e0173d6de2f56.r2.cloudflarestorage.com"
)

// GitHub's container registry (D-746): its API with its token service, and where the API redirects blob downloads.
const (
	GHCRHost     = "ghcr.io"
	GHCRBlobHost = "pkg-containers.githubusercontent.com"
)

// ImageRegistry is one public registry the image route reads.
type ImageRegistry struct {
	Name      string   // the domain of its image references, which a client's ns query names
	API       *url.URL // the registry's API
	Token     *url.URL // its anonymous token service; nil for a registry that asks for no token
	Service   string   // the service a token is asked for
	Redirects []string // the origins API may redirect a blob download to
}

// defaultImageRegistries are the registries of the production route. The first serves a request without an ns query.
func defaultImageRegistries() []ImageRegistry {
	return []ImageRegistry{
		{Name: "docker.io", API: &url.URL{Scheme: "https", Host: ImageHost}, Token: &url.URL{Scheme: "https", Host: ImageTokenHost, Path: "/token"},
			Service: "registry.docker.io", Redirects: []string{"https://" + ImageCDNHost, "https://" + ImageCloudFrontHost, "https://" + ImageR2Host}},
		{Name: GHCRHost, API: &url.URL{Scheme: "https", Host: GHCRHost}, Token: &url.URL{Scheme: "https", Host: GHCRHost, Path: "/token"},
			Service: GHCRHost, Redirects: []string{"https://" + GHCRBlobHost}},
	}
}

// MirrorHosts are the hosts.toml files, by registry name, that send an engine's pulls to the image route at the URL
// mirror: one for each registry but Docker Hub, the only one registry-mirrors covers. containerd names the registry in
// the ns query. The route is the registry's server, so the engine asks no other host and an error is the route's own.
// An engine asks for the referrers of an image's attestation, so the route takes those requests too. A push finds no
// host that takes one.
func MirrorHosts(mirror string) map[string]string {
	files := map[string]string{}
	for _, reg := range defaultImageRegistries()[1:] {
		files[reg.Name] = fmt.Sprintf("server = %q\ncapabilities = [\"pull\", \"resolve\", \"referrers\"]\n", mirror)
	}
	return files
}

// imageRegistry is the registry r asks: the one its ns query names, or the first without one. false when the query
// names no registry of the route's, or more than one.
func (s *Server) imageRegistry(r *http.Request) (*ImageRegistry, bool) {
	if len(s.cfg.Images) == 0 {
		return nil, false
	}
	names, given := r.URL.Query()["ns"]
	if !given {
		return &s.cfg.Images[0], true
	}
	i := slices.IndexFunc(s.cfg.Images, func(reg ImageRegistry) bool { return reg.Name == names[0] })
	if i < 0 || len(names) > 1 {
		return nil, false
	}
	return &s.cfg.Images[i], true
}

// Bounds of the image route (D-432): a manifest (the distribution specification's limit a registry must accept), a
// blob (a layer; the largest package file the registry routes take, which the upstream client's 15 minutes can
// fetch), the request path, a repository name and a token service's answer.
const (
	maxManifest  = 4 << 20
	maxBlob      = maxPackage
	maxImagePath = 512
	maxImageName = 255
	maxTokenBody = 64 << 10
)

// Pull tokens are kept for the life the token service gives, at least minTokenLife and at most maxTokenLife, less
// tokenMargin; at most maxTokens repositories' tokens are kept.
const (
	minTokenLife = time.Minute
	maxTokenLife = time.Hour
	tokenMargin  = 10 * time.Second
	maxTokens    = 256
)

// The manifest media types the route serves: an image index or manifest, in the OCI or the Docker form.
const (
	ociIndex    = "application/vnd.oci.image.index.v1+json"
	ociManifest = "application/vnd.oci.image.manifest.v1+json"
)

var manifestTypes = []string{ociIndex, ociManifest, "application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.docker.distribution.manifest.v2+json"}

// manifestAccept is the Accept header of every manifest request upstream, whatever the client sent.
var manifestAccept = strings.Join(manifestTypes, ", ")

// The distribution specification's grammar of a repository name, a tag and a digest (sha256 and sha512 only).
var (
	imageName   = regexp.MustCompile(`^[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*(/[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*)*$`)
	imageTag    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	imageDigest = regexp.MustCompile(`^(sha256:[a-f0-9]{64}|sha512:[a-f0-9]{128})$`)
)

// errDigest is content whose hash is not the digest it was asked by; it is never cached or served.
var errDigest = errors.New("content does not match its digest")

// digest is a content digest: its algorithm and its lower-case hex value.
type digest struct{ alg, hex string }

func parseDigest(s string) (digest, bool) {
	if !imageDigest.MatchString(s) {
		return digest{}, false
	}
	alg, hx, _ := strings.Cut(s, ":")
	return digest{alg, hx}, true
}

func (d digest) String() string { return d.alg + ":" + d.hex }

func (d digest) hash() hash.Hash {
	if d.alg == "sha512" {
		return sha512.New()
	}
	return sha256.New()
}

// matches reports whether h, fed the content, hashed it to d.
func (d digest) matches(h hash.Hash) bool { return hex.EncodeToString(h.Sum(nil)) == d.hex }

// digestOf is b's digest under algorithm alg.
func digestOf(alg string, b []byte) digest {
	h := digest{alg: alg}.hash()
	h.Write(b)
	return digest{alg, hex.EncodeToString(h.Sum(nil))}
}

// imageKind is what an image route request asks for.
type imageKind int

const (
	imageRoot imageKind = iota
	imageManifest
	imageBlob
	imageReferrers
)

// imageKinds are the kinds a digest names, by their path element.
var imageKinds = map[string]imageKind{"manifests": imageManifest, "blobs": imageBlob, "referrers": imageReferrers}

// imageRequest is a validated image route request: the API root, or a repository's manifest (by tag or by digest)
// or blob, or the list of what refers to a manifest (by digest).
type imageRequest struct {
	reg    *ImageRegistry // set by serveImage, not by parseImagePath
	kind   imageKind
	name   string
	tag    string // a manifest's tag; empty when the request names a digest
	digest digest
}

// parseImagePath accepts the paths the image route serves, escaped as the client sent them: /v2/,
// /v2/NAME/manifests/TAG, /v2/NAME/manifests/DIGEST, /v2/NAME/blobs/DIGEST and /v2/NAME/referrers/DIGEST. NAME, TAG
// and DIGEST follow the distribution specification's grammar, so none holds an escape, a dot-only element or an empty
// one.
func parseImagePath(p string) (imageRequest, bool) {
	if len(p) > maxImagePath {
		return imageRequest{}, false
	}
	if p == "/v2/" {
		return imageRequest{kind: imageRoot}, true
	}
	rest, ok := strings.CutPrefix(p, "/v2/")
	i := strings.LastIndexByte(rest, '/')
	if !ok || i < 0 {
		return imageRequest{}, false
	}
	j := strings.LastIndexByte(rest[:i], '/')
	if j < 0 {
		return imageRequest{}, false
	}
	q := imageRequest{name: rest[:j]}
	kind, ref := rest[j+1:i], rest[i+1:]
	if len(q.name) > maxImageName || !imageName.MatchString(q.name) {
		return imageRequest{}, false
	}
	d, isDigest := parseDigest(ref)
	byDigest, known := imageKinds[kind]
	switch {
	case known && isDigest:
		q.kind, q.digest = byDigest, d
	case kind == "manifests" && imageTag.MatchString(ref):
		q.kind, q.tag = imageManifest, ref
	default:
		return imageRequest{}, false
	}
	return q, true
}

// path is the request's path on the registry: the one parseImagePath read.
func (q imageRequest) path() string {
	switch q.kind {
	case imageBlob:
		return "/v2/" + q.name + "/blobs/" + q.digest.String()
	case imageReferrers:
		return "/v2/" + q.name + "/referrers/" + q.digest.String()
	case imageManifest:
		return "/v2/" + q.name + "/manifests/" + cmp.Or(q.tag, q.digest.String())
	}
	return "/v2/"
}

// Images is the image route's handler, which cmd/emu-goproxy serves on ImagePort. It logs each request as ServeHTTP
// does, and refuses clients in Config.NoImages (403).
func (s *Server) Images() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a, err := netip.ParseAddrPort(r.RemoteAddr); err == nil && s.cfg.NoImages.Contains(a.Addr().Unmap()) {
			s.logged(w, r, func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "this session has no image route", http.StatusForbidden)
			})
			return
		}
		s.logged(w, r, s.serveImage)
	})
}

// serveImage refuses every method but GET and HEAD (405) and every path but those of parseImagePath (404), and
// answers the API root itself: a client pings it to learn the registry speaks the API, and needs no token for it.
func (s *Server) serveImage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q, ok := parseImagePath(r.URL.EscapedPath())
	reg, served := s.imageRegistry(r)
	q.reg = reg
	switch {
	case !ok || !served:
		http.NotFound(w, r)
	case q.kind == imageRoot:
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}\n")
	case q.kind == imageBlob:
		s.imageBlob(w, r, q)
	case q.kind == imageReferrers:
		s.imageReferrers(w, r, q)
	case q.tag != "":
		s.imageTag(w, r, q)
	default:
		s.imageManifest(w, r, q)
	}
}

// cachePath is the cache file of the registry's manifest or blob (kind) with digest d. Content is filed by digest, not by
// repository: bytes that match a digest are the same whichever repository served them.
func (reg *ImageRegistry) cachePath(kind string, d digest) string {
	return filepath.Join("oci", strings.ReplaceAll(reg.API.Host, ":", "_"), kind, d.alg, d.hex)
}

// imageBlob serves a blob from the cache, filling it on a GET that misses. A HEAD that misses asks the registry's HEAD
// instead, so a client's check of a layer it may not fetch does not download the layer.
func (s *Server) imageBlob(w http.ResponseWriter, r *http.Request, q imageRequest) {
	p := q.reg.cachePath("blobs", q.digest)
	if r.Method == http.MethodHead {
		if f, ok := s.cache.open(p); ok {
			serveBlob(w, r, q.digest, f)
			return
		}
		s.imageHead(w, r, q, maxBlob, func(*http.Response) (string, bool) { return "application/octet-stream", true })
		return
	}
	f, ok := s.openFilled(w, r, p, func(ctx context.Context) *failure { return s.fillBlob(ctx, q, p) })
	if ok {
		serveBlob(w, r, q.digest, f)
	}
}

// serveBlob serves the cached blob f with digest d, and closes it.
func serveBlob(w http.ResponseWriter, r *http.Request, d digest, f *os.File) {
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "cache unreadable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Docker-Content-Digest", d.String())
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// fillBlob fetches blob q into the cache file p, hashing it as it is written: a blob over maxBlob, or whose hash is
// not its digest, is removed before it is renamed into place.
func (s *Server) fillBlob(ctx context.Context, q imageRequest, p string) *failure {
	resp, fail := s.imageGet(ctx, http.MethodGet, q)
	if fail != nil {
		return fail
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.ContentLength > maxBlob {
		return &failure{http.StatusBadGateway, "blob exceeds its size bound"}
	}
	h := q.digest.hash()
	err := s.cache.storeChecked(p, io.TeeReader(resp.Body, h), maxBlob, func() error {
		if !q.digest.matches(h) {
			return errDigest
		}
		return nil
	})
	return storeFailure(err)
}

// storeFailure is the answer to a fill whose store ended with err; nil for nil.
func storeFailure(err error) *failure {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errDigest):
		return &failure{http.StatusBadGateway, "upstream content does not match its digest"}
	case errors.Is(err, errTooLarge):
		return &failure{http.StatusBadGateway, "upstream content exceeds its size bound"}
	}
	return &failure{http.StatusBadGateway, "upstream failed"}
}

// imageManifest serves a manifest named by digest from the cache, filling it on a miss (a HEAD too: a manifest is
// small, and the client fetches it next).
func (s *Server) imageManifest(w http.ResponseWriter, r *http.Request, q imageRequest) {
	p := q.reg.cachePath("manifests", q.digest)
	f, ok := s.openFilled(w, r, p, func(ctx context.Context) *failure { return s.fillManifest(ctx, q, p) })
	if !ok {
		return
	}
	defer func() { _ = f.Close() }()
	mt, body, err := cachedManifest(f)
	if err != nil {
		http.Error(w, "cache unreadable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Docker-Content-Digest", q.digest.String())
	http.ServeContent(w, r, "", time.Time{}, body)
}

// maxTypeLine bounds the first line of a cached manifest: its media type and the newline.
const maxTypeLine = 128

// cachedManifest reads the cached manifest f: its media type, on the file's first line, and the manifest after it,
// read in place, so serving a manifest never holds it in memory.
func cachedManifest(f *os.File) (string, *io.SectionReader, error) {
	info, err := f.Stat()
	if err != nil {
		return "", nil, err
	}
	head := make([]byte, maxTypeLine)
	n, err := f.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", nil, err
	}
	mt, _, ok := bytes.Cut(head[:n], []byte("\n"))
	if !ok || !slices.Contains(manifestTypes, string(mt)) {
		return "", nil, errors.New("cached manifest has no media type")
	}
	off := int64(len(mt) + 1)
	return string(mt), io.NewSectionReader(f, off, info.Size()-off), nil
}

// fillManifest fetches manifest q and caches it at p, its media type on the first line, once its bytes match q's
// digest.
func (s *Server) fillManifest(ctx context.Context, q imageRequest, p string) *failure {
	b, mt, _, fail := s.manifestBody(ctx, q)
	if fail != nil {
		return fail
	}
	if digestOf(q.digest.alg, b) != q.digest {
		return storeFailure(errDigest)
	}
	return storeFailure(s.cache.store(p, io.MultiReader(strings.NewReader(mt+"\n"), bytes.NewReader(b)),
		maxTypeLine+maxManifest))
}

// imageTag serves a manifest named by tag, uncached since a tag moves. A GET reads the manifest whole and serves it
// with its own digest, which must equal the one the registry claims; a HEAD passes through, as a registry may not
// count a HEAD against its pull limit, and the client checks the digest it names when it fetches by it.
func (s *Server) imageTag(w http.ResponseWriter, r *http.Request, q imageRequest) {
	held, release, refused := s.hold(w, r, s.slots)
	if refused != nil {
		refused.write(w)
		return
	}
	defer release()
	w = held
	if r.Method == http.MethodHead {
		s.imageHead(w, r, q, maxManifest, func(resp *http.Response) (string, bool) {
			mt := resp.Header.Get("Content-Type")
			return mt, slices.Contains(manifestTypes, mt)
		})
		return
	}
	b, mt, claimed, fail := s.manifestBody(r.Context(), q)
	if fail != nil {
		fail.write(w)
		return
	}
	d := digestOf("sha256", b)
	if claimed != "" {
		up, ok := parseDigest(claimed)
		if !ok || digestOf(up.alg, b) != up {
			storeFailure(errDigest).write(w)
			return
		}
		d = up
	}
	serveManifest(w, r, d, mt, b)
}

// emptyIndex is the list of referrers of a manifest that has none.
const emptyIndex = `{"schemaVersion":2,"mediaType":"` + ociIndex + `","manifests":[]}` + "\n"

// imageReferrers serves the registry's list of the manifests that refer to q's, an image index, uncached since it
// grows. A 404 becomes an empty index: ghcr.io has no referrers API and answers so for every digest.
func (s *Server) imageReferrers(w http.ResponseWriter, r *http.Request, q imageRequest) {
	held, release, refused := s.hold(w, r, s.slots)
	if refused != nil {
		refused.write(w)
		return
	}
	defer release()
	w = held
	b, mt, _, fail := s.manifestBody(r.Context(), q)
	switch {
	case fail != nil && fail.status == http.StatusNotFound:
		b = []byte(emptyIndex)
	case fail != nil:
		fail.write(w)
		return
	case mt != ociIndex:
		http.Error(w, "upstream answer is not an image index", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", ociIndex)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}

// serveManifest serves manifest b, of media type mt and digest d.
func serveManifest(w http.ResponseWriter, r *http.Request, d digest, mt string, b []byte) {
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Docker-Content-Digest", d.String())
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}

// manifestBody fetches manifest q whole, at most maxManifest bytes, with its media type, read from the manifest
// itself, and the digest the registry claims for it ("" when it names none).
func (s *Server) manifestBody(ctx context.Context, q imageRequest) (b []byte, mt, claimed string, fail *failure) {
	resp, fail := s.imageGet(ctx, http.MethodGet, q)
	if fail != nil {
		return nil, "", "", fail
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxManifest+1))
	if err != nil {
		return nil, "", "", storeFailure(err)
	}
	if len(b) > maxManifest {
		return nil, "", "", storeFailure(errTooLarge)
	}
	mt, ok := manifestType(b)
	if !ok {
		return nil, "", "", &failure{http.StatusBadGateway, "upstream answer is not an image manifest"}
	}
	return b, mt, resp.Header.Get("Docker-Content-Digest"), nil
}

// imageHead answers a HEAD from the registry's HEAD of q: the digest the registry names for a tag (q's own for a
// digest), the length when within limit, and the media type typeOf gives, which refuses the answer on false.
func (s *Server) imageHead(w http.ResponseWriter, r *http.Request, q imageRequest, limit int64,
	typeOf func(*http.Response) (string, bool)) {
	resp, fail := s.imageGet(r.Context(), http.MethodHead, q)
	if fail != nil {
		fail.write(w)
		return
	}
	_ = resp.Body.Close()
	d, ok := q.digest, q.tag == ""
	if !ok {
		d, ok = parseDigest(resp.Header.Get("Docker-Content-Digest"))
	}
	mt, typed := typeOf(resp)
	if !ok || !typed || resp.ContentLength > limit {
		http.Error(w, "upstream answer refused", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Docker-Content-Digest", d.String())
	if resp.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	w.WriteHeader(http.StatusOK)
}

// manifestType is the media type of manifest b: its own mediaType, which must be one the route serves, or, for an
// OCI manifest that leaves it out, the type its fields give. Anything that is not a schema 2 manifest is refused.
func manifestType(b []byte) (string, bool) {
	var m struct {
		SchemaVersion int             `json:"schemaVersion"`
		MediaType     string          `json:"mediaType"`
		Manifests     json.RawMessage `json:"manifests"`
		Config        json.RawMessage `json:"config"`
	}
	if json.Unmarshal(b, &m) != nil || m.SchemaVersion != 2 {
		return "", false
	}
	switch {
	case m.MediaType != "":
		return m.MediaType, slices.Contains(manifestTypes, m.MediaType)
	case m.Manifests != nil:
		return ociIndex, true
	case m.Config != nil:
		return ociManifest, true
	}
	return "", false
}

// imageGet asks the registry for q with method, anonymously, and returns its 200 answer. Any other answer is a
// failure: the registry's 404 (and 410) pass through, its 401 and 403, which it gives a repository that does not
// exist or is not public even with a token, become 404, and the rest 502.
func (s *Server) imageGet(ctx context.Context, method string, q imageRequest) (*http.Response, *failure) {
	resp, err := s.imageFetch(ctx, method, q)
	if err != nil {
		return nil, &failure{http.StatusBadGateway, "upstream failed"}
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, &failure{http.StatusNotFound, "image not found, or not public\n"}
	}
	return nil, upstreamFailure(resp, nil)
}

// imageFetch asks the registry for q with the repository's pull token, when one is kept; on a 401 it gets a new
// token and asks once more. Nothing of the client's request is sent: not its credentials, not its headers.
func (s *Server) imageFetch(ctx context.Context, method string, q imageRequest) (*http.Response, error) {
	tok := s.keptToken(q.tokenKey())
	for retried := false; ; retried = true {
		req, err := http.NewRequestWithContext(ctx, method, at(q.reg.API, q.path()).String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "emu-goproxy")
		if q.kind != imageBlob {
			req.Header.Set("Accept", manifestAccept)
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := s.client.Do(req)
		if err != nil || resp.StatusCode != http.StatusUnauthorized || retried {
			return resp, err
		}
		_ = resp.Body.Close()
		if tok, err = s.newPullToken(ctx, q); err != nil {
			return nil, err
		}
	}
}

// pullToken is a repository's anonymous pull token, kept until it expires.
type pullToken struct {
	value string
	until time.Time
}

// tokenKey names q's repository among the kept tokens: its registry and its name.
func (q imageRequest) tokenKey() string { return q.reg.Name + "/" + q.name }

// keptToken is the kept token of the repository key names (tokenKey), "" when none is kept or it expired.
func (s *Server) keptToken(key string) string {
	s.tmu.Lock()
	defer s.tmu.Unlock()
	if t, ok := s.tokens[key]; ok && time.Now().Before(t.until) {
		return t.value
	}
	return ""
}

// newPullToken asks the configured token service of q's registry, never one a registry's challenge names, for an
// anonymous token that may pull q's repository and nothing else, and keeps it.
func (s *Server) newPullToken(ctx context.Context, q imageRequest) (string, error) {
	if q.reg.Token == nil {
		return "", errors.New("no token service")
	}
	u := *q.reg.Token
	u.RawQuery = url.Values{"service": {q.reg.Service}, "scope": {"repository:" + q.name + ":pull"}}.Encode()
	resp, err := s.fetch(ctx, http.MethodGet, &u, "")
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token service: HTTP %d", resp.StatusCode)
	}
	var t struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxTokenBody)).Decode(&t); err != nil {
		return "", err
	}
	tok := cmp.Or(t.Token, t.AccessToken)
	if tok == "" {
		return "", errors.New("token service: no token")
	}
	secs := min(max(t.ExpiresIn, int64(minTokenLife/time.Second)), int64(maxTokenLife/time.Second))
	life := time.Duration(secs)*time.Second - tokenMargin
	s.tmu.Lock()
	defer s.tmu.Unlock()
	if len(s.tokens) >= maxTokens {
		clear(s.tokens)
	}
	s.tokens[q.tokenKey()] = pullToken{tok, time.Now().Add(life)}
	return tok, nil
}
