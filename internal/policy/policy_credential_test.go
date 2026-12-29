package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
)

const credentialPolicy = `
[credential.github]
host = "api.github.com"
source = "EMU_GITHUB_READ_TOKEN"
paths = ["/repos/jpease/", "/search/"]
headers = ["X-GitHub-Api-Version"]
url_env = ["GITHUB_API_URL"]
token_env = ["GH_TOKEN", "GITHUB_TOKEN"]

[credential.docs]
host = "docs.example.com"
source = "DOCS_READ"
header = "X-Docs-Key"
paths = ["/"]
url_env = ["DOCS_URL"]

[repo."/both"]
credentials = ["github", "docs"]

[repo."/narrow"]
credentials = ["github"]

[repo."/narrow".credential_paths]
github = ["/repos/jpease/emu/"]

[repo."/none"]
credentials = []

[repo."/unset".credential_paths]
github = ["/repos/jpease/emu/"]
`

func TestCredentialKeys(t *testing.T) {
	p, err := ParsePolicy("p.toml", credentialPolicy)
	if err != nil {
		t.Fatal(err)
	}
	all := p.Credentials("/both")
	if len(all) != 2 || all[0].Name != "docs" || all[1].Name != "github" {
		t.Fatalf("Credentials(/both) = %+v", all)
	}
	docs, gh := all[0], all[1]
	if docs.Header != "X-Docs-Key" || docs.Scheme != "" || !slices.Equal(docs.Paths, []string{"/"}) || docs.Source != "DOCS_READ" {
		t.Errorf("docs defaults = %+v", docs)
	}
	if gh.Header != "Authorization" || gh.Scheme != "Bearer " || !slices.Equal(gh.TokenEnv, []string{"GH_TOKEN", "GITHUB_TOKEN"}) {
		t.Errorf("github = %+v", gh)
	}
	n := p.Credentials("/narrow")
	if len(n) != 1 || n[0].Name != "github" || !slices.Equal(n[0].Paths, []string{"/repos/jpease/emu/"}) {
		t.Errorf("Credentials(/narrow) = %+v", n)
	}
	if got := p.Credentials("/both")[1].Paths; !slices.Equal(got, []string{"/repos/jpease/", "/search/"}) {
		t.Errorf("narrowing leaked into the global table: %q", got)
	}
	for _, root := range []string{"/none", "/unset", "/other"} {
		if got := p.Credentials(root); len(got) != 0 {
			t.Errorf("Credentials(%s) = %+v", root, got)
		}
	}
	if got := p.CredentialHosts(); !slices.Equal(got, []proxy.Host{"api.github.com", "docs.example.com"}) {
		t.Errorf("CredentialHosts = %q", got)
	}
	var o driver.RunOptions
	var shown []string
	for _, e := range p.Apply(&o, "/narrow", driver.Defaults{}) {
		if e.Key == "credential" {
			shown = append(shown, e.Value+" # "+string(e.Source))
		}
	}
	if len(o.Credentials) != 1 || len(shown) != 1 || !strings.Contains(shown[0], "github api.github.com /repos/jpease/emu/") ||
		!strings.HasSuffix(shown[0], string(FromRepo)) {
		t.Errorf("Apply: credentials %+v, shown %q", o.Credentials, shown)
	}

	// A table's source may be one of its own session variables.
	p, err = ParsePolicy("p.toml", "[credential.gh]\nhost = \"api.github.com\"\nsource = \"GITHUB_TOKEN\"\n"+
		"paths = [\"/\"]\nurl_env = [\"GITHUB_API_URL\"]\ntoken_env = [\"GITHUB_TOKEN\"]\n[repo.\"/r\"]\ncredentials = [\"gh\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	if cs := p.Credentials("/r"); len(cs) != 1 || cs[0].Source != "GITHUB_TOKEN" || !slices.Equal(cs[0].TokenEnv, []string{"GITHUB_TOKEN"}) {
		t.Errorf("source reused as token_env = %+v", cs)
	}
}

const gitCredentialTable = "[credential.private]\nkind = \"git\"\nhost = \"github.com\"\nsource = \"EMU_GIT_TOKEN\"\npaths = [\"/jpease/\"]\n"

// A git credential needs no session variable, sends a default user name, and a repo gets it only by listing it.
func TestGitCredentialTable(t *testing.T) {
	p, err := ParsePolicy("p.toml", gitCredentialTable+"[repo.\"/a\"]\ncredentials = [\"private\"]\n[repo.\"/a\".credential_paths]\n"+
		"private = [\"/jpease/lib\"]\n[repo.\"/b\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	cs := p.Credentials("/a")
	if len(cs) != 1 || cs[0].Kind != "git" || cs[0].User != "x-access-token" || cs[0].Header != "" || cs[0].Scheme != "" ||
		!slices.Equal(cs[0].Paths, []string{"/jpease/lib"}) {
		t.Fatalf("Credentials(/a) = %+v", cs)
	}
	if got := p.Credentials("/b"); len(got) != 0 {
		t.Errorf("Credentials(/b) = %+v", got)
	}
	want := Effective{"credential", "private github.com /jpease/lib (from EMU_GIT_TOKEN; git fetch; --net dev only)", FromRepo}
	if got := p.Apply(&driver.RunOptions{}, "/a", driver.Defaults{}); !slices.Contains(got, want) {
		t.Errorf("policy show lacks %q: %q", want, got)
	}
}

// The registry kinds: npm takes its scopes and a bearer token, pypi a user name and an index path, each with a default.
func TestRegistryCredentialTables(t *testing.T) {
	p, err := ParsePolicy("p.toml", `
[credential.acme]
kind = "npm"
host = "npm.example.com"
source = "EMU_NPM_TOKEN"
paths = ["/@acme/"]
scopes = ["@acme", "@acme-labs"]
[credential.lab]
kind = "npm"
host = "gitlab.example.com"
source = "EMU_LAB_TOKEN"
paths = ["/api/v4/projects/42/packages/npm/"]
index = "/api/v4/projects/42/packages/npm/"
scopes = ["@lab"]
user = "ci"
url_env = ["LAB_NPM_URL"]
token_env = ["NPM_TOKEN"]
[credential.wheels]
kind = "pypi"
host = "py.example.com"
source = "EMU_PYPI_TOKEN"
paths = ["/simple/", "/files/"]
url_env = ["UV_INDEX"]
[repo."/r"]
credentials = ["acme", "lab", "wheels"]
`)
	if err != nil {
		t.Fatal(err)
	}
	cs := p.Credentials("/r")
	if len(cs) != 3 {
		t.Fatalf("credentials %+v", cs)
	}
	acme, lab, wheels := cs[0], cs[1], cs[2]
	if acme.Kind != "npm" || acme.User != "" || acme.Header != "" || acme.Index != "/" || !slices.Equal(acme.Scopes, []string{"@acme", "@acme-labs"}) {
		t.Errorf("acme = %+v", acme)
	}
	if lab.User != "ci" || lab.Index != "/api/v4/projects/42/packages/npm/" {
		t.Errorf("lab = %+v", lab)
	}
	if wheels.User != "__token__" || wheels.Index != "/simple/" || wheels.Header != "" {
		t.Errorf("wheels = %+v", wheels)
	}
	es := p.Apply(&driver.RunOptions{}, "/r", driver.Defaults{})
	for _, want := range []string{"acme npm.example.com /@acme/ (from EMU_NPM_TOKEN; npm install of @acme @acme-labs; --net dev only)",
		"wheels py.example.com /simple/ /files/ (from EMU_PYPI_TOKEN; Python install; --net dev only)"} {
		if !slices.Contains(es, Effective{"credential", want, FromRepo}) {
			t.Errorf("policy show lacks %q: %q", want, es)
		}
	}
}

// emu policy show names the line a repo without the credentials key needs.
func TestCredentialSettingNamesTheLineToAdd(t *testing.T) {
	p, err := ParsePolicy("p.toml", credentialPolicy)
	if err != nil {
		t.Fatal(err)
	}
	show := func(p *Policy, root string) string {
		var lines []string
		for _, e := range p.Apply(&driver.RunOptions{}, root, driver.Defaults{}) {
			if strings.HasPrefix(e.Key, "credential") {
				lines = append(lines, e.Key+" "+e.Value+" # "+string(e.Source))
			}
		}
		return strings.Join(lines, "\n")
	}
	for root, want := range map[string]string{
		"/none":  "credentials (none) # policy [repo]",
		"/unset": `credentials (none; to use them, add credentials = ["docs", "github"] to [repo."/unset"]) # default`,
		"/other": `credentials (none; to use them, add credentials = ["docs", "github"] to [repo."/other"]) # default`,
	} {
		if got := show(p, root); got != want {
			t.Errorf("%s: %q, want %q", root, got, want)
		}
	}
	if got := show(&Policy{}, "/other"); got != "" {
		t.Errorf("no [credential] table: %q", got)
	}
}

func TestCredentialRefusals(t *testing.T) {
	const x, y = "[credential.x]\npaths = [\"/\"]\n", "[credential.y]\npaths = [\"/\"]\n"
	const table = "[credential.github]\nhost = \"api.github.com\"\nsource = \"GH_READ\"\nurl_env = [\"GITHUB_API_URL\"]\npaths = [\"/repos/jpease/\"]\n"
	const npm = "[credential.x]\nkind = \"npm\"\nhost = \"a.example.com\"\nsource = \"S\"\npaths = [\"/\"]\n"
	const pypi = "[credential.x]\nkind = \"pypi\"\nhost = \"a.example.com\"\nsource = \"S\"\npaths = [\"/\"]\n"
	cases := map[string]struct{ text, want string }{
		"global narrowing":  {table + "credentials = []\n", "credentials"},
		"repo table":        {`[repo."/a".credential.x]` + "\nhost = \"a.example.com\"\n", "unknown key"},
		"no paths":          {"[credential.x]\nhost = \"a.example.com\"\nsource = \"S\"\nurl_env = [\"U\"]\n", "[credential.x]: paths: required"},
		"empty paths":       {"[credential.x]\nhost = \"a.example.com\"\nsource = \"S\"\nurl_env = [\"U\"]\npaths = []\n", "[credential.x]: paths: required"},
		"no host":           {x + "source = \"S\"\nurl_env = [\"U\"]\n", "host: required"},
		"wildcard host":     {x + "host = \".example.com\"\nsource = \"S\"\nurl_env = [\"U\"]\n", "host:"},
		"provider host":     {x + "host = \"api.openai.com\"\nsource = \"S\"\nurl_env = [\"U\"]\n", "API host"},
		"provider key":      {x + "host = \"a.example.com\"\nsource = \"ANTHROPIC_API_KEY\"\nurl_env = [\"U\"]\n", "provider key"},
		"no url_env":        {x + "host = \"a.example.com\"\nsource = \"S\"\n", "url_env"},
		"reserved url_env":  {x + "host = \"a.example.com\"\nsource = \"S\"\nurl_env = [\"HTTPS_PROXY\"]\n", "set by emu"},
		"forwarder var":     {x + "host = \"a.example.com\"\nsource = \"S\"\nurl_env = [\"ANTHROPIC_BASE_URL\"]\n", "provider key's forwarding"},
		"shared var":        {table + y + "host = \"b.example.com\"\nsource = \"T\"\nurl_env = [\"GITHUB_API_URL\"]\n", "also named"},
		"unknown name":      {table + `[repo."/a"]` + "\ncredentials = [\"gitlab\"]\n", "names no [credential.gitlab]"},
		"listed twice":      {table + `[repo."/a"]` + "\ncredentials = [\"github\", \"github\"]\n", "listed twice"},
		"wider paths":       {table + `[repo."/a".credential_paths]` + "\ngithub = [\"/repos/\"]\n", "not within"},
		"paths of left out": {table + `[repo."/a"]` + "\ncredentials = []\n[repo.\"/a\".credential_paths]\ngithub = [\"/repos/jpease/emu/\"]\n", "leave"},
		"bad repo path":     {table + `[repo."/a".credential_paths]` + "\ngithub = [\"/repos/jpease/../x/\"]\n", ". or .."},
		"source taken":      {table + y + "host = \"b.example.com\"\nsource = \"GITHUB_API_URL\"\nurl_env = [\"U\"]\n", "also named"},
		"other kind":        {x + "kind = \"cargo\"\nhost = \"a.example.com\"\nsource = \"S\"\nurl_env = [\"U\"]\n", "is not git"},
		"user without kind": {x + "user = \"u\"\nhost = \"a.example.com\"\nsource = \"S\"\nurl_env = [\"U\"]\n", "kinds git, npm and pypi only"},
		"npm header":        {npm + "scopes = [\"@a\"]\nheader = \"X-K\"\n", "do not apply to kind npm"},
		"npm no scope":      {npm, "scopes: name at least one"},
		"npm bad scope":     {npm + "scopes = [\"acme\"]\n", `scopes: "acme"`},
		"npm scope twice":   {npm + "scopes = [\"@a\", \"@a\"]\n", "listed twice"},
		"npm shared scope":  {npm + "scopes = [\"@a\"]\n" + strings.ReplaceAll(strings.Replace(npm, "credential.x", "credential.y", 1), "\"S\"", "\"T\"") + "scopes = [\"@a\"]\n", "@a is also named by [credential.x]"},
		"npm bad index":     {npm + "scopes = [\"@a\"]\nindex = \"/npm\"\n", "index: "},
		"pypi scopes":       {pypi + "url_env = [\"U\"]\nscopes = [\"@a\"]\n", "scopes apply to kind npm only"},
		"pypi no url_env":   {pypi, "url_env"},
		"index alone":       {table + "index = \"/\"\n", "index applies to the kinds npm and pypi only"},
		"git without paths": {strings.Replace(gitCredentialTable, "paths = [\"/jpease/\"]\n", "", 1), "paths: required"},
		"git url_env":       {gitCredentialTable + "url_env = [\"U\"]\n", "do not apply to kind git"},
		"git header":        {gitCredentialTable + "header = \"X-K\"\n", "do not apply to kind git"},
		"git user":          {gitCredentialTable + "user = \"a:b\"\n", "user"},
		"git config var":    {x + "host = \"a.example.com\"\nsource = \"S\"\nurl_env = [\"GIT_CONFIG_KEY_9\"]\n", "set by emu"},
		"refused header":    {x + "host = \"a.example.com\"\nsource = \"S\"\nurl_env = [\"U\"]\nheaders = [\"Cookie\"]\n", "Cookie"},
	}
	for name, tc := range cases {
		_, err := ParsePolicy("p.toml", tc.text)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to mention %q", name, err, tc.want)
		}
	}
}
