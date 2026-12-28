package goproxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// packageHosts are stand-ins for Maven Central, the Gradle plugin portal with the host it keeps its files on, RubyGems
// and NuGet. Each answers with its name and the path, and hits counts what reached them.
type packageHosts struct {
	proxy *Server
	mu    sync.Mutex
	hits  map[string]int
}

func newPackageHosts(t *testing.T) *packageHosts {
	g := &packageHosts{hits: map[string]int{}}
	serve := func(name string, f http.HandlerFunc) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			g.mu.Lock()
			g.hits[name+" "+r.Method+" "+r.URL.EscapedPath()]++
			g.mu.Unlock()
			f(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	echo := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, name+" "+r.URL.Path) }
	}
	central, files := serve("central", echo("central")), serve("files", echo("files"))
	elsewhere := serve("elsewhere", echo("elsewhere"))
	portal := serve("portal", func(w http.ResponseWriter, r *http.Request) {
		to := map[string]string{"/m2/com/acme/plugin/1.0/plugin-1.0.jar": files.URL + "/acme/plugin-1.0.jar",
			"/m2/junit/junit/4.13.2/junit-4.13.2.pom": central.URL + "/maven2/junit/junit/4.13.2/junit-4.13.2.pom",
			"/m2/com/evil/plugin/1.0/plugin-1.0.jar":  elsewhere.URL + "/x"}[r.URL.Path]
		if to != "" {
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		echo("portal")(w, r)
	})
	gems := serve("gems", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Repr-Digest", "sha-256=:x:")
		w.Header().Set("Set-Cookie", "a=b")
		echo("gems")(w, r)
	})
	nuget := serve("nuget", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"@id":"https://api.nuget.org`+r.URL.Path+`"}`)
	})
	g.proxy = New(Config{Modules: mustURL(t, "http://modules.invalid"), SumDB: mustURL(t, "http://sum.invalid"),
		Maven: mustURL(t, central.URL), GradlePlugins: mustURL(t, portal.URL), GradlePluginRedirects: []string{files.URL},
		RubyGems: mustURL(t, gems.URL), NuGet: mustURL(t, nuget.URL),
		CacheDir: t.TempDir(), CacheCap: DefaultCap, Log: io.Discard})
	return g
}

// What Maven, Gradle, Bundler, gem and NuGet read: a released file is fetched once and then comes from the cache, and
// what a release changes is fetched each time.
func TestPackageRoutes(t *testing.T) {
	g := newPackageHosts(t)
	const nuget = `{"@id":"http://emu-goproxy:3150/nuget`
	for _, tc := range []struct {
		path, upstream, body string
		hits                 int
	}{
		{"/maven/central/junit/junit/maven-metadata.xml", "central GET /maven2/junit/junit/maven-metadata.xml", "central /maven2/junit/junit/maven-metadata.xml", 2},
		{"/maven/central/junit/junit/maven-metadata.xml.sha256", "central GET /maven2/junit/junit/maven-metadata.xml.sha256", "central /maven2/junit/junit/maven-metadata.xml.sha256", 2},
		{"/maven/central/org/scala-lang/scala_2.13/2.13.1/scala_2.13-2.13.1-sources.jar.sha1", "central GET /maven2/org/scala-lang/scala_2.13/2.13.1/scala_2.13-2.13.1-sources.jar.sha1",
			"central /maven2/org/scala-lang/scala_2.13/2.13.1/scala_2.13-2.13.1-sources.jar.sha1", 1},
		{"/maven/central/org/apache/maven/apache-maven/3.9.9/apache-maven-3.9.9-bin.zip", "central GET /maven2/org/apache/maven/apache-maven/3.9.9/apache-maven-3.9.9-bin.zip",
			"central /maven2/org/apache/maven/apache-maven/3.9.9/apache-maven-3.9.9-bin.zip", 1},
		{"/maven/gradle-plugins/a/b/a.b.gradle.plugin/3.5.0/a.b.gradle.plugin-3.5.0.pom", "portal GET /m2/a/b/a.b.gradle.plugin/3.5.0/a.b.gradle.plugin-3.5.0.pom",
			"portal /m2/a/b/a.b.gradle.plugin/3.5.0/a.b.gradle.plugin-3.5.0.pom", 1},
		{"/maven/gradle-plugins/com/acme/plugin/1.0/plugin-1.0.jar", "files GET /acme/plugin-1.0.jar", "files /acme/plugin-1.0.jar", 1},
		{"/maven/gradle-plugins/junit/junit/4.13.2/junit-4.13.2.pom", "central GET /maven2/junit/junit/4.13.2/junit-4.13.2.pom", "central /maven2/junit/junit/4.13.2/junit-4.13.2.pom", 1},
		{"/rubygems/versions", "gems GET /versions", "gems /versions", 2},
		{"/rubygems/names", "gems GET /names", "gems /names", 2},
		{"/rubygems/info/net-http2", "gems GET /info/net-http2", "gems /info/net-http2", 2},
		{"/rubygems/info/RedCloth", "gems GET /info/RedCloth", "gems /info/RedCloth", 2},
		{"/rubygems/latest_specs.4.8.gz", "gems GET /latest_specs.4.8.gz", "gems /latest_specs.4.8.gz", 2},
		{"/rubygems/quick/Marshal.4.8/rake-13.2.1.gemspec.rz", "gems GET /quick/Marshal.4.8/rake-13.2.1.gemspec.rz", "gems /quick/Marshal.4.8/rake-13.2.1.gemspec.rz", 1},
		{"/rubygems/gems/nokogiri-1.18.0-aarch64-linux-gnu.gem", "gems GET /gems/nokogiri-1.18.0-aarch64-linux-gnu.gem", "gems /gems/nokogiri-1.18.0-aarch64-linux-gnu.gem", 1},
		{"/nuget/v3-flatcontainer/newtonsoft.json/index.json", "nuget GET /v3-flatcontainer/newtonsoft.json/index.json", `{"@id":"https://api.nuget.org/v3-flatcontainer/newtonsoft.json/index.json"}`, 2},
		{"/nuget/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg", "nuget GET /v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg",
			`{"@id":"https://api.nuget.org/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg"}`, 1},
		{"/nuget/v3-flatcontainer/xunit/2.9.0-pre.1/xunit.nuspec", "nuget GET /v3-flatcontainer/xunit/2.9.0-pre.1/xunit.nuspec", `{"@id":"https://api.nuget.org/v3-flatcontainer/xunit/2.9.0-pre.1/xunit.nuspec"}`, 1},
		{"/nuget/v3/registration5-gz-semver2/xunit/index.json", "nuget GET /v3/registration5-gz-semver2/xunit/index.json", nuget + `/v3/registration5-gz-semver2/xunit/index.json"}`, 2},
		{"/nuget/v3/registration5-gz-semver2/xunit/page/1.0.0/2.0.0-rc.1.json", "nuget GET /v3/registration5-gz-semver2/xunit/page/1.0.0/2.0.0-rc.1.json",
			nuget + `/v3/registration5-gz-semver2/xunit/page/1.0.0/2.0.0-rc.1.json"}`, 2},
		{"/nuget/v3/vulnerabilities/index.json", "nuget GET /v3/vulnerabilities/index.json", nuget + `/v3/vulnerabilities/index.json"}`, 2},
	} {
		for range 2 {
			if w := getAs(g.proxy, http.MethodGet, tc.path, ""); w.Code != http.StatusOK || w.Body.String() != tc.body {
				t.Errorf("%s: %d %q, want %q", tc.path, w.Code, w.Body, tc.body)
			}
		}
		if n := g.hits[tc.upstream]; n != tc.hits {
			t.Errorf("%s: %q asked %d times upstream, want %d; hits %v", tc.path, tc.upstream, n, tc.hits, g.hits)
		}
	}
	w := getAs(g.proxy, http.MethodHead, "/rubygems/versions", "")
	if w.Code != http.StatusOK || w.Header().Get("Repr-Digest") != "sha-256=:x:" || w.Header().Get("Set-Cookie") != "" {
		t.Errorf("HEAD /rubygems/versions: %d %v", w.Code, w.Header())
	}
}

// The NuGet service index names this proxy's resources alone. Without a publish resource a client has nowhere to push,
// and it refuses one for repository signatures that is not https.
func TestNuGetServiceIndex(t *testing.T) {
	g := newPackageHosts(t)
	w := getAs(g.proxy, http.MethodGet, "/nuget/v3/index.json", "")
	body := w.Body.String()
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" ||
		!strings.Contains(body, `{"@id":"http://emu-goproxy:3150/nuget/v3-flatcontainer/","@type":"PackageBaseAddress/3.0.0"}`) {
		t.Errorf("service index: %d %s", w.Code, body)
	}
	for _, not := range []string{"https://", "Publish", "RepositorySignatures"} {
		if strings.Contains(body, not) {
			t.Errorf("service index holds %q: %s", not, body)
		}
	}
	if len(g.hits) != 0 {
		t.Errorf("the service index asked upstream: %v", g.hits)
	}
}

// Publishing, every other method and every path outside the read protocols are refused before anything goes upstream,
// and a redirect to a host off the list is not followed.
func TestPackageRefusals(t *testing.T) {
	g := newPackageHosts(t)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodPut, "/maven/central/com/acme/x/1.0/x-1.0.jar", http.StatusMethodNotAllowed},
		{http.MethodPost, "/maven/gradle-plugins/com/acme/x/1.0/x-1.0.jar", http.StatusMethodNotAllowed},
		{http.MethodPost, "/rubygems/api/v1/gems", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/rubygems/api/v1/gems/yank", http.StatusMethodNotAllowed},
		{http.MethodPut, "/nuget/api/v2/package", http.StatusMethodNotAllowed},
		{http.MethodGet, "/maven/", http.StatusNotFound},
		{http.MethodGet, "/maven/central/", http.StatusNotFound},
		{http.MethodGet, "/maven/central/junit/junit/", http.StatusNotFound},
		{http.MethodGet, "/maven/central/maven-metadata.xml", http.StatusNotFound},
		{http.MethodGet, "/maven/other/junit/junit/4.13.2/junit-4.13.2.pom", http.StatusNotFound},
		{http.MethodGet, "/maven/central/junit/junit/4.13.2/other.pom", http.StatusNotFound},
		{http.MethodGet, "/maven/central/junit/junit/4.13.2/junit-4.13.3.pom", http.StatusNotFound},
		{http.MethodGet, "/maven/central/com/acme/x/1.0-SNAPSHOT/x-1.0-SNAPSHOT.jar", http.StatusNotFound},
		{http.MethodGet, "/maven/central/../../x/x/1/x-1.jar", http.StatusNotFound},
		{http.MethodGet, "/maven/central/a/%2e%2e/x/1/x-1.jar", http.StatusNotFound},
		{http.MethodGet, "/maven/central/a//x/1/x-1.jar", http.StatusNotFound},
		{http.MethodGet, "/maven/central/a%2fb/x/1/x-1.jar", http.StatusNotFound},
		{http.MethodGet, "/maven/central/" + strings.Repeat("a/", 600) + "x/1/x-1.jar", http.StatusNotFound},
		{http.MethodGet, "/rubygems/", http.StatusNotFound},
		{http.MethodGet, "/rubygems/api/v1/gems/rake.json", http.StatusNotFound},
		{http.MethodGet, "/rubygems/info/", http.StatusNotFound},
		{http.MethodGet, "/rubygems/info/..", http.StatusNotFound},
		{http.MethodGet, "/rubygems/info/a/b", http.StatusNotFound},
		{http.MethodGet, "/rubygems/gems/rake", http.StatusNotFound},
		{http.MethodGet, "/rubygems/gems/../rake-1.gem", http.StatusNotFound},
		{http.MethodGet, "/nuget/v3/catalog0/index.json", http.StatusNotFound},
		{http.MethodGet, "/nuget/v3-index/repository-signatures/5.0.0/index.json", http.StatusNotFound},
		{http.MethodGet, "/nuget/v3-flatcontainer/Newtonsoft.Json/index.json", http.StatusNotFound},
		{http.MethodGet, "/nuget/v3-flatcontainer/xunit/2.9.0/other.2.9.0.nupkg", http.StatusNotFound},
		{http.MethodGet, "/nuget/v3-flatcontainer/../v3/index.json", http.StatusNotFound},
		{http.MethodGet, "/nuget/v3/registration5-gz-semver2/xunit/../../index.json", http.StatusNotFound},
	} {
		if w := getAs(g.proxy, tc.method, tc.path, ""); w.Code != tc.want {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, w.Code, tc.want)
		}
	}
	if len(g.hits) != 0 {
		t.Errorf("refused requests reached upstream: %v", g.hits)
	}
	if w := getAs(g.proxy, http.MethodGet, "/maven/gradle-plugins/com/evil/plugin/1.0/plugin-1.0.jar", ""); w.Code != http.StatusBadGateway {
		t.Errorf("a redirect off the list: %d", w.Code)
	}
	if g.hits["elsewhere GET /x"] != 0 {
		t.Error("the redirect off the list was followed")
	}
}

// A proxy whose Config leaves the three registries unset answers their paths 404.
func TestPackageRoutesOff(t *testing.T) {
	p := New(Config{Modules: mustURL(t, "http://modules.invalid"), SumDB: mustURL(t, "http://sum.invalid"),
		CacheDir: t.TempDir(), CacheCap: DefaultCap, Log: io.Discard})
	for _, path := range []string{"/maven/central/junit/junit/maven-metadata.xml", "/maven/gradle-plugins/junit/junit/maven-metadata.xml",
		"/rubygems/versions", "/nuget/v3/index.json"} {
		if w := getAs(p, http.MethodGet, path, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, w.Code)
		}
	}
}
