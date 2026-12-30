package goproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/keyproxy"
)

// Git LFS on the GitHub route (D-712). git-lfs asks for its objects' addresses with a POST, the batch request, and
// then downloads each. The proxy answers the batch request itself with addresses of its own, so no body of a client
// goes up. On a download it asks GitHub for that one object, with a request built from the checked object ID and size,
// and fetches it from the store GitHub names when that is on the fixed list. An object is filed by its SHA-256, which is
// checked before it is cached.

const (
	lfsType    = "application/vnd.git-lfs+json"
	lfsObjects = "info/lfs/objects/"
	// maxLFSRequest bounds a client's batch request, which the proxy holds in memory without a slot. git-lfs asks for 100
	// objects at once unless told otherwise, about 11 KiB.
	maxLFSRequest = 128 << 10
	// maxLFSAnswer bounds GitHub's answer to a batch request.
	maxLFSAnswer = 1 << 20
	// lfsBodyTime is how long a batch request may take to arrive.
	lfsBodyTime = time.Minute
)

var (
	lfsOID  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	lfsFile = regexp.MustCompile(`^([0-9a-f]{64})/(0|[1-9][0-9]{0,9})$`)
)

type lfsPointer struct {
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

type lfsRequest struct {
	Operation string       `json:"operation"`
	Transfers []string     `json:"transfers,omitempty"`
	Objects   []lfsPointer `json:"objects"`
	HashAlgo  string       `json:"hash_algo,omitempty"`
}

type lfsAnswer struct {
	Transfer string         `json:"transfer,omitempty"`
	Objects  []lfsDirection `json:"objects"`
	HashAlgo string         `json:"hash_algo,omitempty"`
}

// lfsDirection says where one object is.
type lfsDirection struct {
	lfsPointer
	Authenticated bool       `json:"authenticated,omitempty"`
	Actions       lfsActions `json:"actions"`
}

type lfsActions struct {
	Download *lfsDownload `json:"download,omitempty"`
}

type lfsDownload struct {
	Href   string            `json:"href"`
	Header map[string]string `json:"header,omitempty"`
}

// refuseLFS answers in the one form git-lfs prints.
func refuseLFS(w http.ResponseWriter, code int, why string) {
	w.Header().Set("Content-Type", lfsType)
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": "emu-goproxy: " + why})
}

// lfsBatch answers a client's batch request for objects of repo. It asks no upstream, so it takes no slot: a client that
// is slow to send its request keeps no other from downloading. The answer is held in memory, so each write of it is
// bounded by writeWait.
func (s *Server) lfsBatch(w http.ResponseWriter, r *http.Request, repo string) {
	w, done := keyproxy.WithWriteWait(w, s.writeWait)
	defer done()
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(lfsBodyTime)) // unsupported on a recorder; a real connection supports it
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLFSRequest))
	if err != nil {
		refuseLFS(w, http.StatusRequestEntityTooLarge, "the batch request is over 128 KiB or did not arrive")
		return
	}
	_ = rc.SetReadDeadline(time.Time{})
	var q lfsRequest
	if err := json.Unmarshal(b, &q); err != nil {
		refuseLFS(w, http.StatusBadRequest, "the batch request is not JSON")
		return
	}
	switch {
	case q.Operation != "download":
		refuseLFS(w, http.StatusForbidden, "uploads are not forwarded; "+gitHubOnly)
		return
	case len(q.Transfers) > 0 && !slices.Contains(q.Transfers, "basic") || q.HashAlgo != "" && q.HashAlgo != "sha256":
		refuseLFS(w, http.StatusUnprocessableEntity, "only basic transfers of sha256 objects are served")
		return
	}
	out := lfsAnswer{Transfer: "basic", HashAlgo: "sha256", Objects: make([]lfsDirection, 0, len(q.Objects))}
	at := base(r) + gitHubPrefix + strings.TrimSuffix(repo, ".git") + ".git/" + lfsObjects
	for _, o := range q.Objects {
		if !lfsOID.MatchString(o.OID) || o.Size < 0 || o.Size > maxPackage {
			refuseLFS(w, http.StatusUnprocessableEntity, "an object has a bad ID or is over 2 GiB")
			return
		}
		out.Objects = append(out.Objects, lfsDirection{lfsPointer: o, Authenticated: true,
			Actions: lfsActions{Download: &lfsDownload{Href: at + o.OID + "/" + strconv.FormatInt(o.Size, 10)}}})
	}
	w.Header().Set("Content-Type", lfsType)
	_ = json.NewEncoder(w).Encode(out)
}

// lfsObject serves the object file names (OID/SIZE) of repo, cached.
func (s *Server) lfsObject(w http.ResponseWriter, r *http.Request, repo, file string) {
	m := lfsFile.FindStringSubmatch(file)
	if m == nil {
		refuseGitHub(w, http.StatusForbidden, gitHubOnly)
		return
	}
	o := lfsPointer{OID: m[1]}
	if o.Size, _ = strconv.ParseInt(m[2], 10, 64); o.Size > maxPackage {
		refuseGitHub(w, http.StatusForbidden, "the object is over 2 GiB")
		return
	}
	p := cachePath("github-lfs", o.OID[:2], o.OID)
	s.serveCached(w, r, p, "application/octet-stream", func(ctx context.Context) *failure { return s.fillLFS(ctx, repo, o, p) })
}

// fillLFS fetches object o of repo into the cache file p.
func (s *Server) fillLFS(ctx context.Context, repo string, o lfsPointer, p string) *failure {
	d, fail := s.lfsLookup(ctx, repo, o)
	if fail != nil {
		return fail
	}
	u, err := url.Parse(d.Href)
	if err != nil || !slices.Contains(s.cfg.GitHubLFS, origin(u)) {
		return &failure{http.StatusBadGateway, "GitHub names an LFS store emu does not know"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return &failure{http.StatusBadGateway, "upstream failed"}
	}
	for k, v := range d.Header { // GitHub's own, for its store
		req.Header.Set(k, v)
	}
	resp, err := s.gitHubFiles.Do(req)
	if err == nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil || resp.StatusCode != http.StatusOK {
		return upstreamFailure(resp, err)
	}
	h := sha256.New()
	want := digest{"sha256", o.OID}
	return storeFailure(s.cache.storeChecked(p, io.TeeReader(resp.Body, h), o.Size, func() error {
		if !want.matches(h) {
			return errDigest
		}
		return nil
	}))
}

// lfsLookup asks GitHub where object o of repo is.
func (s *Server) lfsLookup(ctx context.Context, repo string, o lfsPointer) (*lfsDownload, *failure) {
	b, err := json.Marshal(lfsRequest{Operation: "download", Transfers: []string{"basic"}, Objects: []lfsPointer{o}})
	if err != nil {
		return nil, &failure{http.StatusInternalServerError, "batch request failed"}
	}
	u := at(s.cfg.GitHub, "/"+strings.TrimSuffix(repo, ".git")+".git/"+lfsObjects+"batch")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(b))
	if err != nil {
		return nil, &failure{http.StatusBadGateway, "upstream failed"}
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", lfsType)
	req.Header.Set("Content-Type", lfsType)
	resp, err := s.gitHubFiles.Do(req)
	if err == nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, upstreamFailure(resp, err)
	}
	var a lfsAnswer
	if json.NewDecoder(io.LimitReader(resp.Body, maxLFSAnswer)).Decode(&a) != nil {
		return nil, &failure{http.StatusBadGateway, "upstream failed"}
	}
	for _, d := range a.Objects {
		if d.OID == o.OID && d.Actions.Download != nil {
			return d.Actions.Download, nil
		}
	}
	return nil, &failure{http.StatusNotFound, "GitHub has no such LFS object in this repository\n"}
}
