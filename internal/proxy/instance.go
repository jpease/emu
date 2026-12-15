package proxy

import (
	"fmt"
	"os"
	"strings"

	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/sys"
)

// The names a session uses for the shared containers on its networks: the default instance's container names. A named
// instance's containers carry the instance in their names (ProxyContainer, GoProxyContainer) and join session networks
// under these as aliases too (ConnectArgs), so what a session and the image know is the same in every instance.
const (
	ProxyHost   = "emu-proxy"
	GoProxyHost = "emu-goproxy"
)

// ProxyContainer is the proxy's container: emu-proxy, or emu-NAME-proxy for a named instance.
func ProxyContainer() string { return instance.Object("proxy") }

// GoProxyContainer is the Go module proxy's container: emu-goproxy, or emu-NAME-goproxy for a named instance.
func GoProxyContainer() string { return instance.Object("goproxy") }

// EgressNetwork is the network compose.yaml gives the proxy for its egress and published ports.
func EgressNetwork() string { return instance.Object("egress") }

// LogVolume is the volume that holds the proxy's logs.
func LogVolume() string { return instance.Object("proxy-log") }

// ConnectArgs is the `docker network connect` that joins container, ProxyContainer() or GoProxyContainer(), to
// network, under alias unless "", and under the name a session knows it by (ProxyHost, GoProxyHost) where the
// instance's container name differs from it.
func ConnectArgs(network, container, alias string) []string {
	a := []string{"network", "connect"}
	if alias != "" {
		a = append(a, "--alias", alias)
	}
	for _, c := range [][2]string{{ProxyContainer(), ProxyHost}, {GoProxyContainer(), GoProxyHost}} {
		if container == c[0] && c[0] != c[1] {
			a = append(a, "--alias", c[1])
		}
	}
	return append(a, network, container)
}

// The compose.yaml variables that place the stack in the instance: the prefix of its container, network and volume
// names, and compose's own project name, which only a named instance sets (compose.yaml's name is the default's).
const (
	objectPrefixEnv   = "EMU_OBJECT_PREFIX"
	composeProjectEnv = "COMPOSE_PROJECT_NAME"
)

// setInstanceEnv sets the instance's compose.yaml variables before any `docker compose` run.
func setInstanceEnv() error {
	if err := os.Setenv(objectPrefixEnv, instance.Object("")); err != nil {
		return err
	}
	if n := instance.Name(); n != "" {
		return os.Setenv(composeProjectEnv, "emu-"+n)
	}
	return nil
}

// instanceSettings are the settings a named instance must give, each clear of the default instance's, with a value
// the refusal suggests: ports 1000 above the default's, and pools in 172.31/16 laid out as the defaults are in 172.30/16.
var instanceSettings = []struct{ env, example string }{
	{portBaseEnv, "4128"},
	{PoolLLMEnv, "172.31.64.0/18"},
	{PoolDevEnv, "172.31.128.0/18"},
	{PoolMCPEnv, "172.31.192.0/18"},
}

// CheckInstance refuses a named instance (EMU_INSTANCE) unless it publishes ports and carves session networks out of
// pools of its own: EMU_PORT_BASE and the three EMU_NET_POOL_* settings must each be set and clear of the default
// instance's, which would otherwise take the same host ports and hand out the same subnets. The default instance
// needs none of them.
func CheckInstance(getenv func(string) string) error {
	name := getenv(instance.Env)
	if name == "" {
		return nil
	}
	problems, envs := instanceProblems(getenv)
	if len(problems) == 0 {
		return nil
	}
	try := make([]string, 0, len(envs)+1)
	for _, s := range instanceSettings {
		if envs[s.env] {
			try = append(try, s.env+"="+s.example)
		}
	}
	return sys.Refuse(fmt.Sprintf("the emu instance %q needs ports and network pools of its own: %s", name, strings.Join(problems, "; ")),
		strings.Join(append(try, sys.Rerun()), " "))
}

// poolEnvs are the settings of the three pools, in the order ParsePools takes them.
var poolEnvs = []string{PoolLLMEnv, PoolDevEnv, PoolMCPEnv}

// instanceProblems are what is wrong with a named instance's ports and pools, and the settings they concern.
func instanceProblems(getenv func(string) string) (problems []string, envs map[string]bool) {
	envs = map[string]bool{}
	add := func(why string, env ...string) {
		problems = append(problems, why)
		for _, e := range env {
			envs[e] = true
		}
	}
	if v := getenv(portBaseEnv); v == "" {
		add(portBaseEnv+" is not set", portBaseEnv)
	} else if why := portBaseClash(v); why != "" {
		add(why, portBaseEnv)
	}
	missing := false
	for _, env := range poolEnvs {
		if getenv(env) == "" {
			add(env+" is not set", env)
			missing = true
		}
	}
	if missing {
		return problems, envs // ParsePools would read a missing pool as the default's
	}
	pools, err := ParsePools(getenv(PoolLLMEnv), getenv(PoolDevEnv), getenv(PoolMCPEnv))
	if err != nil {
		add(err.Error(), poolEnvs...)
		return problems, envs
	}
	for _, c := range poolClashes(pools) {
		add(c[1], c[0])
	}
	return problems, envs
}

// portSpan is how far above the port base the highest published port lies: the Go module proxy's image route (D-430),
// above the last slot's verify listener (D-191), every VM slot's listeners and the Go module proxy's port.
var portSpan = max(goproxy.Port, goproxy.ImagePort, vmSlotLast(VMSlots-1), vmLinuxLast()) - SquidPortLLM

// portBaseClash is why port base v cannot serve a named instance: not a valid base, or its published ports overlap the
// default instance's; "" when it can.
func portBaseClash(v string) string {
	base, err := parsePortBase(v)
	if err != nil {
		return fmt.Sprintf("%s: %v", portBaseEnv, err)
	}
	if base <= DefaultPortBase+portSpan && DefaultPortBase <= base+portSpan {
		return fmt.Sprintf("%s=%d publishes ports %d-%d, which overlap the default instance's %d-%d", portBaseEnv, base,
			base, base+portSpan, DefaultPortBase, DefaultPortBase+portSpan)
	}
	return ""
}

// poolClashes are the pools of ps that overlap one of the default instance's: {setting, why} pairs.
func poolClashes(ps Pools) [][2]string {
	def, err := ParsePools("", "", "")
	if err != nil {
		panic("emu's default network pools do not parse: " + err.Error())
	}
	var out [][2]string
	for _, p := range []struct {
		env string
		pl  Pool
	}{{PoolLLMEnv, ps.LLM}, {PoolDevEnv, ps.Dev}, {PoolMCPEnv, ps.MCP}} {
		for _, d := range []Pool{def.LLM, def.Dev, def.MCP} {
			if p.pl.prefix.Overlaps(d.prefix) {
				out = append(out, [2]string{p.env, fmt.Sprintf("%s=%s overlaps the default instance's pool %s", p.env, p.pl, d)})
				break
			}
		}
	}
	return out
}
