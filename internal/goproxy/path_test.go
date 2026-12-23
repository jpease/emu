package goproxy

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestParseModPath(t *testing.T) {
	for path, want := range map[string]modRequest{
		"/example.com/m/@v/list":                    {module: "example.com/m", kind: kindList},
		"/example.com/m/@latest":                    {module: "example.com/m", kind: kindLatest},
		"/github.com/!azure/go-x/v2/@v/v2.1.0.info": {module: "github.com/!azure/go-x/v2", version: "v2.1.0", kind: kindInfo},
		"/example.com/m/@v/v1.2.3+incompatible.mod": {module: "example.com/m", version: "v1.2.3+incompatible", kind: kindMod},
		"/example.com/m/@v/v0.0.0-20240101-abcdef.zip": {module: "example.com/m", version: "v0.0.0-20240101-abcdef",
			kind: kindZip},
	} {
		got, ok := parseModPath(path)
		if !ok || got != want {
			t.Errorf("parseModPath(%q) = %+v, %v; want %+v", path, got, ok, want)
		}
		if ok && got.urlPath() != path {
			t.Errorf("urlPath of %q = %q", path, got.urlPath())
		}
	}
	if _, ok := parseModPath("/" + strings.Repeat("a", maxModuleLen) + ".com/@v/list"); ok {
		t.Error("an over-long module path was accepted")
	}
}

func TestCacheable(t *testing.T) {
	for v, want := range map[string]bool{
		"v1.2.3": true, "v0.0.0-20240101000000-abcdefabcdef": true, "v2.1.0+incompatible": true, "v1.0.0-!r!c1": true,
		"v0.0.1-go1.21.0.linux-arm64": true,
		"v1":                          false, "v1.2": false, "v1-maint": false, "vnext": false, "v1.2.3.4": false,
	} {
		if got := (modRequest{module: "example.com/m", version: v, kind: kindInfo}).cacheable(); got != want {
			t.Errorf("cacheable(%q) = %v, want %v", v, got, want)
		}
	}
}

// Every accepted request's cache file stays under the cache directory.
func FuzzCachePathStaysInside(f *testing.F) {
	for _, s := range []string{"/example.com/m/@v/v1.0.0.zip", "/a.b/../../@v/v1.mod", "/a.b/c/@v/v1/../../x.info"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, path string) {
		m, ok := parseModPath(path)
		if !ok || !m.cacheable() {
			return
		}
		c := &cache{dir: "/cache"}
		p := c.path(m)
		if rel, err := filepath.Rel("/cache", p); err != nil || strings.HasPrefix(rel, "..") || filepath.Clean(p) != p {
			t.Errorf("%q caches at %q", path, p)
		}
	})
}

func TestValidSumDBPath(t *testing.T) {
	for p, want := range map[string]bool{
		"supported": true, "latest": true, "lookup/example.com/m@v1.0.0": true, "lookup/golang.org/x/mod@v0.1.0": true,
		"tile/8/0/000": true, "tile/8/0/x001/234": true, "tile/8/1/x001/x002/003.p/9": true, "tile/8/data/005": true,
		"": false, "lookup/example.com/m": false, "lookup/Example.com/m@v1.0.0": false, "tile/8/0/1234": false,
		"tile/8/0/../000": false, "tile/8/0/000/": false, "other": false, "lookup/../x@v1": false,
	} {
		if got := validSumDBPath(p); got != want {
			t.Errorf("validSumDBPath(%q) = %v, want %v", p, got, want)
		}
	}
}
