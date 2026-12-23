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
url_env = ["DOCS_URL"]

[repo."/narrow"]
credentials = ["github"]

[repo."/narrow".credential_paths]
github = ["/repos/jpease/emu/"]

[repo."/none"]
credentials = []
`

func TestCredentialKeys(t *testing.T) {
	p, err := ParsePolicy("p.toml", credentialPolicy)
	if err != nil {
		t.Fatal(err)
	}
	all := p.Credentials("/other")
	if len(all) != 2 || all[0].Name != "docs" || all[1].Name != "github" {
		t.Fatalf("Credentials(/other) = %+v", all)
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
	if got := p.Credentials("/other")[1].Paths; !slices.Equal(got, []string{"/repos/jpease/", "/search/"}) {
		t.Errorf("narrowing leaked into the global table: %q", got)
	}
	if got := p.Credentials("/none"); len(got) != 0 {
		t.Errorf("Credentials(/none) = %+v", got)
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
		"url_env = [\"GITHUB_API_URL\"]\ntoken_env = [\"GITHUB_TOKEN\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	if cs := p.Credentials("/other"); len(cs) != 1 || cs[0].Source != "GITHUB_TOKEN" || !slices.Equal(cs[0].TokenEnv, []string{"GITHUB_TOKEN"}) {
		t.Errorf("source reused as token_env = %+v", cs)
	}
}

func TestCredentialRefusals(t *testing.T) {
	const table = "[credential.github]\nhost = \"api.github.com\"\nsource = \"GH_READ\"\nurl_env = [\"GITHUB_API_URL\"]\npaths = [\"/repos/jpease/\"]\n"
	cases := map[string]struct{ text, want string }{
		"global narrowing":  {table + "credentials = []\n", "credentials"},
		"repo table":        {`[repo."/a".credential.x]` + "\nhost = \"a.example.com\"\n", "unknown key"},
		"no host":           {"[credential.x]\nsource = \"S\"\nurl_env = [\"U\"]\n", "host: required"},
		"wildcard host":     {"[credential.x]\nhost = \".example.com\"\nsource = \"S\"\nurl_env = [\"U\"]\n", "host:"},
		"provider host":     {"[credential.x]\nhost = \"api.openai.com\"\nsource = \"S\"\nurl_env = [\"U\"]\n", "API host"},
		"provider key":      {"[credential.x]\nhost = \"a.example.com\"\nsource = \"ANTHROPIC_API_KEY\"\nurl_env = [\"U\"]\n", "provider key"},
		"no url_env":        {"[credential.x]\nhost = \"a.example.com\"\nsource = \"S\"\n", "url_env"},
		"reserved url_env":  {"[credential.x]\nhost = \"a.example.com\"\nsource = \"S\"\nurl_env = [\"HTTPS_PROXY\"]\n", "set by emu"},
		"forwarder var":     {"[credential.x]\nhost = \"a.example.com\"\nsource = \"S\"\nurl_env = [\"ANTHROPIC_BASE_URL\"]\n", "provider key's forwarding"},
		"shared var":        {table + "[credential.y]\nhost = \"b.example.com\"\nsource = \"T\"\nurl_env = [\"GITHUB_API_URL\"]\n", "also named"},
		"unknown name":      {table + `[repo."/a"]` + "\ncredentials = [\"gitlab\"]\n", "names no [credential.gitlab]"},
		"listed twice":      {table + `[repo."/a"]` + "\ncredentials = [\"github\", \"github\"]\n", "listed twice"},
		"wider paths":       {table + `[repo."/a".credential_paths]` + "\ngithub = [\"/repos/\"]\n", "not within"},
		"paths of left out": {table + `[repo."/a"]` + "\ncredentials = []\n[repo.\"/a\".credential_paths]\ngithub = [\"/repos/jpease/emu/\"]\n", "leave"},
		"bad repo path":     {table + `[repo."/a".credential_paths]` + "\ngithub = [\"/repos/jpease/../x/\"]\n", ". or .."},
		"source taken":      {table + "[credential.y]\nhost = \"b.example.com\"\nsource = \"GITHUB_API_URL\"\nurl_env = [\"U\"]\n", "also named"},
		"refused header":    {"[credential.x]\nhost = \"a.example.com\"\nsource = \"S\"\nurl_env = [\"U\"]\nheaders = [\"Cookie\"]\n", "Cookie"},
	}
	for name, tc := range cases {
		_, err := ParsePolicy("p.toml", tc.text)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to mention %q", name, err, tc.want)
		}
	}
}
