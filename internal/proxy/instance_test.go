package proxy

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
)

// The default instance's shared objects keep their names; a named instance's carry its name.
func TestInstanceNames(t *testing.T) {
	t.Setenv("EMU_INSTANCE", "")
	if got := []string{ProxyContainer(), GoProxyContainer(), EgressNetwork(), LogVolume()}; !slices.Equal(got, []string{"emu-proxy", "emu-goproxy", "emu-egress", "emu-proxy-log"}) {
		t.Errorf("default instance: %q", got)
	}
	t.Setenv("EMU_INSTANCE", "it")
	if got := []string{ProxyContainer(), GoProxyContainer(), EgressNetwork(), LogVolume()}; !slices.Equal(got, []string{"emu-it-proxy", "emu-it-goproxy", "emu-it-egress", "emu-it-proxy-log"}) {
		t.Errorf("named instance: %q", got)
	}
}

// A named instance's containers join a session network also under the names sessions and the image know them by; the
// default instance's join as before.
func TestConnectArgs(t *testing.T) {
	t.Setenv("EMU_INSTANCE", "")
	if got, want := ConnectArgs("n", ProxyContainer(), "emu-proxy-keys"), []string{"network", "connect", "--alias", "emu-proxy-keys", "n", "emu-proxy"}; !slices.Equal(got, want) {
		t.Errorf("default proxy: %q, want %q", got, want)
	}
	if got, want := ConnectArgs("n", GoProxyContainer(), ""), []string{"network", "connect", "n", "emu-goproxy"}; !slices.Equal(got, want) {
		t.Errorf("default Go module proxy: %q, want %q", got, want)
	}
	t.Setenv("EMU_INSTANCE", "it")
	if got, want := ConnectArgs("n", ProxyContainer(), "emu-proxy-keys"), []string{"network", "connect", "--alias", "emu-proxy-keys", "--alias", ProxyHost, "n", "emu-it-proxy"}; !slices.Equal(got, want) {
		t.Errorf("named proxy: %q, want %q", got, want)
	}
	if got, want := ConnectArgs("n", GoProxyContainer(), ""), []string{"network", "connect", "--alias", GoProxyHost, "n", "emu-it-goproxy"}; !slices.Equal(got, want) {
		t.Errorf("named Go module proxy: %q, want %q", got, want)
	}
}

// The environment's compose project name never wins: compose reads it before compose.yaml's name.
func TestSetInstanceEnvProject(t *testing.T) {
	for _, tc := range []struct{ instance, want string }{{"", "emu"}, {"it", "emu-it"}} {
		t.Setenv("EMU_INSTANCE", tc.instance)
		t.Setenv(objectPrefixEnv, "")
		t.Setenv(composeProjectEnv, "myapp")
		if err := setInstanceEnv(); err != nil {
			t.Fatal(err)
		}
		if got := os.Getenv(composeProjectEnv); got != tc.want {
			t.Errorf("instance %q: compose project %q, want %q", tc.instance, got, tc.want)
		}
	}
}

// The integration tests' instances run beside each other and beside an installed emu: no two publish the same host port
// or hand out the same subnet.
func TestIntegrationInstancesAreApart(t *testing.T) {
	type place struct {
		name  string
		ports [2]int
		pools Pools
	}
	var places []place
	for name, s := range testinstance.Instances {
		env := maps.Clone(s)
		env["EMU_INSTANCE"] = name
		if err := CheckInstance(envOf(env)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		base, err := parsePortBase(s[portBaseEnv])
		if err != nil {
			t.Fatal(err)
		}
		pools, err := ParsePools(s[PoolLLMEnv], s[PoolDevEnv], s[PoolMCPEnv])
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range places {
			if base <= o.ports[1] && o.ports[0] <= base+portSpan {
				t.Errorf("%s and %s publish the same ports", name, o.name)
			}
			for _, p := range []Pool{pools.LLM, pools.Dev, pools.MCP} {
				for _, q := range []Pool{o.pools.LLM, o.pools.Dev, o.pools.MCP} {
					if p.prefix.Overlaps(q.prefix) {
						t.Errorf("%s's pool %s overlaps %s's %s", name, p, o.name, q)
					}
				}
			}
		}
		places = append(places, place{name, [2]int{base, base + portSpan}, pools})
	}
	if len(places) != 2 {
		t.Errorf("%d instances, want the 2 of the Linux recipe", len(places))
	}
}

func envOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

// A named instance must publish its own ports and use its own pools; the refusal names each setting at fault.
func TestCheckInstance(t *testing.T) {
	own := map[string]string{"EMU_INSTANCE": "it"}
	for k, v := range testinstance.Settings {
		own[k] = v
	}
	if err := CheckInstance(envOf(own)); err != nil {
		t.Errorf("the integration tests' settings: %v", err)
	}
	if err := CheckInstance(envOf(map[string]string{portBaseEnv: "3128"})); err != nil {
		t.Errorf("the default instance needs no settings: %v", err)
	}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range own {
			m[a] = b
		}
		m[k] = v
		return m
	}
	for _, tc := range []struct {
		name string
		env  map[string]string
		bad  []string // settings the refusal must name
	}{
		{"nothing set", map[string]string{"EMU_INSTANCE": "it"}, []string{portBaseEnv, PoolLLMEnv, PoolDevEnv, PoolMCPEnv}},
		{"default ports", with(portBaseEnv, "3128"), []string{portBaseEnv}},
		{"ports overlapping the default's", with(portBaseEnv, "3140"), []string{portBaseEnv}},
		{"ports reaching the default's first", with(portBaseEnv, strconv.Itoa(DefaultPortBase-portSpan)), []string{portBaseEnv}},
		{"ports from the default's last", with(portBaseEnv, strconv.Itoa(DefaultPortBase+portSpan)), []string{portBaseEnv}},
		{"a bad port base", with(portBaseEnv, "80"), []string{portBaseEnv}},
		{"a pool inside a default one", with(PoolDevEnv, "172.30.128.0/20"), []string{PoolDevEnv}},
		{"a pool spanning the defaults", with(PoolMCPEnv, "172.30.0.0/16"), []string{PoolMCPEnv}},
		{"a pool missing", with(PoolLLMEnv, ""), []string{PoolLLMEnv}},
	} {
		err := CheckInstance(envOf(tc.env))
		var r sys.Refusal
		if !errors.As(err, &r) {
			t.Errorf("%s: %v, want a refusal", tc.name, err)
			continue
		}
		for _, env := range tc.bad {
			if !strings.Contains(r.What, env) || !strings.Contains(r.Try, env+"=") {
				t.Errorf("%s: refusal %q / try %q does not name %s", tc.name, r.What, r.Try, env)
			}
		}
		if !strings.Contains(r.Try, "emu") {
			t.Errorf("%s: try %q runs no emu command", tc.name, r.Try)
		}
	}
	for _, base := range []string{strconv.Itoa(DefaultPortBase - portSpan - 1), strconv.Itoa(DefaultPortBase + portSpan + 1)} {
		if err := CheckInstance(envOf(with(portBaseEnv, base))); err != nil {
			t.Errorf("ports right beside the default's (%s): %v", base, err)
		}
	}
}
