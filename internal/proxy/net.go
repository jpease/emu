// Package proxy is the shared egress proxy: network profiles and host ports, allowlists, session address
// pools, the rendered Squid configuration and the compose project.
package proxy

import (
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/sys"
)

// NetProfile is the egress profile of a session.
type NetProfile string

// The --net values.
const (
	NetLLM NetProfile = "llm"
	NetDev NetProfile = "dev"
)

// ParseNetProfile accepts the --net values.
func ParseNetProfile(s string) (NetProfile, error) {
	switch p := NetProfile(s); p {
	case NetLLM, NetDev:
		return p, nil
	}
	return "", sys.Errorf("--net must be llm or dev")
}

// The proxy's fixed listeners inside its container (http_port in the rendered squid.conf). They never move: container
// sessions reach llm and dev on their own networks, key forwarders reach keys and MCP gateways reach mcp on theirs,
// the Go module proxy reaches goproxy on its own (compose.yaml's goproxy network), and keys and mcp are published on
// the host (HostPorts).
const (
	SquidPortLLM     = 3128
	SquidPortDev     = 3129
	SquidPortKeys    = 3130
	SquidPortMCP     = 3131
	SquidPortGoProxy = 3151 // after slot 0's VM listeners and the Go module proxy's own port; never published
)

// HostPorts are the 127.0.0.1 ports the proxy's compose project publishes: the keys and mcp listeners and the Go module
// proxy (goproxy.Port), each at the port base plus its container port's distance from SquidPortLLM. The default base
// publishes each on its own number. The VM listeners have no host port, as the proxy VM alone has them.
type HostPorts struct{ base int }

const DefaultPortBase = SquidPortLLM

func PortsAt(base int) HostPorts { return HostPorts{base: base} }

// Of is the host port of listener l.
func (h HostPorts) Of(l Listener) int { return h.base + l.Port - SquidPortLLM }

// GoProxy is the host port of the Go module proxy.
func (h HostPorts) GoProxy() int { return h.base + goproxy.Port - SquidPortLLM }

// The compose.yaml variables holding the published ports: the keys and mcp listeners' and the Go module proxy's.
const (
	ProxyPortKeysEnv    = "EMU_PORT_KEYS"
	ProxyPortMCPEnv     = "EMU_PORT_MCP"
	ProxyPortGoProxyEnv = "EMU_PORT_GOPROXY"
)
