package driver

import (
	"slices"
	"testing"

	"github.com/jpease/emu/internal/keyproxy"
)

// What a session gets for its registry credentials: the index at the forwarder for each npm scope and in the named
// variables, npm's lockfile setting, and pip's trust in the forwarder beside the registry proxy.
func TestRegistryCredentialEnv(t *testing.T) {
	npm := Credential{Credential: keyproxy.Credential{Name: "acme", Kind: keyproxy.KindNPM}, Index: "/npm/", Scopes: []string{"@acme", "@lab"},
		URLEnv: []string{"ACME_URL"}, TokenEnv: []string{"NPM_TOKEN"}}
	pypi := Credential{Credential: keyproxy.Credential{Name: "wheels", Kind: keyproxy.KindPyPI}, Index: "/simple/", URLEnv: []string{"UV_INDEX"}}
	for _, tc := range []struct {
		cs   []Credential
		want []string
	}{
		{[]Credential{npm}, []string{"ACME_URL=http://f:8080/cred/acme/npm/", "npm_config_@acme:registry=http://f:8080/cred/acme/npm/",
			"npm_config_@lab:registry=http://f:8080/cred/acme/npm/", "NPM_TOKEN=emu-proxy-held", "npm_config_omit_lockfile_registry_resolved=true"}},
		{[]Credential{pypi}, []string{"UV_INDEX=http://f:8080/cred/wheels/simple/", "PIP_TRUSTED_HOST=emu-goproxy:3150 f:8080"}},
	} {
		if got := CredentialEnv(tc.cs, "http://f:8080", "http://emu-goproxy:3150"); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.cs[0].Name, got, tc.want)
		}
	}
}
