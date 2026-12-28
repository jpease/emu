package driver

import (
	"context"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// Credential is one host credential a repo's policy gives its dev sessions: what the key forwarder holds
// (Value empty until HoldCredentials reads Source from the env file), and the session variables that receive its base
// URL and the placeholder, none for a git credential (gitCredentialConfig).
type Credential struct {
	keyproxy.Credential
	Source   string   // the env-file variable that holds the value
	URLEnv   []string // the session variables set to the credential's base URL at the forwarder
	TokenEnv []string // the session variables set to the placeholder
	Index    string   // a registry credential: the path of its index on the host, ending in /; "" for another kind
	Scopes   []string // an npm credential: the scopes the session installs from it, such as @acme
}

// baseURL is what a session's clients reach c by at the forwarder's url: a registry's index, else the host's root.
func (c Credential) baseURL(url string) string { return url + c.Path() + c.Index }

// ScopeVar is the variable that sends npm and pnpm to a registry for scope, whatever the repo's .npmrc says. It is no
// shell identifier: bash passes it on to what it starts, and a plain sh drops it.
func ScopeVar(scope string) string { return "npm_config_" + scope + ":registry" }

// SessionCredentials are the credentials o's session gets: the policy's, on --net dev only. An llm session stays
// provider-only.
func SessionCredentials(o *RunOptions) []Credential {
	if o.Net != proxy.NetDev {
		return nil
	}
	return o.Credentials
}

// HoldCredentials reads each credential's value from c's env file (literal, command-sourced or encrypted, as provider
// keys are) and returns the credentials with their values. One whose source the env file does not set is left out
// with a note; a value the forwarder cannot carry in a header refuses the session. ctx is the trace parent of its
// key commands.
func HoldCredentials(ctx context.Context, c *config.Config, cs []Credential) ([]Credential, error) {
	if len(cs) == 0 {
		return nil, nil
	}
	names := make([]string, len(cs))
	for i, cr := range cs {
		names[i] = cr.Source
	}
	values, err := tool.SecretEnv(ctx, c, names)
	if err != nil {
		return nil, err
	}
	var out []Credential
	for _, cr := range cs {
		v, ok := values[cr.Source]
		if !ok {
			sys.Note("credential %s is not held: the env file sets no %s", cr.Name, cr.Source)
			continue
		}
		if err := keyproxy.CheckKey(v); err != nil {
			return nil, sys.Errorf("credential %s (%s): %v", cr.Name, cr.Source, err) // CheckKey's errors never contain the value
		}
		cr.Value = v
		out = append(out, cr)
	}
	return out, nil
}

// CredentialEnv is what a session receives for cs at the forwarder's url: each URLEnv set to the credential's base
// URL, each TokenEnv to the placeholder, and each npm scope sent to its registry. With an npm credential npm leaves
// the addresses of registry packages out of package-lock.json, which would name the forwarder. With a pypi one pip
// trusts the forwarder's plain HTTP beside the registry proxy's, at registryURL.
func CredentialEnv(cs []Credential, url, registryURL string) []string {
	var env []string
	npm, pypi := false, false
	for _, c := range cs {
		npm, pypi = npm || c.Kind == keyproxy.KindNPM, pypi || c.Kind == keyproxy.KindPyPI
		for _, n := range c.URLEnv {
			env = append(env, n+"="+c.baseURL(url))
		}
		for _, s := range c.Scopes {
			env = append(env, ScopeVar(s)+"="+c.baseURL(url))
		}
		for _, n := range c.TokenEnv {
			env = append(env, n+"="+tool.PlaceholderKey)
		}
	}
	if npm {
		env = append(env, "npm_config_omit_lockfile_registry_resolved=true")
	}
	if pypi {
		env = append(env, "PIP_TRUSTED_HOST="+strings.TrimPrefix(registryURL, "http://")+" "+strings.TrimPrefix(url, "http://"))
	}
	return env
}

// gitCredentialConfig is the git configuration that sends a session's git to the git credentials among cs at the
// forwarder's url (GitConfigEnv).
func gitCredentialConfig(cs []Credential, url string) [][2]string {
	var kv [][2]string
	for _, c := range cs {
		kv = append(kv, c.GitConfig(url)...)
	}
	return kv
}

// CredentialArgs are the forwarder's --credential flags for cs, in the order their values go on its stdin.
func CredentialArgs(cs []Credential) []string {
	var a []string
	for _, c := range cs {
		a = append(a, "--credential", c.Spec())
	}
	return a
}

// CredentialStdin is what the forwarder reads cs's values from, after the provider keys: one line each, in cs's order.
func CredentialStdin(cs []Credential) string {
	var b strings.Builder
	for _, c := range cs {
		b.WriteString(c.Value + "\n")
	}
	return b.String()
}

// CredentialNames names cs without their values, for a banner.
func CredentialNames(cs []Credential) string {
	n := make([]string, len(cs))
	for i, c := range cs {
		n[i] = c.Name + " (" + c.Host + ")"
	}
	return strings.Join(n, ", ")
}
