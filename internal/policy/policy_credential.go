package policy

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/tool"
)

// maxCredentials bounds the [credential] tables: each one is a flag and a stdin line of every dev session's forwarder.
const maxCredentials = 8

// credentialDoc is one [credential.NAME] table as written (#242). The table is global only: which hosts the owner's
// tokens reach is never a repo's choice. A [repo] table takes the ones its credentials key lists, and credential_paths
// can only narrow their paths.
type credentialDoc struct {
	Kind     *string  `toml:"kind"`      // "git" for git fetches (D-660), "npm" or "pypi" for a private registry (D-748); unset for GET and HEAD
	Host     *string  `toml:"host"`      // the fixed HTTPS host the forwarder sends to
	User     *string  `toml:"user"`      // the three kinds: the user name sent with the value (defaultUser)
	Source   *string  `toml:"source"`    // the env-file variable that holds the value
	Header   *string  `toml:"header"`    // the header that carries it; default Authorization
	Scheme   *string  `toml:"scheme"`    // the value's prefix in Header; default "Bearer " for Authorization, else ""
	Paths    []string `toml:"paths"`     // path prefixes (ending in /) or exact paths; at least one
	Headers  []string `toml:"headers"`   // client headers forwarded beyond the built-in set
	URLEnv   []string `toml:"url_env"`   // session variables set to the base URL; at least one
	TokenEnv []string `toml:"token_env"` // session variables set to the placeholder
	Index    *string  `toml:"index"`     // npm and pypi: the path of the registry's index, ending in /
	Scopes   []string `toml:"scopes"`    // npm: the scopes installed from the registry; at least one
}

// parseCredentials checks every [credential.NAME] table into p.credentials, and refuses a session variable or source
// named by two tables. A table's source may also be one of its own session variables.
func (p *Policy) parseCredentials(name string, docs map[string]credentialDoc) []error {
	var errs []error
	if len(docs) > maxCredentials {
		errs = append(errs, fmt.Errorf("%s: credential: at most %d tables", name, maxCredentials))
	}
	p.credentials = map[string]driver.Credential{}
	owner := map[string]string{} // variable -> the table that names it
	for _, n := range slices.Sorted(maps.Keys(docs)) {
		c, err := resolveCredential(n, docs[n])
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: [credential.%s]: %w", name, n, err))
			continue
		}
		for _, v := range slices.Concat([]string{c.Source}, c.URLEnv, c.TokenEnv, c.Scopes) {
			if o, dup := owner[v]; dup && o != n { // within a table, only source may repeat a session variable
				errs = append(errs, fmt.Errorf("%s: [credential.%s]: %s is also named by [credential.%s]", name, n, v, o))
			}
			owner[v] = n
		}
		p.credentials[n] = c
	}
	return errs
}

// resolveCredential checks one table: the forwarder's checks of the declaration (keyproxy.Credential.Check), an exact
// allowlist host, a source that is not a provider key, and session variables emu does not set itself. A git credential
// takes no session variable: the session's git settings point at it. A registry credential also has an index and, for npm,
// scopes (resolveRegistry).
func resolveCredential(name string, d credentialDoc) (driver.Credential, error) {
	var errs []error
	c := driver.Credential{Credential: d.declared(name), URLEnv: d.URLEnv, TokenEnv: d.TokenEnv}
	if d.Host == nil {
		errs = append(errs, errors.New("host: required"))
	} else if h, err := proxy.ParseHost(*d.Host); err != nil {
		errs = append(errs, fmt.Errorf("host: %w", err))
	} else {
		c.Host = string(h)
	}
	switch {
	case len(c.Paths) == 0:
		errs = append(errs, errors.New(`paths: required, the path prefixes the forwarder sends, such as paths = ["/repos/OWNER/"] (["/"] is every path)`))
	case c.Host != "":
		errs = append(errs, c.Check())
	}
	switch {
	case d.Source == nil:
		errs = append(errs, errors.New("source: required (the env-file variable that holds the value)"))
	case !envName.MatchString(*d.Source):
		errs = append(errs, fmt.Errorf("source: %q is not a variable name", *d.Source))
	case providerKey(*d.Source) || tool.ForwarderVar(*d.Source):
		errs = append(errs, fmt.Errorf("source: %s is a provider key; it goes only to its provider", *d.Source))
	default:
		c.Source = *d.Source
	}
	errs = append(errs, resolveRegistry(d, &c)...)
	return c, errors.Join(append(errs, checkSessionVars(c)...)...)
}

// npmScope is a scope as npm names it.
var npmScope = regexp.MustCompile(`^@[a-z0-9~-][a-z0-9._~-]{0,212}$`)

// defaultIndex is where a registry of each kind has its index unless the policy says otherwise.
var defaultIndex = map[string]string{keyproxy.KindNPM: "/", keyproxy.KindPyPI: "/simple/"}

// resolveRegistry checks index and scopes into c, and refuses them on a credential of a kind that has none.
func resolveRegistry(d credentialDoc, c *driver.Credential) []error {
	var errs []error
	c.Index, c.Scopes = orElse(d.Index, defaultIndex[c.Kind]), d.Scopes
	switch {
	case d.Index == nil:
	case !keyproxy.IsRegistry(c.Kind):
		errs = append(errs, errors.New("index applies to the kinds npm and pypi only"))
	case !strings.HasSuffix(c.Index, "/"):
		errs = append(errs, fmt.Errorf("index: %q must end in /", c.Index))
	default:
		if err := keyproxy.CheckCredentialPath(c.Index); err != nil {
			errs = append(errs, fmt.Errorf("index: %w", err))
		}
	}
	switch {
	case c.Kind == keyproxy.KindNPM && len(d.Scopes) == 0:
		errs = append(errs, errors.New(`scopes: name at least one, such as "@acme"; npm asks the registry for these alone`))
	case c.Kind != keyproxy.KindNPM && len(d.Scopes) > 0:
		errs = append(errs, errors.New("scopes apply to kind npm only"))
	}
	for i, s := range d.Scopes {
		switch {
		case !npmScope.MatchString(s):
			errs = append(errs, fmt.Errorf("scopes: %q is not a scope, such as @acme", s))
		case slices.Contains(d.Scopes[:i], s):
			errs = append(errs, fmt.Errorf("scopes: %s is listed twice", s))
		}
	}
	return errs
}

// declared is the forwarder's side of the table without its host, with the defaults of its kind.
func (d credentialDoc) declared(name string) keyproxy.Credential {
	c := keyproxy.Credential{Name: name, Paths: d.Paths, Headers: d.Headers, Kind: orElse(d.Kind, "")}
	header, scheme := "Authorization", ""
	if _, fixed := defaultUser[c.Kind]; fixed {
		header = ""
	}
	c.User, c.Header = orElse(d.User, defaultUser[c.Kind]), orElse(d.Header, header)
	if strings.EqualFold(c.Header, "Authorization") {
		scheme = "Bearer "
	}
	c.Scheme = orElse(d.Scheme, scheme)
	return c
}

// defaultUser is the user name of each kind that authenticates by itself, without a header key. npm's "" is a bearer
// token.
var defaultUser = map[string]string{keyproxy.KindGit: keyproxy.GitUser, keyproxy.KindNPM: "", keyproxy.KindPyPI: keyproxy.PyPIUser}

// orElse is *v, or def when the key is unset.
func orElse(v *string, def string) string {
	if v == nil {
		return def
	}
	return *v
}

// checkSessionVars refuses session variables on a git credential, a missing url_env on any other but npm's, whose scopes
// point its client at the forwarder, one listed twice, and
// each that checkSessionVar refuses.
func checkSessionVars(c driver.Credential) []error {
	var errs []error
	git := c.Kind == keyproxy.KindGit
	switch {
	case git && len(c.URLEnv)+len(c.TokenEnv) > 0:
		errs = append(errs, errors.New("url_env and token_env do not apply to kind git; the session's git settings point at the forwarder"))
	case !git && c.Kind != keyproxy.KindNPM && len(c.URLEnv) == 0:
		errs = append(errs, errors.New("url_env: name at least one session variable for the base URL"))
	}
	seen := map[string]bool{}
	for _, n := range slices.Concat(c.URLEnv, c.TokenEnv) {
		errs = append(errs, checkSessionVar(n))
		if seen[n] {
			errs = append(errs, fmt.Errorf("%s is listed twice", n))
		}
		seen[n] = true
	}
	return errs
}

// providerKey reports whether name is one of a tool's env-file keys.
func providerKey(name string) bool {
	return slices.ContainsFunc(tool.ToolTable(), func(s tool.ToolSpec) bool { return slices.Contains(s.Keys, name) })
}

// checkSessionVar refuses a credential's session variable that is not a variable name or that emu or a key
// forwarding sets.
func checkSessionVar(n string) error {
	switch {
	case !envName.MatchString(n):
		return fmt.Errorf("%q is not a variable name", n)
	case driver.ReservedEnv(n) || driver.RegistryVar(n):
		return fmt.Errorf("%s is set by emu itself", n)
	case providerKey(n) || tool.ForwarderVar(n):
		return fmt.Errorf("%s belongs to a provider key's forwarding", n)
	}
	return nil
}

// resolveCredentialRepo checks the repo-only credentials and credential_paths shapes; the names are checked against
// the [credential] tables by checkCredentialNames once every table is read.
func resolveCredentialRepo(s policySettings, r *settings, check func(key string, err error)) {
	if s.Credentials != nil {
		r.creds = slices.Clone(*s.Credentials)
		if r.creds == nil {
			r.creds = []string{}
		}
	}
	r.credPaths = s.CredentialPaths
	for n, ps := range s.CredentialPaths {
		if len(ps) == 0 {
			check("credential_paths."+n, errors.New("list at least one path; leave the credential out of credentials to drop it"))
		}
		for _, p := range ps {
			check("credential_paths."+n, keyproxy.CheckCredentialPath(p))
		}
	}
}

// checkCredentialNames refuses the credentials of the [repo] table at path naming no [credential] table or one twice,
// and credential_paths for a credential a set credentials key leaves out or wider than the table's paths. Without the
// credentials key the credential_paths have no effect: an error there would stop every repo's runs (D-116).
func (p *Policy) checkCredentialNames(name, path string) []error {
	var errs []error
	r := p.repos[path]
	at := func(key string) string { return fmt.Sprintf("%s: [repo.%q]: %s", name, path, key) }
	seen := map[string]bool{}
	for _, n := range r.creds {
		if _, ok := p.credentials[n]; !ok {
			errs = append(errs, fmt.Errorf("%s: %q names no [credential.%s] table", at("credentials"), n, n))
		}
		if seen[n] {
			errs = append(errs, fmt.Errorf("%s: %q is listed twice", at("credentials"), n))
		}
		seen[n] = true
	}
	for _, n := range slices.Sorted(maps.Keys(r.credPaths)) {
		c, ok := p.credentials[n]
		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("%s: no [credential.%s] table", at("credential_paths."+n), n))
			continue
		case r.creds != nil && !seen[n]:
			errs = append(errs, fmt.Errorf("%s: the repo's credentials leave %q out", at("credential_paths."+n), n))
			continue
		}
		for _, q := range r.credPaths[n] {
			if !narrows(q, c.Paths) {
				errs = append(errs, fmt.Errorf("%s: %q is not within the table's paths (%s)", at("credential_paths."+n), q,
					strings.Join(c.Paths, " ")))
			}
		}
	}
	return errs
}

// narrows reports whether path q admits only paths that one of ps admits: q is one of them, or lies under one that
// is a prefix.
func narrows(q string, ps []string) bool {
	return slices.ContainsFunc(ps, func(p string) bool { return q == p || strings.HasSuffix(p, "/") && strings.HasPrefix(q, p) })
}

// Credentials are the host credentials root's sessions get, by name: the [credential] tables the repo's credentials
// key lists, with the repo's credential_paths in place of a table's paths; none without the key. root is the repo's
// resolved root. Values are not read here (driver.HoldCredentials).
func (p *Policy) Credentials(root string) []driver.Credential {
	t := p.table(root)
	out := make([]driver.Credential, 0, len(t.creds))
	for _, n := range slices.Sorted(slices.Values(t.creds)) {
		c := p.credentials[n]
		c.Paths = slices.Clone(c.Paths)
		if ps := t.credPaths[n]; len(ps) > 0 {
			c.Paths = slices.Clone(ps)
		}
		out = append(out, c)
	}
	return out
}

// credentialEffective lists root's credentials as `emu policy show` prints them, one line each: name, host, paths and
// the env-file source. A repo without the credentials key gets the line to add when the file declares any credential.
func (p *Policy) credentialEffective(root string) []Effective {
	if len(p.credentials) == 0 {
		return nil
	}
	t, table, ok := p.repoTable(root)
	if !ok {
		table = root
	}
	switch {
	case t.creds == nil:
		names := slices.Sorted(maps.Keys(p.credentials))
		return []Effective{{"credentials", fmt.Sprintf("(none; to use them, add credentials = %s to [repo.%q])",
			PathList("", names, "").Value, table), FromDefault}}
	case len(t.creds) == 0:
		return []Effective{{"credentials", "(none)", FromRepo}}
	}
	var out []Effective
	for _, c := range p.Credentials(root) {
		what := "--net dev only"
		switch c.Kind {
		case keyproxy.KindGit:
			what = "git fetch; " + what
		case keyproxy.KindNPM:
			what = "npm install of " + strings.Join(c.Scopes, " ") + "; " + what
		case keyproxy.KindPyPI:
			what = "Python install; " + what
		}
		out = append(out, Effective{"credential", fmt.Sprintf("%s %s %s (from %s; %s)", c.Name, c.Host,
			strings.Join(c.Paths, " "), c.Source, what), FromRepo})
	}
	return out
}

// CredentialHosts are the hosts of every [credential] table, sorted: added to the keys listener's allowlist, which
// only the key forwarders reach.
func (p *Policy) CredentialHosts() []proxy.Host {
	var hs []proxy.Host
	for _, c := range p.credentials {
		if !slices.Contains(hs, proxy.Host(c.Host)) {
			hs = append(hs, proxy.Host(c.Host))
		}
	}
	slices.Sort(hs)
	return hs
}
