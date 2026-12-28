package goproxy

import (
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzGitHubPath: every download path the GitHub route accepts names a file below its repository however it is unescaped
// and cleaned, and every repository it accepts is two plain names.
func FuzzGitHubPath(f *testing.F) {
	for _, s := range []string{
		"o/r/archive/v1.tar.gz", "o/r/raw/main/a/b", "o/r/raw/main/../../x", "o/r/raw/main/%2e%2e%2fx", "o/r/raw/main/%252e",
		"o/r/releases/download/%40a%2Fb%401/x", "o/r/releases/latest/download/x", "o/../archive/x", "o/r.git/info/refs",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, p string) {
		repo, what, ok := splitGitHub(p)
		if !ok {
			return
		}
		if repo+"/"+what != p || strings.Count(repo, "/") != 1 || path.Clean("/"+repo) != "/"+repo || strings.ContainsAny(repo, "%\\?#") {
			t.Fatalf("%q: repository %q, rest %q", p, repo, what)
		}
		if !gitHubDownload(what) {
			return
		}
		plain, err := url.PathUnescape(what)
		if err != nil || path.Clean("/"+plain) != "/"+plain {
			t.Fatalf("%q unescapes to %q, %v", p, plain, err)
		}
	})
}

// FuzzParseImagePath: every path parseImagePath accepts round-trips through path(), names a repository of the
// distribution grammar (no empty, dot-led or escaped element), and gives a cache file directly under the image
// route's directory for its digest.
func FuzzParseImagePath(f *testing.F) {
	d := sha(testLayer)
	for _, s := range []string{
		"/v2/", "/v2", "/v2/library/alpine/manifests/latest", "/v2/library/alpine/blobs/" + d,
		"/v2/a/manifests/" + d, "/v2/a/referrers/" + d, "/v2/a/blobs/uploads/", "/v2/a/../b/manifests/x", "/v2/a%2f..%2fb/manifests/x",
		"/v2/a//b/blobs/" + d, "/v2/a/blobs/manifests/latest", "/v2/_catalog", "/v2/a/tags/list",
		"/v2/a/manifests/sha512:" + strings.Repeat("0", 128),
	} {
		f.Add(s)
	}
	reg := &ImageRegistry{API: &url.URL{Scheme: "https", Host: "registry.test:443"}}
	f.Fuzz(func(t *testing.T, p string) {
		q, ok := parseImagePath(p)
		if !ok {
			return
		}
		if got := q.path(); got != p {
			t.Fatalf("%q round-trips to %q", p, got)
		}
		if q.kind == imageRoot {
			return
		}
		for _, e := range strings.Split(q.name, "/") {
			if e == "" || e[0] == '.' || strings.ContainsAny(e, "%\\:") {
				t.Fatalf("%q: name element %q", p, e)
			}
		}
		if q.tag != "" || q.kind == imageReferrers { // never cached
			return
		}
		kind := map[imageKind]string{imageManifest: "manifests", imageBlob: "blobs"}[q.kind]
		c := reg.cachePath(kind, q.digest)
		dir := filepath.Join("oci", "registry.test_443", kind, q.digest.alg)
		if filepath.Dir(c) != dir || filepath.Base(c) != q.digest.hex {
			t.Fatalf("%q: cache file %s outside %s", p, c, dir)
		}
	})
}
