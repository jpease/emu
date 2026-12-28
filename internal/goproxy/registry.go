package goproxy

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

// The registry hosts (D-117, D-181): what the read-only registry proxy fetches from. Squid's goproxy listener allows
// them; a session's dev listener allows only the last, so a session can install from the registries but never publish to
// one. rustup's dist server takes no uploads: sessions reach it directly, and the proxy serves it for verify runs, which
// reach nothing else.
const (
	NPMHost          = "registry.npmjs.org"
	PyPIHost         = "pypi.org"
	PyPIFilesHost    = "files.pythonhosted.org"
	CratesIndexHost  = "index.crates.io"
	CratesStaticHost = "static.crates.io"
	HexHost          = "repo.hex.pm"
	HexBuildsHost    = "builds.hex.pm"
	RustupHost       = "static.rust-lang.org"
)

// Size bounds of registry responses: an index document (an npm packument, a PyPI project page, a crates.io index
// file) and a package file (an npm tarball, a wheel or sdist, a .crate). Some wheels (CUDA builds) pass 1 GiB.
const (
	maxIndex   = 128 << 20
	maxPackage = 2 << 30
)

var (
	npmName     = regexp.MustCompile(`^(@[a-z0-9_~-][a-z0-9._~-]*/[A-Za-z0-9_~-]|[A-Za-z0-9])[A-Za-z0-9._~-]*$`)
	npmTarball  = regexp.MustCompile(`^[A-Za-z0-9_~-][A-Za-z0-9._~+-]*\.tgz$`)
	pypiProject = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	pypiSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+~-]*$`)
	crateName   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	crateIndex  = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
	crateVer    = regexp.MustCompile(`^[0-9][0-9A-Za-z.+-]{0,63}$`)
	hexName     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,127}$`)
	hexTarball  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,127}-[0-9][0-9A-Za-z.+-]{0,63}\.tar$`)
	// hexInstall are the lists `mix local.hex` and `mix local.rebar` read, and the files the lists name, in the forms of
	// every Elixir release from 1.15 on.
	hexInstall = regexp.MustCompile(`^((hex|hex-1\.x|rebar|rebar3-1\.x)\.csv(\.signed)?|` +
		`[0-9][0-9A-Za-z.+-]{0,31}/(hex-[0-9][0-9A-Za-z.+-]{0,63}\.ez|rebar3-[0-9][0-9A-Za-z.+-]{0,63}))$`)
	rustChannel = regexp.MustCompile(`^channel-rust-[a-z0-9][a-z0-9.-]{0,63}\.toml(\.sha256|\.asc)?$`)
	rustDate    = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	rustFile    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,199}$`)
	hostHeader  = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}(:[0-9]{1,5})?$`)
)

// registry serves a request under /npm/, /pypi/, /crates/, /hex/, /rustup/, /maven/, /rubygems/ or /nuget/ and reports
// whether the path was one of them. A registry whose upstream Config leaves nil answers 404.
func (s *Server) registry(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.EscapedPath()
	for _, reg := range []struct {
		prefix string
		up     *url.URL
		serve  func(http.ResponseWriter, *http.Request, string)
	}{
		{"/npm/", s.cfg.NPM, s.npm}, {"/pypi/", s.cfg.PyPI, s.pypi}, {"/crates/", s.cfg.CratesIndex, s.crates},
		{"/hex/", s.cfg.Hex, s.hex}, {"/rustup/", s.cfg.Rustup, s.rustup}, {"/maven/", s.cfg.Maven, s.maven},
		{"/rubygems/", s.cfg.RubyGems, s.rubygems}, {"/nuget/", s.cfg.NuGet, s.nuget},
	} {
		rest, ok := strings.CutPrefix(p, reg.prefix)
		if !ok {
			continue
		}
		if reg.up == nil || !hostHeader.MatchString(r.Host) {
			http.NotFound(w, r)
		} else {
			reg.serve(w, r, rest)
		}
		return true
	}
	return false
}

// base is where the client reaches this proxy, as its own Host header says: the prefix of every URL the proxy writes
// into an index, so the client fetches the package through the proxy too.
func base(r *http.Request) string { return "http://" + r.Host }

// caseSafe is s as a cache path element on a case-insensitive file system: each upper-case letter becomes '!' and the
// letter, as Go's module paths are escaped, so two names that differ only in case never share a file. '!' is outside
// every name this proxy accepts.
func caseSafe(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= 'A' && c <= 'Z' {
			b.WriteByte('!')
			c += 'a' - 'A'
		}
		b.WriteRune(c)
	}
	return b.String()
}

// cachePath is the cache file of registry reg's package at elems, each element validated by its caller.
func cachePath(reg string, elems ...string) string {
	parts := []string{reg}
	for _, e := range elems {
		parts = append(parts, caseSafe(e))
	}
	return filepath.Join(parts...)
}

// rewritten serves u's index document with every occurrence of from replaced by to, so the package URLs in it point
// at this proxy. It is never cached: an index changes with every release. The document is streamed, never held, so
// its memory is a buffer however large the packument; a document over maxIndex, or an upstream that fails after the
// headers went out, aborts the connection so the client sees a truncated body, not a complete one.
func (s *Server) rewritten(w http.ResponseWriter, r *http.Request, u *url.URL, from, to string) {
	release, refused := s.acquire(r.Context())
	if refused != nil {
		refused.write(w)
		return
	}
	defer release()
	resp, err := s.fetch(r.Context(), http.MethodGet, u, r.Header.Get("Accept"))
	if err == nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil || resp.StatusCode != http.StatusOK {
		upstreamError(w, resp, err)
		return
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	n, err := replaceStream(w, resp.Body, []byte(from), []byte(to), maxIndex+1)
	if err != nil || n > maxIndex {
		panic(http.ErrAbortHandler)
	}
}

// replaceStream copies at most limit bytes of src to dst, replacing every from with to, and returns how many it read.
// It keeps the last len(from)-1 bytes of each chunk back, so an occurrence split across two reads is still found.
func replaceStream(dst io.Writer, src io.Reader, from, to []byte, limit int64) (int64, error) {
	buf := make([]byte, 64<<10)
	carry := 0
	var read int64
	src = io.LimitReader(src, limit)
	for {
		// Not io.ReadFull: it reports a source that was cut off the same way as one that ended.
		n := carry
		var rerr error
		for n < len(buf) && rerr == nil {
			var m int
			m, rerr = src.Read(buf[n:])
			n += m
			read += int64(m)
		}
		if rerr != nil && rerr != io.EOF {
			return read, rerr
		}
		data, eof := buf[:n], rerr == io.EOF
		i := 0
		for {
			j := bytes.Index(data[i:], from)
			if j < 0 {
				break
			}
			if _, err := dst.Write(data[i : i+j]); err != nil {
				return read, err
			}
			if _, err := dst.Write(to); err != nil {
				return read, err
			}
			i += j + len(from)
		}
		keep := 0
		if !eof {
			keep = min(len(from)-1, len(data)-i)
		}
		if _, err := dst.Write(data[i : len(data)-keep]); err != nil {
			return read, err
		}
		if eof {
			return read, nil
		}
		carry = copy(buf, data[len(data)-keep:])
	}
}

// npm serves the npm registry's read protocol: a packument at /npm/NAME (a scoped NAME as @scope/name or
// @scope%2fname), with its tarball URLs pointed here, and a tarball at /npm/NAME/-/FILE.tgz, cached. Everything else
// (search, audit, login, publish) is 404, or 405 for a method other than GET and HEAD.
func (s *Server) npm(w http.ResponseWriter, r *http.Request, rest string) {
	rest = strings.Replace(strings.Replace(rest, "%2f", "/", 1), "%2F", "/", 1)
	name, file, isTarball := strings.Cut(rest, "/-/")
	if !npmName.MatchString(name) || len(name) > 214 || isTarball && !npmTarball.MatchString(file) {
		http.NotFound(w, r)
		return
	}
	if isTarball {
		s.cached(w, r, cachePath("npm", append(strings.Split(name, "/"), "-", file)...),
			at(s.cfg.NPM, "/"+name+"/-/"+file), "application/octet-stream", maxPackage)
		return
	}
	u := at(s.cfg.NPM, "/"+name)
	if strings.HasPrefix(name, "@") {
		u.RawPath = "/" + strings.Replace(name, "/", "%2f", 1)
	}
	s.rewritten(w, r, u, `"https://`+NPMHost+`/`, `"`+base(r)+`/npm/`)
}

// pypi serves PyPI's simple repository API: a project page at /pypi/simple/PROJECT/ (HTML or JSON, as the client's
// Accept asks), with its file URLs pointed here, and a file at /pypi/files/packages/..., cached. The index root and
// everything else is 404.
func (s *Server) pypi(w http.ResponseWriter, r *http.Request, rest string) {
	if project, ok := strings.CutPrefix(rest, "simple/"); ok {
		project, ok = strings.CutSuffix(project, "/")
		if !ok || !pypiProject.MatchString(project) || len(project) > 200 {
			http.NotFound(w, r)
			return
		}
		s.rewritten(w, r, at(s.cfg.PyPI, "/simple/"+project+"/"), "https://"+PyPIFilesHost+"/", base(r)+"/pypi/files/")
		return
	}
	file, ok := strings.CutPrefix(rest, "files/packages/")
	elems := strings.Split(file, "/")
	if !ok || s.cfg.PyPIFiles == nil || len(elems) < 2 || len(elems) > 8 {
		http.NotFound(w, r)
		return
	}
	for _, e := range elems {
		if !pypiSegment.MatchString(e) || len(e) > 255 {
			http.NotFound(w, r)
			return
		}
	}
	s.cached(w, r, cachePath("pypi", elems...), at(s.cfg.PyPIFiles, "/packages/"+file), "application/octet-stream",
		maxPackage)
}

// crates serves crates.io's sparse index for cargo's source replacement: /crates/config.json names this proxy as the
// download location, an index file (/crates/1/a, /crates/3/a/abc, /crates/ab/cd/abcd...) passes through, and a crate
// at /crates/dl/NAME/VERSION/download comes from static.crates.io, cached. The registry's API (search, publish, yank,
// owners) is not served.
func (s *Server) crates(w http.ResponseWriter, r *http.Request, rest string) {
	if rest == "config.json" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"dl":"`+base(r)+`/crates/dl","auth-required":false}`+"\n")
		return
	}
	if dl, ok := strings.CutPrefix(rest, "dl/"); ok {
		parts := strings.Split(dl, "/")
		if len(parts) != 3 || parts[2] != "download" || !crateName.MatchString(parts[0]) || !crateVer.MatchString(parts[1]) ||
			s.cfg.CratesStatic == nil {
			http.NotFound(w, r)
			return
		}
		name, ver := parts[0], parts[1]
		s.cached(w, r, cachePath("crates", name, ver+".crate"),
			at(s.cfg.CratesStatic, "/crates/"+name+"/"+name+"-"+ver+".crate"), "application/octet-stream", maxIndex)
		return
	}
	if !validIndexPath(rest) {
		http.NotFound(w, r)
		return
	}
	s.pass(w, r, at(s.cfg.CratesIndex, "/"+rest), maxIndex)
}

// hexFreshness is the header with the signature Hex checks a registry resource's age by.
const hexFreshness = "X-Hex-Freshness"

// hex serves Hex to a client whose HEX_MIRROR names /hex: the signed registry resources /hex/names, /hex/versions and
// /hex/packages/NAME and the key lists /hex/keys/intermediate and /hex/keys/signing pass through uncached, and a tarball
// at /hex/tarballs/NAME-VERSION.tar comes from repo.hex.pm, cached. What `mix local.hex` and `mix local.rebar` install,
// under /hex/installs/, passes through from builds.hex.pm; mix checks a file against the list's hash. Every byte passes
// unchanged, so Hex's check of the registry's signature and of each tarball's checksum still holds. Organizations'
// repositories (/repos/...), documentation and the API, which takes uploads, are not served.
func (s *Server) hex(w http.ResponseWriter, r *http.Request, rest string) {
	name, isPackage := strings.CutPrefix(rest, "packages/")
	if rest == "names" || rest == "versions" || rest == "keys/intermediate" || rest == "keys/signing" ||
		isPackage && hexName.MatchString(name) {
		s.pass(w, r, at(s.cfg.Hex, "/"+rest), maxIndex, hexFreshness)
		return
	}
	if install, ok := strings.CutPrefix(rest, "installs/"); ok && s.cfg.HexBuilds != nil && hexInstall.MatchString(install) {
		s.pass(w, r, at(s.cfg.HexBuilds, "/"+rest), maxIndex)
		return
	}
	file, ok := strings.CutPrefix(rest, "tarballs/")
	if !ok || !hexTarball.MatchString(file) {
		http.NotFound(w, r)
		return
	}
	s.cached(w, r, cachePath("hex", file), at(s.cfg.Hex, "/tarballs/"+file), "application/octet-stream", maxIndex)
}

// rustup serves rustup's dist server to a client whose RUSTUP_DIST_SERVER names /rustup: a channel manifest at
// /rustup/dist/channel-rust-CHANNEL.toml (and its .sha256 and .asc) passes through uncached, as a channel moves, and a
// file under a release date, /rustup/dist/YYYY-MM-DD/FILE (a dated manifest or a component archive), comes from
// static.rust-lang.org, cached. rustup itself points a manifest's static.rust-lang.org URLs at the server it was given,
// so every byte passes unchanged and rustup's hash checks still hold. rustup's self-update and anything else is 404.
func (s *Server) rustup(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(rest, "/")
	switch {
	case parts[0] != "dist":
		http.NotFound(w, r)
	case len(parts) == 2 && rustChannel.MatchString(parts[1]):
		s.pass(w, r, at(s.cfg.Rustup, "/"+rest), maxIndex)
	case len(parts) == 3 && rustDate.MatchString(parts[1]) && rustFile.MatchString(parts[2]):
		s.cached(w, r, cachePath("rustup", parts[1], parts[2]), at(s.cfg.Rustup, "/"+rest), "application/octet-stream",
			maxPackage)
	default:
		http.NotFound(w, r)
	}
}

// validIndexPath accepts a sparse index file path: the crate's lower-case name under the directories its length
// gives (1/, 2/, 3/FIRST/, or the first two and next two letters).
func validIndexPath(p string) bool {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return false
	}
	n := p[i+1:]
	if !crateIndex.MatchString(n) {
		return false
	}
	var dir string
	switch len(n) {
	case 1, 2:
		dir = string(rune('0' + len(n)))
	case 3:
		dir = "3/" + n[:1]
	default:
		dir = n[:2] + "/" + n[2:4]
	}
	return p[:i] == dir
}
