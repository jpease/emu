package goproxy

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// The package hosts of the JVM, Ruby and .NET (D-741). The portal keeps its files on a host of its own and redirects to
// Maven Central for what it only mirrors. repo.maven.apache.org and api.nuget.org take no uploads; the other two do.
const (
	MavenHost             = "repo.maven.apache.org"
	GradlePluginsHost     = "plugins.gradle.org"
	GradlePluginFilesHost = "plugins-artifacts.gradle.org"
	RubyGemsHost          = "rubygems.org"
	NuGetHost             = "api.nuget.org"
)

var (
	// mavenElem is one element of a repository path: part of a group, an artifact, a version or a file name.
	mavenElem = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+~-]{0,199}$`)
	// mavenMetadata is the file that lists an artifact's versions, and its checksums.
	mavenMetadata = regexp.MustCompile(`^maven-metadata\.xml(\.(md5|sha1|sha256|sha512))?$`)
	gemName       = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,199}$`)
	gemIndexes    = []string{"versions", "names", "specs.4.8.gz", "latest_specs.4.8.gz", "prerelease_specs.4.8.gz"}
	nugetID       = regexp.MustCompile(`^[a-z0-9_][a-z0-9._-]{0,99}$`)
	nugetVersion  = regexp.MustCompile(`^[0-9][0-9a-z.+-]{0,127}$`)
	// nugetRegistration is the metadata of a package's versions: the index, a page of it, or one version.
	nugetRegistration = regexp.MustCompile(`^v3/registration5-(semver1|gz-semver1|gz-semver2)/[a-z0-9_][a-z0-9._-]{0,99}/` +
		`(page/[0-9][0-9a-z.+-]{0,127}/)?([0-9][0-9a-z.+-]{0,127}|index)\.json$`)
	nugetVulnerabilities = regexp.MustCompile(`^v3-vulnerabilities/([0-9][0-9.]{0,31}/){1,2}vulnerability\.(base|update)\.json$`)
)

// maxMavenPath bounds a path below a Maven repository.
const maxMavenPath = 1024

// maven serves Maven repositories read-only: Maven Central at /maven/central/ and the Gradle plugin portal at
// /maven/gradle-plugins/. An artifact's version list, GROUP/ARTIFACT/maven-metadata.xml, passes through. A file of a
// release, GROUP/ARTIFACT/VERSION/ARTIFACT-VERSION..., never changes and is cached. Snapshots and directory listings are
// not served.
func (s *Server) maven(w http.ResponseWriter, r *http.Request, rest string) {
	repo, p, _ := strings.Cut(rest, "/")
	var up *url.URL
	switch repo {
	case "central":
		up = at(s.cfg.Maven, "/maven2/"+p)
	case "gradle-plugins":
		if s.cfg.GradlePlugins != nil {
			up = at(s.cfg.GradlePlugins, "/m2/"+p)
		}
	}
	elems := strings.Split(p, "/")
	n := len(elems)
	if up == nil || len(p) > maxMavenPath || n < 3 || slices.ContainsFunc(elems, func(e string) bool { return !mavenElem.MatchString(e) }) {
		http.NotFound(w, r)
		return
	}
	file := elems[n-1]
	switch {
	case mavenMetadata.MatchString(file):
		s.pass(w, r, up, maxIndex)
	case n > 3 && strings.HasPrefix(file, elems[n-3]+"-"+elems[n-2]) && !strings.HasSuffix(elems[n-2], "-SNAPSHOT"):
		s.cached(w, r, cachePath("maven", append([]string{repo}, elems...)...), up, "application/octet-stream", maxPackage)
	default:
		http.NotFound(w, r)
	}
}

// rubygems serves RubyGems to Bundler and gem: the compact index (/rubygems/versions, /names and /info/NAME) and the older
// spec lists pass through with their digests, which the clients check. A gem at /rubygems/gems/FILE.gem and its
// specification at /rubygems/quick/Marshal.4.8/FILE.gemspec.rz are cached. The API, which takes uploads, is not served.
func (s *Server) rubygems(w http.ResponseWriter, r *http.Request, rest string) {
	info, isInfo := strings.CutPrefix(rest, "info/")
	if slices.Contains(gemIndexes, rest) || isInfo && gemName.MatchString(info) {
		s.pass(w, r, at(s.cfg.RubyGems, "/"+rest), maxIndex, "ETag", "Digest", "Repr-Digest")
		return
	}
	for _, kind := range []struct {
		dir, ext string
		limit    int64
	}{{"gems/", ".gem", maxPackage}, {"quick/Marshal.4.8/", ".gemspec.rz", maxMeta}} {
		file, ok := strings.CutPrefix(rest, kind.dir)
		if name, isFile := strings.CutSuffix(file, kind.ext); ok && isFile && gemName.MatchString(name) {
			s.cached(w, r, cachePath("rubygems", file), at(s.cfg.RubyGems, "/"+rest), "application/octet-stream", kind.limit)
			return
		}
	}
	http.NotFound(w, r)
}

// nuget serves NuGet's version 3 protocol. The service index, /nuget/v3/index.json, is the proxy's own: it names the
// resources served here and no other, so a client finds nowhere to publish, and none for repository signatures, whose
// address it refuses over plain HTTP. A package's version list, its registration pages (their URLs pointed here) and the
// known vulnerabilities pass through. A package and its .nuspec are cached.
func (s *Server) nuget(w http.ResponseWriter, r *http.Request, rest string) {
	switch {
	case rest == "v3/index.json":
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, nugetIndex(base(r)+"/nuget/"))
	case rest == "v3/vulnerabilities/index.json", nugetRegistration.MatchString(rest):
		s.rewritten(w, r, at(s.cfg.NuGet, "/"+rest), "https://"+NuGetHost+"/", base(r)+"/nuget/")
	case nugetVulnerabilities.MatchString(rest):
		s.pass(w, r, at(s.cfg.NuGet, "/"+rest), maxIndex)
	default:
		s.nugetPackage(w, r, rest)
	}
}

// nugetPackage serves the flat container: /nuget/v3-flatcontainer/ID/index.json, ID/VERSION/ID.VERSION.nupkg and
// ID/VERSION/ID.nuspec, all in lower case.
func (s *Server) nugetPackage(w http.ResponseWriter, r *http.Request, rest string) {
	p, ok := strings.CutPrefix(rest, "v3-flatcontainer/")
	parts := strings.Split(p, "/")
	up := at(s.cfg.NuGet, "/"+rest)
	switch {
	case !ok || !nugetID.MatchString(parts[0]):
		http.NotFound(w, r)
	case len(parts) == 2 && parts[1] == "index.json":
		s.pass(w, r, up, maxIndex)
	case len(parts) == 3 && nugetVersion.MatchString(parts[1]) &&
		(parts[2] == parts[0]+"."+parts[1]+".nupkg" || parts[2] == parts[0]+".nuspec"):
		s.cached(w, r, cachePath("nuget", parts...), up, "application/octet-stream", maxPackage)
	default:
		http.NotFound(w, r)
	}
}

// nugetIndex is the service index of a NuGet source at the address src.
func nugetIndex(src string) string {
	var b strings.Builder
	b.WriteString(`{"version":"3.0.0","resources":[`)
	for i, res := range [][2]string{{"v3-flatcontainer/", "PackageBaseAddress/3.0.0"},
		{"v3/registration5-semver1/", "RegistrationsBaseUrl"},
		{"v3/registration5-gz-semver1/", "RegistrationsBaseUrl/3.4.0"},
		{"v3/registration5-gz-semver2/", "RegistrationsBaseUrl/3.6.0"},
		{"v3/registration5-gz-semver2/", "RegistrationsBaseUrl/Versioned"},
		{"v3/vulnerabilities/index.json", "VulnerabilityInfo/6.7.0"}} {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"@id":"%s%s","@type":"%s"`, src, res[0], res[1])
		if res[1] == "RegistrationsBaseUrl/Versioned" {
			b.WriteString(`,"clientVersion":"4.3.0-alpha"`)
		}
		b.WriteByte('}')
	}
	b.WriteString("]}\n")
	return b.String()
}
